mod ffi;
mod provider;

use blabbrr_core::{
    Attachment, BridgeQuestion, Build, Chat, Event, GateProblem, Login, PendingReply, Picture,
    QuoteMode, Script, SessionStore, layout, upload_approval,
};
use serde_json::{Value, json};
use std::{
    path::{Path, PathBuf},
    sync::{Arc, Condvar, Mutex, mpsc},
    thread,
};

pub trait Host: Send + Sync + 'static {
    fn update(&self, json: &str);
    fn event(&self, json: &str);
    fn picture(&self, id: u64, bytes: Option<&[u8]>);
    fn load_session(&self, api: &str) -> Option<String>;
    fn save_session(&self, api: &str, cookie: Option<&str>) -> bool;
}

struct Keychain(Arc<dyn Host>);

impl SessionStore for Keychain {
    fn load(&self, api: &str) -> Option<String> {
        self.0.load_session(api)
    }
    fn save(&self, api: &str, cookie: Option<&str>) -> bool {
        self.0.save_session(api, cookie)
    }
}

struct Gate {
    host: Box<dyn Host>,
    calls: Mutex<Calls>,
    idle: Condvar,
}

#[derive(Default)]
struct Calls {
    closed: bool,
    running: usize,
}

impl Gate {
    fn new(host: impl Host) -> Self {
        Self {
            host: Box::new(host),
            calls: Mutex::default(),
            idle: Condvar::new(),
        }
    }

    fn call<T>(&self, call: impl FnOnce(&dyn Host) -> T) -> Option<T> {
        {
            let mut calls = self.calls.lock().unwrap();
            if calls.closed {
                return None;
            }
            calls.running += 1;
        }
        let result = call(&*self.host);
        self.calls.lock().unwrap().running -= 1;
        self.idle.notify_all();
        Some(result)
    }

    fn close(&self) {
        let mut calls = self.calls.lock().unwrap();
        calls.closed = true;
        while calls.running > 0 {
            calls = self.idle.wait(calls).unwrap();
        }
    }
}

impl Host for Gate {
    fn update(&self, json: &str) {
        self.call(|host| host.update(json));
    }
    fn event(&self, json: &str) {
        self.call(|host| host.event(json));
    }
    fn picture(&self, id: u64, bytes: Option<&[u8]>) {
        self.call(|host| host.picture(id, bytes));
    }
    fn load_session(&self, api: &str) -> Option<String> {
        self.call(|host| host.load_session(api)).flatten()
    }
    fn save_session(&self, api: &str, cookie: Option<&str>) -> bool {
        self.call(|host| host.save_session(api, cookie))
            .unwrap_or(false)
    }
}

const POINTS_PER_REM: f32 = 16.0;

enum Job {
    Event(u64, Event),
    Command(Value),
    Question(String, mpsc::SyncSender<String>),
    Provider(u64, Option<provider::Return>),
    Stop,
}

pub struct Client {
    jobs: mpsc::Sender<Job>,
    host: Arc<Gate>,
    worker: Option<thread::JoinHandle<()>>,
}

impl Client {
    pub fn start(host: impl Host, data: PathBuf) -> Self {
        Self::start_build(host, data, Build::default())
    }

    fn start_build(host: impl Host, data: PathBuf, build: Build) -> Self {
        let (jobs, inbox) = mpsc::channel();
        let sender = jobs.clone();
        let gate = Arc::new(Gate::new(host));
        let shared = gate.clone();
        let worker = thread::spawn(move || {
            let mut worker = Worker {
                host: shared,
                jobs: sender,
                chat: Chat::default(),
                session: 0,
                data,
                build,
                provider: None,
                attempts: 0,
                appearance_readable: true,
                foreground: None,
            };
            for job in inbox {
                match job {
                    Job::Event(session, event) if session == worker.session => {
                        worker.receive(event)
                    }
                    Job::Event(..) => {}
                    Job::Command(command) => worker.command(command),
                    Job::Provider(attempt, returned) => worker.provider_returned(attempt, returned),
                    Job::Question(request, reply) => {
                        let _ = reply.send(worker.answer(&request));
                    }
                    Job::Stop => return,
                }
            }
        });
        Self {
            jobs,
            host: gate,
            worker: Some(worker),
        }
    }

    pub fn send(&self, command: Value) {
        let _ = self.jobs.send(Job::Command(command));
    }

    pub fn ask(&self, request: Value) -> Value {
        serde_json::from_str(&self.ask_raw(request.to_string())).unwrap_or_default()
    }

    pub(crate) fn ask_raw(&self, request: String) -> String {
        let (reply, answer) = mpsc::sync_channel(1);
        let on_worker = self
            .worker
            .as_ref()
            .is_some_and(|worker| worker.thread().id() == thread::current().id());
        if on_worker || self.jobs.send(Job::Question(request, reply)).is_err() {
            return "null".into();
        }
        answer.recv().unwrap_or_else(|_| "null".into())
    }
}

impl Drop for Client {
    fn drop(&mut self) {
        let _ = self.jobs.send(Job::Stop);
        self.host.close();
        if let Some(worker) = self.worker.take() {
            let _ = worker.join();
        }
    }
}

pub fn catalog() -> String {
    let fonts: Vec<_> = layout::CHAT_FONTS
        .iter()
        .map(|(id, family)| json!({"id":id, "family":family}))
        .collect();
    format!(
        r#"{{"themes":{},"textSizes":{},"textSizeIds":{},"chatFonts":{}}}"#,
        layout::THEMES,
        json!(layout::SIZES),
        json!(layout::SIZE_IDS),
        json!(fonts)
    )
}

const APPEARANCE: &str = "appearance.json";

fn read_record(path: &Path) -> std::io::Result<Option<Value>> {
    let bytes = match std::fs::read(path) {
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => return Ok(None),
        read => read?,
    };
    let record: serde_json::Map<String, Value> = serde_json::from_slice(&bytes)?;
    Ok(Some(record.into()))
}

fn write_record(path: &Path, record: &Value) -> std::io::Result<()> {
    if let Some(folder) = path.parent() {
        std::fs::create_dir_all(folder)?;
    }
    let draft = path.with_extension("json.tmp");
    std::fs::write(&draft, record.to_string())?;
    std::fs::rename(draft, path)
}

struct Worker {
    host: Arc<dyn Host>,
    jobs: mpsc::Sender<Job>,
    chat: Chat,
    session: u64,
    data: PathBuf,
    build: Build,
    provider: Option<Waiting>,
    attempts: u64,
    appearance_readable: bool,
    foreground: Option<bool>,
}

struct Waiting {
    id: u64,
    remember: bool,
    attempt: provider::Attempt,
}

fn text<'a>(command: &'a Value, key: &str) -> &'a str {
    command[key].as_str().unwrap_or_default()
}

impl Worker {
    fn emit(&self, event: Value) {
        self.host.event(&event.to_string());
    }

    fn store(&self, command: &Value) -> Option<Arc<dyn SessionStore>> {
        (command["remember"] == true)
            .then(|| Arc::new(Keychain(self.host.clone())) as Arc<dyn SessionStore>)
    }

    fn apply(&mut self, input: impl Into<blabbrr_core::Input>) {
        let known = self.chat.message_link("").is_some();
        if self.chat.apply(input).is_none() && known && !self.chat.problem.is_empty() {
            let text = std::mem::take(&mut self.chat.problem);
            self.emit(json!({"kind":"notice","text":text}));
        }
        if let Some(record) = self.chat.take_appearance_record()
            && self.appearance_readable
            && write_record(&self.data.join(APPEARANCE), &record).is_err()
        {
            self.emit(
                json!({"kind":"notice","text":"Couldn’t save your appearance settings on this device."}),
            );
        }
    }

    fn saved_appearance(&mut self, asked: &Value) -> Option<Value> {
        let asked = asked.as_object()?;
        let saved = read_record(&self.data.join(APPEARANCE));
        self.appearance_readable = saved.is_ok();
        match saved {
            Ok(Some(record)) => return Some(record),
            Ok(None) => {}
            Err(_) => {
                self.emit(
                    json!({"kind":"notice","text":"Couldn’t load your appearance settings on this device."}),
                );
                return Some(json!({}));
            }
        }
        let Some(legacy) = asked.get("legacy") else {
            return Some(json!({}));
        };
        let mut legacy = legacy.clone();
        if let Some(site) = legacy["server"].as_str().and_then(blabbrr_core::site_of) {
            legacy["server"] = json!(site);
        }
        Some(json!({"legacy":legacy}))
    }

    fn receive(&mut self, event: Event) {
        match event {
            Event::Input(input) => self.apply(input),
            Event::Response(id, Ok(value)) => {
                self.emit(json!({"kind":"response","id":id,"value":value}))
            }
            Event::Response(id, Err(reason)) => {
                self.emit(json!({"kind":"response","id":id,"error":reason}))
            }
            Event::LoginFailed(reason) => self.emit(json!({"kind":"loginFailed","reason":reason})),
            Event::Notice(text) => self.emit(json!({"kind":"notice","text":text})),
        }
    }

    fn connect(&mut self, command: &Value) {
        let server = text(command, "server").trim();
        let login = Login {
            client: std::env::consts::OS,
            autobrr_dialogs: false,
            script: Script::PHONE,
            server: server.to_owned(),
            store: self.store(command),
            preferred: command["preferred"].as_u64(),
            build: self.build.clone(),
            appearance: self.saved_appearance(&command["appearance"]),
        };
        self.session += 1;
        let (session, jobs) = (self.session, self.jobs.clone());
        let connected = Chat::connect(login, move |event| {
            let _ = jobs.send(Job::Event(session, event));
        });
        match connected {
            Ok(mut chat) => {
                let host = self.host.clone();
                chat.mirror(move |update| host.update(update));
                let approvals = self.data.join("upload-approvals");
                if let Err(reason) = chat.upload_store(move |key, version, save| {
                    upload_approval(&approvals, &key, &version, save)
                }) {
                    self.emit(json!({"kind":"notice","text":reason}));
                }
                self.chat = chat;
                self.foreground = None;
                self.emit(json!({"kind":"connected","server":server}));
            }
            Err(reason) => {
                self.chat = Chat::default();
                self.emit(json!({"kind":"refused","reason":reason}))
            }
        }
    }

    fn tell_activity(&mut self, foreground: bool) {
        if self.foreground.replace(foreground) != Some(foreground) {
            self.chat
                .note_activity(if foreground { "active" } else { "idle" });
        }
    }

    fn command(&mut self, command: Value) {
        let flag = |key: &str| command[key] == true;
        match text(&command, "op") {
            "connect" => {
                self.provider = None;
                self.connect(&command)
            }
            "disconnect" => {
                self.provider = None;
                self.session += 1;
                self.chat = Chat::default();
            }
            "authenticate" => {
                let store = self.store(&command);
                let result = self.chat.authenticate(
                    text(&command, "username"),
                    text(&command, "password"),
                    text(&command, "again"),
                    store,
                );
                match result {
                    Ok(()) => self.emit(json!({"kind":"submitted"})),
                    Err(problem) => self.emit(json!({
                        "kind":"gateProblem","field":problem.field.key(),"reason":problem.reason,
                    })),
                }
            }
            "redeem" => {
                let store = self.store(&command);
                let (code, verifier) = (text(&command, "code"), text(&command, "verifier"));
                match self
                    .chat
                    .redeem_provider(code.into(), verifier.into(), store)
                {
                    Some(()) => self.emit(json!({"kind":"submitted"})),
                    None => self.emit(json!({"kind":"loginFailed","reason":""})),
                }
            }
            "start" => {}
            "provider" => self.start_provider(flag("remember")),
            "cancelProvider" => self.provider = None,
            "send" => {
                let reply: Option<PendingReply> =
                    serde_json::from_value(command["reply"].clone()).unwrap_or_default();
                let quote: QuoteMode =
                    serde_json::from_value(command["quote"].clone()).unwrap_or_default();
                self.chat
                    .send_reply(text(&command, "text"), reply.as_ref().map(|r| (r, quote)));
            }
            "read" => {
                self.chat.read(flag("following"), flag("attending"));
                self.tell_activity(flag("attending"));
            }
            "showMentions" => {
                let ids = serde_json::from_value(command["ids"].clone()).unwrap_or_default();
                self.chat.show_mentions(ids);
            }
            "near" => {
                self.chat.near(flag("older"), flag("newer"));
            }
            "page" => self.chat.page_history(flag("older")),
            "retryHistory" => self.chat.retry_history(flag("older")),
            "attach" => {
                let Some(room) = command["room"].as_u64() else {
                    return;
                };
                let files = command["files"]
                    .as_array()
                    .into_iter()
                    .flatten()
                    .filter_map(|file| file["path"].as_str())
                    .map(|path| Attachment::Path(path.into()))
                    .collect();
                self.chat
                    .queue_files(room, files, command["retry"].as_u64(), flag("picked"));
            }
            "picture" => {
                let Some(id) = command["id"].as_u64() else {
                    return;
                };
                let key = match (command["preview"].as_str(), command["network"].as_u64()) {
                    (Some(token), _) => Picture::Preview(token.into()),
                    (None, Some(network)) => Picture::Icon(network, text(&command, "hash").into()),
                    (None, None) => return self.host.picture(id, None),
                };
                if self.chat.message_link("").is_none() {
                    return self.host.picture(id, None);
                }
                let host = self.host.clone();
                self.chat
                    .picture(key, move |bytes| host.picture(id, bytes.as_deref()));
            }
            _ => self.apply(command),
        }
    }

    fn provider_failed(&self) -> String {
        self.chat
            .gate_panel(false)
            .and_then(|panel| panel.oidc)
            .map_or_else(|| GateProblem::default().reason, |provider| provider.failed)
    }

    fn provider_ended(&mut self, attempt: u64) {
        self.emit(json!({"kind":"providerEnded","attempt":attempt,"ok":false}));
        let reason = self.provider_failed();
        self.emit(json!({"kind":"loginFailed","reason":reason}));
    }

    fn start_provider(&mut self, remember: bool) {
        self.provider = None;
        self.attempts += 1;
        let id = self.attempts;
        let available = self
            .chat
            .gate_panel(false)
            .and_then(|panel| panel.oidc)
            .is_some_and(|provider| provider.unavailable.is_none());
        let jobs = self.jobs.clone();
        let started = available
            .then(|| self.chat.message_link("api/auth/oidc/rune"))
            .flatten()
            .and_then(|link| {
                provider::start(&link, provider::TIMEOUT, move |returned| {
                    let _ = jobs.send(Job::Provider(id, returned));
                })
            });
        let Some(attempt) = started else {
            return self.provider_ended(id);
        };
        self.emit(json!({"kind":"providerURL","attempt":id,"url":attempt.url}));
        self.provider = Some(Waiting {
            id,
            remember,
            attempt,
        });
    }

    fn provider_returned(&mut self, attempt: u64, returned: Option<provider::Return>) {
        if self
            .provider
            .as_ref()
            .is_none_or(|waiting| waiting.id != attempt)
        {
            return;
        }
        let Some(waiting) = self.provider.take() else {
            return;
        };
        let Some(provider::Return::Code(code)) = returned else {
            return self.provider_ended(attempt);
        };
        let store = waiting
            .remember
            .then(|| Arc::new(Keychain(self.host.clone())) as Arc<dyn SessionStore>);
        match self
            .chat
            .redeem_provider(code, waiting.attempt.verifier, store)
        {
            Some(()) => {
                self.emit(json!({"kind":"providerEnded","attempt":attempt,"ok":true}));
                self.emit(json!({"kind":"submitted"}));
            }
            None => self.provider_ended(attempt),
        }
    }

    fn answer(&self, raw: &str) -> String {
        let request = BridgeQuestion::NAMES
            .iter()
            .any(|name| raw.contains(name))
            .then(|| serde_json::from_str::<Value>(raw).ok())
            .flatten();
        let local = request
            .as_ref()
            .and_then(|request| Some((BridgeQuestion::named(text(request, "kind"))?, request)));
        match local {
            Some((BridgeQuestion::MessageLink, request)) => {
                json!(self.chat.message_link(text(request, "query"))).to_string()
            }
            Some((BridgeQuestion::SameServer, request)) => json!(blabbrr_core::same_server(
                text(request, "left"),
                text(request, "right")
            ))
            .to_string(),
            Some((BridgeQuestion::SidePanels, request)) => {
                let flag = |key: &str| request[key] == true;
                let width = request["width"].as_f64().unwrap_or_default() as f32;
                let placed = layout::side_panels(
                    width / POINTS_PER_REM,
                    flag("channels"),
                    flag("people"),
                    flag("hasMembers"),
                );
                json!({
                    "channels": format!("{:?}", placed.channels),
                    "people": format!("{:?}", placed.people),
                    "docking": placed.docking.map(|(channels, people)| json!({"channels":channels,"people":people})),
                })
                .to_string()
            }
            None => self.chat.answer(raw),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::{
        sync::Mutex,
        time::{Duration, Instant},
    };

    #[derive(Clone, Default)]
    struct Recorder(Arc<Mutex<Vec<(&'static str, Value)>>>);

    impl Host for Recorder {
        fn update(&self, json: &str) {
            let update = serde_json::from_str(json).unwrap();
            self.0.lock().unwrap().push(("update", update));
        }
        fn event(&self, json: &str) {
            let event = serde_json::from_str(json).unwrap();
            self.0.lock().unwrap().push(("event", event));
        }
        fn picture(&self, id: u64, bytes: Option<&[u8]>) {
            let seen = json!({"id":id,"found":bytes.is_some()});
            self.0.lock().unwrap().push(("picture", seen));
        }
        fn load_session(&self, _: &str) -> Option<String> {
            None
        }
        fn save_session(&self, _: &str, _: Option<&str>) -> bool {
            true
        }
    }

    impl Recorder {
        fn wait(&self, kind: &str, matches: impl Fn(&Value) -> bool) -> Value {
            let until = Instant::now() + Duration::from_secs(20);
            loop {
                let found = self
                    .0
                    .lock()
                    .unwrap()
                    .iter()
                    .find(|(seen, value)| *seen == kind && matches(value))
                    .map(|(_, value)| value.clone());
                if let Some(value) = found {
                    return value;
                }
                assert!(Instant::now() < until, "no {kind} arrived in time");
                thread::sleep(Duration::from_millis(10));
            }
        }
    }

    fn closed_port() -> String {
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        format!("http://{}", listener.local_addr().unwrap())
    }

    #[test]
    fn reports_an_unreachable_server_and_answers_from_the_shared_client() {
        let host = Recorder::default();
        let client = Client::start(host.clone(), std::env::temp_dir());
        assert_eq!(client.ask(json!({"kind":"unavailable"})), Value::Null);

        let server = closed_port();
        client.send(json!({"op":"connect","server":server,"remember":false}));
        host.wait("event", |event| {
            event["kind"] == "connected" && event["server"] == server.as_str()
        });
        host.wait("update", |update| update["view"]["auth"] == "unreachable");
        let panel = client.ask(json!({"kind":"unavailable"}));
        assert!(panel["message"].is_string() && panel["retry"].is_string());
        assert_eq!(
            client.ask(json!({"kind":"messageLink","query":"api/x"})),
            json!(format!("{server}/api/x"))
        );
        assert_eq!(
            client.ask_raw(r#"{"kind":"messageLink","query":"api/y"}"#.into()),
            json!(format!("{server}/api/y")).to_string()
        );
        assert_eq!(
            client.ask_raw(
                json!({"kind":"sameServer","left":server,"right":format!("{server}/")}).to_string()
            ),
            "true"
        );
        let raw_panel: Value =
            serde_json::from_str(&client.ask_raw(r#"{"kind":"unavailable"}"#.into())).unwrap();
        assert_eq!(raw_panel, panel);

        let placed = |width: u32, channels: bool| {
            client.ask(json!({"kind":"sidePanels","width":width,"channels":channels,"people":true,"hasMembers":true}))["people"].clone()
        };
        assert_eq!(placed(1194, true), "Dock");
        assert_eq!(placed(1087, true), "Sheet");
        assert_eq!(placed(834, false), "Dock");
        assert_eq!(placed(744, false), "Pane");
        assert_eq!(
            client.ask(json!({"kind":"sidePanels","width":1194,"channels":true,"people":false,"hasMembers":true})),
            json!({"channels":"Dock","people":"Hidden","docking":{"channels":true,"people":false}})
        );

        client.send(json!({"op":"picture","id":7}));
        host.wait("picture", |seen| seen == &json!({"id":7,"found":false}));
    }

    #[test]
    fn names_itself_and_its_version_to_the_server() {
        use std::io::{BufRead, BufReader};
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let server = format!("http://{}", listener.local_addr().unwrap());
        let client = Client::start(Recorder::default(), std::env::temp_dir());
        client.send(json!({"op":"connect","server":server,"remember":false}));
        let (heads, seen) = std::sync::mpsc::channel();
        std::thread::spawn(move || {
            let (stream, _) = listener.accept().unwrap();
            let head: Vec<_> = BufReader::new(stream)
                .lines()
                .map(Result::unwrap)
                .take_while(|line| !line.is_empty())
                .collect();
            heads.send(head).unwrap();
        });
        let named = format!(
            "blabbrr-client: {}/{}",
            std::env::consts::OS,
            blabbrr_core::VERSION
        );
        let head = seen.recv_timeout(Duration::from_secs(20)).unwrap();
        assert!(
            head.iter().any(|line| line.eq_ignore_ascii_case(&named)),
            "{head:?}"
        );
    }

    #[test]
    fn refuses_an_address_that_is_not_a_server_and_drops_the_old_connection() {
        let host = Recorder::default();
        let client = Client::start(host.clone(), std::env::temp_dir());
        client.send(json!({"op":"connect","server":"ftp://example.test"}));
        let refused = host.wait("event", |event| event["kind"] == "refused");
        assert!(refused["reason"].as_str().unwrap().contains("https://"));

        client.send(json!({"op":"connect","server":closed_port()}));
        host.wait("event", |event| event["kind"] == "connected");
        client.send(json!({"op":"disconnect"}));
        assert_eq!(
            client.ask(json!({"kind":"messageLink","query":""})),
            Value::Null
        );

        client.send(json!({"op":"connect","server":closed_port()}));
        host.wait("event", |event| event["kind"] == "connected");
        client.send(json!({"op":"connect","server":"ftp://example.test"}));
        assert_eq!(
            client.ask(json!({"kind":"messageLink","query":""})),
            Value::Null
        );
        assert_eq!(events(&host, "refused").len(), 2);
    }

    #[test]
    fn stopping_waits_for_a_running_callback_and_silences_the_rest() {
        use std::sync::atomic::{AtomicBool, AtomicUsize, Ordering};

        #[derive(Clone, Default)]
        struct Slow {
            calls: Arc<AtomicUsize>,
            stopped: Arc<AtomicBool>,
            late: Arc<AtomicUsize>,
        }
        impl Host for Slow {
            fn update(&self, _: &str) {}
            fn event(&self, _: &str) {}
            fn picture(&self, _: u64, _: Option<&[u8]>) {
                self.calls.fetch_add(1, Ordering::SeqCst);
                thread::sleep(Duration::from_millis(20));
                if self.stopped.load(Ordering::SeqCst) {
                    self.late.fetch_add(1, Ordering::SeqCst);
                }
            }
            fn load_session(&self, _: &str) -> Option<String> {
                None
            }
            fn save_session(&self, _: &str, _: Option<&str>) -> bool {
                true
            }
        }

        let host = Slow::default();
        let client = Client::start(host.clone(), std::env::temp_dir());
        for id in 0..10 {
            client.send(json!({"op":"picture","id":id}));
        }
        let until = Instant::now() + Duration::from_secs(20);
        while host.calls.load(Ordering::SeqCst) == 0 {
            assert!(Instant::now() < until, "no picture arrived in time");
            thread::sleep(Duration::from_millis(1));
        }
        drop(client);
        host.stopped.store(true, Ordering::SeqCst);
        thread::sleep(Duration::from_millis(300));
        assert_eq!(host.late.load(Ordering::SeqCst), 0);
        assert!(host.calls.load(Ordering::SeqCst) < 10);
    }

    #[test]
    fn asking_from_inside_a_worker_callback_answers_null_instead_of_waiting_on_itself() {
        use std::sync::{OnceLock, Weak};

        fn same() -> Value {
            json!({"kind":"sameServer","left":"https://a.test","right":"https://a.test/"})
        }

        #[derive(Clone)]
        struct Asker {
            client: Arc<OnceLock<Weak<Client>>>,
            answers: mpsc::Sender<String>,
        }
        impl Host for Asker {
            fn update(&self, _: &str) {}
            fn event(&self, _: &str) {
                let Some(client) = self.client.get().and_then(Weak::upgrade) else {
                    return;
                };
                let answer = client.ask_raw(same().to_string());
                drop(client);
                let _ = self.answers.send(answer);
            }
            fn picture(&self, _: u64, _: Option<&[u8]>) {}
            fn load_session(&self, _: &str) -> Option<String> {
                None
            }
            fn save_session(&self, _: &str, _: Option<&str>) -> bool {
                true
            }
        }

        let (answers, answered) = mpsc::channel();
        let host = Asker {
            client: Arc::default(),
            answers,
        };
        let client = Arc::new(Client::start(host.clone(), std::env::temp_dir()));
        host.client.set(Arc::downgrade(&client)).unwrap();
        client.send(json!({"op":"connect","server":"ftp://example.test"}));
        let answer = answered
            .recv_timeout(Duration::from_secs(20))
            .unwrap_or_else(|_| {
                std::mem::forget(client.clone());
                panic!("the worker waited on its own answer")
            });
        assert_eq!(answer, "null");
        assert_eq!(client.ask(same()), json!(true));
    }

    fn fixture(
        answer: impl Fn(&str, &[u8]) -> (&'static str, &'static str) + Send + 'static,
    ) -> String {
        use std::io::{Read, Write};
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let server = format!("http://{}", listener.local_addr().unwrap());
        thread::spawn(move || {
            let mut live = Vec::new();
            for mut stream in listener.incoming().flatten() {
                let mut request = Vec::new();
                let mut buf = [0; 4096];
                let (head, length) = loop {
                    let count = stream.read(&mut buf).unwrap_or(0);
                    if count == 0 {
                        break (String::new(), 0);
                    }
                    request.extend_from_slice(&buf[..count]);
                    let text = String::from_utf8_lossy(&request).into_owned();
                    if let Some(end) = text.find("\r\n\r\n") {
                        let length = text[..end]
                            .lines()
                            .find_map(|line| {
                                let (name, value) = line.split_once(':')?;
                                name.eq_ignore_ascii_case("content-length")
                                    .then(|| value.trim().parse::<usize>().ok())?
                            })
                            .unwrap_or(0);
                        break (text[..end + 4].to_owned(), length);
                    }
                };
                while request.len() < head.len() + length {
                    let count = stream.read(&mut buf).unwrap_or(0);
                    if count == 0 {
                        break;
                    }
                    request.extend_from_slice(&buf[..count]);
                }
                let line = head.lines().next().unwrap_or_default();
                let (status, body) = answer(line, &request[head.len()..]);
                if line.starts_with("GET /api/events") && status == "200 OK" {
                    let _ = write!(
                        stream,
                        "HTTP/1.1 {status}\r\nContent-Type: text/event-stream\r\n\r\n{body}"
                    );
                    live.push(stream);
                    continue;
                }
                if line.starts_with("PUT /api/buffers/")
                    || line.starts_with("POST /api/conversations/reset ")
                {
                    live.clear();
                }
                let _ = write!(
                    stream,
                    "HTTP/1.1 {status}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                    body.len()
                );
            }
        });
        server
    }

    fn account_server() -> (String, Arc<Mutex<Vec<Value>>>) {
        let redeemed = Arc::new(Mutex::new(Vec::new()));
        let seen = redeemed.clone();
        let server = fixture(move |line, body| {
            let parsed = || serde_json::from_slice(body).unwrap_or_default();
            match line {
                _ if line.starts_with("GET /api/auth/check-setup") => (
                    "200 OK",
                    r#"{"setupRequired":false,"mode":"oidc","oidcAvailable":true}"#,
                ),
                _ if line.starts_with("GET /api/push ") => (
                    "200 OK",
                    r#"{"publicKey":"test-key","session":"tag","recordSize":2048}"#,
                ),
                _ if line.starts_with("PUT /api/push/devices ") => {
                    seen.lock().unwrap().push(parsed());
                    ("204 No Content", "")
                }
                _ if line.starts_with("DELETE /api/push/devices?") => {
                    seen.lock().unwrap().push(json!(line));
                    ("204 No Content", "")
                }
                _ if line.starts_with("POST /api/auth/oidc/rune/redeem ") => {
                    seen.lock().unwrap().push(parsed());
                    ("401 Unauthorized", r#"{"error":"unauthorized"}"#)
                }
                _ if line.starts_with("GET /api/auth/me ") => {
                    ("401 Unauthorized", r#"{"error":"unauthorized"}"#)
                }
                _ => ("404 Not Found", r#"{"error":"not found"}"#),
            }
        });
        (server, redeemed)
    }

    fn locked_with_provider() -> (Recorder, Client, Arc<Mutex<Vec<Value>>>) {
        let (server, redeemed) = account_server();
        let host = Recorder::default();
        let client = Client::start(host.clone(), std::env::temp_dir());
        client.send(json!({"op":"connect","server":server,"remember":false}));
        host.wait("update", |update| update["view"]["auth"] == "locked");
        let gate = client.ask(json!({"kind":"gate","checking":false}));
        assert!(gate["oidc"]["action"].is_string() && gate["oidc"]["unavailable"].is_null());
        (host, client, redeemed)
    }

    fn events(host: &Recorder, kind: &str) -> Vec<Value> {
        host.0
            .lock()
            .unwrap()
            .iter()
            .filter(|(seen, event)| *seen == "event" && event["kind"] == kind)
            .map(|(_, event)| event.clone())
            .collect()
    }

    #[test]
    fn phone_registers_and_removes_a_web_push_address() {
        let (host, client, requests) = locked_with_provider();
        let call = |id: u64, method: &str, args: Value| {
            client.send(json!({"op":"call","method":method,"id":id,"args":args}));
            let reply = host.wait("event", |v| v["kind"] == "response" && v["id"] == id);
            assert!(reply["error"].is_null(), "{reply}");
            reply["value"].clone()
        };
        assert_eq!(
            call(1, "pushKey", json!([])),
            json!({"publicKey":"test-key","session":"tag","recordSize":2048})
        );
        let address = "https://push.example.invalid/v1/push/abc";
        let device = json!({"endpoint":address,"keys":{"p256dh":"point","auth":"secret"}});
        call(2, "savePushDevice", json!([device]));
        call(3, "dropPushDevice", json!([address]));
        let sent = requests.lock().unwrap();
        assert_eq!(sent[0], device);
        assert!(sent[1].as_str().unwrap().starts_with("DELETE /api/push/devices?endpoint=https%3A%2F%2Fpush.example.invalid%2Fv1%2Fpush%2Fabc "));
    }

    #[test]
    fn an_older_server_reaches_the_phone_as_a_state_with_its_own_panel() {
        let current = Arc::new(std::sync::atomic::AtomicBool::new(false));
        let updated = current.clone();
        let server = fixture(move |line, _| match line {
            _ if line.starts_with("GET /api/auth/me ") => ("200 OK", r#"{"username":"fox"}"#),
            _ if line.starts_with("GET /api/version ") => (
                "200 OK",
                if updated.load(std::sync::atomic::Ordering::Relaxed) {
                    r#"{"version":"1.4.0","minimumClientVersion":"1.0.0","features":[]}"#
                } else {
                    r#"{"version":"1.0.0","minimumClientVersion":"1.0.0","features":[]}"#
                },
            ),
            _ => ("404 Not Found", r#"{"error":"no such endpoint"}"#),
        });
        let host = Recorder::default();
        let build = Build::stamped("1.5.0", "1.2.0");
        let client = Client::start_build(host.clone(), std::env::temp_dir(), build);
        client.send(json!({"op":"connect","server":server,"remember":false}));
        let update = host.wait("update", |update| update["view"]["auth"] == "outdated");
        assert_eq!(
            update["view"]["outdated"],
            json!({
                "side":"server",
                "message":"This server runs 1.0.0. This version of blabbrr needs 1.2.0 or newer. The server needs an update before you can use it here.",
                "versions":[{"label":"This app","version":"1.5.0"},{"label":"Server","version":"1.0.0"}],
                "retry":"Try again","checking":false,"signOut":"Sign out","problem":null,
            })
        );
        let listed: Value =
            serde_json::from_str(include_str!("../../../internal/compat/compat.json")).unwrap();
        let unsupported: serde_json::Map<_, _> = listed["features"]
            .as_array()
            .unwrap()
            .iter()
            .map(|feature| (feature.as_str().unwrap().to_owned(), json!(false)))
            .collect();
        assert_eq!(update["view"]["support"], Value::Object(unsupported));

        current.store(true, std::sync::atomic::Ordering::Relaxed);
        client.send(json!({"op":"recheck"}));
        host.wait("update", |update| update["view"]["auth"] == "open");
    }

    fn identified_server() -> String {
        fixture(|line, _| match line {
            _ if line.starts_with("GET /api/auth/me ") => {
                ("200 OK", r#"{"username":"fox","userId":"f1"}"#)
            }
            _ if line.starts_with("GET /api/version ") => (
                "200 OK",
                r#"{"version":"1.5.0","minimumClientVersion":"1.0.0","features":["user-identity"]}"#,
            ),
            _ => ("404 Not Found", r#"{"error":"no such endpoint"}"#),
        })
    }

    #[test]
    fn a_phone_that_asks_gets_the_previous_appearance_offered_and_keeps_its_choices() {
        let folder = tempdir("appearance");
        let server = identified_server();
        let build = || Build::stamped("1.5.0", "1.2.0");
        let worn = |update: &Value| update["view"]["appearance"].clone();
        let legacy = json!({"server":format!("{server}/"),"username":"fox","previous":{"theme":"darcula","mode":"dark","size":2,"font":"theme"}});
        let connect =
            json!({"op":"connect","server":server,"remember":false,"appearance":{"legacy":legacy}});

        let host = Recorder::default();
        let client = Client::start_build(host.clone(), folder.clone(), build());
        client.send(connect.clone());
        let update = host.wait("update", |update| update["view"]["auth"] == "open");
        let offer = &worn(&update)["offer"];
        assert_eq!(offer["gate"], true);
        assert!(offer["title"].is_string() && offer["hint"].is_string());
        let answers: Vec<_> = offer["actions"]
            .as_array()
            .unwrap()
            .iter()
            .map(|a| a["answer"].clone())
            .collect();
        assert_eq!(answers, ["keep", "later", "decline"]);
        assert_eq!(worn(&update)["theme"], "blabbrr");
        assert!(!update.to_string().contains("darcula"));

        client.send(json!({"op":"answerAppearance","answer":"keep"}));
        let kept = host.wait("update", |update| worn(update)["theme"] == "darcula");
        assert_eq!(worn(&kept)["mode"], "dark");
        assert_eq!(worn(&kept)["size"], "large");
        assert_eq!(worn(&kept)["offer"], Value::Null);
        client.send(json!({"op":"chooseAppearance","change":{"font":"inter"}}));
        drop(client);

        let host = Recorder::default();
        let client = Client::start_build(host.clone(), folder.clone(), build());
        client.send(connect);
        let update = host.wait("update", |update| update["view"]["auth"] == "open");
        assert_eq!(
            [
                &worn(&update)["theme"],
                &worn(&update)["font"],
                &worn(&update)["offer"]
            ],
            [&json!("darcula"), &json!("inter"), &Value::Null]
        );
        drop(client);
        std::fs::remove_dir_all(folder).unwrap();
    }

    #[test]
    fn a_phone_shares_its_appearance_and_another_phone_follows_it() {
        let shared = Arc::new(Mutex::new(None::<&'static str>));
        let asked = Arc::new(Mutex::new(Vec::new()));
        let (saved, requests) = (shared.clone(), asked.clone());
        let server = fixture(move |line, body| match line {
            _ if line.starts_with("GET /api/auth/me ") => {
                ("200 OK", r#"{"username":"fox","userId":"f1"}"#)
            }
            _ if line.starts_with("GET /api/version ") => (
                "200 OK",
                r#"{"version":"1.5.0","minimumClientVersion":"1.0.0","features":["user-identity","shared-appearance"]}"#,
            ),
            _ if line.starts_with("GET /api/events") => {
                let preferences = saved.lock().unwrap().unwrap_or(r#"{"revision":1}"#);
                let snapshot = format!(
                    r#"{{"head":0,"networks":[],"buffers":[],"preferences":{preferences}}}"#
                );
                let frame = format!("event: snapshot\ndata: {snapshot}\n\n");
                ("200 OK", Box::leak(frame.into_boxed_str()))
            }
            _ if line.starts_with("PATCH /api/preferences ") => {
                let body: Value = serde_json::from_slice(body).unwrap();
                let choices = &body["shareAppearance"]["choices"];
                let answer = json!({"revision":2,"appearance":choices}).to_string();
                requests.lock().unwrap().push(body.clone());
                let answer: &'static str = Box::leak(answer.into_boxed_str());
                *saved.lock().unwrap() = Some(answer);
                ("200 OK", answer)
            }
            _ => ("404 Not Found", r#"{"error":"no such endpoint"}"#),
        });
        let worn = |update: &Value| update["view"]["appearance"].clone();
        let sharing = |update: &Value| worn(update)["share"]["state"].clone();
        let phone = |name: &str| {
            let folder = tempdir(name);
            let host = Recorder::default();
            let build = Build::stamped("1.5.0", "1.2.0");
            let client = Client::start_build(host.clone(), folder.clone(), build);
            client.send(json!({
                "op":"connect","server":server,"remember":false,"appearance":{},
            }));
            (host, client, folder)
        };

        let (host, client, folder) = phone("sharing");
        let update = host.wait("update", |update| sharing(update) == "ready");
        let share = &worn(&update)["share"];
        assert!(share["title"].is_string() && share["hint"].is_string());
        assert!(share["action"].is_string());
        assert_eq!(share["busy"], false);
        client.send(json!({"op":"chooseAppearance","change":{"theme":"nord","font":"inter"}}));
        client.send(json!({"op":"shareAppearance"}));
        let update = host.wait("update", |update| sharing(update) == "saved");
        assert!(worn(&update)["share"]["status"].is_string());
        assert_eq!(worn(&update)["share"]["action"], Value::Null);
        assert_eq!(
            *asked.lock().unwrap(),
            [json!({"shareAppearance":{"userId":"f1","choices":{"theme":"nord","font":"inter"}}})]
        );
        drop(client);
        std::fs::remove_dir_all(folder).unwrap();

        let (host, client, folder) = phone("following");
        let update = host.wait("update", |update| sharing(update) == "shared");
        assert_eq!(
            [&worn(&update)["theme"], &worn(&update)["font"]],
            ["nord", "inter"]
        );
        client.send(json!({"op":"chooseAppearance","change":{"theme":"dracula"}}));
        let update = host.wait("update", |update| worn(update)["theme"] == "dracula");
        assert_eq!(worn(&update)["font"], "inter");
        drop(client);
        std::fs::remove_dir_all(folder).unwrap();
        assert_eq!(asked.lock().unwrap().len(), 1);
    }

    #[test]
    fn a_phone_keeps_one_setting_and_changes_the_rest_for_every_device() {
        let asked = Arc::new(Mutex::new(Vec::new()));
        let requests = asked.clone();
        let server = fixture(move |line, body| match line {
            _ if line.starts_with("GET /api/auth/me ") => {
                ("200 OK", r#"{"username":"fox","userId":"f1"}"#)
            }
            _ if line.starts_with("GET /api/version ") => (
                "200 OK",
                r#"{"version":"1.5.0","minimumClientVersion":"1.0.0","features":["user-identity","shared-appearance","shared-appearance-edits"]}"#,
            ),
            _ if line.starts_with("GET /api/events") => (
                "200 OK",
                concat!(
                    "event: snapshot\ndata: ",
                    r#"{"head":0,"networks":[],"buffers":[],"preferences":{"revision":2,"appearance":{"theme":"catppuccin","size":"small"}}}"#,
                    "\n\n"
                ),
            ),
            _ if line.starts_with("PATCH /api/preferences ") => {
                requests
                    .lock()
                    .unwrap()
                    .push(serde_json::from_slice::<Value>(body).unwrap());
                (
                    "200 OK",
                    r#"{"revision":3,"appearance":{"theme":"dracula","size":"small"}}"#,
                )
            }
            _ => ("404 Not Found", r#"{"error":"no such endpoint"}"#),
        });
        let worn = |update: &Value| update["view"]["appearance"].clone();
        let folder = tempdir("scopes");
        let host = Recorder::default();
        let client = Client::start_build(
            host.clone(),
            folder.clone(),
            Build::stamped("1.5.0", "1.2.0"),
        );
        client.send(json!({"op":"connect","server":server,"remember":false,"appearance":{}}));
        let update = host.wait("update", |update| {
            worn(update)["scopes"]["size"]["scope"] == "shared"
        });
        let size = &worn(&update)["scopes"]["size"];
        assert_eq!(size["setting"], "size");
        assert!(size["label"].is_string());
        assert_eq!(size["choices"][0]["id"], "device");
        assert!(size["choices"][0]["label"].is_string());

        let accent = &worn(&update)["scopes"]["accent"]["setting"];
        assert_eq!(*accent, json!({"accent":"catppuccin"}));
        client.send(json!({"op":"scopeAppearance","setting":accent,"scope":"device"}));
        client
            .send(json!({"op":"chooseAppearance","change":{"variations":{"catppuccin":"peach"}}}));
        let update = host.wait("update", |update| {
            worn(update)["variations"]["catppuccin"] == "peach"
        });
        assert_eq!(worn(&update)["scopes"]["accent"]["scope"], "device");
        let picker = client.ask(json!({
            "kind":"appearance","choice":worn(&update),"preview":null,"dark":true
        }));
        assert_eq!(picker["variation"], "peach");
        assert_eq!(
            picker["scope"],
            "Only changes to your theme and color mode apply across devices."
        );

        client.send(json!({"op":"scopeAppearance","setting":"size","scope":"device"}));
        client.send(json!({"op":"chooseAppearance","change":{"size":"larger"}}));
        let update = host.wait("update", |update| worn(update)["size"] == "larger");
        assert_eq!(worn(&update)["scopes"]["size"]["scope"], "device");
        assert!(asked.lock().unwrap().is_empty());
        client.send(json!({"op":"chooseAppearance","change":{"theme":"dracula"}}));
        host.wait("update", |update| {
            worn(update)["share"]["state"] == "saving"
        });
        let update = host.wait("update", |update| {
            worn(update)["theme"] == "dracula" && worn(update)["share"]["state"] == "shared"
        });
        assert_eq!(worn(&update)["size"], "larger");
        assert_eq!(
            *asked.lock().unwrap(),
            [json!({"changeAppearance":{"userId":"f1","choices":{"theme":"dracula"}}})]
        );
        host.0.lock().unwrap().clear();
        client.send(json!({"op":"scopeAppearance","setting":"size","scope":"shared"}));
        let update = host.wait("update", |update| worn(update)["size"] == "small");
        assert_eq!(worn(&update)["scopes"]["size"]["scope"], "shared");
        drop(client);
        std::fs::remove_dir_all(folder).unwrap();
        assert_eq!(asked.lock().unwrap().len(), 1);
    }

    #[test]
    fn a_phone_finds_the_owner_of_a_previous_appearance_by_server_address() {
        let server = identified_server();
        for (index, (address, offered)) in [
            (server.clone(), true),
            (format!(" {} ", server.replace("http", "HTTP")), true),
            (format!("{server}/irc"), false),
            ("not an address".into(), false),
        ]
        .into_iter()
        .enumerate()
        {
            let folder = tempdir(&format!("appearance-{index}"));
            let host = Recorder::default();
            let build = Build::stamped("1.5.0", "1.2.0");
            let client = Client::start_build(host.clone(), folder.clone(), build);
            let legacy = json!({"server":address,"username":"fox","previous":{"theme":"darcula"}});
            client.send(json!({
                "op":"connect","server":server,"remember":false,"appearance":{"legacy":legacy},
            }));
            let update = host.wait("update", |update| update["view"]["auth"] == "open");
            assert_eq!(
                update["view"]["appearance"]["offer"].is_object(),
                offered,
                "{address}"
            );
            drop(client);
            std::fs::remove_dir_all(folder).unwrap();
        }
    }

    #[test]
    fn a_phone_leaves_an_appearance_it_cannot_read_alone() {
        let server = identified_server();
        for damaged in [Some("{\"user:"), Some("7"), None] {
            let folder = tempdir("unreadable");
            let path = folder.join(APPEARANCE);
            match damaged {
                Some(text) => std::fs::write(&path, text).unwrap(),
                None => std::fs::create_dir_all(&path).unwrap(),
            }
            let host = Recorder::default();
            let build = Build::stamped("1.5.0", "1.2.0");
            let client = Client::start_build(host.clone(), folder.clone(), build);
            client.send(json!({
                "op":"connect","server":server,"remember":false,
                "appearance":{"legacy":{"previous":{"theme":"darcula"}}},
            }));
            let update = host.wait("update", |update| update["view"]["auth"] == "open");
            assert_eq!(update["view"]["appearance"]["offer"], Value::Null);
            host.wait("event", |event| {
                event["text"] == "Couldn’t load your appearance settings on this device."
            });
            client.send(json!({"op":"chooseAppearance","change":{"theme":"nord"}}));
            host.wait("update", |update| {
                update["view"]["appearance"]["theme"] == "nord"
            });
            drop(client);
            match damaged {
                Some(text) => assert_eq!(std::fs::read_to_string(&path).unwrap(), text),
                None => assert!(path.is_dir()),
            }
            std::fs::remove_dir_all(folder).unwrap();
        }
    }

    #[test]
    fn a_phone_that_does_not_ask_never_waits_for_an_answer() {
        let folder = tempdir("no-appearance");
        let host = Recorder::default();
        let client = Client::start_build(
            host.clone(),
            folder.clone(),
            Build::stamped("1.5.0", "1.2.0"),
        );
        client.send(json!({"op":"connect","server":identified_server(),"remember":false}));
        let update = host.wait("update", |update| update["view"]["auth"] == "open");
        assert_eq!(update["view"]["appearance"]["offer"], Value::Null);
        assert_eq!(
            client.ask(
                json!({"kind":"sameServer","left":"https://a.test","right":"https://a.test/"})
            ),
            true
        );
        assert!(!folder.join(APPEARANCE).exists());
        drop(client);
        std::fs::remove_dir_all(folder).unwrap();
    }

    fn tempdir(name: &str) -> PathBuf {
        let folder = std::env::temp_dir().join(format!("blabbrr-{name}-{}", std::process::id()));
        std::fs::create_dir_all(&folder).unwrap();
        folder
    }

    type Requests = Arc<Mutex<Vec<(String, Value)>>>;

    fn phone_with_pins(
        features: &'static str,
        sent: impl Fn(bool) -> &'static str + Send + Sync + 'static,
    ) -> (Recorder, Client, Requests) {
        let moved = Arc::new(std::sync::atomic::AtomicBool::new(false));
        let asked = Arc::new(Mutex::new(Vec::new()));
        let requests = asked.clone();
        let server = fixture(move |line, body| match line {
            _ if line.starts_with("GET /api/auth/me ") => ("200 OK", r#"{"username":"fox"}"#),
            _ if line.starts_with("GET /api/version ") => ("200 OK", features),
            _ if line.starts_with("GET /api/events") => (
                "200 OK",
                sent(moved.load(std::sync::atomic::Ordering::Relaxed)),
            ),
            _ if line.starts_with("PUT /api/buffers/")
                || line.starts_with("POST /api/conversations/") =>
            {
                let path = line.split(' ').nth(1).unwrap().to_owned();
                let body = serde_json::from_slice(body).unwrap();
                requests.lock().unwrap().push((path, body));
                moved.store(true, std::sync::atomic::Ordering::Relaxed);
                if line.starts_with("POST /api/conversations/close ") {
                    return (
                        "200 OK",
                        r#"{"chats":[{"id":21,"outcome":"changed"},{"id":14,"outcome":"closed"}]}"#,
                    );
                }
                ("204 No Content", "")
            }
            _ => ("404 Not Found", r#"{"error":"no such endpoint"}"#),
        });
        let host = Recorder::default();
        let build = Build::stamped("1.5.0", "1.0.0");
        let client = Client::start_build(host.clone(), std::env::temp_dir(), build);
        client.send(json!({"op":"connect","server":server,"remember":false}));
        host.wait("update", |update| {
            update["sidebar"]["pinned"]
                .as_array()
                .is_some_and(|pins| !pins.is_empty())
        });
        (host, client, asked)
    }

    fn pinned(update: &Value) -> Vec<&str> {
        let Some(pins) = update["sidebar"]["pinned"].as_array() else {
            return vec![];
        };
        pins.iter()
            .filter_map(|pin| update["channels"][pin.as_u64()? as usize]["name"].as_str())
            .collect()
    }

    fn step(menu: &Value, command: &str) -> Option<String> {
        let groups = menu["groups"].as_array()?;
        let mut items = groups.iter().filter_map(Value::as_array).flatten();
        let item = items.find(|item| item["command"] == command)?;
        item["label"].as_str().map(str::to_owned)
    }

    macro_rules! pinned_rooms {
        ($order:literal) => {
            concat!(
                "event: snapshot\ndata: ",
                r##"{"head":0,"networks":[
                    {"id":1,"name":"North","nick":"fox","phase":"ready","revision":1},
                    {"id":2,"name":"South","nick":"fox","phase":"ready","muted":true,"revision":1}],
                "buffers":[
                    {"id":11,"network":1,"kind":"channel","name":"#lounge","pinned":true,"position":1,"readUpTo":0,"newest":0,"unread":0,"mentions":0},
                    {"id":12,"network":1,"kind":"channel","name":"#help","pinned":true,"position":2,"readUpTo":0,"newest":0,"unread":0,"mentions":0},
                    {"id":21,"network":2,"kind":"query","name":"wren","pinned":true,"position":1,"readUpTo":0,"newest":9,"unread":3,"mentions":0}]"##,
                $order,
                "}\n\n"
            )
        };
    }

    fn one_line(raw: String) -> &'static str {
        let (head, body) = raw.split_once("data: ").unwrap();
        let body: String = body.trim_end().split('\n').map(str::trim).collect();
        Box::leak(format!("{head}data: {body}\n\n").into_boxed_str())
    }

    #[test]
    fn the_phone_moves_a_private_chat_between_pins_of_other_networks() {
        let (host, client, asked) = phone_with_pins(
            r#"{"version":"1.5.0","minimumClientVersion":"1.0.0","features":["conversation-order"]}"#,
            |moved| {
                one_line(if moved {
                    pinned_rooms!(r#","order":{"pinned":[11,21,12],"channels":[],"direct":[]}"#)
                        .into()
                } else {
                    pinned_rooms!(r#","order":{"pinned":[11,12,21],"channels":[],"direct":[]}"#)
                        .into()
                })
            },
        );
        let first = host.wait("update", |update| pinned(update).len() == 3);
        assert_eq!(pinned(&first), ["#lounge", "#help", "wren"]);
        let quiet = &first["channels"][2];
        assert_eq!(
            (
                &quiet["muted"],
                &quiet["badge"],
                &first["sidebar"]["pinnedBadge"]
            ),
            (&json!(true), &Value::Null, &Value::Null)
        );

        let menu = client.ask(json!({"kind":"roomMenu","id":21}));
        assert_eq!(step(&menu, "up").as_deref(), Some("Move up"));
        assert_eq!(step(&menu, "down"), None);
        assert_eq!(
            menu["up"],
            json!({"from":"pinned","to":"pinned","view":"mixed","before":12})
        );
        let tabs = client
            .ask(json!({"kind":"roomMenu","id":12,"collapsed":{"overview":true,"networks":[]}}));
        assert_eq!(
            tabs["up"],
            json!({"from":"pinned","to":"pinned","view":"channels","before":11})
        );

        client.send(json!({"op":"orderBuffer","room":21,"pinned":true,"over":menu["up"]}));
        host.wait("update", |update| {
            update["sidebar"]["pinned"] == json!([0, 2, 1])
        });
        assert_eq!(
            *asked.lock().unwrap(),
            [("/api/buffers/21/place".to_owned(), menu["up"].clone())]
        );
    }

    fn listed(channels: [u64; 2], direct: [u64; 2]) -> &'static str {
        listed_with_pins(&[11], &channels, &direct)
    }

    fn listed_with_pins(pins: &[u64], channels: &[u64], direct: &[u64]) -> &'static str {
        let room = |id: u64, network: u64, kind: &str, name: &str| json!({"id":id,"network":network,"kind":kind,"name":name,"pinned":pins.contains(&id),"readUpTo":0,"newest":0,"unread":0,"mentions":0});
        let network = |id: u64, name: &str| json!({"id":id,"name":name,"nick":"fox","phase":"ready","revision":1});
        let snapshot = json!({
            "head": 0,
            "networks": [network(1, "North"), network(2, "South")],
            "buffers": [
                room(11, 1, "channel", "#lounge"), room(12, 1, "channel", "#help"), room(13, 1, "channel", "#den"),
                room(21, 2, "query", "wren"), room(14, 1, "query", "ash"),
            ],
            "order": {"pinned":pins,"channels":channels,"direct":direct},
        });
        Box::leak(format!("event: snapshot\ndata: {snapshot}\n\n").into_boxed_str())
    }

    #[test]
    fn the_phone_sorts_one_list_after_asking() {
        for (list, channels, direct, sorted, body) in [
            (
                json!(1),
                [13, 12],
                [21, 14],
                [["#den", "#help"], ["wren", "ash"]],
                json!({"list":"channels","network":1}),
            ),
            (
                Value::Null,
                [12, 13],
                [14, 21],
                [["#help", "#den"], ["ash", "wren"]],
                json!({"list":"direct"}),
            ),
        ] {
            let before = listed([12, 13], [21, 14]);
            let after = listed(channels, direct);
            let (host, client, asked) = phone_with_pins(
                r#"{"version":"1.5.0","minimumClientVersion":"1.0.0","features":["conversation-order","conversation-reset"]}"#,
                move |sorted| if sorted { after } else { before },
            );
            let first = host.wait("update", |update| update["sidebar"]["pinned"] == json!([0]));
            let shown = |update: &Value| {
                let sidebar = &update["sidebar"];
                let channels = update.get("channels").unwrap_or(&first["channels"]);
                [&sidebar["following"][0]["rooms"], &sidebar["direct"]].map(|rooms| {
                    let rooms = rooms.as_array().into_iter().flatten();
                    let name = |room: &Value| channels[room.as_u64()? as usize]["name"].as_str();
                    rooms
                        .filter_map(name)
                        .map(str::to_owned)
                        .collect::<Vec<_>>()
                })
            };
            assert_eq!(shown(&first), [["#help", "#den"], ["wren", "ash"]]);
            let menu = client.ask(json!({"kind":"networkMenu","id":1,"folded":false}));
            assert!(step(&json!({"groups":menu}), "reset").is_some());
            let direct = &first["sidebar"]["directMenu"];
            assert!(step(&json!({"groups":direct}), "reset").is_some());
            let nothing = client.ask(json!({"kind":"orderReset","channelsOf":2}));
            assert_eq!(nothing, Value::Null);
            let prompt = client.ask(json!({"kind":"orderReset","channelsOf":list}));
            for text in ["title", "warning", "cancel"] {
                assert!(prompt[text].as_str().is_some_and(|text| !text.is_empty()));
            }
            assert!(asked.lock().unwrap().is_empty(), "asking sorted the list");

            client.send(json!({"op":"call","id":1,"method":"resetConversations","args":[list]}));
            let last = host.wait("update", |update| shown(update) == sorted);
            assert_eq!(last["sidebar"]["pinned"], json!([0]));
            assert_eq!(
                *asked.lock().unwrap(),
                [("/api/conversations/reset".to_owned(), body)]
            );
        }
    }

    #[test]
    fn the_phone_pins_to_the_place_that_the_server_remembers() {
        let current = r#"{"version":"1.5.0","minimumClientVersion":"1.0.0","features":["conversation-order","conversation-pins"]}"#;
        let older = r#"{"version":"1.5.0","minimumClientVersion":"1.0.0","features":["conversation-order"]}"#;
        let before = listed([12, 13], [21, 14]);
        let with_wren = listed_with_pins(&[11, 21], &[12, 13], &[14]);
        let without_pins = listed_with_pins(&[], &[12, 11, 13], &[21, 14]);
        for (version, id, pin, label, after, shown, path, body) in [
            (
                current,
                21,
                true,
                "Pin conversation",
                with_wren,
                json!([[0, 4], 2]),
                "/api/buffers/21/place",
                json!({"from":"direct","to":"pinned","restore":true}),
            ),
            (
                current,
                11,
                false,
                "Unpin conversation",
                without_pins,
                json!([[], 3]),
                "/api/buffers/11/place",
                json!({"from":"pinned","to":"channels","restore":true}),
            ),
            (
                older,
                21,
                true,
                "Pin conversation",
                with_wren,
                json!([[0, 4], 2]),
                "/api/buffers/21/order",
                json!({"buffers":[21],"pinned":true}),
            ),
        ] {
            let (host, client, asked) =
                phone_with_pins(version, move |moved| if moved { after } else { before });
            let supported = version == current;
            host.wait("update", |update| pinned(update) == ["#lounge"]);
            host.wait("update", |update| {
                update["view"]["support"]["conversation-pins"] == json!(supported)
            });
            let menu = client.ask(json!({"kind":"roomMenu","id":id}));
            let command = if pin { "pin" } else { "unpin" };
            assert_eq!(step(&menu, command).as_deref(), Some(label));
            client.send(json!({"op":"orderBuffer","room":id,"pinned":pin,"over":null}));
            host.wait("update", |update| {
                let sidebar = &update["sidebar"];
                let rooms = sidebar["following"][0]["rooms"].as_array();
                json!([sidebar["pinned"], rooms.map(Vec::len)]) == shown
            });
            assert_eq!(*asked.lock().unwrap(), [(path.to_owned(), body)]);
        }
    }

    #[test]
    fn the_phone_drags_between_the_lists_on_screen() {
        let current = r#"{"version":"1.5.0","minimumClientVersion":"1.0.0","features":["conversation-order","conversation-pins"]}"#;
        let before = listed_with_pins(&[11, 21, 12], &[13], &[14]);
        let wide = json!({"networks":[]});
        let tabs = json!({"overview":true,"networks":[]});
        for (hidden, id, list, index, offered, place, body, after) in [
            (
                &wide,
                12,
                "pinned",
                0,
                json!([{"list":"pinned","rooms":[11,21,12]},{"list":"network:1","rooms":[13]}]),
                "1 of 3 in Pinned",
                json!({"from":"pinned","to":"pinned","view":"mixed","before":11}),
                listed_with_pins(&[12, 11, 21], &[13], &[14]),
            ),
            (
                &tabs,
                12,
                "pinned",
                0,
                json!([{"list":"pinned","rooms":[11,12]},{"list":"network:1","rooms":[13]}]),
                "1 of 2 in Pinned",
                json!({"from":"pinned","to":"pinned","view":"channels","before":11}),
                listed_with_pins(&[12, 21, 11], &[13], &[14]),
            ),
            (
                &tabs,
                21,
                "direct",
                1,
                json!([{"list":"pinned","rooms":[21]},{"list":"direct","rooms":[14]}]),
                "2 of 2 in Direct messages",
                json!({"from":"pinned","to":"direct","view":"direct","after":14}),
                listed_with_pins(&[11, 12], &[13], &[14, 21]),
            ),
            (
                &tabs,
                14,
                "pinned",
                1,
                json!([{"list":"pinned","rooms":[21]},{"list":"direct","rooms":[14]}]),
                "2 of 2 in Pinned",
                json!({"from":"direct","to":"pinned","view":"direct","after":21}),
                listed_with_pins(&[11, 21, 14, 12], &[13], &[]),
            ),
        ] {
            let (host, client, asked) =
                phone_with_pins(current, move |moved| if moved { after } else { before });
            let first = host.wait("update", |update| {
                pinned(update).len() == 3 && update["sidebar"]["arrange"].is_object()
            });
            for label in ["edit", "done", "empty", "unpin"] {
                let text = &first["sidebar"]["arrange"][label];
                assert!(text.as_str().is_some_and(|text| !text.is_empty()));
            }
            let lifted = client.ask(json!({"kind":"conversationDrag","id":id,"collapsed":hidden}));
            assert_eq!(lifted["targets"], offered);
            let ask = |list: &str, index: usize| {
                client.ask(json!({"kind":"conversationDrop","id":id,"collapsed":hidden,"list":list,"index":index}))
            };
            let (elsewhere, owner) = if id == 21 {
                ("network:1", "South")
            } else {
                ("network:2", "North")
            };
            let refused = ask(elsewhere, 0);
            assert!(refused["refusal"].as_str().unwrap().contains(owner));
            assert_eq!(refused["move"], Value::Null);
            let drop = ask(list, index);
            assert_eq!(drop["move"], body);
            for said in ["over", "dropped"] {
                assert!(drop[said].as_str().unwrap().contains(place), "{drop}");
            }
            assert!(asked.lock().unwrap().is_empty(), "a preview saved the move");

            client.send(json!({"op":"dropConversation","room":id,"move":drop["move"]}));
            let path = format!("/api/buffers/{id}/place");
            let until = Instant::now() + Duration::from_secs(20);
            while asked.lock().unwrap().is_empty() {
                assert!(Instant::now() < until, "the drop was never sent");
                thread::sleep(Duration::from_millis(10));
            }
            assert_eq!(*asked.lock().unwrap(), [(path, body)]);
        }
    }

    #[test]
    fn the_phone_offers_no_drag_on_an_older_server() {
        let (host, client, asked) = phone_with_pins(
            r#"{"version":"1.5.0","minimumClientVersion":"1.0.0","features":["conversation-order"]}"#,
            |_| listed_with_pins(&[11, 21, 12], &[13], &[14]),
        );
        let first = host.wait("update", |update| {
            pinned(update).len() == 3
                && update["view"]["support"]["conversation-order"] == json!(true)
        });
        assert_eq!(first["sidebar"]["arrange"], Value::Null);
        let hidden = json!({"networks":[]});
        let lifted = client.ask(json!({"kind":"conversationDrag","id":12,"collapsed":hidden}));
        assert_eq!(lifted, Value::Null);
        let drop = client.ask(
            json!({"kind":"conversationDrop","id":12,"collapsed":hidden,"list":"pinned","index":0}),
        );
        assert_eq!(drop, Value::Null);
        let menu = client.ask(json!({"kind":"roomMenu","id":12}));
        assert_eq!(step(&menu, "up").as_deref(), Some("Move up"));
        assert!(asked.lock().unwrap().is_empty());
    }

    #[test]
    fn the_phone_closes_only_the_selected_chats_after_it_asks() {
        let current = r#"{"version":"1.5.0","minimumClientVersion":"1.0.0","features":["conversation-order","conversation-close"]}"#;
        let older = r#"{"version":"1.5.0","minimumClientVersion":"1.0.0","features":["conversation-order"]}"#;
        for (version, offered) in [(current, true), (older, false)] {
            let (host, client, asked) = phone_with_pins(version, |_| listed([12, 13], [21, 14]));
            let first = host.wait("update", |update| {
                update["view"]["support"]["conversation-close"] == json!(offered)
                    && update["sidebar"]["direct"]
                        .as_array()
                        .is_some_and(|direct| !direct.is_empty())
            });
            let menu = json!({"groups":first["sidebar"]["directMenu"]});
            assert_eq!(step(&menu, "manage").is_some(), offered);
            let jump = client.ask(json!({"kind":"jump","query":"private chats","docking":null}));
            assert_eq!(jump.to_string().contains(r#""target":"Chats""#), offered);
            let panel = || client.ask(json!({"kind":"directChats","drafts":[]}));
            client.send(json!({"op":"manageChats"}));
            client.send(json!({"op":"chooseChats","rooms":[21,14],"chosen":true}));
            if !offered {
                assert_eq!(panel(), Value::Null);
                client.send(json!({"op":"closeChats","drafts":[]}));
                assert_eq!(panel(), Value::Null);
                assert!(asked.lock().unwrap().is_empty());
                continue;
            }
            let chosen = panel();
            for text in ["title", "counts", "warning", "cancel", "confirm"] {
                let text = &chosen["prompt"][text];
                assert!(text.as_str().is_some_and(|text| !text.is_empty()));
            }
            assert!(asked.lock().unwrap().is_empty(), "asking closed a chat");
            client.send(json!({"op":"closeChats","drafts":[]}));
            let until = Instant::now() + Duration::from_secs(20);
            let done = loop {
                let shown = panel();
                if shown["result"] != "" {
                    break shown;
                }
                assert!(Instant::now() < until, "the result never came");
                thread::sleep(Duration::from_millis(10));
            };
            assert_eq!(
                done["result"],
                "Closed 1 chat. Skipped 1 chat that changed or is in use."
            );
            let mut rows = done["rows"].as_array().unwrap().iter();
            let skipped = rows.find(|row| row["id"] == 21).unwrap();
            let detail = skipped["detail"].as_str().unwrap();
            assert!(detail.starts_with("Skipped"), "{detail}");
            let [(path, body)] = &asked.lock().unwrap()[..] else {
                panic!("one request closes the whole selection");
            };
            assert_eq!(path, "/api/conversations/close");
            let sent = body["chats"].as_array().unwrap();
            let ids: Vec<_> = sent.iter().map(|chat| chat["id"].as_u64()).collect();
            assert_eq!(ids, [Some(21), Some(14)]);
        }
    }

    #[test]
    fn the_phone_filters_chats_and_confirms_drafts() {
        let version = r#"{"version":"1.5.0","minimumClientVersion":"1.0.0","features":["conversation-order","conversation-close"]}"#;
        let snapshot = |dated: bool| {
            let room = |id: u64, network: u64, extra: Value| {
                let mut room = json!({"id":id,"network":network,"kind":"query","name":"Fiona","readUpTo":7,"newest":7,"unread":0,"mentions":0});
                room.as_object_mut()
                    .unwrap()
                    .extend(extra.as_object().unwrap().clone());
                if dated {
                    room["newestAt"] = json!(1_700_000_000_000_u64);
                }
                room
            };
            let network = |id: u64, name: &str| json!({"id":id,"name":name,"nick":"fox","phase":"ready","revision":1});
            let snapshot = json!({
                "head": 7,
                "networks": [network(1, "North"), network(2, "South")],
                "buffers": [
                    room(21, 2, json!({"pinned":true,"muted":true})), room(14, 1, json!({})),
                    room(15, 1, json!({"name":"elm","newest":0,"readUpTo":0})),
                    {"id":11,"network":1,"kind":"channel","name":"#lounge","pinned":true,"readUpTo":0,"newest":0,"unread":0,"mentions":0},
                ],
                "order": {"pinned":[11, 21],"channels":[],"direct":[14, 15]},
            });
            Box::leak(format!("event: snapshot\ndata: {snapshot}\n\n").into_boxed_str())
                as &'static str
        };
        for dated in [true, false] {
            let sent = snapshot(dated);
            let (_host, client, asked) = phone_with_pins(version, move |_| sent);
            let panel = |drafts: &[u64], network: Value, text: &str, accepted: &[u64]| {
                client.ask(json!({"kind":"directChats","drafts":drafts,"view":{"network":network,"text":text,"accepted":accepted}}))
            };
            let ids = |panel: &Value| {
                let rows = panel["rows"].as_array().unwrap().iter();
                rows.map(|row| row["id"].as_u64().unwrap())
                    .collect::<Vec<_>>()
            };
            client.send(json!({"op":"manageChats"}));
            let all = client.ask(json!({"kind":"directChats","drafts":[]}));
            assert_eq!(ids(&all), [21, 14, 15]);
            assert_eq!(all["rows"][2]["activity"], "No history");
            let time = all["rows"][0]["activity"].as_str().unwrap();
            assert_eq!(!time.is_empty(), dated);
            let networks = all["networks"]["choices"].as_array().unwrap();
            let labels: Vec<_> = networks.iter().map(|choice| &choice["label"]).collect();
            assert_eq!(labels, ["All networks", "North", "South"]);
            assert_eq!(ids(&panel(&[], Value::Null, "FIO", &[])), [21, 14]);
            assert_eq!(ids(&panel(&[], json!(2), "fio", &[])), [21]);

            client.send(json!({"op":"chooseChats","rooms":[21],"chosen":true}));
            client.send(json!({"op":"chooseChats","rooms":[14],"chosen":true}));
            let hidden = panel(&[14], json!(2), "none", &[]);
            assert_eq!(hidden["none"], "No chats match.");
            assert_eq!(
                hidden["hidden"],
                "2 selected chats are hidden by your filters."
            );
            let prompt = &hidden["prompt"];
            assert_eq!(prompt["counts"], "Pinned: 1 · Unread: 0 · Drafts: 1");
            assert_eq!(prompt["disabled"], true);
            assert_eq!(
                prompt["drafts"],
                json!({"label":"Close 1 chat with a draft","rooms":[14],"checked":false})
            );
            assert_eq!(
                panel(&[14], Value::Null, "", &[14])["prompt"]["disabled"],
                false
            );
            let mut close = json!({"op":"closeChats","drafts":[14]});
            if dated {
                close["accepted"] = json!([14]);
            }
            client.send(close);
            let until = Instant::now() + Duration::from_secs(20);
            while panel(&[], Value::Null, "", &[])["result"] == "" {
                assert!(Instant::now() < until, "the result never came");
                thread::sleep(Duration::from_millis(10));
            }
            let [(_, body)] = &asked.lock().unwrap()[..] else {
                panic!("one request closes the whole selection");
            };
            let sent = body["chats"].as_array().unwrap();
            let sent: Vec<_> = sent.iter().map(|chat| chat["id"].as_u64()).collect();
            let expected = [Some(21), Some(14)];
            assert_eq!(sent, expected[..if dated { 2 } else { 1 }]);
        }
    }

    #[test]
    fn the_phone_hides_sorting_on_an_older_server() {
        let (host, client, asked) = phone_with_pins(
            r#"{"version":"1.5.0","minimumClientVersion":"1.0.0","features":["conversation-order"]}"#,
            |_| listed([12, 13], [21, 14]),
        );
        let first = host.wait("update", |update| update["sidebar"]["pinned"] == json!([0]));
        assert_eq!(first["sidebar"]["directMenu"], json!([]));
        let menu = client.ask(json!({"kind":"networkMenu","id":1,"folded":false}));
        assert!(step(&json!({"groups":menu}), "edit").is_some());
        assert_eq!(step(&json!({"groups":menu}), "reset"), None);
        for list in [json!(1), Value::Null] {
            let prompt = client.ask(json!({"kind":"orderReset","channelsOf":list}));
            assert_eq!(prompt, Value::Null);
        }
        assert!(asked.lock().unwrap().is_empty());
    }

    #[test]
    fn the_phone_keeps_the_older_moves_on_an_older_server() {
        let (host, client, asked) = phone_with_pins(
            r#"{"version":"1.4.0","minimumClientVersion":"1.0.0","features":[]}"#,
            |_| one_line(pinned_rooms!("").into()),
        );
        host.wait("update", |update| {
            pinned(update) == ["#lounge", "#help", "wren"]
        });
        let private = client.ask(json!({"kind":"roomMenu","id":21}));
        assert_eq!((step(&private, "up"), step(&private, "down")), (None, None));
        let menu = client.ask(json!({"kind":"roomMenu","id":12}));
        assert_eq!(step(&menu, "down"), None);
        client.send(json!({"op":"orderBuffer","room":12,"pinned":true,"over":menu["up"]}));
        let until = Instant::now() + Duration::from_secs(20);
        while asked.lock().unwrap().is_empty() {
            assert!(Instant::now() < until, "the older move was never sent");
            thread::sleep(Duration::from_millis(10));
        }
        assert_eq!(
            *asked.lock().unwrap(),
            [(
                "/api/buffers/12/order".to_owned(),
                json!({"buffers":[12,11],"pinned":true})
            )]
        );
    }

    #[test]
    fn signs_in_through_the_provider_and_redeems_the_code_with_its_verifier() {
        redeems_through_the_provider(false);
    }

    #[test]
    fn staying_signed_in_asks_the_server_for_a_lasting_sign_in() {
        redeems_through_the_provider(true);
    }

    fn redeems_through_the_provider(remember: bool) {
        let (host, client, redeemed) = locked_with_provider();
        client.send(json!({"op":"provider","remember":remember}));
        let opened = host.wait("event", |event| event["kind"] == "providerURL");
        let url = opened["url"].as_str().unwrap();
        assert!(url.contains("/api/auth/oidc/rune?port="));
        let challenge = url::Url::parse(url)
            .unwrap()
            .query_pairs()
            .find(|(key, _)| key == "challenge")
            .unwrap()
            .1
            .into_owned();
        let (port, state) = provider::tests::port_and_state(url);

        let answer = provider::tests::visit(
            port,
            &provider::tests::redirect(port, &format!("state={state}&code=from-the-provider")),
        );
        assert!(answer.starts_with("HTTP/1.1 200 OK"));
        let ended = host.wait("event", |event| event["kind"] == "providerEnded");
        assert_eq!(ended["attempt"], opened["attempt"]);
        assert_eq!(ended["ok"], true);
        host.wait("event", |event| event["kind"] == "submitted");

        let failed = host.wait("event", |event| event["kind"] == "loginFailed");
        let gate = client.ask(json!({"kind":"gate","checking":false}));
        assert_eq!(failed["reason"], gate["oidc"]["failed"]);
        let body = redeemed.lock().unwrap()[0].clone();
        assert_eq!(body["code"], "from-the-provider");
        assert_eq!(body["rememberMe"], remember);
        assert_eq!(body["lasting"], remember);
        let verifier = body["verifier"].as_str().unwrap();
        assert_eq!(provider::challenge(verifier), challenge);
    }

    #[test]
    fn a_provider_error_fails_the_sign_in_without_reaching_the_server() {
        let (host, client, redeemed) = locked_with_provider();
        client.send(json!({"op":"provider","remember":true}));
        let opened = host.wait("event", |event| event["kind"] == "providerURL");
        let (port, state) = provider::tests::port_and_state(opened["url"].as_str().unwrap());
        provider::tests::visit(
            port,
            &provider::tests::redirect(port, &format!("state={state}&error=failed")),
        );
        let ended = host.wait("event", |event| event["kind"] == "providerEnded");
        assert_eq!(ended["ok"], false);
        let failed = host.wait("event", |event| event["kind"] == "loginFailed");
        assert_eq!(
            failed["reason"],
            "OpenID Connect sign-in failed. Try again."
        );
        assert!(events(&host, "submitted").is_empty());
        assert!(redeemed.lock().unwrap().is_empty());
    }

    #[test]
    fn cancelling_closes_the_port_and_a_new_attempt_replaces_the_old_one() {
        let (host, client, _) = locked_with_provider();
        client.send(json!({"op":"provider","remember":false}));
        let first = host.wait("event", |event| event["kind"] == "providerURL");
        let (port, _) = provider::tests::port_and_state(first["url"].as_str().unwrap());
        client.send(json!({"op":"cancelProvider"}));
        let until = Instant::now() + Duration::from_secs(5);
        while std::net::TcpStream::connect(("127.0.0.1", port)).is_ok() {
            assert!(
                Instant::now() < until,
                "the port stayed open after cancelling"
            );
            thread::sleep(Duration::from_millis(20));
        }

        client.send(json!({"op":"provider","remember":false}));
        let second = host.wait("event", |event| {
            event["kind"] == "providerURL" && event["attempt"] != first["attempt"]
        });
        client.send(json!({"op":"provider","remember":false}));
        host.wait("event", |event| {
            event["kind"] == "providerURL"
                && event["attempt"] != first["attempt"]
                && event["attempt"] != second["attempt"]
        });
        thread::sleep(Duration::from_millis(100));
        assert!(
            events(&host, "providerEnded").is_empty(),
            "replaced attempts end quietly"
        );
        assert!(events(&host, "loginFailed").is_empty());
    }

    #[test]
    fn the_provider_is_not_offered_before_a_server_has_one() {
        let host = Recorder::default();
        let client = Client::start(host.clone(), std::env::temp_dir());
        client.send(json!({"op":"connect","server":closed_port()}));
        host.wait("update", |update| update["view"]["auth"] == "unreachable");
        client.send(json!({"op":"provider","remember":false}));
        let ended = host.wait("event", |event| event["kind"] == "providerEnded");
        assert_eq!(ended["ok"], false);
        assert!(host.wait("event", |event| event["kind"] == "loginFailed")["reason"].is_string());
        assert!(events(&host, "providerURL").is_empty());
    }

    #[test]
    fn a_server_with_a_full_catalog_gives_the_phone_only_the_custom_network() {
        let (_, client, call) = phone_beside_a_catalog();
        let custom = json!({"custom":{"id":"custom","name":"Another network","network":"Any IRC server","address":"","tls":true,"fields":[],"announce":[],"bots":[],"chat":[]}});
        assert_eq!(call("presets", json!([])), custom);
        client.send(
            json!({"op":"start","preferred":null,"site":"http://127.0.0.1/","trackers":true}),
        );
        assert_eq!(call("presets", json!([])), custom);
    }

    #[test]
    fn a_network_in_the_catalog_keeps_a_neutral_website_field_on_the_phone() {
        let (_, client, call) = phone_beside_a_catalog();
        let settings = call("networkSettings", json!([1]));
        assert_eq!(settings["address"], "irc.shore.example:6697");
        assert_eq!(settings["guessedWebsite"], "");
        let mut draft = client.ask(json!({"kind":"initialNetwork","settings":settings}));
        draft["website"] = json!("mine.example");
        for guess in ["", "pinewood.example"] {
            let mut settings = settings.clone();
            settings["guessedWebsite"] = json!(guess);
            let editor = client.ask(json!({"kind":"networkEditor","name":"Shore","settings":settings,"draft":draft,"saving":false}));
            let fields = editor["form"]["fields"].as_array().unwrap();
            let website = fields.iter().find(|f| f["key"] == "website").unwrap();
            assert_eq!(website["kind"], "text");
            assert_eq!(website["placeholder"], "example.org");
            assert_eq!(website["hint"], WEBSITE_HINT);
            assert_eq!(editor["form"]["invalid"], Value::Null);
            assert_no_catalog(&editor);
        }
    }

    #[test]
    fn the_phone_closes_a_private_chat_with_the_last_trailing_swipe() {
        const EVENTS: &str = concat!(
            "event: snapshot\ndata: ",
            r##"{"head":3,"networks":[{"id":1,"name":"North","nick":"fox","phase":"ready","revision":1}],"buffers":["##,
            r##"{"id":2,"network":1,"kind":"query","name":"River","readUpTo":0,"newest":3,"unread":2,"mentions":0},"##,
            r##"{"id":3,"network":1,"kind":"query","name":"Fern","pinned":true,"muted":true,"readUpTo":0,"newest":0,"unread":0,"mentions":0},"##,
            r##"{"id":4,"network":1,"kind":"channel","name":"#chat","readUpTo":0,"newest":0,"unread":0,"mentions":0}]}"##,
            "\n\n"
        );
        let sent = Arc::new(Mutex::new(Vec::new()));
        let seen = sent.clone();
        let server = fixture(move |line, body| match line {
            _ if line.starts_with("GET /api/auth/me ") => ("200 OK", r#"{"username":"fox"}"#),
            _ if line.starts_with("GET /api/events") => ("200 OK", EVENTS),
            _ => {
                if String::from_utf8_lossy(body).contains("/close") {
                    seen.lock().unwrap().push((
                        line.to_owned(),
                        serde_json::from_slice::<Value>(body).unwrap(),
                    ));
                }
                ("404 Not Found", r#"{"error":"no such endpoint"}"#)
            }
        });
        let host = Recorder::default();
        let client = Client::start(host.clone(), std::env::temp_dir());
        client.send(json!({"op":"connect","server":server,"remember":false}));
        let update = host.wait("update", |update| {
            update["channels"]
                .as_array()
                .is_some_and(|rooms| rooms.len() == 3)
        });
        let trailing = ["River", "Fern", "#chat"].map(|name| {
            let rooms = update["channels"].as_array().unwrap();
            let room = rooms.iter().find(|room| room["name"] == name).unwrap();
            room["swipes"]["trailing"].clone()
        });
        assert_eq!(
            trailing[0],
            json!([{"command":"mute","label":"Mute"},{"command":"pin","label":"Pin"},{"command":"close","label":"Close"}])
        );
        assert_eq!(
            trailing[1],
            json!([{"command":"unmute","label":"Unmute"},{"command":"unpin","label":"Unpin"},{"command":"close","label":"Close"}])
        );
        assert_eq!(
            trailing[2],
            json!([{"command":"mute","label":"Mute"},{"command":"pin","label":"Pin"}])
        );
        assert!(
            sent.lock().unwrap().is_empty(),
            "showing the action sends nothing"
        );
        client.send(json!({"op":"command","room":2,"text":"/close"}));
        let until = std::time::Instant::now() + Duration::from_secs(5);
        while sent.lock().unwrap().is_empty() && std::time::Instant::now() < until {
            thread::sleep(Duration::from_millis(10));
        }
        let sent = sent.lock().unwrap();
        let (line, body) = sent.first().expect("the server receives the command");
        assert!(line.starts_with("POST /api/buffers/2/"), "{line}");
        assert_eq!(body["text"], "/close");
    }

    #[test]
    fn a_network_added_by_hand_on_the_phone_still_gets_its_icon() {
        let (host, client, call) = phone_beside_a_catalog();
        let preset = call("presets", json!([]))["custom"].clone();
        let mut draft = client.ask(json!({"kind":"initialSetup","preset":preset}));
        draft["fields"]["address"] = json!("irc.shore.example:6697");
        call("addNetwork", json!([draft]));
        let update = host.wait("update", |update| {
            update["networks"][0]["icon"] == "a1b2c3d4e5f6"
        });
        assert_eq!(update["networks"][0]["name"], "irc.shore.example");
        client.send(json!({"op":"picture","id":7,"network":1,"hash":"a1b2c3d4e5f6"}));
        assert_eq!(host.wait("picture", |v| v["id"] == 7)["found"], true);
    }

    #[test]
    fn moving_a_network_in_the_catalog_shows_no_invite_examples_on_the_phone() {
        let (_, client, call) = phone_beside_a_catalog();
        let login = json!({"address":"soju.example:6697","tls":true,"username":"fox","password":"disposable"});
        let mut draft = call("reviewSoju", json!([login, "1", "Shore"]));
        assert_eq!(draft["review"]["address"], "irc.shore.example:6697");
        assert_eq!(draft["review"]["templates"], json!([]));
        draft["fields"]["direct-stage"] = json!("channels");
        draft["fields"]["direct-invite-0"] = json!("Doorman let me in");
        let panel = client.ask(json!({"kind":"directMove","draft":draft,"working":false}));
        let controls = panel["controls"].as_array().unwrap();
        assert!(controls.iter().any(|c| c["key"] == "direct-invite-0"));
        assert!(controls.iter().all(|c| c["key"] != "templates"));
        assert_eq!(panel["disabled"], false);
        assert_no_catalog(&panel);
        let confirm = client.ask(json!({"kind":"directStep","draft":draft,"stage":"confirm"}));
        let panel = client.ask(json!({"kind":"directMove","draft":confirm,"working":false}));
        assert!(
            panel
                .to_string()
                .contains("Send 1 invite command after signing in.")
        );
    }

    #[test]
    fn choosing_soju_networks_shows_no_invite_examples_on_the_phone() {
        let (_, client, call) = phone_beside_a_catalog();
        let login = json!({"address":"soju.example:6697","tls":true,"username":"fox","password":"disposable"});
        let found = call("findSoju", json!([login]));
        let again = call("retrySoju", json!([1]));
        for mut draft in [found["draft"].clone(), again["draft"].clone()] {
            assert_eq!(draft["offers"][0]["templates"], json!([]));
            draft["fields"]["soju-way"] = json!("move");
            draft["fields"]["soju-0-channels"] = json!("yes");
            draft["offers"][0]["templates"] = json!(["Gatekeeper enter #pine USERNAME IRCKEY"]);
            let panel = client.ask(json!({"kind":"soju","draft":draft,"working":false}));
            let channels = &panel["rows"][0]["sections"][1]["controls"];
            let shown = |key: &str| channels.as_array().unwrap().iter().any(|c| c["key"] == key);
            assert!(shown("soju-0-invite-0"));
            assert!(!shown("soju-0-templates"));
            assert_no_catalog(&panel);
        }
    }

    #[test]
    fn the_phone_bundle_has_no_tracker_search_and_ignores_invite_examples_in_a_draft() {
        let (_, client, call) = phone_beside_a_catalog();
        let list = json!([{"id":"pine","name":"Pine","network":"West Shore"}]);
        for query in ["", "pine"] {
            let answer =
                client.ask(json!({"kind":"trackers","trackers":list,"open":true,"query":query}));
            assert_eq!(answer, Value::Null);
        }
        let login = json!({"address":"soju.example:6697","tls":true,"username":"fox","password":"disposable"});
        let mut draft = call("reviewSoju", json!([login, "1", "Shore"]));
        draft["fields"]["direct-stage"] = json!("channels");
        draft["review"]["templates"] = json!(["Gatekeeper enter #pine USERNAME IRCKEY"]);
        let panel = client.ask(json!({"kind":"directMove","draft":draft,"working":false}));
        assert!(!panel["controls"].as_array().unwrap().is_empty());
        assert_no_catalog(&panel);
    }

    #[test]
    fn storage_reports_hide_the_catalog_name_of_a_channel_from_the_phone() {
        let (_, _, call) = phone_beside_a_catalog();
        for (method, args) in [
            ("storage", json!([])),
            ("setChannelType", json!([2, "auto"])),
            ("confirmRetention", json!(["checked"])),
            ("saveLogging", json!([{"revision":1,"rule":{}}])),
        ] {
            let report = call(method, args);
            assert_eq!(report["rooms"][0]["name"], "#news", "{method}: {report}");
            assert_eq!(report["rooms"][0]["detectedBy"], "announcements");
            assert_eq!(report["rooms"][1]["detectedBy"], "");
        }
    }

    #[test]
    fn jump_to_does_not_answer_to_the_word_tracker_on_the_phone() {
        let (_, client, _) = phone_beside_a_catalog();
        let finds_add = |query: &str| {
            let groups = client.ask(json!({"kind":"jump","query":query,"docking":null}));
            groups
                .as_array()
                .unwrap()
                .iter()
                .flat_map(|group| group["items"].as_array().unwrap())
                .any(|item| item["target"] == "Add")
        };
        assert!(finds_add("add a network"));
        assert!(!finds_add("tracker"));
    }

    const WEBSITE_HINT: &str = "Its icon shows beside the network’s name. If you leave it empty, blabbrr looks for the site using the server address.";

    fn assert_no_catalog(seen: &Value) {
        let text = seen.to_string().to_lowercase();
        for name in ["pine", "hill", "west shore", "gatekeeper", "tracker"] {
            assert!(!text.contains(name), "{name}: {text}");
        }
    }

    fn phone_beside_a_catalog() -> (Recorder, Arc<Client>, impl Fn(&str, Value) -> Value) {
        const STORAGE: &str = r##"{"revision":1,"default":{"days":0,"count":0,"includeEarlier":false},
            "expired":0,"lastCheck":0,"paused":false,"fileBytes":0,"databaseBytes":0,"walBytes":0,"reusableBytes":0,
            "networks":[{"id":1,"name":"Shore","rule":null}],
            "rooms":[
                {"id":2,"network":1,"name":"#news","kind":"channel","type":"auto","detectedBy":"Pine","rule":null,
                 "effective":{"days":0,"count":0,"includeEarlier":false},"source":"default","closed":false},
                {"id":3,"network":1,"name":"#chat","kind":"channel","type":"auto","detectedBy":"","rule":null,
                 "effective":{"days":0,"count":0,"includeEarlier":false},"source":"default","closed":false}]}"##;
        let server = fixture(|line, body| match line {
            _ if line.starts_with("GET /api/auth/me ") => ("200 OK", r#"{"username":"fox"}"#),
            _ if line.starts_with("POST /api/networks ") => {
                let sent: Value = serde_json::from_slice(body).unwrap();
                assert_eq!(sent["preset"], "custom");
                assert_eq!(sent["address"], "irc.shore.example:6697");
                assert_eq!(sent.get("website"), None);
                (
                    "201 Created",
                    r#"{"id":1,"name":"irc.shore.example","phase":"ready","nick":"fox","icon":"a1b2c3d4e5f6","iconTone":"dark","revision":1}"#,
                )
            }
            _ if line.starts_with("GET /api/networks/1/icon?v=a1b2c3d4e5f6 ") => {
                ("200 OK", "the picture")
            }
            _ if line.starts_with("GET /api/presets ") => (
                "200 OK",
                r##"{"source":"test",
                    "presets":[
                        {"id":"pine","name":"Pine","network":"West Shore","address":"irc.shore.example:6697","tls":true,"fields":[],"announce":["#news"],"bots":["Gatekeeper"]},
                        {"id":"hill","name":"Hill","network":"West Shore","address":"irc.hill.example:6697","tls":true,"fields":[],"announce":[]}],
                    "custom":{"id":"custom","name":"Another network","network":"Any IRC server","address":"","tls":true,"fields":[],"announce":[]}}"##,
            ),
            _ if line.starts_with("GET /api/networks/1 ") => (
                "200 OK",
                r#"{"id":1,"name":"Shore","address":"irc.shore.example:6697","tls":true,"nick":"fox","account":"",
                    "hasAccountPassword":false,"hasServerPassword":false,"inviteRevision":"1","inviteCommands":[],"invites":[],"inviteSecrets":[],
                    "connected":true,"website":"","guessedWebsite":"pinewood.example"}"#,
            ),
            _ if line.starts_with("POST /api/soju/review ") => (
                "200 OK",
                r##"{"token":"t","name":"Shore","address":"irc.shore.example:6697","tls":true,"nick":"fox","username":"fox","realname":"Fox",
                    "complete":true,"templates":["Gatekeeper enter #pine USERNAME IRCKEY"],
                    "targets":[{"id":1,"name":"Shore","channels":[{"name":"#chat","state":"joined","detached":false,"hidden":false,"join":true}]}]}"##,
            ),
            _ if line.starts_with("GET /api/version ") => (
                "200 OK",
                r#"{"version":"1.4.0","minimumClientVersion":"1.0.0","features":["soju-history","soju-move","soju-setup"]}"#,
            ),
            _ if line.starts_with("GET /api/events") => (
                "200 OK",
                "event: snapshot\ndata: {\"head\":0,\"networks\":[],\"buffers\":[]}\n\n",
            ),
            _ if line.starts_with("POST /api/soju/preview ") => (
                "200 OK",
                r##"{"networks":[{"soju":"7","state":"connected","network":0,"name":"Shore","address":"irc.shore.example:6697","tls":true,"nick":"fox",
                    "username":"fox","realname":"Fox","login":"none","paused":false,"history":"available","complete":true,
                    "templates":["Gatekeeper enter #pine USERNAME IRCKEY"],"channels":[]}]}"##,
            ),
            _ if line.starts_with("POST /api/soju/moves/plan ") => (
                "200 OK",
                r##"{"network":1,"name":"Shore","address":"irc.shore.example:6697","tls":true,"nick":"fox","username":"fox","realname":"Fox","login":"none",
                    "paused":false,"history":"available","complete":true,"templates":["Gatekeeper enter #pine USERNAME IRCKEY"],"channels":[]}"##,
            ),
            _ if line.contains(" /api/storage") || line.starts_with("PUT /api/buffers/2/type ") => {
                ("200 OK", STORAGE)
            }
            _ => ("404 Not Found", r#"{"error":"no such endpoint"}"#),
        });
        let host = Recorder::default();
        let client = Arc::new(Client::start(host.clone(), std::env::temp_dir()));
        client.send(json!({"op":"connect","server":server,"remember":false}));
        host.wait("update", |update| update["view"]["auth"] == "open");
        let (events, sender) = (host.clone(), client.clone());
        let last = std::cell::Cell::new(0);
        let call = move |method: &str, args: Value| {
            let id = last.get() + 1;
            last.set(id);
            sender.send(json!({"op":"call","id":id,"method":method,"args":args}));
            let reply = events.wait("event", |v| v["kind"] == "response" && v["id"] == id);
            for (_, value) in events.0.lock().unwrap().iter() {
                assert_no_catalog(value);
            }
            reply["value"].clone()
        };
        (host, client, call)
    }

    #[test]
    fn the_catalog_lists_themes_text_sizes_and_chat_fonts() {
        let catalog: Value = serde_json::from_str(&catalog()).unwrap();
        assert!(catalog["themes"].as_array().unwrap().len() > 10);
        assert_eq!(
            catalog["textSizes"].as_array().unwrap().len(),
            layout::TEXT_LABELS.len()
        );
        let fonts = catalog["chatFonts"].as_array().unwrap();
        assert_eq!(fonts.len(), 6);
        assert_eq!(fonts[0], json!({"id":"theme", "family":null}));
        assert!(
            fonts[1..]
                .iter()
                .all(|font| font["family"].as_str().is_some_and(|name| !name.is_empty()))
        );
    }
}
