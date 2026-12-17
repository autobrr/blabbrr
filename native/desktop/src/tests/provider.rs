use super::*;
use blabbrr_core::SessionStore;
use std::{
    io::{Read, Write},
    net::{Ipv4Addr, TcpStream},
    process::{Command, Stdio},
    sync::{Arc, Mutex},
};

#[derive(Default)]
struct Keyring(Mutex<HashMap<String, String>>);
impl SessionStore for Keyring {
    fn load(&self, api: &str) -> Option<String> {
        self.0.lock().unwrap().get(api).cloned()
    }
    fn save(&self, api: &str, cookie: Option<&str>) -> bool {
        let mut items = self.0.lock().unwrap();
        if let Some(value) = cookie {
            items.insert(api.to_owned(), value.to_owned());
        } else {
            items.remove(api);
        }
        true
    }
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
        rt.state.test_store = Some(store.clone());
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
    assert!(store.0.lock().unwrap().is_empty());
    browser(choose(&mut rt), "Ada");
    wait_for(&mut rt, |s| s.chat.synced && !s.chat.lines.is_empty());
    assert_eq!(rt.state.chat.username.as_deref(), Some("demo"));
    assert_eq!(store.0.lock().unwrap().len(), 1);
    let settings = rt.state.settings.clone();
    drop(rt);
    let mut restored = start(settings);
    assert!(restored.state.chat.synced);
    click(&mut restored, "settings");
    click(&mut restored, "section-Account");
    assert!(restored.find("save-password").is_none());
    edit_click(&mut restored, "logout");
    wait_until(&mut restored, |rt| rt.find("sign-in-oidc").is_some());
    assert!(store.0.lock().unwrap().is_empty());
    assert!(restored.state.session_store(true).is_some());
    assert!(restored.state.form.on("remember"));
    click(&mut restored, "remember");
    assert!(!restored.state.form.on("remember"));
    browser(choose(&mut restored), "Bryn");
    wait_for(&mut restored, |s| s.chat.synced);
    assert_eq!(restored.state.chat.username.as_deref(), Some("demo"));
    assert!(store.0.lock().unwrap().is_empty());
    let settings = restored.state.settings.clone();
    drop(restored);
    assert_eq!(start(settings).state.chat.auth, Auth::Locked);
}
