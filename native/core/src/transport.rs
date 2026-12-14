use crate::{Attachment, Auth, Chat, Effect, Event, GateProblem};
use reqwest::{
    Url,
    blocking::{Client, Response},
    cookie::{CookieStore, Jar},
};
use serde_json::{Value, json};
use std::{
    collections::HashMap,
    fs::File,
    io::{BufRead, BufReader},
    sync::{Arc, Weak, mpsc},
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
    pub store: Option<Arc<dyn SessionStore>>,
    pub preferred: Option<u64>,
}

pub(crate) struct Connection {
    client: Client,
    api: String,
    notify: Arc<Notify>,
    timer: mpsc::Sender<Option<u64>>,
    stream: Option<Arc<()>>,
    jar: Arc<Jar>,
    store: Option<Arc<dyn SessionStore>>,
    held: HashMap<String, Arc<Attachment>>,
}

pub fn same_server(left: &str, right: &str) -> bool {
    matches!((endpoint(left), endpoint(right)), (Ok(a), Ok(b)) if a == b)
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

#[derive(serde::Deserialize, Debug, PartialEq)]
#[serde(rename_all = "lowercase")]
pub(super) enum SessionChange {
    Save,
    Clear,
}

impl SessionChange {
    fn commit(&self, jar: &Jar, api: &str, store: &dyn SessionStore) -> bool {
        match self {
            Self::Clear => store.save(api, None),
            Self::Save => {
                let url = Url::parse(&format!("{api}/events")).expect("validated URL");
                jar.cookies(&url)
                    .as_ref()
                    .and_then(|header| header.to_str().ok())
                    .is_some_and(|cookie| store.save(api, Some(cookie)))
            }
        }
    }
}

impl Chat {
    pub fn message_link(&self, query: &str) -> Option<String> {
        let root = self.connection.as_ref()?.api.strip_suffix("/api")?;
        Some(format!("{root}/{query}"))
    }

    pub fn authenticate(
        &mut self,
        username: &str,
        password: &str,
        again: &str,
        store: Option<Arc<dyn SessionStore>>,
    ) -> Result<(), GateProblem> {
        let username = username.trim();
        if !matches!(self.auth, Auth::Setup | Auth::Locked) {
            return Err(GateProblem::default());
        }
        self.check_gate(username, password, again)?;
        let remember = store.is_some();
        if let Some(connection) = self.connection.as_mut() {
            connection.store = store;
        }
        self.apply(json!({"op":"authenticate", "login":{
            "username":username, "password":password, "rememberMe":remember
        }}))
        .ok_or_else(GateProblem::default)?;
        Ok(())
    }
}

impl Connection {
    pub fn connect(
        login: Login,
        notify: impl Fn(Event) + Send + Sync + 'static,
    ) -> Result<Self, String> {
        let api = endpoint(&login.server)?;
        let site = format!("{}/", api.strip_suffix("/api").expect("validated API path"));
        let jar = Arc::new(Jar::default());
        let client = Client::builder()
            .no_proxy()
            .redirect(reqwest::redirect::Policy::none())
            .cookie_provider(jar.clone())
            .connect_timeout(Duration::from_secs(6))
            .timeout(Duration::from_secs(15))
            .build()
            .map_err(|_| "Couldn’t start the HTTP client")?;
        let notify: Arc<Notify> = Arc::new(notify);
        let (timer, rx) = mpsc::channel();
        let target = Arc::downgrade(&notify);
        thread::spawn(move || clock(rx, target));
        let connection = Self {
            client,
            api: api.clone(),
            notify,
            jar: jar.clone(),
            store: login.store.clone(),
            timer,
            stream: None,
            held: HashMap::new(),
        };
        let target = Arc::downgrade(&connection.notify);
        thread::spawn(move || {
            if let Some(cookie) = login.store.as_ref().and_then(|s| s.load(&api)) {
                let url = Url::parse(&format!("{api}/events")).expect("validated URL");
                for pair in cookie.split("; ") {
                    jar.add_cookie_str(&format!("{pair}; Path=/"), &url)
                }
            }
            if let Some(notify) = target.upgrade() {
                notify(Event::Input(
                    json!({"op":"start", "preferred":login.preferred, "site":site}),
                ));
            }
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
    pub fn hold(&mut self, handle: String, file: Attachment) {
        self.held.insert(handle, Arc::new(file));
    }
    pub fn schedule(&self, delay: Option<u64>) {
        let _ = self.timer.send(delay);
    }
    pub fn perform(&mut self, effect: Effect) {
        match effect {
            Effect::Refused { error } => (self.notify)(Event::LoginFailed(error)),
            Effect::Attached(_) => {}
            Effect::Released { paths } => {
                for path in paths {
                    self.held.remove(&path);
                }
            }
            Effect::Result { id, error, value } => {
                (self.notify)(Event::Response(id, error.map_or(Ok(value), Err)))
            }
            Effect::Stream { id, path } => {
                let lease = Arc::new(());
                let token = Arc::downgrade(&lease);
                self.stream = Some(lease);
                let notify = Arc::downgrade(&self.notify);
                let req = self
                    .client
                    .get(self.url(&path))
                    .timeout(Duration::from_secs(86400));
                thread::spawn(move || {
                    let response = req.send().and_then(Response::error_for_status);
                    if let Ok(stream) = response {
                        let mut kind = String::new();
                        let mut data = Vec::new();
                        for line in BufReader::new(stream).lines().map_while(Result::ok) {
                            if token.strong_count() == 0 {
                                return;
                            }
                            if let Some(name) = line.strip_prefix("event:") {
                                kind = name.trim().into()
                            } else if let Some(part) = line.strip_prefix("data:") {
                                data.push(part.trim_start().to_owned())
                            } else if line.is_empty() && !data.is_empty() {
                                let Some(send) = notify.upgrade() else { return };
                                send(frame(id, &kind, &data.join("\n")));
                                kind.clear();
                                data.clear();
                            }
                        }
                    } else if response.err().and_then(|e| e.status())
                        == Some(reqwest::StatusCode::UNAUTHORIZED)
                    {
                        if token.strong_count() > 0
                            && let Some(send) = notify.upgrade()
                        {
                            send(Event::LoginFailed("Session expired. Sign in again.".into()));
                        }
                        return;
                    }
                    if token.strong_count() > 0
                        && let Some(send) = notify.upgrade()
                    {
                        send(frame(id, "error", ""));
                    }
                });
            }
            Effect::Http {
                id,
                method,
                path,
                body,
                file,
                timeout_ms,
                session,
            } => {
                let mut req = self
                    .client
                    .request(
                        method.parse().expect("shared client HTTP method"),
                        self.url(&path),
                    )
                    .header("X-Requested-With", "blabbrr")
                    .timeout(Duration::from_millis(timeout_ms));
                if let Some(body) = body {
                    req = req.json(&body)
                }
                let upload = file.map(|handle| self.held.get(&handle).cloned());
                let target = Arc::downgrade(&self.notify);
                let pending = session
                    .zip(self.store.clone())
                    .map(|(change, store)| (change, store, self.api.clone(), self.jar.clone()));
                thread::spawn(move || {
                    let req = match upload {
                        None => Some(req),
                        Some(file) => file.and_then(|file| {
                            let req = req
                                .header(reqwest::header::CONTENT_TYPE, "application/octet-stream");
                            match &*file {
                                Attachment::Path(path) => std::fs::metadata(path)
                                    .ok()
                                    .filter(|meta| meta.is_file())
                                    .and_then(|_| File::open(path).ok())
                                    .map(|f| req.body(f)),
                                Attachment::Bytes { bytes, .. } => Some(req.body(bytes.clone())),
                            }
                        }),
                    };
                    let (status, payload) = match req.map(|req| req.send()) {
                        Some(Ok(r)) => (
                            i32::from(r.status().as_u16()),
                            r.json::<Value>().unwrap_or_default(),
                        ),
                        Some(Err(e)) => (if e.is_timeout() { -1 } else { 0 }, Value::Null),
                        None => (-2, Value::Null),
                    };
                    let Some(send) = target.upgrade() else { return };
                    if let Some((change, store, api, jar)) = pending
                        && (200..300).contains(&status)
                        && !change.commit(&jar, &api, &*store)
                    {
                        send(Event::Notice("Couldn’t update the system keyring.".into()));
                    }
                    send(Event::Input(
                        json!({"op":"response","id":id,"status":status,"payload":payload}),
                    ))
                });
            }
        }
    }
    fn url(&self, path: &str) -> String {
        format!(
            "{}/{}",
            self.api,
            path.strip_prefix("/api/").expect("shared client API path")
        )
    }
}

fn frame(id: u64, kind: &str, data: &str) -> Event {
    Event::Input(json!({"op":"frame","id":id,"type":kind,"data":data}))
}

fn clock(rx: mpsc::Receiver<Option<u64>>, notify: Weak<Notify>) {
    let mut delay = None;
    loop {
        delay = if let Some(ms) = delay {
            match rx.recv_timeout(Duration::from_millis(ms)) {
                Ok(next) => next,
                Err(mpsc::RecvTimeoutError::Timeout) => {
                    let Some(send) = notify.upgrade() else { return };
                    send(Event::Input(json!({"op":"tick"})));
                    None
                }
                Err(_) => return,
            }
        } else if let Ok(next) = rx.recv() {
            next
        } else {
            return;
        };
    }
}
