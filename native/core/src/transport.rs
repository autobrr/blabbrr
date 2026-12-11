use crate::{Event, Message, Page, Snapshot};
use reqwest::blocking::{Client, Response};
use serde::Deserialize;
use serde_json::json;
use std::{
    io::{BufRead, BufReader},
    sync::{Arc, Weak},
    thread,
    time::Duration,
};

type Notify = dyn Fn(Event) + Send + Sync;

pub(crate) struct Connection {
    client: Client,
    api: String,
    notify: Arc<Notify>,
}

#[derive(Deserialize)]
struct Sent {
    messages: Vec<Message>,
    partial: bool,
}

impl Connection {
    pub fn demo(
        port: u16,
        password: String,
        notify: impl Fn(Event) + Send + Sync + 'static,
    ) -> Self {
        let connection = Self {
            client: Client::builder()
                .no_proxy()
                .redirect(reqwest::redirect::Policy::none())
                .cookie_store(true)
                .connect_timeout(Duration::from_secs(4))
                .timeout(Duration::from_secs(10))
                .build()
                .expect("HTTP client"),
            api: format!("http://127.0.0.1:{port}/api"),
            notify: Arc::new(notify),
        };
        let client = connection.client.clone();
        let api = connection.api.clone();
        let target = Arc::downgrade(&connection.notify);
        thread::spawn(move || {
            let login = client
                .post(format!("{api}/auth/login"))
                .header("X-Requested-With", "blabbrr")
                .json(&json!({"username":"demo", "password":password}))
                .send()
                .and_then(Response::error_for_status);
            if login.is_err() {
                if let Some(notify) = target.upgrade() {
                    notify(Event::LoginFailed);
                }
                return;
            }
            listen(client, api, target);
        });
        connection
    }

    pub fn history(&self, room: u64, before: Option<u64>, generation: u64) {
        let mut request = self
            .client
            .get(format!("{}/buffers/{room}/messages?limit=100", self.api));
        if let Some(id) = before {
            request = request.query(&[("before", id)]);
        }
        let notify = self.notify.clone();
        thread::spawn(move || {
            let page = request
                .send()
                .and_then(Response::error_for_status)
                .and_then(Response::json::<Page>)
                .ok();
            notify(Event::History { generation, page });
        });
    }

    pub fn send(&self, room: u64, text: &str, tag: &str) {
        let request = self
            .client
            .post(format!("{}/buffers/{room}/messages", self.api))
            .header("X-Requested-With", "blabbrr")
            .json(&json!({"text":text,"clientTag":tag}));
        let notify = self.notify.clone();
        let tag = tag.to_owned();
        thread::spawn(move || {
            let result = request
                .send()
                .and_then(Response::error_for_status)
                .and_then(Response::json::<Sent>);
            match result {
                Ok(sent) => notify(Event::Sent {
                    tag,
                    messages: sent.messages,
                    partial: sent.partial,
                }),
                Err(_) => notify(Event::SendFailed(tag)),
            }
        });
    }
}

fn listen(client: Client, api: String, target: Weak<Notify>) {
    let mut cursor = None;
    let mut backoff = 1;
    while target.strong_count() > 0 {
        let mut request = client
            .get(format!("{api}/events"))
            .timeout(Duration::from_secs(40));
        if let Some(last) = cursor {
            request = request.query(&[("after", last)]);
        }
        let stream = request.send().and_then(Response::error_for_status);
        if let Ok(stream) = stream {
            let mut kind = String::new();
            for line in BufReader::new(stream).lines().map_while(Result::ok) {
                let Some(notify) = target.upgrade() else {
                    return;
                };
                if let Some(name) = line.strip_prefix("event:") {
                    kind = name.trim().to_owned();
                } else if let Some(data) = line.strip_prefix("data:") {
                    match decode(&kind, data, &mut cursor) {
                        Ok(Some(event)) => {
                            backoff = 1;
                            notify(event);
                        }
                        Ok(None) => {}
                        Err(_) => break,
                    }
                }
            }
        } else if stream.as_ref().err().and_then(reqwest::Error::status)
            == Some(reqwest::StatusCode::UNAUTHORIZED)
        {
            if let Some(notify) = target.upgrade() {
                notify(Event::LoginFailed);
            }
            return;
        }
        if let Some(notify) = target.upgrade() {
            notify(Event::Disconnected);
        }
        thread::sleep(Duration::from_secs(backoff));
        backoff = (backoff * 2).min(15);
    }
}

fn decode(kind: &str, data: &str, cursor: &mut Option<u64>) -> serde_json::Result<Option<Event>> {
    Ok(Some(match kind {
        "snapshot" => {
            let snapshot: Snapshot = serde_json::from_str(data)?;
            cursor.get_or_insert(snapshot.head);
            Event::Online(snapshot)
        }
        "message" => {
            let message: Message = serde_json::from_str(data)?;
            *cursor = Some(cursor.unwrap_or_default().max(message.id));
            Event::Incoming(message)
        }
        "reset" => {
            #[derive(Deserialize)]
            struct Reset {
                head: u64,
            }
            *cursor = Some(serde_json::from_str::<Reset>(data)?.head);
            Event::Reset
        }
        "network" => Event::Network(serde_json::from_str(data)?),
        _ => return Ok(None),
    }))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_second_drop_during_replay_keeps_the_last_delivered_position() {
        let mut cursor = None;
        decode(
            "snapshot",
            r#"{"networks":[],"buffers":[],"head":50}"#,
            &mut cursor,
        )
        .unwrap();
        assert_eq!(cursor, Some(50));
        decode(
            "snapshot",
            r#"{"networks":[],"buffers":[],"head":72}"#,
            &mut cursor,
        )
        .unwrap();
        assert_eq!(cursor, Some(50));
        decode(
            "message",
            r#"{"id":53,"buffer":1,"ts":0,"nick":"fox","kind":"message","text":"hello"}"#,
            &mut cursor,
        )
        .unwrap();
        decode(
            "snapshot",
            r#"{"networks":[],"buffers":[],"head":83}"#,
            &mut cursor,
        )
        .unwrap();
        assert_eq!(cursor, Some(53));
        decode("reset", r#"{"head":3097}"#, &mut cursor).unwrap();
        assert_eq!(cursor, Some(3097));
    }
}
