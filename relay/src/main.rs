#![forbid(unsafe_code)]

use blabbrr_relay::{Providers, Relay, set_blocked, stats};
use std::{env, net::SocketAddr, path::PathBuf, process::ExitCode};
use tokio::{
    net::TcpListener,
    signal::unix::{SignalKind, signal},
};

fn setting(name: &'static str) -> Result<String, &'static str> {
    env::var(name).ok().filter(|v| !v.is_empty()).ok_or(name)
}

#[tokio::main(worker_threads = 4)]
async fn main() -> ExitCode {
    match run().await {
        Ok(()) => ExitCode::SUCCESS,
        Err(reason) => {
            eprintln!("relay: {reason}");
            ExitCode::FAILURE
        }
    }
}

async fn run() -> Result<(), &'static str> {
    let args: Vec<String> = env::args().skip(1).collect();
    let db = PathBuf::from(setting("RELAY_DATABASE")?);
    match args.as_slice() {
        [action] if action == "stats" => {
            println!("{}", stats(&db).map_err(|_| "cannot load counters")?);
            return Ok(());
        }
        [action, key] if action == "block" || action == "unblock" => {
            return set_blocked(&db, key, action == "block").map_err(|_| "cannot update account");
        }
        [] => {}
        _ => return Err("usage: blabbrr-relay [stats | block PUBLIC_KEY | unblock PUBLIC_KEY]"),
    }
    let listen: SocketAddr = env::var("RELAY_LISTEN")
        .unwrap_or_else(|_| "127.0.0.1:8787".into())
        .parse()
        .map_err(|_| "invalid listen address")?;
    if !listen.ip().is_loopback() {
        return Err("listen on loopback behind a TLS proxy");
    }
    let proxy = env::var("RELAY_PROXY")
        .ok()
        .map(|address| address.parse())
        .transpose()
        .map_err(|_| "invalid proxy address")?;
    let countries = env::var_os("RELAY_COUNTRIES").map(PathBuf::from);
    let sender = Providers::new(
        setting("RELAY_APNS_KEY")?.as_ref(),
        &setting("RELAY_APNS_KEY_ID")?,
        &setting("RELAY_APNS_TEAM")?,
        &setting("RELAY_APNS_TOPIC")?,
        setting("RELAY_FCM_KEY")?.as_ref(),
    )
    .map_err(|_| "invalid provider configuration or unsafe key permissions")?;
    let mut relay = Relay::open(&db, sender).map_err(|_| "cannot open database")?;
    relay
        .configure(proxy, countries.as_deref())
        .map_err(|_| "cannot open country database")?;
    let mut terminate = signal(SignalKind::terminate()).map_err(|_| "cannot observe shutdown")?;
    let listener = TcpListener::bind(listen)
        .await
        .map_err(|_| "cannot bind socket")?;
    relay
        .serve(listener, async move {
            tokio::select! {
                _ = terminate.recv() => {}
                _ = tokio::signal::ctrl_c() => {}
            }
        })
        .await
        .map_err(|_| "listener stopped")
}
