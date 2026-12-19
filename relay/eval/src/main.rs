mod faults;
mod fixture;
mod limits;
mod provider;
mod rig;
mod traffic;

use anyhow::Result;
use std::env;

#[tokio::main(worker_threads = 4)]
async fn main() -> Result<()> {
    let args: Vec<_> = env::args().skip(1).collect();
    match args.as_slice() {
        [cmd, port, provider] if cmd == "--serve" => {
            rig::serve(port.parse()?, provider.parse()?).await
        }
        [cmd] if cmd == "limits" => limits::run(true).await,
        [cmd] if cmd == "load" => traffic::load(600).await,
        [cmd] if cmd == "soak" => traffic::load(3600).await,
        [cmd] if cmd == "fairness" => traffic::fairness().await,
        [cmd] if cmd == "restart" => faults::restart().await,
        [cmd] if cmd == "faults" => {
            faults::providers(true).await?;
            faults::damage().await
        }
        [cmd] if cmd == "disk" => faults::disk().await,
        [cmd] if cmd == "smoke" => {
            limits::run(false).await?;
            limits::bindings().await?;
            faults::providers(false).await?;
            faults::damage().await?;
            traffic::load(2).await
        }
        _ => anyhow::bail!("choose smoke, load, soak, fairness, restart, limits, faults or disk"),
    }
}
