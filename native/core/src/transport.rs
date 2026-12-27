use crate::images::{self, Prepared};
use crate::{Attachment, Auth, Chat, Effect, Event, GateProblem, Inbox, Input, Script};
use bytes::Bytes;
use reqwest::{
    Url,
    blocking::{Client, Response},
    cookie::{CookieStore, Jar},
    header::{ACCEPT_ENCODING, HeaderMap, HeaderName, HeaderValue},
};
use serde_json::{Value, json};
use std::{
    collections::HashMap,
    io::{BufRead, BufReader, Read},
    sync::{
        Arc, Mutex, Weak,
        atomic::{AtomicBool, Ordering},
        mpsc,
    },
    thread,
    time::{Duration, Instant},
};
#[derive(serde::Deserialize)]
pub(crate) enum UploadHeader {
    #[serde(rename = "X-API-Key")]
    ApiKey,
    Authorization,
}

#[derive(serde::Deserialize)]
#[serde(untagged)]
pub(crate) enum ProviderUpload {
    Put {
        disposition: String,
    },
    Multipart {
        header: Option<UploadHeader>,
        key: String,
        name: String,
    },
}

impl std::fmt::Debug for ProviderUpload {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str("ProviderUpload")
    }
}

type Notify = dyn Fn(Event) + Send + Sync;

pub trait SessionStore: Send + Sync {
    fn load(&self, api: &str) -> Option<String>;
    fn save(&self, api: &str, cookie: Option<&str>) -> bool;
}

const CLIENT_HEADER: &str = "blabbrr-client";

pub struct Login {
    pub client: &'static str,
    pub autobrr_dialogs: bool,
    pub script: Script,
    pub server: String,
    pub store: Option<Arc<dyn SessionStore>>,
    pub preferred: Option<u64>,
    pub build: crate::Build,
    pub appearance: Option<Value>,
}

static CODEC: std::sync::Mutex<()> = std::sync::Mutex::new(());

enum Held {
    Path(std::path::PathBuf),
    Ready(Source),
    Pending {
        opened: mpsc::Receiver<Source>,
        _lease: Arc<()>,
    },
}

#[derive(Clone)]
enum Source {
    File(Arc<std::fs::File>, Option<std::time::SystemTime>),
    Bytes(Bytes),
}

impl Held {
    fn for_upload(&mut self) -> Option<Self> {
        match self {
            Self::Path(path) => Some(Self::Path(path.clone())),
            Self::Ready(source) => Some(Self::Ready(source.clone())),
            Self::Pending { opened, .. } => {
                let source = opened.try_recv().ok()?;
                *self = Self::Ready(source.clone());
                Some(Self::Ready(source))
            }
        }
    }

    fn source(self) -> Option<Source> {
        match self {
            Self::Ready(source) => Some(source),
            Self::Pending { opened, .. } => opened.try_recv().ok(),
            Self::Path(_) => None,
        }
    }
}

impl Source {
    fn read_image(self, size: u64) -> Option<Bytes> {
        match self {
            Self::Bytes(bytes) => (bytes.len() as u64 == size).then_some(bytes),
            Self::File(file, modified) => {
                let meta = file.metadata().ok()?;
                if meta.len() != size || meta.modified().ok() != modified {
                    return None;
                }
                let mut read = vec![0; usize::try_from(size).ok()?];
                read_exact_at(&file, &mut read, 0).ok()?;
                Some(read.into())
            }
        }
    }
}

#[cfg(unix)]
fn read_exact_at(file: &std::fs::File, read: &mut [u8], offset: u64) -> std::io::Result<()> {
    std::os::unix::fs::FileExt::read_exact_at(file, read, offset)
}

#[cfg(windows)]
fn read_exact_at(file: &std::fs::File, read: &mut [u8], offset: u64) -> std::io::Result<()> {
    use std::os::windows::fs::FileExt;
    let mut done = 0;
    while done < read.len() {
        match file.seek_read(&mut read[done..], offset + done as u64)? {
            0 => return Err(std::io::ErrorKind::UnexpectedEof.into()),
            n => done += n,
        }
    }
    Ok(())
}

fn file_body(file: Arc<std::fs::File>, size: u64) -> reqwest::Body {
    const CHUNK: u64 = 64 * 1024;
    reqwest::Body::wrap_stream(futures_util::stream::try_unfold(0, move |offset| {
        let file = file.clone();
        async move {
            let length = CHUNK.min(size - offset);
            if length == 0 {
                return Ok(None);
            }
            let chunk = tokio::task::spawn_blocking(move || {
                let mut chunk = vec![0; length as usize];
                read_exact_at(&file, &mut chunk, offset).map(|()| Bytes::from(chunk))
            })
            .await
            .map_err(std::io::Error::other)??;
            Ok::<_, std::io::Error>(Some((chunk, offset + length)))
        }
    }))
}

pub(crate) struct Connection {
    client: Client,
    pool_suspect: bool,
    name: HeaderValue,
    api: String,
    notify: Arc<Notify>,
    timer: mpsc::Sender<Option<u64>>,
    stream: Option<Arc<()>>,
    jar: Arc<Jar>,
    store: Option<Arc<SessionWriter>>,
    session_change: Option<mpsc::Receiver<()>>,
    held: HashMap<String, Held>,
    transfers: HashMap<String, tokio::sync::oneshot::Sender<()>>,
    uploader: reqwest::Client,
}

pub fn same_server(left: &str, right: &str) -> bool {
    matches!((endpoint(left), endpoint(right)), (Ok(a), Ok(b)) if a == b)
}

pub fn site_of(server: &str) -> Option<String> {
    let api = endpoint(server).ok()?;
    Some(format!("{}/", api.strip_suffix("/api")?))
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

struct SessionWriter {
    store: Arc<dyn SessionStore>,
    writing: Mutex<()>,
    closed: AtomicBool,
}

impl SessionWriter {
    fn new(store: Arc<dyn SessionStore>) -> Arc<Self> {
        Arc::new(Self {
            store,
            writing: Mutex::new(()),
            closed: AtomicBool::new(false),
        })
    }

    fn clear(self: Arc<Self>, api: String) -> mpsc::Receiver<bool> {
        self.closed.store(true, Ordering::Release);
        let (tx, rx) = mpsc::channel();
        thread::spawn(move || {
            let _writer = self.writing.lock().unwrap();
            let _ = tx.send(self.store.save(&api, None));
        });
        rx
    }

    fn save(&self, api: &str, jar: &Jar) -> bool {
        let _writer = self.writing.lock().unwrap();
        if self.closed.load(Ordering::Acquire) {
            return true;
        }
        let url = Url::parse(&format!("{api}/events")).expect("validated URL");
        jar.cookies(&url)
            .as_ref()
            .and_then(|header| header.to_str().ok())
            .is_some_and(|cookie| self.store.save(api, Some(cookie)))
    }
}

impl Chat {
    pub fn message_link(&self, query: &str) -> Option<String> {
        let root = self.connection.as_ref()?.api.strip_suffix("/api")?;
        Some(format!("{root}/{query}"))
    }

    pub fn redeem_provider(
        &mut self,
        code: String,
        verifier: String,
        store: Option<Arc<dyn SessionStore>>,
    ) -> Option<()> {
        let remember = store.is_some();
        self.connection.as_mut()?.store = store.map(SessionWriter::new);
        self.apply(json!({"op":"authenticate", "login":{
            "code":code, "verifier":verifier, "rememberMe":remember, "lasting":remember
        }}))?;
        Some(())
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
            connection.store = store.map(SessionWriter::new);
        }
        self.apply(json!({"op":"authenticate", "login":{
            "username":username, "password":password, "rememberMe":remember, "lasting":remember
        }}))
        .ok_or_else(GateProblem::default)?;
        Ok(())
    }
}

#[cfg(feature = "test-clock")]
impl Chat {
    pub fn trust_gofile_fixture(&mut self, pem: &[u8], port: u16) {
        self.connection.as_mut().unwrap().uploader = upload_client()
            .resolve("upload.gofile.io", ([127, 0, 0, 1], port).into())
            .add_root_certificate(reqwest::Certificate::from_pem(pem).unwrap())
            .build()
            .unwrap();
    }

    pub fn trust_upload_fixture(&mut self, pem: &[u8]) {
        self.connection.as_mut().unwrap().uploader = upload_client()
            .add_root_certificate(reqwest::Certificate::from_pem(pem).unwrap())
            .build()
            .unwrap();
    }
}

pub fn upload_approval(dir: &std::path::Path, key: &str, version: &str, save: bool) -> bool {
    use ring::digest::{SHA256, digest};
    let path = dir.join(hex::encode(digest(&SHA256, key.as_bytes())));
    let value = digest(&SHA256, version.as_bytes());
    if save {
        return std::fs::create_dir_all(dir)
            .and_then(|_| std::fs::write(path, value))
            .is_ok();
    }
    std::fs::read(path).is_ok_and(|stored| stored == value.as_ref())
}

fn upload_client() -> reqwest::ClientBuilder {
    reqwest::Client::builder()
        .no_gzip()
        .no_proxy()
        .redirect(reqwest::redirect::Policy::none())
        .connect_timeout(Duration::from_secs(6))
}

/// How long an event stream may stay silent before its read ends and lets go of
/// the connection. The shared client gives up on a silent stream after 40 s.
const STREAM_SILENCE: Duration = Duration::from_secs(45);
const PICTURE_TIMEOUT: Duration = Duration::from_secs(15);

fn server_client(name: &HeaderValue, jar: &Arc<Jar>, silence: Duration) -> reqwest::Result<Client> {
    Client::builder()
        .default_headers(HeaderMap::from_iter([(
            HeaderName::from_static(CLIENT_HEADER),
            name.clone(),
        )]))
        .no_proxy()
        .redirect(reqwest::redirect::Policy::none())
        .cookie_provider(jar.clone())
        .connect_timeout(Duration::from_secs(6))
        .timeout(silence)
        .build()
}

impl Connection {
    pub fn connect(
        login: Login,
        notify: impl Fn(Event) + Send + Sync + 'static,
    ) -> Result<Self, String> {
        let api = endpoint(&login.server)?;
        let site = format!("{}/", api.strip_suffix("/api").expect("validated API path"));
        let jar = Arc::new(Jar::default());
        let name = HeaderValue::from_str(&format!("{}/{}", login.client, login.build.version))
            .map_err(|_| "Couldn’t read this build’s version")?;
        let client = server_client(&name, &jar, STREAM_SILENCE)
            .map_err(|_| "Couldn’t start the HTTP client")?;
        let notify: Arc<Notify> = Arc::new(notify);
        let (timer, rx) = mpsc::channel();
        let target = Arc::downgrade(&notify);
        thread::spawn(move || clock(rx, target));
        let connection = Self {
            client,
            pool_suspect: false,
            name,
            api: api.clone(),
            notify,
            jar: jar.clone(),
            store: login.store.clone().map(SessionWriter::new),
            session_change: None,
            timer,
            stream: None,
            held: HashMap::new(),
            transfers: HashMap::new(),
            uploader: upload_client()
                .build()
                .map_err(|_| "Couldn’t start the upload client")?,
        };
        let target = Arc::downgrade(&connection.notify);
        thread::spawn(move || {
            let saved = login.store.as_ref().and_then(|s| s.load(&api));
            let signed_in = saved.is_some();
            if let Some(cookie) = saved {
                let url = Url::parse(&format!("{api}/events")).expect("validated URL");
                for pair in cookie.split("; ") {
                    jar.add_cookie_str(&format!("{pair}; Path=/"), &url)
                }
            }
            if let Some(notify) = target.upgrade() {
                notify(Event::Input(
                    json!({
                        "op":"start", "preferred":login.preferred, "signedIn":signed_in, "site":site,
                        "autobrrDialogs":login.autobrr_dialogs, "build":login.build,
                        "appearance":login.appearance,
                    })
                    .into(),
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
        let client = self.client.clone();
        thread::spawn(move || {
            let result = req
                .timeout(PICTURE_TIMEOUT)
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
            drop(client);
        });
    }
    pub fn hold(&mut self, handle: String, file: Attachment) {
        let held = match file {
            Attachment::Path(path) => Held::Path(path),
            Attachment::Bytes { bytes, .. } => Held::Ready(Source::Bytes(bytes.into())),
        };
        self.held.insert(handle, held);
    }
    pub fn schedule(&self, delay: Option<u64>) {
        let _ = self.timer.send(delay);
    }
    pub fn perform(&mut self, effect: Effect) {
        match effect {
            Effect::Refused { error } => (self.notify)(Event::LoginFailed(error)),
            Effect::Attached(_) => {}
            Effect::Inspect { id, handle } => {
                let (opened, file) = mpsc::channel();
                let selected = self.held.get_mut(&handle).map(|held| {
                    std::mem::replace(
                        held,
                        Held::Pending {
                            opened: file,
                            _lease: Arc::new(()),
                        },
                    )
                });
                let target = Arc::downgrade(&self.notify);
                thread::spawn(move || {
                    let header = match selected {
                        Some(Held::Path(path)) => inspect(&path, opened).ok(),
                        _ => None,
                    };
                    if let Some(send) = target.upgrade() {
                        send(Event::Input(Input::Response {
                            id,
                            status: if header.is_some() { 200 } else { -2 },
                            body: json!(header).to_string(),
                        }));
                    }
                });
            }
            Effect::Image {
                id,
                handle,
                size,
                job,
                output,
            } => {
                let (ready, opened) = mpsc::channel();
                let lease = Arc::new(());
                let token = Arc::downgrade(&lease);
                let source = self.held.remove(&handle).and_then(Held::source);
                if let Some(source) = &source {
                    self.held.insert(handle, Held::Ready(source.clone()));
                    self.held.insert(
                        output,
                        Held::Pending {
                            opened,
                            _lease: lease,
                        },
                    );
                }
                let target = Arc::downgrade(&self.notify);
                thread::spawn(move || {
                    let result = source.and_then(|source| {
                        let _guard = CODEC.lock().unwrap_or_else(|e| e.into_inner());
                        let stopped = || token.strong_count() == 0;
                        if stopped() {
                            return None;
                        }
                        let bytes = source.read_image(size)?;
                        match std::panic::catch_unwind(|| images::prepare(&bytes, job, stopped))
                            .ok()??
                        {
                            Prepared::Original => Some(json!(size)),
                            Prepared::Transparent => Some(json!("transparent")),
                            Prepared::Unavailable => Some(json!("unavailable")),
                            Prepared::Clean(bytes) => {
                                let length = bytes.len() as u64;
                                ready.send(Source::Bytes(bytes.into())).ok()?;
                                Some(json!(length))
                            }
                        }
                    });
                    if let Some(send) = target.upgrade() {
                        send(Event::Input(Input::Response {
                            id,
                            status: if result.is_some() { 200 } else { -2 },
                            body: json!(result).to_string(),
                        }));
                    }
                });
            }
            Effect::Released { paths } => {
                for path in paths {
                    self.held.remove(&path);
                    self.transfers.remove(&path);
                }
            }
            Effect::Result { id, error, value } => {
                (self.notify)(Event::Response(id, error.map_or(Ok(value), Err)))
            }
            Effect::Hangup => {
                self.stream = None;
                self.pool_suspect = true;
            }
            Effect::Stream { id, path } => {
                self.replace_suspect_pool();
                let lease = Arc::new(());
                let token = Arc::downgrade(&lease);
                self.stream = Some(lease);
                let notify = Arc::downgrade(&self.notify);
                let req = self
                    .client
                    .get(self.url(&path))
                    .header(ACCEPT_ENCODING, "identity");
                thread::spawn(move || {
                    let inbox = Inbox::default();
                    let mut deliver = |kind, data| {
                        let Some(send) = notify.upgrade() else {
                            return false;
                        };
                        if inbox.push(kind, data) {
                            let inbox = inbox.clone();
                            send(Event::Input(Input::Frames { id, inbox }));
                        }
                        true
                    };
                    let response = req.send().and_then(Response::error_for_status);
                    if let Ok(stream) = response {
                        let reader = BufReader::with_capacity(64 * 1024, stream);
                        read_stream(reader, &token, &mut deliver);
                    }
                    if token.strong_count() > 0 {
                        deliver("error".into(), String::new());
                    }
                });
            }
            Effect::Http {
                id,
                method,
                path,
                body,
                file,
                size,
                media_type,
                provider,
                timeout_ms,
                session,
            } => {
                if let Some(handle) = file {
                    self.upload(
                        id,
                        handle,
                        &path,
                        size,
                        (media_type, provider),
                        Duration::from_millis(timeout_ms),
                    );
                    return;
                }
                if session != Some(SessionChange::Clear) {
                    self.replace_suspect_pool();
                }
                let timeout = Duration::from_millis(timeout_ms);
                let mut req = self
                    .client
                    .request(
                        method.parse().expect("shared client HTTP method"),
                        self.url(&path),
                    )
                    .header("X-Requested-With", "blabbrr")
                    .timeout(timeout);
                if let Some(body) = body {
                    req = req.json(&body)
                }
                let client = self.client.clone();
                let target = Arc::downgrade(&self.notify);
                let (finished, finishing) = mpsc::channel::<()>();
                let earlier = session
                    .is_some()
                    .then(|| self.session_change.replace(finishing))
                    .flatten();
                let pending = session
                    .zip(self.store.clone())
                    .map(|(change, store)| (change, store, self.api.clone(), self.jar.clone()));
                let removal = match &pending {
                    Some((SessionChange::Clear, store, api, _)) => {
                        Some((Instant::now(), store.clone().clear(api.clone())))
                    }
                    _ => None,
                };
                thread::spawn(move || {
                    if let Some(earlier) = earlier {
                        let waiting = Instant::now();
                        let _ = earlier.recv_timeout(timeout / 2);
                        req = req.timeout(timeout.saturating_sub(waiting.elapsed()));
                    }
                    let (status, body) = match req.send() {
                        Ok(mut r) => {
                            let mut body = String::new();
                            if r.read_to_string(&mut body).is_err() {
                                body.clear();
                            }
                            (i32::from(r.status().as_u16()), body)
                        }
                        Err(e) => (if e.is_timeout() { -1 } else { 0 }, String::new()),
                    };
                    drop(finished);
                    let removed = removal.is_none_or(|(started, rx)| {
                        rx.recv_timeout(timeout.saturating_sub(started.elapsed())) == Ok(true)
                    });
                    let Some(send) = target.upgrade() else { return };
                    if !removed {
                        send(Event::Notice(
                            "Couldn’t remove the saved session from the system keyring.".into(),
                        ));
                    }
                    if let Some((SessionChange::Save, store, api, jar)) = pending
                        && (200..300).contains(&status)
                        && !store.save(&api, &jar)
                    {
                        send(Event::Notice("Couldn’t update the system keyring.".into()));
                    }
                    send(Event::Input(Input::Response { id, status, body }));
                    drop(client);
                });
            }
        }
    }
    fn upload(
        &mut self,
        id: u64,
        handle: String,
        path: &str,
        size: Option<u64>,
        (media_type, provider): (Option<String>, Option<ProviderUpload>),
        timeout: Duration,
    ) {
        let media_type = media_type.unwrap_or_else(|| "application/octet-stream".into());
        let external = provider.is_some();
        let (request, multipart) = match provider {
            Some(ProviderUpload::Put { disposition }) => (
                self.uploader
                    .put(path)
                    .header(reqwest::header::CONTENT_TYPE, media_type)
                    .header(reqwest::header::CONTENT_DISPOSITION, disposition),
                None,
            ),
            Some(ProviderUpload::Multipart { header, key, name }) => {
                let request = self.uploader.post(path);
                let request = match header {
                    Some(UploadHeader::ApiKey) => request.header("X-API-Key", key),
                    Some(UploadHeader::Authorization) => request.header("Authorization", key),
                    None => request,
                };
                (request, Some((name, media_type)))
            }
            None => {
                let url = Url::parse(&self.url(path)).expect("validated API path");
                let mut request = self
                    .uploader
                    .post(url.clone())
                    .header(CLIENT_HEADER, self.name.clone())
                    .header("X-Requested-With", "blabbrr")
                    .header(reqwest::header::CONTENT_TYPE, media_type);
                if let Some(cookie) = self.jar.cookies(&url) {
                    request = request.header(reqwest::header::COOKIE, cookie);
                }
                (request, None)
            }
        };
        let request = request.timeout(timeout);
        let file = if !external {
            self.held.get_mut(&handle).and_then(Held::for_upload)
        } else {
            self.held.remove(&handle)
        };
        let (cancel, stopped) = tokio::sync::oneshot::channel();
        self.transfers.insert(handle, cancel);
        let target = Arc::downgrade(&self.notify);
        thread::spawn(move || {
            let result = match tokio::runtime::Builder::new_current_thread()
                .enable_all()
                .build()
            {
                Ok(runtime) => runtime.block_on(async {
                    tokio::select! {
                        biased;
                        _ = stopped => None,
                        answer = send_file(request, file, size, multipart, external) => Some(answer),
                    }
                }),
                Err(_) => Some((0, String::new())),
            };
            if let (Some((status, body)), Some(send)) = (result, target.upgrade()) {
                send(Event::Input(Input::Response { id, status, body }));
            }
        });
    }
    fn replace_suspect_pool(&mut self) {
        if !self.pool_suspect {
            return;
        }
        if let Ok(client) = server_client(&self.name, &self.jar, STREAM_SILENCE) {
            let retired = std::mem::replace(&mut self.client, client);
            thread::spawn(move || drop(retired));
            self.pool_suspect = false;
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

fn inspect(path: &std::path::Path, opened: mpsc::Sender<Source>) -> std::io::Result<Vec<u8>> {
    let not_regular =
        || std::io::Error::new(std::io::ErrorKind::InvalidInput, "expected a regular file");
    if !path.metadata()?.is_file() {
        return Err(not_regular());
    }
    let mut options = std::fs::File::options();
    options.read(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        options.custom_flags(libc::O_NONBLOCK);
    }
    let file = options.open(path)?;
    let metadata = file.metadata()?;
    if !metadata.is_file() {
        return Err(not_regular());
    }
    let modified = metadata.modified().ok();
    let mut bytes = Vec::new();
    (&file).take(512).read_to_end(&mut bytes)?;
    let _ = opened.send(Source::File(Arc::new(file), modified));
    Ok(bytes)
}

async fn send_file(
    request: reqwest::RequestBuilder,
    file: Option<Held>,
    size: Option<u64>,
    multipart: Option<(String, String)>,
    external: bool,
) -> (i32, String) {
    let unreadable = (-2, String::new());
    let Some(size) = size else { return unreadable };
    let body = match file {
        Some(Held::Path(path)) if size == 0 => {
            if !tokio::fs::metadata(path)
                .await
                .is_ok_and(|m| m.is_file() && m.len() == 0)
            {
                return unreadable;
            }
            Vec::new().into()
        }
        file => match file.and_then(Held::source) {
            Some(Source::Bytes(bytes)) if bytes.len() as u64 == size => bytes.into(),
            Some(Source::File(file, modified)) => {
                if !file
                    .metadata()
                    .is_ok_and(|m| m.is_file() && m.len() == size && m.modified().ok() == modified)
                {
                    return unreadable;
                }
                file_body(file, size)
            }
            _ => return unreadable,
        },
    };
    let put = external && multipart.is_none();
    let request = if let Some((name, media_type)) = multipart {
        let part = reqwest::multipart::Part::stream_with_length(body, size).file_name(name);
        let Ok(part) = part.mime_str(&media_type) else {
            return unreadable;
        };
        request.multipart(reqwest::multipart::Form::new().part("file", part))
    } else {
        request
            .header(reqwest::header::CONTENT_LENGTH, size)
            .body(body)
    };
    match request.send().await {
        Ok(mut response) if external => {
            let status = i32::from(response.status().as_u16());
            if put {
                if status == 200 && !matches!(response.chunk().await, Ok(None)) {
                    return (0, String::new());
                }
                return (status, String::new());
            }
            let mut body = Vec::new();
            loop {
                match response.chunk().await {
                    Ok(Some(chunk)) if body.len() + chunk.len() <= 65536 => {
                        body.extend_from_slice(&chunk)
                    }
                    Ok(None) => return (status, String::from_utf8(body).unwrap_or_default()),
                    _ => return (status, String::new()),
                }
            }
        }
        Ok(response) => (
            i32::from(response.status().as_u16()),
            response.text().await.unwrap_or_default(),
        ),
        Err(e) => (if e.is_timeout() { -1 } else { 0 }, String::new()),
    }
}

fn read_stream(
    mut reader: BufReader<impl Read>,
    lease: &Weak<()>,
    mut send: impl FnMut(String, String) -> bool,
) {
    let mut kind = String::new();
    let mut data: Option<String> = None;
    let mut line = String::new();
    while lease.strong_count() > 0 {
        line.clear();
        let read = reader.read_line(&mut line);
        if lease.strong_count() == 0 || matches!(read, Ok(0) | Err(_)) {
            return;
        }
        let line = line.trim_end_matches(['\r', '\n']);
        if let Some(name) = line.strip_prefix("event:") {
            kind.clear();
            kind.push_str(name.trim());
        } else if let Some(part) = line.strip_prefix("data:") {
            if let Some(text) = &mut data {
                text.push('\n');
                text.push_str(part.trim_start());
            } else {
                data = Some(part.trim_start().to_owned());
            }
        } else if line.is_empty()
            && let Some(data) = data.take()
            && !send(std::mem::take(&mut kind), data)
        {
            return;
        }
    }
}

fn clock(rx: mpsc::Receiver<Option<u64>>, notify: Weak<Notify>) {
    let mut delay = None;
    loop {
        delay = if let Some(ms) = delay {
            match rx.recv_timeout(Duration::from_millis(ms)) {
                Ok(next) => next,
                Err(mpsc::RecvTimeoutError::Timeout) => {
                    let Some(send) = notify.upgrade() else { return };
                    send(Event::Input(json!({"op":"tick"}).into()));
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

#[cfg(test)]
mod tests {
    use super::*;

    fn upload_connection() -> (Connection, mpsc::Receiver<(u64, i32, String)>) {
        let (send, received) = mpsc::channel();
        let connection = Connection::connect(
            Login {
                client: "test",
                autobrr_dialogs: false,
                script: Script::DESKTOP,
                server: "http://127.0.0.1/".into(),
                store: None,
                preferred: None,
                build: crate::Build::default(),
                appearance: None,
            },
            move |event| {
                if let Event::Input(Input::Response { id, status, body }) = event {
                    send.send((id, status, body)).unwrap();
                }
            },
        )
        .unwrap();
        (connection, received)
    }

    fn get(id: u64, path: &str, session: Option<SessionChange>) -> Effect {
        Effect::Http {
            id,
            method: "GET".into(),
            path: path.into(),
            body: None,
            file: None,
            size: None,
            media_type: None,
            provider: None,
            timeout_ms: 2_000,
            session,
        }
    }

    fn kept_alive_server() -> (String, mpsc::Receiver<(usize, String, std::net::TcpStream)>) {
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let api = format!("http://{}/api", listener.local_addr().unwrap());
        let (seen, requests) = mpsc::channel();
        thread::spawn(move || {
            for (number, stream) in listener.incoming().enumerate() {
                let (stream, seen) = (stream.unwrap(), seen.clone());
                thread::spawn(move || {
                    let mut lines = BufReader::new(stream.try_clone().unwrap()).lines();
                    loop {
                        let head: Vec<String> = lines
                            .by_ref()
                            .map_while(Result::ok)
                            .take_while(|line| !line.is_empty())
                            .collect();
                        if head.is_empty() {
                            return;
                        }
                        let _ = seen.send((number, head.join("\n"), stream.try_clone().unwrap()));
                    }
                });
            }
        });
        (api, requests)
    }

    fn answer(mut stream: &std::net::TcpStream, headers: &str) {
        use std::io::Write;
        write!(
            stream,
            "HTTP/1.1 200 OK\r\n{headers}Content-Length: 0\r\n\r\n"
        )
        .unwrap();
    }

    #[test]
    fn a_reconnect_leaves_the_old_connections_and_finishes_their_requests() {
        let (mut connection, received) = upload_connection();
        let (api, requests) = kept_alive_server();
        connection.api = api;
        let request = || requests.recv_timeout(Duration::from_secs(5)).unwrap();
        let status = || {
            let (id, status, _) = received.recv_timeout(Duration::from_secs(5)).unwrap();
            (id, status)
        };

        connection.perform(get(1, "/api/first", None));
        let (first, _, stream) = request();
        answer(&stream, "Set-Cookie: session=kept; Path=/\r\n");
        assert_eq!(status(), (1, 200));
        connection.perform(get(2, "/api/slow", None));
        let (reused, _, slow) = request();
        assert_eq!(reused, first);
        connection.perform(get(3, "/api/beside", None));
        let (beside, _, stream) = request();
        answer(&stream, "");
        assert_eq!(status(), (3, 200));

        connection.perform(Effect::Hangup);
        connection.perform(get(4, "/api/version", None));
        let (fresh, head, stream) = request();
        assert!(fresh != first && fresh != beside);
        assert!(head.to_lowercase().contains("cookie: session=kept"));
        answer(&stream, "");
        assert_eq!(status(), (4, 200));
        connection.perform(get(5, "/api/after", None));
        let (after, _, stream) = request();
        assert_eq!(after, fresh);
        answer(&stream, "");
        assert_eq!(status(), (5, 200));

        answer(&slow, "");
        assert_eq!(status(), (2, 200));
        assert!(requests.try_recv().is_err());
    }

    fn open_stream(connection: &mut Connection, id: u64) {
        connection.perform(Effect::Stream {
            id,
            path: "/api/events".into(),
        });
    }

    #[test]
    fn a_new_event_stream_leaves_the_old_connections() {
        let (mut connection, received) = upload_connection();
        let (api, requests) = kept_alive_server();
        connection.api = api;
        let request = || requests.recv_timeout(Duration::from_secs(5)).unwrap();

        connection.perform(get(1, "/api/first", None));
        let (first, _, stream) = request();
        answer(&stream, "Set-Cookie: session=kept; Path=/\r\n");
        assert_eq!(
            received.recv_timeout(Duration::from_secs(5)).unwrap().1,
            200
        );
        connection.perform(Effect::Hangup);
        open_stream(&mut connection, 2);
        let (fresh, head, _stream) = request();
        assert_ne!(fresh, first);
        assert!(head.to_lowercase().contains("cookie: session=kept"));
    }

    #[test]
    fn a_silent_event_stream_lets_go_and_a_live_one_stays() {
        use std::io::{Read, Write};
        let (mut connection, _received) = upload_connection();
        let (api, requests) = kept_alive_server();
        connection.api = api;
        connection.client = server_client(
            &connection.name,
            &connection.jar,
            Duration::from_millis(500),
        )
        .unwrap();
        let mut open = |id| {
            open_stream(&mut connection, id);
            let (_, _, mut stream) = requests.recv_timeout(Duration::from_secs(5)).unwrap();
            write!(
                stream,
                "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\n"
            )
            .unwrap();
            stream
        };

        let mut live = open(1);
        for _ in 0..15 {
            live.write_all(b"event: ping\ndata: {}\n\n").unwrap();
            thread::sleep(Duration::from_millis(100));
        }
        live.set_nonblocking(true).unwrap();
        assert_eq!(
            live.read(&mut [0]).unwrap_err().kind(),
            std::io::ErrorKind::WouldBlock
        );
        live.set_nonblocking(false).unwrap();
        live.set_read_timeout(Some(Duration::from_secs(5))).unwrap();
        assert_eq!(live.read(&mut [0]).unwrap(), 0);
    }

    #[test]
    fn signing_out_uses_the_connection_that_is_already_open() {
        let (mut connection, received) = upload_connection();
        let (api, requests) = kept_alive_server();
        connection.api = api;
        let mut used = Vec::new();
        for (id, session) in [(1, None), (2, Some(SessionChange::Clear))] {
            connection.perform(get(id, "/api/auth", session));
            let (number, _, stream) = requests.recv_timeout(Duration::from_secs(5)).unwrap();
            used.push(number);
            answer(&stream, "");
            assert_eq!(
                received.recv_timeout(Duration::from_secs(5)).unwrap().1,
                200
            );
            connection.perform(Effect::Hangup);
        }
        assert_eq!(used, [0, 0]);
    }

    #[cfg(unix)]
    #[test]
    fn inspection_refuses_a_queued_file_replaced_by_a_pipe_without_a_writer() {
        let path = std::env::temp_dir().join(format!("blabbrr-{}", uuid::Uuid::new_v4()));
        std::fs::write(&path, b"photo").unwrap();
        let (mut connection, received) = upload_connection();
        connection.hold("queued".into(), Attachment::Path(path.clone()));
        std::fs::remove_file(&path).unwrap();
        assert!(
            std::process::Command::new("mkfifo")
                .arg(&path)
                .status()
                .unwrap()
                .success()
        );
        connection.perform(Effect::Inspect {
            id: 21,
            handle: "queued".into(),
        });
        let result = received.recv_timeout(Duration::from_secs(3));
        std::fs::remove_file(path).unwrap();
        assert_eq!(result.unwrap(), (21, -2, "null".into()));
    }

    #[test]
    fn empty_file_reaches_the_server_again_after_a_destination_change() {
        use std::{io::Write, net::TcpListener};

        let (mut connection, received) = upload_connection();
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        connection.api = format!("http://{}/api", listener.local_addr().unwrap());
        let path = std::env::temp_dir().join(format!("blabbrr-{}", uuid::Uuid::new_v4()));
        std::fs::write(&path, []).unwrap();
        connection.hold("empty".into(), Attachment::Path(path.clone()));
        let server = thread::spawn(move || {
            for status in ["409 Conflict", "400 Bad Request"] {
                let (mut client, _) = listener.accept().unwrap();
                client
                    .set_read_timeout(Some(Duration::from_secs(3)))
                    .unwrap();
                for line in BufReader::new(&client).lines() {
                    if line.unwrap().is_empty() {
                        break;
                    }
                }
                write!(
                    client,
                    "HTTP/1.1 {status}\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
                )
                .unwrap();
            }
        });
        for status in [409, 400] {
            connection.upload(
                1,
                "empty".into(),
                "/api/uploads",
                Some(0),
                (None, None),
                Duration::from_secs(3),
            );
            assert_eq!(
                received.recv_timeout(Duration::from_secs(5)).unwrap().1,
                status
            );
        }
        server.join().unwrap();
        std::fs::remove_file(path).unwrap();
    }

    #[test]
    fn original_upload_still_works_during_and_after_a_stopped_conversion() {
        use std::{io::Write, net::TcpListener};

        for immediate in [false, true] {
            let (mut connection, received) = upload_connection();
            let listener = TcpListener::bind("127.0.0.1:0").unwrap();
            connection.api = format!("http://{}/api", listener.local_addr().unwrap());
            let next = || received.recv_timeout(Duration::from_secs(5)).unwrap();
            let path = std::env::temp_dir().join(format!("blabbrr-{}", uuid::Uuid::new_v4()));
            std::fs::write(&path, b"photo").unwrap();
            connection.hold("original".into(), Attachment::Path(path.clone()));
            connection.perform(Effect::Inspect {
                id: 1,
                handle: "original".into(),
            });
            assert_eq!(next().1, 200);
            std::fs::remove_file(path).unwrap();

            let mut busy = Some(CODEC.lock().unwrap_or_else(|e| e.into_inner()));
            connection.perform(Effect::Image {
                id: 2,
                handle: "original".into(),
                output: "clean".into(),
                size: 5,
                job: serde_json::from_value(json!({"format":"png", "edge":0, "quality":85}))
                    .unwrap(),
            });
            connection.perform(Effect::Released {
                paths: vec!["clean".into()],
            });
            if !immediate {
                drop(busy.take());
                assert_eq!(next().1, -2);
            }
            let reply = thread::spawn(move || {
                let (mut client, _) = listener.accept().unwrap();
                client
                    .set_read_timeout(Some(Duration::from_secs(5)))
                    .unwrap();
                let mut reader = BufReader::new(&client);
                for line in reader.by_ref().lines() {
                    if line.unwrap().is_empty() {
                        break;
                    }
                }
                let mut body = [0; 5];
                reader.read_exact(&mut body).unwrap();
                client
                    .write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n")
                    .unwrap();
                body
            });
            connection.upload(
                3,
                "original".into(),
                "/api/uploads",
                Some(5),
                (None, None),
                Duration::from_secs(3),
            );
            assert_eq!(next(), (3, 200, String::new()), "immediate = {immediate}");
            assert_eq!(reply.join().unwrap(), *b"photo");
            if immediate {
                drop(busy);
                assert_eq!(next().1, -2);
            }
        }
    }

    #[test]
    fn an_original_upload_keeps_its_bytes_while_the_same_file_is_converted() {
        use std::{io::Write, net::TcpListener};

        let mut original = include_bytes!("../../../web/public/icon-192.png").to_vec();
        original.extend((0..24_u32 << 20).map(|i| (i / 251 + i) as u8));
        let size = original.len() as u64;
        for cancelled in [false, true] {
            let (mut connection, received) = upload_connection();
            let listener = TcpListener::bind("127.0.0.1:0").unwrap();
            connection.api = format!("http://{}/api", listener.local_addr().unwrap());
            let next = || received.recv_timeout(Duration::from_secs(20)).unwrap();
            let path = std::env::temp_dir().join(format!("blabbrr-{}", uuid::Uuid::new_v4()));
            std::fs::write(&path, &original).unwrap();
            connection.hold("original".into(), Attachment::Path(path.clone()));
            connection.perform(Effect::Inspect {
                id: 1,
                handle: "original".into(),
            });
            assert_eq!(next().1, 200);
            let (started, sending) = mpsc::channel();
            let (resume, paused) = mpsc::channel::<()>();
            let reply = thread::spawn(move || {
                let (mut client, _) = listener.accept().unwrap();
                client
                    .set_read_timeout(Some(Duration::from_secs(20)))
                    .unwrap();
                let mut reader = BufReader::new(&client);
                for line in reader.by_ref().lines() {
                    if line.unwrap().is_empty() {
                        break;
                    }
                }
                let mut body = vec![0; usize::try_from(size).unwrap()];
                let (head, rest) = body.split_at_mut(1 << 20);
                reader.read_exact(head).unwrap();
                started.send(()).unwrap();
                paused.recv_timeout(Duration::from_secs(20)).unwrap();
                reader.read_exact(rest).unwrap();
                client
                    .write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n")
                    .unwrap();
                body
            });
            connection.upload(
                3,
                "original".into(),
                "/api/uploads",
                Some(size),
                (None, None),
                Duration::from_secs(20),
            );
            sending.recv_timeout(Duration::from_secs(20)).unwrap();
            connection.perform(Effect::Image {
                id: 2,
                handle: "original".into(),
                output: "clean".into(),
                size,
                job: serde_json::from_value(json!({"format":"png", "edge":64, "quality":85}))
                    .unwrap(),
            });
            if cancelled {
                connection.perform(Effect::Released {
                    paths: vec!["clean".into()],
                });
            }
            let (id, status, _) = next();
            assert_eq!(id, 2);
            if !cancelled {
                assert_eq!(status, 200);
            }
            resume.send(()).unwrap();
            assert_eq!(next(), (3, 200, String::new()), "cancelled = {cancelled}");
            assert!(reply.join().unwrap() == original, "cancelled = {cancelled}");
            std::fs::remove_file(path).unwrap();
        }
    }

    #[test]
    fn cleaning_keeps_the_source_separate_and_cannot_reopen_a_released_handle() {
        let (mut connection, received) = upload_connection();
        let image = include_bytes!("../../../web/public/icon-192.png");
        connection.hold(
            "paste".into(),
            Attachment::Bytes {
                name: "private.png".into(),
                bytes: image.to_vec(),
            },
        );
        let convert = || Effect::Image {
            id: 8,
            handle: "paste".into(),
            output: "clean".into(),
            size: image.len() as u64,
            job: serde_json::from_value(json!({"format":"webp", "edge":2048, "quality":85}))
                .unwrap(),
        };
        connection.perform(convert());
        let (_, status, size) = received.recv_timeout(Duration::from_secs(5)).unwrap();
        assert_eq!(status, 200);
        let Some(Source::Bytes(output)) = connection.held.remove("clean").and_then(Held::source)
        else {
            panic!("expected cleaned bytes");
        };
        assert_eq!(size, output.len().to_string());
        assert_eq!(&output[8..12], b"WEBP");
        assert_eq!(image::load_from_memory(&output).unwrap().width(), 192);
        let Some(Source::Bytes(original)) = connection.held.remove("paste").and_then(Held::source)
        else {
            panic!("expected original bytes");
        };
        assert_eq!(original.as_ref(), image);
        connection.perform(convert());
        assert_eq!(received.recv_timeout(Duration::from_secs(3)).unwrap().1, -2);
        assert!(connection.held.is_empty());
    }

    #[test]
    fn releasing_uploads_frees_held_files_and_interrupts_only_their_transfers() {
        let (mut connection, received) = upload_connection();
        connection.hold(
            "queued".into(),
            Attachment::Bytes {
                name: "a.txt".into(),
                bytes: vec![1],
            },
        );
        let (cancel, mut stopped) = tokio::sync::oneshot::channel();
        connection.transfers.insert("sending".into(), cancel);
        let (other, mut waiting) = tokio::sync::oneshot::channel();
        connection.transfers.insert("other".into(), other);
        connection.perform(Effect::Released {
            paths: vec!["queued".into(), "sending".into()],
        });
        assert!(connection.held.is_empty());
        assert_eq!(connection.transfers.len(), 1);
        assert_eq!(
            stopped.try_recv(),
            Err(tokio::sync::oneshot::error::TryRecvError::Closed)
        );
        assert_eq!(
            waiting.try_recv(),
            Err(tokio::sync::oneshot::error::TryRecvError::Empty)
        );
        connection.perform(Effect::Inspect {
            id: 17,
            handle: "queued".into(),
        });
        assert_eq!(
            received.recv_timeout(Duration::from_secs(3)).unwrap(),
            (17, -2, "null".into())
        );
        assert!(connection.held.is_empty());
    }

    #[test]
    fn a_refused_stream_goes_back_to_the_session_that_opened_it() {
        use std::{io::Write, net::TcpListener};

        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let server = format!("http://{}", listener.local_addr().unwrap());
        let reply = thread::spawn(move || {
            let (mut client, _) = listener.accept().unwrap();
            client
                .set_read_timeout(Some(Duration::from_secs(5)))
                .unwrap();
            for line in BufReader::new(&client).lines() {
                if line.unwrap().is_empty() {
                    break;
                }
            }
            client
                .write_all(b"HTTP/1.1 401 Unauthorized\r\nContent-Length: 0\r\n\r\n")
                .unwrap();
        });
        let (tx, rx) = mpsc::channel();
        let mut connection = Connection::connect(
            Login {
                client: "test",
                autobrr_dialogs: false,
                script: Script::DESKTOP,
                server,
                store: None,
                preferred: None,
                build: crate::Build::default(),
                appearance: None,
            },
            move |event| {
                tx.send(event).unwrap();
            },
        )
        .unwrap();
        let next = || rx.recv_timeout(Duration::from_secs(5)).unwrap();
        assert!(matches!(next(), Event::Input(Input::Command(_))));
        connection.perform(Effect::Stream {
            id: 7,
            path: "/api/events".into(),
        });
        let event = next();
        reply.join().unwrap();
        assert!(
            matches!(event, Event::Input(Input::Frames { id: 7, inbox }) if inbox.take()[0].0 == "error")
        );
    }

    #[test]
    fn a_sign_out_ends_the_session_that_a_pending_password_change_renewed() {
        use std::{io::Write, net::TcpListener};

        struct StalledKeyring(Mutex<mpsc::Receiver<()>>);
        impl SessionStore for StalledKeyring {
            fn load(&self, _: &str) -> Option<String> {
                None
            }
            fn save(&self, _: &str, _: Option<&str>) -> bool {
                let _ = self.0.lock().unwrap().recv();
                true
            }
        }

        let (mut connection, _received) = upload_connection();
        let (_stalled, keyring) = mpsc::channel();
        connection.store = Some(SessionWriter::new(Arc::new(StalledKeyring(Mutex::new(
            keyring,
        )))));
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        connection.api = format!("http://{}/api", listener.local_addr().unwrap());
        connection.jar.add_cookie_str(
            "session=before; Path=/",
            &Url::parse(&connection.api).unwrap(),
        );
        let (heads, seen) = mpsc::channel();
        let (answer, answered) = mpsc::channel::<()>();
        thread::spawn(move || {
            let answered = Arc::new(Mutex::new(answered));
            for mut client in listener.incoming().flatten() {
                let (heads, answered) = (heads.clone(), answered.clone());
                thread::spawn(move || {
                    let head: Vec<_> = BufReader::new(client.try_clone().unwrap())
                        .lines()
                        .map_while(Result::ok)
                        .take_while(|line| !line.is_empty())
                        .collect();
                    let cookie = head.iter().find(|line| line.starts_with("cookie: "));
                    heads
                        .send((head[0].clone(), cookie.cloned().unwrap_or_default()))
                        .unwrap();
                    if head[0].starts_with("PUT ") {
                        let _ = answered.lock().unwrap().recv();
                    }
                    let _ = client.write_all(
                        b"HTTP/1.1 204 No Content\r\nSet-Cookie: session=after; Path=/\r\nConnection: close\r\n\r\n",
                    );
                });
            }
        });
        for (id, method, path, session) in [
            (1, "PUT", "/api/auth/password", "save"),
            (2, "POST", "/api/auth/logout", "clear"),
        ] {
            connection.perform(
                serde_json::from_value(json!({
                    "kind":"http", "id":id, "method":method, "path":path,
                    "timeoutMs":5000, "session":session,
                }))
                .unwrap(),
            );
        }
        let next = || seen.recv_timeout(Duration::from_secs(5)).unwrap();
        assert_eq!(
            next(),
            (
                "PUT /api/auth/password HTTP/1.1".into(),
                "cookie: session=before".into()
            )
        );
        assert!(seen.recv_timeout(Duration::from_millis(200)).is_err());
        answer.send(()).unwrap();
        assert_eq!(
            next(),
            (
                "POST /api/auth/logout HTTP/1.1".into(),
                "cookie: session=after".into()
            )
        );
    }

    #[test]
    fn a_server_that_stops_answering_does_not_hold_up_a_sign_out() {
        use std::{io::Read, net::TcpListener};

        let (mut connection, received) = upload_connection();
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        connection.api = format!("http://{}/api", listener.local_addr().unwrap());
        let (heads, seen) = mpsc::channel();
        thread::spawn(move || {
            let mut open = Vec::new();
            for mut client in listener.incoming().flatten() {
                let mut head = [0; 5];
                client.read_exact(&mut head).unwrap();
                heads.send(head).unwrap();
                open.push(client);
            }
        });
        let mut change = |id, method, path, session, timeout| {
            connection.perform(
                serde_json::from_value(json!({
                    "kind":"http", "id":id, "method":method, "path":path,
                    "timeoutMs":timeout, "session":session,
                }))
                .unwrap(),
            );
        };
        let next = || seen.recv_timeout(Duration::from_secs(5)).unwrap();
        change(1, "PUT", "/api/auth/password", "save", 15_000);
        assert_eq!(&next(), b"PUT /");
        let started = Instant::now();
        change(2, "POST", "/api/auth/logout", "clear", 2_000);
        assert_eq!(&next(), b"POST ");
        let sent = started.elapsed();
        assert!(sent >= Duration::from_secs(1), "sent after {sent:?}");
        let (id, status, _) = received.recv_timeout(Duration::from_secs(5)).unwrap();
        assert_eq!((id, status), (2, -1));
        let ended = started.elapsed();
        assert!(ended < Duration::from_secs(3), "ended after {ended:?}");
        assert!(seen.try_recv().is_err());
    }

    #[test]
    fn answers_arrive_compressed_and_the_event_stream_does_not() {
        use std::{io::Write, net::TcpListener};

        const PACKED: &[u8] = b"\x1f\x8b\x08\x00\x00\x00\x00\x00\x02\xff\xab\x56\xca\xcf\x56\xb2\x2a\x29\x2a\x4d\xad\x05\x00\x90\x5f\xd4\xa7\x0b\x00\x00\x00";
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let (mut connection, received) = upload_connection();
        connection.api = format!("http://{}/api", listener.local_addr().unwrap());
        let server = thread::spawn(move || {
            let mut accepted = Vec::new();
            for mut client in listener.incoming().take(2).flatten() {
                let head = BufReader::new(client.try_clone().unwrap())
                    .lines()
                    .map_while(Result::ok)
                    .take_while(|line| !line.is_empty());
                accepted.extend(head.filter_map(|line| {
                    let line = line.to_ascii_lowercase();
                    line.strip_prefix("accept-encoding: ").map(String::from)
                }));
                write!(
                    client,
                    "HTTP/1.1 200 OK\r\nContent-Encoding: gzip\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
                    PACKED.len()
                )
                .unwrap();
                client.write_all(PACKED).unwrap();
            }
            accepted
        });
        connection.perform(
            serde_json::from_value(json!({
                "kind":"http", "id":1, "method":"GET", "path":"/api/version", "timeoutMs":5000,
            }))
            .unwrap(),
        );
        let (id, status, body) = received.recv_timeout(Duration::from_secs(5)).unwrap();
        assert_eq!((id, status, body.as_str()), (1, 200, r#"{"ok":true}"#));
        connection.perform(Effect::Stream {
            id: 2,
            path: "/api/events".into(),
        });
        assert_eq!(server.join().unwrap(), ["gzip", "identity"]);
    }

    #[test]
    fn only_the_users_own_server_learns_the_name_and_version_of_the_client() {
        use std::{io::Write, net::TcpListener};

        fn host(requests: usize) -> (String, mpsc::Receiver<Vec<String>>) {
            let listener = TcpListener::bind("127.0.0.1:0").unwrap();
            let url = format!("http://{}", listener.local_addr().unwrap());
            let (heads, seen) = mpsc::channel();
            thread::spawn(move || {
                for mut client in listener.incoming().take(requests).flatten() {
                    let mut reader = BufReader::new(client.try_clone().unwrap());
                    let mut head = Vec::new();
                    loop {
                        let mut line = String::new();
                        if reader.read_line(&mut line).unwrap() < 3 {
                            break;
                        }
                        head.push(line.trim_end().to_ascii_lowercase());
                    }
                    let length = head
                        .iter()
                        .find_map(|line| line.strip_prefix("content-length: "))
                        .map_or(0, |length| length.parse().unwrap());
                    std::io::copy(&mut reader.take(length), &mut std::io::sink()).unwrap();
                    client
                        .write_all(b"HTTP/1.1 302 Found\r\nLocation: http://127.0.0.1:9/\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
                        .unwrap();
                    heads.send(head).unwrap();
                }
            });
            (url, seen)
        }

        let (mut connection, _received) = upload_connection();
        let (own, asked) = host(5);
        let (service, uploaded) = host(4);
        connection.api = format!("{own}/api");
        let version = format!("/{}", crate::VERSION).to_ascii_lowercase();
        let names = |seen: &mpsc::Receiver<Vec<String>>, request: &str| {
            let head = seen.recv_timeout(Duration::from_secs(5)).unwrap();
            assert!(head[0].starts_with(request), "{head:?}");
            head.into_iter()
                .filter(|line| line.contains("blabbrr-client") || line.contains(&version))
                .collect::<Vec<_>>()
        };
        let named = [format!("blabbrr-client: test{version}")];

        connection.perform(
            serde_json::from_value(json!({
                "kind":"http", "id":1, "method":"POST", "path":"/api/auth/login",
                "body":{}, "timeoutMs":5000,
            }))
            .unwrap(),
        );
        assert_eq!(names(&asked, "post /api/auth/login "), named);
        connection.perform(Effect::Stream {
            id: 2,
            path: "/api/events".into(),
        });
        assert_eq!(names(&asked, "get /api/events "), named);
        connection.picture(crate::Picture::Icon(1, "a".into()), |_| {});
        assert_eq!(names(&asked, "get /api/networks/1/icon?v=a "), named);
        connection.picture(crate::Picture::Preview("b".into()), |_| {});
        assert_eq!(names(&asked, "get /api/previews/b "), named);

        let mut upload = |path: &str, provider: Value| {
            connection.hold(
                "file".into(),
                Attachment::Bytes {
                    name: "a.txt".into(),
                    bytes: vec![1],
                },
            );
            connection.upload(
                3,
                "file".into(),
                path,
                Some(1),
                (None, serde_json::from_value(provider).unwrap()),
                Duration::from_secs(5),
            );
        };
        upload("/api/uploads", Value::Null);
        assert_eq!(names(&asked, "post /api/uploads "), named);
        upload(&format!("{service}/put"), json!({"disposition":"inline"}));
        assert!(names(&uploaded, "put /put ").is_empty());
        for header in [json!("X-API-Key"), json!("Authorization"), Value::Null] {
            upload(
                &format!("{service}/form"),
                json!({"header":header, "key":"key", "name":"a.txt"}),
            );
            assert!(names(&uploaded, "post /form ").is_empty());
        }
    }

    #[test]
    fn events_wait_together_in_order_while_the_window_is_busy() {
        let mut events = vec![];
        for id in 0..747 {
            events.push(("message".to_string(), format!("{{\"id\":{id}}}")));
            events.push(("members".to_string(), "first\nsecond".to_string()));
        }
        let mut body = "event: message\r\ndata: hello\r\n\r\n".to_string();
        for (kind, data) in &events {
            body.push_str(&format!("event: {kind}\n"));
            for line in data.lines() {
                body.push_str(&format!("data: {line}\n"));
            }
            body.push('\n');
        }
        let inbox = Inbox::default();
        let lease = Arc::new(());
        let mut wakes = 0;
        let mut received = vec![];
        read_stream(
            BufReader::new(body.as_bytes()),
            &Arc::downgrade(&lease),
            |kind, data| {
                wakes += usize::from(inbox.push(kind, data));
                if received.is_empty() {
                    received = inbox.take();
                }
                true
            },
        );
        assert_eq!(received, [("message".to_string(), "hello".to_string())]);
        assert_eq!(wakes, 2, "one wake for each time the inbox was emptied");
        assert_eq!(inbox.take(), events);
        assert!(inbox.take().is_empty());
    }

    #[test]
    fn a_malformed_frame_does_not_drop_earlier_messages() {
        let lease = Arc::new(());
        let mut delivered = vec![];
        read_stream(
            BufReader::new(&b"event: message\ndata: first\n\nevent: message\ndata: \xff\n\n"[..]),
            &Arc::downgrade(&lease),
            |kind, data| {
                assert_eq!(kind, "message");
                delivered.push(data);
                true
            },
        );
        assert_eq!(delivered, ["first"]);
    }

    #[test]
    fn delivers_a_complete_message_before_reading_a_partial_line() {
        struct Socket(bool);
        impl Read for Socket {
            fn read(&mut self, buf: &mut [u8]) -> std::io::Result<usize> {
                assert!(
                    !self.0,
                    "waited for the next frame before delivering the first"
                );
                self.0 = true;
                (&b"event: message\ndata: first\n\nevent: message\ndata: partial"[..]).read(buf)
            }
        }
        let lease = Arc::new(());
        let mut delivered = false;
        read_stream(
            BufReader::new(Socket(false)),
            &Arc::downgrade(&lease),
            |kind, data| {
                assert_eq!(kind, "message");
                assert_eq!(data, "first");
                delivered = true;
                false
            },
        );
        assert!(delivered);
    }
}
