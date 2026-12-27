use super::*;
use blabbrr_core::SessionStore;
use std::{
    io::{Read, Write},
    net::{Ipv4Addr, TcpStream},
    process::{Command, Stdio},
    sync::{
        Arc, Mutex,
        atomic::{AtomicBool, Ordering},
        mpsc,
    },
};

#[derive(Default)]
pub(super) struct Keyring {
    items: Mutex<HashMap<String, String>>,
    block_removal: AtomicBool,
    prompt: Mutex<Option<mpsc::Receiver<()>>>,
}
impl SessionStore for Keyring {
    fn load(&self, api: &str) -> Option<String> {
        self.items.lock().unwrap().get(api).cloned()
    }
    fn save(&self, api: &str, cookie: Option<&str>) -> bool {
        if let Some(value) = cookie {
            self.items
                .lock()
                .unwrap()
                .insert(api.to_owned(), value.to_owned());
        } else {
            if self.block_removal.load(Ordering::Relaxed) {
                return false;
            }
            let prompt = self.prompt.lock().unwrap().take();
            if let Some(prompt) = prompt
                && prompt.recv().is_err()
            {
                return false;
            }
            self.items.lock().unwrap().remove(api);
        }
        true
    }
}

#[test]
fn remembered_sessions_follow_the_settings_profile() {
    let api = "https://chat.test/api";
    let keyring = Arc::new(Keyring::default());
    let mut window = Window {
        keyring: Some(keyring.clone()),
        settings: json!({}),
        ..Default::default()
    };
    let saved = window.session_store(true).unwrap();
    assert!(saved.save(api, Some("current")));
    if cfg!(windows) {
        assert!(keyring.save(api, Some("trial")));
        let reopened = window.session_store(true).unwrap();
        assert_eq!(reopened.load(api).as_deref(), Some("current"));
        assert!(reopened.save(api, Some("refreshed")));
        assert_eq!(keyring.load(api).as_deref(), Some("trial"));
        assert!(reopened.save(api, None));
        assert_eq!(reopened.load(api), None);
        assert_eq!(keyring.load(api).as_deref(), Some("trial"));
    } else {
        assert_eq!(keyring.load(api).as_deref(), Some("current"));
    }

    window.settings["sessionSlot"] = json!("rotated");
    let rotated = window.session_store(true).unwrap();
    assert!(keyring.save(&format!("{api}#rotated"), Some("next")));
    assert_eq!(rotated.load(api).as_deref(), Some("next"));
}

fn choose(rt: &mut Runtime<Window>) -> String {
    assert!(rt.take_url_requests().is_empty());
    click(rt, "sign-in-oidc");
    let mut opened = rt.take_url_requests();
    assert_eq!(opened.len(), 1);
    opened.pop().unwrap()
}

fn port(start: &str) -> u16 {
    url::Url::parse(start)
        .unwrap()
        .query_pairs()
        .find(|(name, _)| name == "port")
        .unwrap()
        .1
        .parse()
        .unwrap()
}

fn closed(start: &str) {
    let address = (Ipv4Addr::LOCALHOST, port(start));
    let deadline = Instant::now() + Duration::from_secs(2);
    while TcpStream::connect(address).is_ok() {
        assert!(
            Instant::now() < deadline,
            "the cancelled listener still accepts connections"
        );
        std::thread::yield_now();
    }
}

fn browser(start: String, name: &str) {
    let mut child = Command::new("node")
        .args(["native/rune-browser.mjs", name])
        .stdin(Stdio::piped())
        .spawn()
        .unwrap();
    child
        .stdin
        .take()
        .unwrap()
        .write_all(start.as_bytes())
        .unwrap();
    assert!(child.wait().unwrap().success());
    closed(&start);
}

#[test]
#[ignore = "native/parity.mjs starts the local provider and IRC simulator"]
fn browser_sign_in() {
    let server = env::var("BLABBRR__URL").unwrap();
    assert!(server.starts_with("http://127.0.0.1:"));
    let store = Arc::new(Keyring::default());
    let start = |settings: Value| {
        let mut rt = focused_window((1280., 800.));
        rt.state.keyring = Some(store.clone());
        rt.state.settings = settings;
        rt.state.form.set("server", &server);
        rt.state.check_server();
        wait_for(&mut rt, |s| s.chat.auth == Auth::Locked || s.chat.synced);
        rt
    };
    let mut rt = start(json!({"theme":"meridian","light":false}));
    wait_until(&mut rt, |rt| {
        rt.find("sign-in-oidc").is_some() || rt.find("retry-provider").is_some()
    });
    if rt.find("retry-provider").is_some() {
        click(&mut rt, "retry-provider");
        wait_until(&mut rt, |rt| rt.find("sign-in-oidc").is_some());
    }
    assert!(rt.find("password").is_some());
    let cancelled = choose(&mut rt);
    click(&mut rt, "cancel-oidc");
    closed(&cancelled);
    let switched = choose(&mut rt);
    click(&mut rt, "change-server");
    closed(&switched);
    rt.frame(0.016);
    assert_eq!(rt.state.chat.auth, Auth::Server);
    assert!(rt.state.form.error.is_empty());
    click(&mut rt, "login");
    wait_until(&mut rt, |rt| rt.find("sign-in-oidc").is_some());
    rt.update(|s, tx| {
        s.open_browser(tx, Duration::ZERO).unwrap();
    });
    wait_for(&mut rt, |s| !s.form.error.is_empty());
    closed(&rt.take_url_requests().pop().unwrap());
    let retry = choose(&mut rt);
    let local = port(&retry);
    let mut stream = TcpStream::connect((Ipv4Addr::LOCALHOST, local)).unwrap();
    stream
        .set_read_timeout(Some(Duration::from_secs(2)))
        .unwrap();
    write!(
        stream,
        "GET /blabbrr?state=old&code=late HTTP/1.1\r\nHost: 127.0.0.1:{local}\r\n\r\n"
    )
    .unwrap();
    assert_eq!(stream.read(&mut [0u8; 1]).unwrap(), 0);
    rt.frame(0.016);
    assert!(rt.find("cancel-oidc").is_some());
    browser(retry, "Cancel");
    wait_for(&mut rt, |s| !s.form.error.is_empty());
    assert_eq!(rt.state.chat.auth, Auth::Locked);
    let rejected = choose(&mut rt);
    let local = port(&rejected);
    let url = url::Url::parse(&rejected).unwrap();
    let state = url.query_pairs().find(|(key, _)| key == "state").unwrap().1;
    let mut callback = TcpStream::connect((Ipv4Addr::LOCALHOST, local)).unwrap();
    write!(
        callback,
        "GET /blabbrr?state={state}&code=expired HTTP/1.1\r\nHost: 127.0.0.1:{local}\r\n\r\n"
    )
    .unwrap();
    wait_for(&mut rt, |s| !s.form.error.is_empty() && !s.submitting());
    closed(&rejected);
    assert!(store.items.lock().unwrap().is_empty());
    browser(choose(&mut rt), "Ada");
    wait_for(&mut rt, |s| s.chat.synced && !s.chat.lines.is_empty());
    assert_eq!(rt.state.chat.username.as_deref(), Some("demo"));
    assert_eq!(store.items.lock().unwrap().len(), 1);
    let settings = rt.state.settings.clone();
    drop(rt);
    let mut restored = start(settings);
    assert!(restored.state.chat.synced);
    click(&mut restored, "settings");
    click(&mut restored, "section-Account");
    assert!(restored.find("save-password").is_none());
    edit_click(&mut restored, "logout");
    wait_until(&mut restored, |rt| rt.find("sign-in-oidc").is_some());
    assert!(store.items.lock().unwrap().is_empty());
    assert!(restored.state.session_store(true).is_some());
    assert!(restored.state.form.on("remember"));
    click(&mut restored, "remember");
    assert!(!restored.state.form.on("remember"));
    browser(choose(&mut restored), "Bryn");
    wait_for(&mut restored, |s| s.chat.synced);
    assert_eq!(restored.state.chat.username.as_deref(), Some("demo"));
    assert!(store.items.lock().unwrap().is_empty());
    let settings = restored.state.settings.clone();
    drop(restored);
    assert_eq!(start(settings).state.chat.auth, Auth::Locked);
}

#[test]
#[ignore = "web/e2e/activity.mjs stops the first server and controls logout on the next"]
fn sign_out_offline() {
    let original = env::var("BLABBRR__URL").unwrap();
    assert!(original.starts_with("http://127.0.0.1:"));
    let next = format!(
        "http://127.0.0.1:{}",
        env::var("BLABBRR__DEMO_PORT")
            .unwrap()
            .parse::<u16>()
            .unwrap()
    );
    let store = Arc::new(Keyring::default());
    let mut rt = focused_window((1280., 800.));
    rt.state.keyring = Some(store.clone());
    rt.frame(0.016);
    let mut release: Option<mpsc::Sender<()>> = None;
    for outcome in [
        "stalled",
        "offline",
        "timeout",
        "503",
        "both stalled",
        "keyring",
        "success",
    ] {
        let server = if outcome == "offline" {
            &original
        } else {
            &next
        };
        let api = format!("{server}/api");
        replace_input(&mut rt, "server", server);
        click(&mut rt, "login");
        wait_for(&mut rt, |s| s.chat.auth == Auth::Locked);
        replace_input(&mut rt, "username", "fox");
        replace_input(&mut rt, "password", "local fixture");
        click(&mut rt, "login");
        wait_for(&mut rt, |s| s.chat.synced);
        let saved = rt.state.session_store(true).unwrap();
        if let Some(release) = release.take() {
            assert_eq!(store.items.lock().unwrap().len(), 2);
            release.send(()).unwrap();
            wait_for(&mut rt, |_| store.items.lock().unwrap().len() == 1);
        }
        assert!(saved.load(&api).is_some());
        replace_input(&mut rt, "composer", "discard this draft");
        click(&mut rt, "settings");
        click(&mut rt, "section-Account");
        if outcome == "offline" {
            advance_fixture();
        } else if matches!(outcome, "timeout" | "both stalled") {
            replace_input(&mut rt, "password-input-0", "local fixture");
            replace_input(&mut rt, "password-input-1", "new password");
            replace_input(&mut rt, "password-input-2", "new password");
            if outcome == "timeout" {
                edit_click(&mut rt, "save-password");
            }
        }
        let blocked = outcome == "keyring";
        store.block_removal.store(blocked, Ordering::Relaxed);
        let stalled = matches!(outcome, "stalled" | "both stalled");
        if stalled {
            let (tx, rx) = mpsc::channel();
            *store.prompt.lock().unwrap() = Some(rx);
            release = Some(tx);
        }
        let started = Instant::now();
        edit_click(&mut rt, "logout");
        if outcome == "both stalled" {
            edit_click(&mut rt, "save-password");
        }
        wait_for(&mut rt, |s| {
            assert!(
                !stalled || started.elapsed() < Duration::from_secs(3),
                "sign-out waited for the keyring prompt"
            );
            s.signing_out.is_none() && s.chat.auth != Auth::Checking
        });
        assert_eq!(saved.load(&api).is_some(), blocked || stalled, "{outcome}");
        assert!(rt.state.draft.text.is_empty());
        assert_eq!(rt.state.settings["remember"], false);
        let notice = rt
            .elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some("gate-feedback"))
            .and_then(|e| e.text);
        if outcome == "success" {
            assert_eq!(rt.state.chat.auth, Auth::Locked);
            assert!(notice.is_none());
        } else {
            assert_eq!(rt.state.chat.auth, Auth::Server);
            assert!(rt.find("server").is_some());
            let notice = notice.unwrap();
            if blocked || stalled {
                assert!(notice.contains("keyring"));
            } else {
                assert!(notice.contains("Signed out on this device"));
            }
            assert_eq!(
                notice.contains("until your password changes"),
                outcome != "stalled"
            );
            if outcome == "offline" {
                assert!(notice.contains("couldn’t reach the server"));
            }
        }
    }
}
