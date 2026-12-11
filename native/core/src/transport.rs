use crate::{Call, Cursor, Event, Message, Page, Pending, Snapshot};
use reqwest::{
    Url,
    blocking::{Client, RequestBuilder, Response},
    cookie::{CookieStore, Jar},
};
use serde::Deserialize;
use serde_json::{Value, json};
use std::{
    io::{BufRead, BufReader},
    sync::{Arc, Weak},
    thread,
    time::Duration,
};
type Notify = dyn Fn(Event) + Send + Sync;

pub trait SessionStore: Send + Sync {
    fn load(&self, api: &str) -> Option<String>;
    fn save(&self, api: &str, cookie: Option<&str>) -> bool;
}

pub struct Login {
    pub server: String,
    pub username: String,
    pub password: String,
    pub setup: bool,
    pub store: Option<Arc<dyn SessionStore>>,
    pub restore: bool,
}

pub(crate) struct Connection {
    client: Client,
    api: String,
    notify: Arc<Notify>,
    jar: Arc<Jar>,
    store: Option<Arc<dyn SessionStore>>,
}

#[derive(Deserialize)]
struct Sent {
    messages: Vec<Message>,
    partial: bool,
    note: Option<String>,
    opened: Option<u64>,
}

fn endpoint(server: &str) -> Result<String, String> {
    let error = "Enter a server URL starting with https:// or http://";
    let url = Url::parse(server.trim()).map_err(|_| error)?;
    if !matches!(url.scheme(), "https" | "http")
        || url.host().is_none()
        || url.query().is_some()
        || url.fragment().is_some()
        || !url.username().is_empty()
        || url.password().is_some()
    {
        return Err(error.into());
    }
    Ok(format!("{}/api", url.as_str().trim_end_matches('/')))
}

fn execute(req: RequestBuilder) -> Result<Value, String> {
    let response = req.send().map_err(|e| {
        if e.is_timeout() {
            "Request timed out"
        } else {
            "Couldn’t reach the server"
        }
    })?;
    let status = response.status();
    if status.as_u16() == 204 {
        return Ok(Value::Null);
    }
    let data = response.json::<Value>();
    if !status.is_success() {
        return Err(data
            .ok()
            .and_then(|v| v["error"].as_str().map(str::to_owned))
            .unwrap_or_else(|| status.to_string()));
    }
    data.map_err(|_| "Unexpected server response".into())
}

fn save(jar: &Jar, api: &str, store: &dyn SessionStore, notify: &Notify) {
    let url = Url::parse(&format!("{api}/events")).expect("validated URL");
    let header = jar.cookies(&url);
    if !store.save(api, header.as_ref().and_then(|v| v.to_str().ok())) {
        notify(Event::Notice("Couldn’t update the system keyring.".into()));
    }
}

impl Connection {
    pub fn connect(
        login: Login,
        notify: impl Fn(Event) + Send + Sync + 'static,
    ) -> Result<Self, String> {
        let api = endpoint(&login.server)?;
        let jar = Arc::new(Jar::default());
        let client = Client::builder()
            .no_proxy()
            .redirect(reqwest::redirect::Policy::none())
            .cookie_provider(jar.clone())
            .connect_timeout(Duration::from_secs(6))
            .timeout(Duration::from_secs(15))
            .build()
            .map_err(|_| "Couldn’t start the HTTP client")?;
        let connection = Self {
            client: client.clone(),
            api: api.clone(),
            notify: Arc::new(notify),
            jar: jar.clone(),
            store: login.store.clone(),
        };
        let target = Arc::downgrade(&connection.notify);
        thread::spawn(move || {
            let result = if login.restore {
                if let Some(cookie) = login.store.as_ref().and_then(|s| s.load(&api)) {
                    let url = Url::parse(&format!("{api}/events")).expect("validated URL");
                    for pair in cookie.split("; ") {
                        jar.add_cookie_str(&format!("{pair}; Path=/"), &url)
                    }
                    execute(client.get(format!("{api}/auth/me")))
                } else {
                    Err("Sign in again".into())
                }
            } else {
                let path = if login.setup { "setup" } else { "login" };
                execute(client.post(format!("{api}/auth/{path}")).header("X-Requested-With","blabbrr")
                    .json(&json!({"username":login.username,"password":login.password,"rememberMe":login.store.is_some()})))
            };
            drop(login.password);
            if let Some(notify) = target.upgrade() {
                if let Err(reason) = result {
                    notify(Event::LoginFailed(reason));
                    return;
                }
                if let Some(store) = login.store {
                    save(&jar, &api, &*store, &*notify)
                }
            } else {
                return;
            }
            listen(client, api, target);
        });
        Ok(connection)
    }
    pub fn picture(
        &self,
        key: crate::Picture,
        done: impl FnOnce(Option<Vec<u8>>) + Send + 'static,
    ) {
        use std::io::Read;
        let req = match key {
            crate::Picture::Icon(id, hash) => self
                .client
                .get(format!("{}/networks/{id}/icon", self.api))
                .query(&[("v", hash)]),
            crate::Picture::Preview(token) => {
                if token.is_empty()
                    || !token
                        .bytes()
                        .all(|b| b.is_ascii_alphanumeric() || matches!(b, b'-' | b'_'))
                {
                    done(None);
                    return;
                }
                self.client.get(format!("{}/previews/{token}", self.api))
            }
        };
        thread::spawn(move || {
            let result = req
                .send()
                .and_then(Response::error_for_status)
                .ok()
                .and_then(|r| {
                    const MAX: u64 = 8 << 20;
                    let mut bytes = Vec::new();
                    r.take(MAX + 1).read_to_end(&mut bytes).ok()?;
                    (bytes.len() <= MAX as usize).then_some(bytes)
                });
            done(result);
        });
    }
    pub fn request(&self, id: u64, call: Call) {
        let logout = matches!(call, Call::Logout);
        let change = matches!(call, Call::Password(_));
        let req = call
            .build(&self.client, &self.api)
            .timeout(Duration::from_secs(60));
        let notify = self.notify.clone();
        let (api, jar, store) = (self.api.clone(), self.jar.clone(), self.store.clone());
        thread::spawn(move || {
            let result = execute(req);
            if let Some(store) = store
                && result.is_ok()
            {
                if logout {
                    store.save(&api, None);
                } else if change {
                    save(&jar, &api, &*store, &*notify)
                }
            }
            notify(Event::Response(id, result))
        });
    }
    pub fn history(&self, room: u64, cursor: Cursor, generation: u64) {
        let req = self
            .client
            .get(format!("{}/buffers/{room}/messages?limit=100", self.api));
        let req = match cursor {
            Cursor::Latest => req,
            Cursor::Around(id) => req.query(&[("around", id)]),
            Cursor::Before(id) => req.query(&[("before", id)]),
            Cursor::After(id) => req.query(&[("after", id)]),
        };
        let notify = self.notify.clone();
        thread::spawn(move || {
            let page = req
                .send()
                .and_then(Response::error_for_status)
                .and_then(Response::json::<Page>)
                .ok();
            notify(Event::History { generation, page });
        });
    }
    pub fn send(&self, p: &Pending) {
        let mut body = json!({"text":p.text,"clientTag":p.tag});
        if let Some((id, quote)) = &p.reply {
            body["replyTo"] = json!(id);
            body["quote"] = json!(quote)
        }
        let request = self
            .client
            .post(format!("{}/buffers/{}/messages", self.api, p.room))
            .header("X-Requested-With", "blabbrr")
            .timeout(Duration::from_secs(60))
            .json(&body);
        let notify = self.notify.clone();
        let tag = p.tag.clone();
        thread::spawn(move || {
            let result = execute(request).and_then(|v| {
                serde_json::from_value::<Sent>(v).map_err(|_| "Unexpected server response".into())
            });
            match result {
                Ok(sent) => notify(Event::Sent {
                    tag,
                    messages: sent.messages,
                    partial: sent.partial,
                    opened: sent.opened,
                    note: sent.note,
                }),
                Err(reason) => notify(Event::SendFailed(tag, reason)),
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
                notify(Event::LoginFailed("Session expired. Sign in again.".into()));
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
        "buffer" => Event::Buffer(serde_json::from_str(data)?),
        "read" => Event::Read(serde_json::from_str(data)?),
        "preferences" => Event::Preferences(serde_json::from_str(data)?),
        "members" => Event::Members(
            serde_json::from_str::<Value>(data)?["buffer"]
                .as_u64()
                .unwrap_or_default(),
        ),
        "revised" => {
            #[derive(Deserialize)]
            struct Revised {
                buffer: u64,
                messages: Vec<Message>,
            }
            let r: Revised = serde_json::from_str(data)?;
            Event::Revised(r.buffer, r.messages)
        }
        "networks-ordered" => {
            #[derive(Deserialize)]
            struct Order {
                networks: Vec<u64>,
            }
            Event::Order(serde_json::from_str::<Order>(data)?.networks)
        }
        "network-removed" => Event::Removed(
            serde_json::from_str::<Value>(data)?["id"]
                .as_u64()
                .unwrap_or_default(),
        ),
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
