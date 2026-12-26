use super::*;
use blabbrr_core::Build;
use std::{
    io::{Read, Write},
    net::{Shutdown, TcpListener, TcpStream},
    sync::{
        Arc, Mutex,
        atomic::{AtomicUsize, Ordering},
    },
};

struct Account {
    version: Option<&'static str>,
    minimum_client: &'static str,
    signed_in: bool,
    accepts_messages: bool,
    restarting: bool,
    linked: bool,
    failing: Option<(&'static str, u16)>,
    holding: Option<&'static str>,
    released: bool,
    picture_known: bool,
    seen: Vec<String>,
    streams: Vec<TcpStream>,
}

#[derive(Clone)]
struct Server {
    address: String,
    account: Arc<Mutex<Account>>,
}

impl Server {
    fn start(version: Option<&'static str>, minimum_client: &'static str) -> Self {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let address = format!("http://{}", listener.local_addr().unwrap());
        let account = Arc::new(Mutex::new(Account {
            version,
            minimum_client,
            signed_in: false,
            accepts_messages: true,
            restarting: false,
            linked: false,
            failing: None,
            holding: None,
            released: false,
            picture_known: false,
            seen: Vec::new(),
            streams: Vec::new(),
        }));
        let server = Self { address, account };
        let handler = server.clone();
        std::thread::spawn(move || {
            for stream in listener.incoming().flatten() {
                let handler = handler.clone();
                std::thread::spawn(move || handler.answer(stream));
            }
        });
        server
    }

    fn change(&self, change: impl FnOnce(&mut Account)) {
        change(&mut self.account.lock().unwrap());
    }

    fn restart(&self, version: Option<&'static str>) {
        self.change(|account| {
            account.version = version;
            account.picture_known = false;
            for stream in account.streams.drain(..) {
                let _ = stream.shutdown(Shutdown::Both);
            }
        });
    }

    fn requests(&self, path: &str) -> Vec<String> {
        let account = self.account.lock().unwrap();
        account
            .seen
            .iter()
            .filter(|seen| seen.contains(path))
            .cloned()
            .collect()
    }

    fn answer(&self, mut stream: TcpStream) {
        let mut request = Vec::new();
        let mut chunk = [0; 4096];
        let whole = loop {
            let text = String::from_utf8_lossy(&request).into_owned();
            if let Some((head, body)) = text.split_once("\r\n\r\n") {
                let length = head
                    .lines()
                    .find_map(|line| {
                        line.to_ascii_lowercase()
                            .strip_prefix("content-length:")?
                            .trim()
                            .parse()
                            .ok()
                    })
                    .unwrap_or(0);
                if body.len() >= length {
                    break text;
                }
            }
            match stream.read(&mut chunk) {
                Ok(0) | Err(_) => return,
                Ok(count) => request.extend_from_slice(&chunk[..count]),
            }
        };
        let line = whole.lines().next().unwrap_or_default().to_owned();
        let body = whole.split_once("\r\n\r\n").unwrap().1.to_owned();
        let mut account = self.account.lock().unwrap();
        account.seen.push(format!("{line}\n{body}"));
        let held = account.holding.filter(|path| line.contains(path));
        while held.is_some() && !account.released {
            drop(account);
            std::thread::sleep(Duration::from_millis(5));
            account = self.account.lock().unwrap();
        }
        let profile = json!({"username":"fox"});
        let refused = (401, json!({"error":"unauthorized"}));
        let route = line.rsplit_once(' ').unwrap().0;
        let (status, payload) = match route {
            "GET /api/auth/check-setup" => (
                200,
                json!({"setupRequired":false,"minimumClientVersion":account.minimum_client}),
            ),
            "POST /api/auth/login" => {
                account.signed_in = true;
                (200, profile)
            }
            "POST /api/auth/logout" => {
                account.signed_in = false;
                (200, Value::Null)
            }
            _ if account.restarting => (503, Value::Null),
            _ if !account.signed_in => refused,
            "GET /api/auth/me" => (200, profile),
            "GET /api/version" => match account.version {
                Some(version) => (
                    200,
                    json!({"version":version,"minimumClientVersion":account.minimum_client,"features":[]}),
                ),
                None => (404, json!({"error":"no such endpoint"})),
            },
            "GET /api/mention-words" => (200, json!({"words":[]})),
            "POST /api/buffers/3/messages" if !account.accepts_messages => {
                (503, json!({"error":"restarting"}))
            }
            "POST /api/buffers/3/messages" => {
                let sent: Value = serde_json::from_str(&body).unwrap();
                (
                    200,
                    json!({"partial":false,"messages":[{
                        "id":7,"buffer":3,"ts":1_000,"kind":"message","nick":"fox","text":sent["text"],
                        "self":true,"highlight":false,"clientTag":sent["clientTag"],
                    }]}),
                )
            }
            _ if route.contains("/messages?") => {
                let messages = account.linked.then(|| {
                    let (id, buffer, text) = if route.contains("/buffers/3/") {
                        (6, 3, "look https://cats.example/cat.png")
                    } else {
                        (5, 4, "nothing to see")
                    };
                    json!({"id":id,"buffer":buffer,"ts":1_000,"kind":"message","nick":"bitowl",
                        "text":text,"self":false,"highlight":false})
                });
                (
                    200,
                    json!({"messages":messages.as_slice(),"hasOlder":false,"hasNewer":false,"head":6}),
                )
            }
            _ if held.is_some() => (503, json!({"error":"restarting"})),
            _ if account
                .failing
                .is_some_and(|(path, _)| route.contains(path)) =>
            {
                (account.failing.unwrap().1, json!({"error":"no preview"}))
            }
            _ if route.contains("/preview?") => {
                account.picture_known = true;
                (
                    200,
                    json!({"link":"https://cats.example/cat.png","site":"cats.example","kind":"image",
                        "picture":{"token":"cat","width":512,"height":512,"type":"image/png","bytes":9_000,"animated":false}}),
                )
            }
            "GET /api/previews/cat" if account.picture_known => {
                let picture = include_bytes!("../../../../web/public/bunny.png");
                write!(stream, "HTTP/1.1 200 OK\r\nContent-Type: image/png\r\nContent-Length: {}\r\nConnection: close\r\n\r\n", picture.len()).unwrap();
                stream.write_all(picture).unwrap();
                return;
            }
            _ if route.starts_with("GET /api/events") => {
                let mut snapshot = json!({"head":if account.linked { 6 } else { 0 },"networks":[
                    {"id":2,"name":"Simnet","nick":"fox","phase":"ready","muted":false,"revision":1}],
                    "buffers":[{"id":3,"network":2,"kind":"query","name":"bitowl","muted":false,"previews":"on",
                        "closed":false,"readUpTo":0,"newest":if account.linked { 6 } else { 0 },"unread":0,"mentions":0}]});
                if account.linked {
                    let mut quiet = snapshot["buffers"][0].clone();
                    quiet["id"] = json!(4);
                    quiet["name"] = json!("newt");
                    quiet["newest"] = json!(5);
                    snapshot["buffers"].as_array_mut().unwrap().push(quiet);
                }
                write!(
                    stream,
                    "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\nevent: snapshot\ndata: {snapshot}\n\n"
                )
                .unwrap();
                account.streams.push(stream);
                return;
            }
            _ => (404, json!({"error":"no such endpoint"})),
        };
        drop(account);
        let payload = payload.to_string();
        let _ = write!(
            stream,
            "HTTP/1.1 {status} Fixture\r\nContent-Type: application/json\r\nSet-Cookie: session=fixture; Path=/\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{payload}",
            payload.len()
        );
    }
}

fn open_window(server: &Server) -> Runtime<Window> {
    let mut rt = focused_window((1280., 800.));
    rt.state.build = Build::stamped("1.5.0", "1.2.0");
    rt.state.form.set("server", &server.address);
    rt.state.check_server();
    rt
}

fn sign_in(rt: &mut Runtime<Window>) {
    wait_for(rt, |s| s.chat.auth == Auth::Locked);
    replace_input(rt, "username", "fox");
    replace_input(rt, "password", "local fixture");
    click(rt, "login");
}

fn shown(rt: &Runtime<Window>, key: &str) -> String {
    rt.elements()
        .iter()
        .find(|element| !element.exiting && element.key.as_deref() == Some(key))
        .unwrap_or_else(|| panic!("missing {key}"))
        .text
        .clone()
        .unwrap_or_default()
}

fn ink(rt: &Runtime<Window>, key: &str) -> Option<Color> {
    rt.elements()
        .into_iter()
        .find(|element| element.key.as_deref() == Some(key))
        .and_then(|element| element.text_color)
}

#[test]
fn an_older_server_shows_what_it_needs_until_it_is_updated() {
    let server = Server::start(Some("1.0.0"), "1.0.0");
    let mut rt = open_window(&server);
    sign_in(&mut rt);
    wait_for(&mut rt, |s| s.chat.auth == Auth::Outdated);
    rt.frame(0.016);
    assert_eq!(
        shown(&rt, "gate-error"),
        "This server runs 1.0.0. This version of blabbrr needs 1.2.0 or newer. The server needs an update before you can use it here."
    );
    assert_eq!(
        shown(&rt, "gate-versions"),
        "This app: 1.5.0 · Server: 1.0.0"
    );
    assert!(rt.find("change-server").is_some());
    assert_eq!(rt.state.form.get("server"), server.address);
    assert!(rt.state.form.get("password").is_empty());
    assert_eq!(rt.state.settings["server"], server.address);
    assert!(server.requests("/api/events").is_empty());

    click(&mut rt, "recheck-server");
    wait_for(&mut rt, |s| {
        s.chat
            .outdated
            .as_ref()
            .is_some_and(|panel| !panel.checking)
    });
    assert_eq!(rt.state.chat.auth, Auth::Outdated);

    let retry = rt.find("recheck-server");
    server.change(|account| account.restarting = true);
    click(&mut rt, "recheck-server");
    wait_for(&mut rt, |s| {
        s.chat
            .outdated
            .as_ref()
            .is_some_and(|panel| panel.problem.is_some())
    });
    rt.frame(0.016);
    assert_eq!(shown(&rt, "gate-feedback"), "The server did not answer.");
    assert_eq!(ink(&rt, "gate-feedback"), Some(foreground()));
    assert_eq!(rt.find("recheck-server"), retry);

    server.change(|account| account.restarting = false);
    server.restart(Some("1.4.0"));
    click(&mut rt, "recheck-server");
    wait_for(&mut rt, |s| s.chat.synced);
    assert_eq!(rt.state.chat.auth, Auth::Open);
    assert_eq!(rt.state.chat.username.as_deref(), Some("fox"));
}

#[test]
fn an_unanswered_try_moves_nothing_when_long_versions_wrap() {
    let server = Server::start(Some("1.0.0-nightly.20261218153000+8d548ba"), "1.0.0");
    let mut rt = focused_window((390., 844.));
    rt.state.build = Build::stamped("1.5.0-nightly.20261218153000+1234567", "1.2.0");
    rt.state.form.set("server", &server.address);
    rt.state.check_server();
    sign_in(&mut rt);
    wait_for(&mut rt, |s| s.chat.auth == Auth::Outdated);
    rt.frame(0.016);
    let element = |rt: &Runtime<Window>, key: &str| {
        rt.elements()
            .into_iter()
            .find(|element| element.key.as_deref() == Some(key))
            .unwrap_or_else(|| panic!("missing {key}"))
            .rect
    };
    let places = |rt: &Runtime<Window>| {
        [
            "gate-brand",
            "gate-error",
            "gate-versions",
            "recheck-server",
        ]
        .map(|key| element(rt, key))
    };
    let before = places(&rt);
    assert!(before[2][3] > 32., "{:?}", before[2]);
    server.change(|account| account.restarting = true);
    click(&mut rt, "recheck-server");
    wait_for(&mut rt, |s| {
        s.chat
            .outdated
            .as_ref()
            .is_some_and(|panel| panel.problem.is_some())
    });
    rt.frame(0.016);
    assert_eq!(places(&rt), before);
    let notice = element(&rt, "gate-feedback");
    assert_eq!(notice[..2], before[2][..2]);
    assert!(notice[1] + notice[3] <= before[3][1]);
}

#[test]
fn a_server_without_a_version_shows_the_message_that_leaves_it_out() {
    let server = Server::start(None, "1.0.0");
    let mut rt = open_window(&server);
    sign_in(&mut rt);
    wait_for(&mut rt, |s| s.chat.auth == Auth::Outdated);
    rt.frame(0.016);
    assert_eq!(
        shown(&rt, "gate-error"),
        "This server is too old for this version of blabbrr. The server needs an update before you can use it here."
    );
    assert_eq!(
        shown(&rt, "gate-versions"),
        "This app: 1.5.0 · Needed server: 1.2.0 or newer"
    );
    click(&mut rt, "gate-sign-out");
    wait_for(&mut rt, |s| s.chat.auth == Auth::Locked);
    assert_eq!(server.requests("/api/auth/logout").len(), 1);
    assert!(rt.state.chat.username.is_none());
}

#[test]
fn an_older_client_looks_for_an_update_at_once() {
    static CHECKS: AtomicUsize = AtomicUsize::new(0);
    let server = Server::start(Some("2.0.0"), "1.6.0");
    let mut rt = focused_window((1280., 800.));
    rt.state.build = Build::stamped("1.5.0", "1.2.0");
    rt.state.update_check = Some(|_, _| {
        CHECKS.fetch_add(1, Ordering::Relaxed);
    });
    rt.state.form.set("server", &server.address);
    rt.state.check_server();
    wait_for(&mut rt, |s| s.chat.auth == Auth::Outdated);
    rt.frame(0.016);
    assert_eq!(
        shown(&rt, "gate-error"),
        "This version of blabbrr is too old for this server. Update blabbrr to keep using it here."
    );
    assert_eq!(
        shown(&rt, "gate-versions"),
        "This app: 1.5.0 · Needed: 1.6.0 or newer"
    );
    assert!(rt.find("gate-sign-out").is_none());
    assert!(server.requests("/api/version").is_empty());
    assert_eq!(CHECKS.load(Ordering::Relaxed), 1);

    let asked = server.requests("/api/auth/check-setup").len();
    rt.window_focus(false);
    rt.window_focus(true);
    wait_for(&mut rt, |s| {
        s.chat
            .outdated
            .as_ref()
            .is_some_and(|panel| !panel.checking)
            && server.requests("/api/auth/check-setup").len() > asked
    });
    assert_eq!(CHECKS.load(Ordering::Relaxed), 1);
    server.change(|account| account.minimum_client = "1.0.0");
    click(&mut rt, "recheck-server");
    sign_in(&mut rt);
    wait_for(&mut rt, |s| s.chat.synced);
}

#[test]
fn a_draft_and_a_waiting_message_survive_a_server_that_became_too_old() {
    let server = Server::start(Some("1.4.0"), "1.0.0");
    let mut rt = open_window(&server);
    sign_in(&mut rt);
    wait_for(&mut rt, |s| s.chat.synced && s.chat.active == Some(3));
    server.change(|account| account.accepts_messages = false);
    replace_input(&mut rt, "composer", "sent before the restart");
    rt.key(Key::Enter.into());
    wait_for(&mut rt, |s| {
        s.chat.pending.len() == 1 && !server.requests("POST /api/buffers/3/messages").is_empty()
    });
    replace_input(&mut rt, "composer", "still typing");
    server.restart(Some("1.0.0"));
    wait_for(&mut rt, |s| s.chat.auth == Auth::Outdated);
    let streams = server.requests("/api/events").len();
    let sent = server.requests("POST /api/buffers/3/messages");

    server.change(|account| {
        account.accepts_messages = true;
        account.version = Some("1.4.0");
    });
    rt.window_focus(false);
    rt.window_focus(true);
    wait_for(&mut rt, |s| {
        s.chat.link == Link::Live
            && server.requests("POST /api/buffers/3/messages").len() > sent.len()
    });
    assert_eq!(server.requests("/api/events").len(), streams + 1);
    assert_eq!(rt.state.draft.text, "still typing");
    let tag = |request: &String| {
        let body: Value = serde_json::from_str(request.split_once('\n').unwrap().1).unwrap();
        assert_eq!(body["text"], "sent before the restart");
        body["clientTag"].clone()
    };
    let resent = server.requests("POST /api/buffers/3/messages");
    assert_eq!(
        resent
            .iter()
            .map(tag)
            .collect::<std::collections::HashSet<_>>()
            .len(),
        1
    );
}

const CARDS: &str = "/preview?";
const PICTURES: &str = "/previews/";

fn linked_window(change: impl FnOnce(&mut Account)) -> (Server, Runtime<Window>) {
    let server = Server::start(Some("1.4.0"), "1.0.0");
    server.change(|account| {
        account.linked = true;
        change(account);
    });
    let mut rt = open_window(&server);
    sign_in(&mut rt);
    (server, rt)
}

fn preview_requests(server: &Server) -> [usize; 2] {
    [CARDS, PICTURES].map(|path| server.requests(path).len())
}

fn reconnect(server: &Server, rt: &mut Runtime<Window>) {
    let streams = server.requests("/api/events").len();
    server.restart(Some("1.4.0"));
    wait_for(rt, |s| {
        s.chat.link == Link::Live && server.requests("/api/events").len() > streams
    });
}

fn visit_another_room(_: &Server, rt: &mut Runtime<Window>) {
    for room in [4, 3] {
        rt.update(|s, tx| s.open(room, tx));
        wait_for(rt, |s| s.chat.active == Some(room) && !s.chat.loading);
    }
}

fn settled_requests(server: &Server, rt: &mut Runtime<Window>) -> [usize; 2] {
    for _ in 0..3 {
        wait_for(rt, |s| s.media.settled());
        for _ in 0..10 {
            rt.frame(0.016);
        }
    }
    preview_requests(server)
}

#[test]
fn a_link_card_that_failed_loads_after_the_server_returns() {
    for (path, before, after) in [(CARDS, [1, 0], [2, 1]), (PICTURES, [1, 1], [2, 2])] {
        let (server, mut rt) = linked_window(|account| account.failing = Some((path, 503)));
        wait_for(&mut rt, |_| !server.requests(path).is_empty());
        assert_eq!(settled_requests(&server, &mut rt), before);
        assert!(rt.find("card-image-6-0").is_none());

        server.change(|account| account.failing = None);
        reconnect(&server, &mut rt);
        wait_until(&mut rt, |rt| rt.find("card-image-6-0").is_some());
        assert_eq!(settled_requests(&server, &mut rt), after);

        reconnect(&server, &mut rt);
        assert_eq!(settled_requests(&server, &mut rt), after);
        assert!(rt.find("card-image-6-0").is_some());
    }
}

#[test]
fn a_request_that_fails_after_a_return_is_sent_again() {
    let returns: [fn(&Server, &mut Runtime<Window>); 2] = [reconnect, visit_another_room];
    for path in [CARDS, PICTURES] {
        for return_to_room in returns {
            let (server, mut rt) = linked_window(|account| account.holding = Some(path));
            wait_for(&mut rt, |_| !server.requests(path).is_empty());
            server.change(|account| account.holding = None);
            return_to_room(&server, &mut rt);
            server.change(|account| account.released = true);
            wait_until(&mut rt, |rt| rt.find("card-image-6-0").is_some());
            let settled = settled_requests(&server, &mut rt);
            assert!(settled[0] <= 2 && settled[1] <= 3, "{path} {settled:?}");
        }
    }
}

#[test]
fn a_missing_picture_is_checked_once_for_each_return() {
    let (server, mut rt) = linked_window(|account| account.failing = Some((PICTURES, 404)));
    wait_until(&mut rt, |rt| rt.find("card-6-0").is_some());
    assert_eq!(settled_requests(&server, &mut rt), [1, 1]);
    reconnect(&server, &mut rt);
    assert_eq!(settled_requests(&server, &mut rt), [2, 2]);
    assert!(rt.find("card-6-0").is_some());
    visit_another_room(&server, &mut rt);
    assert_eq!(settled_requests(&server, &mut rt), [3, 3]);
}

#[test]
fn a_link_without_a_preview_is_not_asked_for_on_every_visit() {
    for (status, after) in [(403, [1, 0]), (404, [1, 0]), (503, [2, 0])] {
        let (server, mut rt) = linked_window(|account| account.failing = Some((CARDS, status)));
        wait_for(&mut rt, |_| !server.requests(CARDS).is_empty());
        assert_eq!(settled_requests(&server, &mut rt), [1, 0]);
        visit_another_room(&server, &mut rt);
        assert_eq!(settled_requests(&server, &mut rt), after);
    }
}
