use blabbrr_relay::{Delivery, Outcome, Platform, Sender};
use bytes::Bytes;
use http_body_util::Empty;
use hyper::{Request, Response, body::Incoming, server::conn::http1, service::service_fn};
use hyper_util::rt::TokioIo;
use reqwest::Client;
use std::{
    io,
    net::Ipv4Addr,
    sync::{Arc, Mutex},
    time::Duration,
};
use tokio::{net::TcpListener, task::JoinHandle, time::sleep};

pub struct LocalSender {
    pub http: Client,
    pub url: String,
}

fn platform_name(platform: Platform) -> &'static str {
    match platform {
        Platform::Apple => "apple",
        Platform::Google => "google",
    }
}

impl Sender for LocalSender {
    async fn send(&self, delivery: Delivery<'_>) -> Outcome {
        let response = self
            .http
            .post(&self.url)
            .header("x-platform", platform_name(delivery.platform()))
            .header("x-device", delivery.token())
            .header("x-topic", delivery.topic())
            .send()
            .await;
        match response.map(|r| r.status().as_u16()) {
            Ok(200) => Outcome::Accepted,
            Ok(400) => Outcome::Refused,
            Ok(410) => Outcome::Gone,
            _ => Outcome::Failed,
        }
    }
}

#[derive(Clone, Copy, Default)]
pub enum Mode {
    #[default]
    Ok,
    Slow(Duration),
    Down,
    Drop,
    Expired,
    Refused,
    Gone,
}

#[derive(Default, Clone, Copy)]
pub struct Receipt {
    device: usize,
    pub attempts: u32,
    pub accepted: u32,
}

#[derive(Default)]
pub struct Journal {
    devices: Vec<(Platform, String)>,
    calls: Vec<Receipt>,
    pub modes: [Mode; 2],
    pub unexpected: usize,
}

pub type Log = Arc<Mutex<Journal>>;

impl Journal {
    pub fn register(&mut self, platform: Platform, token: String) -> usize {
        self.devices.push((platform, token));
        self.devices.len() - 1
    }

    pub fn device(&self, id: usize) -> (Platform, String) {
        self.devices[id].clone()
    }

    pub fn plan(&mut self, device: usize) -> usize {
        self.calls.push(Receipt {
            device,
            ..Receipt::default()
        });
        self.calls.len() - 1
    }

    pub fn receipt(&self, topic: usize) -> Receipt {
        self.calls[topic]
    }

    pub fn in_flight(&self) -> usize {
        self.calls
            .iter()
            .filter(|r| r.attempts > 0 && r.accepted == 0)
            .count()
    }

    pub fn accepted(&self) -> usize {
        self.calls.iter().map(|r| r.accepted as usize).sum()
    }

    fn receive(&mut self, req: &Request<Incoming>) -> Option<(usize, Mode)> {
        let headers = req.headers();
        let topic = headers
            .get("x-topic")?
            .to_str()
            .ok()?
            .parse::<usize>()
            .ok()?;
        let receipt = self.calls.get_mut(topic)?;
        let (platform, token) = &self.devices[receipt.device];
        if headers.get("x-platform")? != platform_name(*platform)
            || headers.get("x-device")? != token
        {
            return None;
        }
        receipt.attempts += 1;
        Some((topic, self.modes[*platform as usize]))
    }
}

async fn reply(log: Log, request: Request<Incoming>) -> io::Result<Response<Empty<Bytes>>> {
    let (topic, mode) = {
        let mut journal = log.lock().unwrap();
        let Some(call) = journal.receive(&request) else {
            journal.unexpected += 1;
            return Err(io::Error::other("unexpected delivery"));
        };
        call
    };
    let status = match mode {
        Mode::Ok => 200,
        Mode::Slow(delay) => {
            sleep(delay).await;
            200
        }
        Mode::Down => 503,
        Mode::Drop => return Err(io::Error::other("provider closed connection")),
        Mode::Expired => 401,
        Mode::Refused => 400,
        Mode::Gone => 410,
    };
    if status == 200 {
        log.lock().unwrap().calls[topic].accepted += 1;
    }
    Ok(Response::builder()
        .status(status)
        .body(Empty::new())
        .unwrap())
}

pub async fn listen(log: Log) -> io::Result<(u16, JoinHandle<()>)> {
    let socket = TcpListener::bind((Ipv4Addr::LOCALHOST, 0)).await?;
    let port = socket.local_addr()?.port();
    let task = tokio::spawn(async move {
        while let Ok((stream, _)) = socket.accept().await {
            let log = log.clone();
            tokio::spawn(async move {
                let _ = http1::Builder::new()
                    .serve_connection(
                        TokioIo::new(stream),
                        service_fn(move |req| reply(log.clone(), req)),
                    )
                    .await;
            });
        }
    });
    Ok((port, task))
}
