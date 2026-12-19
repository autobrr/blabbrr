use crate::{
    fixture::{self, Account, ORIGIN},
    provider::{self, LocalSender, Log},
};
use anyhow::{Context, Result, anyhow, ensure};
use blabbrr_relay::{Platform, Relay};
use bytes::Bytes;
use reqwest::{Client, header::HeaderValue, redirect::Policy};
use rustix::process::{Pid, Signal, kill_process};
use serde_json::{Value, json};
use std::{
    env, fs,
    net::Ipv4Addr,
    path::{Path, PathBuf},
    process::Stdio,
    time::{Duration, Instant},
};
use tempfile::TempDir;
use tokio::{
    io::{AsyncBufReadExt, BufReader},
    net::TcpListener,
    process::{Child, Command},
    signal::unix::{SignalKind, signal},
    task::JoinHandle,
    time::timeout,
};

const DATABASE: &str = "relay.sqlite";

fn origin(port: u16) -> String {
    format!("http://{}:{port}", Ipv4Addr::LOCALHOST)
}

fn registration(platform: Platform, token: &str, account: &Account) -> Value {
    match platform {
        Platform::Apple => {
            json!({"platform":"apple", "token":token, "publicKey":account.key, "environment":"production"})
        }
        Platform::Google => {
            json!({"platform":"google", "token":token, "publicKey":account.key})
        }
    }
}

fn client() -> Result<Client> {
    Client::builder()
        .no_proxy()
        .redirect(Policy::none())
        .timeout(Duration::from_secs(12))
        .connect_timeout(Duration::from_secs(1))
        .build()
        .context("cannot initialize HTTP")
}

pub async fn serve(port: u16, provider: u16) -> Result<()> {
    let sender = LocalSender {
        http: client()?,
        url: origin(provider),
    };
    let Ok(mut relay) = Relay::open(Path::new(DATABASE), sender) else {
        println!("rejected");
        anyhow::bail!("relay refused database");
    };
    relay
        .configure(Some(Ipv4Addr::LOCALHOST.into()), None)
        .map_err(|_| anyhow!("cannot configure relay"))?;
    let mut terminate = signal(SignalKind::terminate())?;
    let listener = TcpListener::bind((Ipv4Addr::LOCALHOST, port)).await?;
    println!("{}", listener.local_addr()?.port());
    relay
        .serve(listener, async move {
            terminate.recv().await;
        })
        .await?;
    Ok(())
}

pub struct Rig {
    child: Option<Child>,
    dir: TempDir,
    port: u16,
    provider: u16,
    task: JoinHandle<()>,
    registrations: u32,
    pub driver: Driver,
}

impl Drop for Rig {
    fn drop(&mut self) {
        self.task.abort();
    }
}

impl Rig {
    pub async fn new() -> Result<Self> {
        let scratch = PathBuf::from(env::var_os("HOME").context("HOME")?)
            .join(".cache/agent-scratch/blabbrr-relay/eval");
        fs::create_dir_all(&scratch)?;
        let log = Log::default();
        let (provider, task) = provider::listen(log.clone()).await?;
        let mut rig = Self {
            child: None,
            dir: tempfile::tempdir_in(scratch)?,
            port: 0,
            provider,
            task,
            registrations: 0,
            driver: Driver {
                http: client()?,
                body: fixture::record(),
                log,
            },
        };
        ensure!(rig.start().await?, "fresh database rejected");
        Ok(rig)
    }

    pub fn database(&self) -> PathBuf {
        self.dir.path().join(DATABASE)
    }

    pub fn pid(&self) -> u32 {
        self.child.as_ref().unwrap().id().unwrap()
    }

    pub async fn start(&mut self) -> Result<bool> {
        ensure!(self.child.is_none());
        let mut child = Command::new(env::current_exe()?)
            .current_dir(self.dir.path())
            .env_clear()
            .arg("--serve")
            .arg(self.port.to_string())
            .arg(self.provider.to_string())
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .kill_on_drop(true)
            .spawn()?;
        let mut output = BufReader::new(child.stdout.take().unwrap());
        let mut line = String::new();
        timeout(Duration::from_secs(10), output.read_line(&mut line)).await??;
        if line.trim() == "rejected" {
            ensure!(
                !timeout(Duration::from_secs(2), child.wait())
                    .await??
                    .success()
            );
            return Ok(false);
        }
        let port = line.trim().parse::<u16>().context("relay did not start")?;
        ensure!(port > 0 && (self.port == 0 || self.port == port));
        self.port = port;
        self.child = Some(child);
        Ok(true)
    }

    pub async fn stop(&mut self) -> Result<()> {
        let pid = Pid::from_raw(self.pid() as i32).unwrap();
        kill_process(pid, Signal::TERM)?;
        let mut child = self.child.take().unwrap();
        ensure!(
            timeout(Duration::from_secs(15), child.wait())
                .await??
                .success(),
            "shutdown failed"
        );
        Ok(())
    }

    pub fn stats(&self) -> Result<Value> {
        ensure!(self.child.is_none());
        blabbrr_relay::stats(&self.database()).map_err(|_| anyhow!("stats failed"))
    }

    pub async fn health(&self) -> Result<(u16, Value)> {
        let response = self
            .driver
            .http
            .get(format!("{}/health", origin(self.port)))
            .send()
            .await
            .map_err(|_| anyhow!("health request failed"))?;
        Ok((
            response.status().as_u16(),
            response.json().await.unwrap_or(Value::Null),
        ))
    }

    pub async fn register(&mut self, account: &Account, platform: Platform) -> Result<Phone> {
        let (code, phone) = self.try_register(account, platform).await?;
        phone.with_context(|| format!("registration HTTP {code}"))
    }

    pub async fn try_register(
        &mut self,
        account: &Account,
        platform: Platform,
    ) -> Result<(u16, Option<Phone>)> {
        let token = fixture::random::<32>()
            .iter()
            .map(|b| format!("{b:02x}"))
            .collect::<String>();
        let body = registration(platform, &token, account);
        let source = Ipv4Addr::from(u32::from(Ipv4Addr::LOCALHOST) + self.registrations / 30);
        self.registrations += 1;
        let host = origin(self.port);
        let response = self
            .driver
            .http
            .post(format!("{host}/v1/devices"))
            .header("x-real-ip", source.to_string())
            .json(&body)
            .send()
            .await
            .map_err(|_| anyhow!("registration failed"))?;
        let code = response.status().as_u16();
        if code != 201 {
            return Ok((code, None));
        }
        let value: Value = response
            .json()
            .await
            .map_err(|_| anyhow!("registration not JSON"))?;
        let id = value["endpoint"]
            .as_str()
            .and_then(|s| s.strip_prefix(ORIGIN))
            .and_then(|s| s.strip_prefix("/v1/push/"))
            .filter(|id| {
                id.len() >= 22
                    && id
                        .bytes()
                        .all(|b| b.is_ascii_alphanumeric() || b == b'-' || b == b'_')
            })
            .context("invalid push address")?;
        let phone = Phone {
            url: format!("{host}/v1/push/{id}"),
            secret: value["secret"]
                .as_str()
                .context("no device secret")?
                .to_owned(),
            auth: account.auth.clone(),
            device: self.driver.log.lock().unwrap().register(platform, token),
        };
        Ok((code, Some(phone)))
    }

    pub async fn phones(&mut self, count: usize) -> Result<Vec<Phone>> {
        let mut phones = Vec::with_capacity(count);
        for i in 0..count {
            let platform = if i % 2 == 0 {
                Platform::Apple
            } else {
                Platform::Google
            };
            phones.push(self.register(&Account::new(), platform).await?);
        }
        Ok(phones)
    }
}

#[derive(Clone)]
pub struct Driver {
    http: Client,
    body: Bytes,
    pub log: Log,
}

#[derive(Clone)]
pub struct Phone {
    url: String,
    secret: String,
    pub auth: HeaderValue,
    device: usize,
}

pub struct Reply {
    pub code: u16,
    pub failure: Option<&'static str>,
    pub elapsed: Duration,
    pub retry_after: Option<u64>,
    pub body: Bytes,
}

impl Driver {
    pub fn separate_pool(&self) -> Result<Self> {
        Ok(Self {
            http: client()?,
            body: self.body.clone(),
            log: self.log.clone(),
        })
    }

    pub fn plan(&self, phone: &Phone) -> usize {
        self.log.lock().unwrap().plan(phone.device)
    }

    pub async fn rebind(&self, phone: &Phone, account: &Account) -> Result<Phone> {
        let (platform, token) = self.log.lock().unwrap().device(phone.device);
        let response = self
            .http
            .put(&phone.url)
            .bearer_auth(&phone.secret)
            .json(&registration(platform, &token, account))
            .send()
            .await
            .map_err(|_| anyhow!("device update failed"))?;
        ensure!(response.status() == 204);
        Ok(Phone {
            auth: account.auth.clone(),
            ..phone.clone()
        })
    }

    pub async fn status(&self, phone: &Phone) -> Result<(u16, Value)> {
        let response = self
            .http
            .get(&phone.url)
            .bearer_auth(&phone.secret)
            .send()
            .await
            .map_err(|_| anyhow!("device status failed"))?;
        let status = response.status().as_u16();
        if status != 200 {
            return Ok((status, Value::Null));
        }
        Ok((
            status,
            response
                .json()
                .await
                .map_err(|_| anyhow!("device status not JSON"))?,
        ))
    }

    pub async fn push(&self, phone: &Phone, topic: usize) -> Reply {
        self.push_version(phone, topic, "blabbrr/dev (linux amd64)")
            .await
    }

    pub async fn push_version(&self, phone: &Phone, topic: usize, version: &str) -> Reply {
        let start = Instant::now();
        let response = self
            .http
            .post(&phone.url)
            .header("x-real-ip", Ipv4Addr::LOCALHOST.to_string())
            .header("user-agent", version)
            .header("authorization", phone.auth.clone())
            .header("content-type", "application/octet-stream")
            .header("content-encoding", "aes128gcm")
            .header("ttl", "43200")
            .header("urgency", "high")
            .header("topic", topic.to_string())
            .body(self.body.clone())
            .send()
            .await;
        let mut code = 0;
        let mut retry_after = None;
        let mut body = Bytes::new();
        let mut failure = None;
        match response {
            Ok(response) => {
                let status = response.status().as_u16();
                retry_after = response
                    .headers()
                    .get("retry-after")
                    .and_then(|v| v.to_str().ok()?.parse().ok());
                match response.bytes().await {
                    Ok(bytes) => {
                        code = status;
                        body = bytes;
                    }
                    Err(_) => failure = Some("body"),
                }
            }
            Err(e) if e.is_connect() => failure = Some("connect"),
            Err(e) if e.is_timeout() => failure = Some("timeout"),
            Err(_) => failure = Some("other"),
        }
        Reply {
            code,
            failure,
            retry_after,
            body,
            elapsed: start.elapsed(),
        }
    }

    pub async fn once(&self, phone: &Phone, expected: u16) -> Result<Reply> {
        let topic = self.plan(phone);
        let reply = self.push(phone, topic).await;
        ensure!(
            reply.code == expected,
            "expected HTTP {expected}, observed {}",
            reply.code
        );
        let log = self.log.lock().unwrap();
        let receipt = log.receipt(topic);
        ensure!(
            log.unexpected == 0 && receipt.accepted == u32::from(expected == 201),
            "provider acceptance mismatch"
        );
        ensure!(
            receipt.attempts == u32::from(matches!(expected, 201 | 410 | 502)),
            "provider attempt mismatch"
        );
        Ok(reply)
    }
}
