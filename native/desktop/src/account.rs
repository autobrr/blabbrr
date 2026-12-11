use super::*;
use blabbrr_core::{Login, SessionStore};
use rune::credentials::Credentials;
use std::{fs, path::PathBuf, sync::Arc};

struct Keyring;
impl SessionStore for Keyring {
    fn load(&self, api: &str) -> Option<String> {
        let item = Credentials::system()
            .read_account("org.autobrr.blabbrr", api)
            .ok()??;
        String::from_utf8(item.secret().to_vec()).ok()
    }
    fn save(&self, api: &str, cookie: Option<&str>) -> bool {
        let store = Credentials::system();
        if let Some(value) = cookie {
            store
                .write_account("org.autobrr.blabbrr", api, value.as_bytes())
                .is_ok()
        } else {
            store.delete_account("org.autobrr.blabbrr", api).is_ok()
        }
    }
}

fn config() -> Option<PathBuf> {
    env::var_os("XDG_CONFIG_HOME")
        .map(PathBuf::from)
        .or_else(|| env::var_os("HOME").map(|v| PathBuf::from(v).join(".config")))
        .map(|p| p.join("blabbrr/desktop.json"))
}

impl Window {
    pub fn persist(&mut self) {
        if self.demo || cfg!(test) {
            return;
        }
        let Some(path) = config() else { return };
        let tmp = path.with_extension(format!("{}.tmp", std::process::id()));
        if fs::create_dir_all(path.parent().unwrap())
            .and_then(|_| fs::write(&tmp, self.settings.to_string()))
            .and_then(|_| fs::rename(tmp, path))
            .is_err()
        {
            self.chat.notice = "Couldn’t save settings".into()
        }
    }
    pub fn initialize(handle: rune::AppHandle<Self>) -> Self {
        let mut s = Self {
            handle: Some(handle),
            focused: true,
            ..Default::default()
        };
        if let Ok(password) = env::var("BLABBRR_DEMO_PASSWORD") {
            let port = env::var("BLABBRR_DEMO_PORT")
                .ok()
                .and_then(|v| v.parse::<u16>().ok())
                .unwrap_or(7495);
            s.demo = true;
            s.settings = json!({"theme":"meridian","light":false});
            s.form.set("server", format!("http://127.0.0.1:{port}"));
            s.form.set("username", "demo");
            s.form.set("password", password);
            s.login(false);
        } else if !cfg!(test) {
            s.settings = config()
                .and_then(|p| fs::read(p).ok())
                .and_then(|bytes| serde_json::from_slice(&bytes).ok())
                .filter(Value::is_object)
                .unwrap_or(json!({}));
            s.form.set("server", string(&s.settings["server"]));
            s.form.set("username", string(&s.settings["username"]));
            if s.settings["remember"] == true {
                s.form.set("remember", "yes");
                s.login(true);
            }
        }
        s
    }
    pub fn sign_out(&mut self) {
        let mut settings = self.settings.take();
        settings["remember"] = json!(false);
        *self = Self {
            settings,
            handle: self.handle.take(),
            session: self.session + 1,
            demo: self.demo,
            focused: self.focused,
            ..Default::default()
        };
        self.form.set("server", string(&self.settings["server"]));
        self.form
            .set("username", string(&self.settings["username"]));
        self.persist();
    }
    pub fn login(&mut self, restore: bool) {
        if self.connected {
            return;
        }
        let server = self.form.get("server").trim().to_owned();
        let username = self.form.get("username").trim().to_owned();
        let remember = self.form.on("remember") && !self.demo && !cfg!(test);
        let login = Login {
            server: server.clone(),
            username: username.clone(),
            password: self.form.get("password").into(),
            setup: self.form.on("setup"),
            restore,
            preferred: if self.settings["server"] == server && self.settings["username"] == username
            {
                self.settings["active"].as_u64()
            } else {
                None
            },
            store: remember.then(|| Arc::new(Keyring) as Arc<dyn SessionStore>),
        };
        self.session += 1;
        let session = self.session;
        let handle = self.handle.clone().unwrap();
        match Chat::connect(login, move |event| {
            handle.update(move |s, tx| {
                if s.session == session {
                    s.receive(event, tx)
                }
            })
        }) {
            Ok(chat) => {
                if self.settings["server"] != server || self.settings["username"] != username {
                    self.settings["folded"] = json!([]);
                    self.settings["active"] = Value::Null;
                }
                self.settings["server"] = json!(server);
                self.settings["username"] = json!(username);
                self.settings["remember"] = json!(remember);
                self.connected = true;
                self.chat = chat;
                self.form.set("password", "");
                self.form.error.clear();
            }
            Err(e) => self.form.error = e,
        }
    }
    pub fn account(&self) -> El {
        let setup = self.form.on("setup");
        let mut body = col()
            .w(354.)
            .gap(14.)
            .padding(24.)
            .radius(14.)
            .fill(panel())
            .border(1., edge())
            .child(label("blabbrr", 26., 750., foreground()))
            .child(self.form.field("server", "Server URL", false))
            .child(self.form.field("username", "Username", false))
            .child(
                self.form
                    .input("password", "Password", true)
                    .on_submit(|s: &mut Window, _: &mut Tx| s.login(false)),
            )
            .child(self.form.toggle("remember", "Stay signed in"));
        if !self.form.error.is_empty() {
            body = body.child(hint(&self.form.error))
        }
        body = body
            .child(
                action("login", if setup { "Create account" } else { "Sign in" })
                    .on_press(|s: &mut Window| s.login(false)),
            )
            .child(
                action(
                    "setup",
                    if setup {
                        "Back to sign in"
                    } else {
                        "Set up a new server"
                    },
                )
                .on_press(|s: &mut Window| s.form.flip("setup")),
            );
        col().w_full().h_full().center().fill(bg()).child(body)
    }
    pub fn notify(&self, m: &Message) {
        if self.demo || cfg!(test) || self.settings["notifications"] != true || m.mine {
            return;
        }
        let Some(c) = self.chat.channels.iter().find(|c| c.id == m.buffer) else {
            return;
        };
        if c.muted
            || c.closed
            || m.id <= c.read_up_to
            || (!m.highlight && c.kind != "query")
            || self
                .chat
                .networks
                .iter()
                .any(|n| n.id == c.network && n.muted)
        {
            return;
        }
        if self.focused
            && !self.away
            && self.chat.active == Some(c.id)
            && self.screen == Screen::None
        {
            return;
        }
        let Some(handle) = self.handle.clone() else {
            return;
        };
        let (session, id, room) = (self.session, m.id, c.id);
        let note = rune_notify::Notification::new(
            format!("room-{room}"),
            format!("{} · {}", m.nick, c.name),
        )
        .body(&m.text)
        .info("session", session.to_string())
        .info("room", room.to_string())
        .info("id", id.to_string())
        .sound(self.settings["silent"] != true);
        std::thread::spawn(move || {
            std::thread::sleep(std::time::Duration::from_secs(3));
            handle.update(move |s, _| {
                if s.session == session
                    && s.settings["notifications"] == true
                    && s.chat
                        .channels
                        .iter()
                        .find(|c| c.id == room)
                        .is_some_and(|c| {
                            s.chat
                                .networks
                                .iter()
                                .any(|n| n.id == c.network && !n.muted)
                        })
                    && s.chat
                        .channels
                        .iter()
                        .any(|c| c.id == room && !c.muted && c.read_up_to < id)
                {
                    std::thread::spawn(move || {
                        rune_notify::post(&note);
                    });
                }
            });
        });
    }
}
pub fn notifications(handle: rune::AppHandle<Window>) {
    let _ = rune_notify::register(&rune_notify::Identity::new(
        "org.autobrr.blabbrr",
        "blabbrr",
    ));
    rune_notify::on_click(move |click: rune_notify::Click| {
        let get = |key: &str| click.get(key).and_then(|v| v.parse::<u64>().ok());
        if let (Some(session), Some(room), Some(id)) = (get("session"), get("room"), get("id")) {
            if let Some(token) = click.activation_token() {
                handle.activate(token)
            } else {
                handle.focus()
            }
            handle.update(move |s, tx| {
                if s.session == session && s.chat.channels.iter().any(|c| c.id == room) {
                    s.jump(room, id, tx)
                }
            });
        }
    });
}
