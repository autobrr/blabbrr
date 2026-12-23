use super::*;
use blabbrr_core::{Login, OutdatedSide, Script, SessionStore};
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

struct SessionSlot {
    keyring: Arc<dyn SessionStore>,
    id: String,
}

impl SessionStore for SessionSlot {
    fn load(&self, api: &str) -> Option<String> {
        self.keyring.load(&format!("{api}#{}", self.id))
    }

    fn save(&self, api: &str, cookie: Option<&str>) -> bool {
        self.keyring.save(&format!("{api}#{}", self.id), cookie)
    }
}

/// The password the demo signs in with. One reading decides both the settings the window opens
/// with and whether it may save them.
pub(super) fn demo() -> Option<String> {
    env::var("BLABBRR__DEMO_PASSWORD").ok()
}

/// The settings the window opens with. The demo keeps to its own and leaves the saved file
/// alone; `BLABBRR__DEMO_TITLEBAR` opens it with blabbrr's title bar.
pub(super) fn opening_settings() -> Value {
    if demo().is_some() {
        return json!({
            "theme": "meridian",
            "light": false,
            titlebar::SETTING: env::var_os("BLABBRR__DEMO_TITLEBAR").is_some(),
        });
    }
    if cfg!(test) {
        return json!({});
    }
    config()
        .and_then(|p| fs::read(p).ok())
        .and_then(|bytes| serde_json::from_slice(&bytes).ok())
        .filter(Value::is_object)
        .unwrap_or(json!({}))
}

fn config() -> Option<PathBuf> {
    let folder = if cfg!(windows) {
        env::var_os("APPDATA").map(PathBuf::from)
    } else {
        env::var_os("XDG_CONFIG_HOME")
            .map(PathBuf::from)
            .or_else(|| env::var_os("HOME").map(|v| PathBuf::from(v).join(".config")))
    };
    folder.map(|p| p.join("blabbrr/desktop.json"))
}

impl Window {
    pub(super) fn submitting(&self) -> bool {
        matches!(self.sign_in, SignIn::Submitting)
    }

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
            self.chat.problem = "Couldn’t save settings".into()
        } else {
            self.frame.wrote(&self.settings);
        }
    }
    pub fn initialize(handle: rune::AppHandle<Self>, settings: Value) -> Self {
        let mut s = Self {
            handle: Some(handle),
            own_titlebar: titlebar::chosen(&settings),
            settings,
            ..Default::default()
        };
        if let Some(password) = demo() {
            let port = env::var("BLABBRR__DEMO_PORT")
                .ok()
                .and_then(|v| v.parse::<u16>().ok())
                .unwrap_or(7495);
            s.demo = true;
            s.form.set("server", format!("http://127.0.0.1:{port}"));
            s.form.set("username", "demo");
            s.form.set("password", password);
            s.check_server();
        } else if !cfg!(test) {
            s.device = Some(Box::new(alerts::System));
            s.keyring = Some(Arc::new(Keyring));
            s.form.set("server", string(&s.settings["server"]));
            s.form.set("username", string(&s.settings["username"]));
            if !s.form.get("server").is_empty() {
                s.check_server();
            }
            s.sync_tray();
        }
        s
    }
    pub(super) fn session_expired(&mut self) {
        if self.signing_out.is_some() || self.chat.username.is_none() {
            self.sign_out();
            return;
        }
        self.keep_unsent();
        let drafts = std::mem::take(&mut self.drafts);
        let sends = std::mem::take(&mut self.interrupted_sends);
        self.sign_out();
        self.drafts = drafts;
        self.interrupted_sends = sends;
    }

    pub(super) fn keep_unsent(&mut self) {
        if self.chat.username.is_some() {
            self.park_draft(self.chat.active);
            self.interrupted_sends = self.chat.interrupted_sends();
        }
    }

    pub(super) fn start_sign_out(&mut self) {
        if self.signing_out.is_some() {
            return;
        }
        self.ticket += 1;
        self.signing_out = Some((self.ticket, None));
        if self.settings["remember"] == true {
            self.settings["remember"] = json!(false);
            self.persist();
        }
        self.chat.request(self.ticket, Call::Logout);
    }

    pub fn sign_out(&mut self) {
        self.clear_local_session();
        self.check_server();
    }

    pub(super) fn clear_local_session(&mut self) {
        let mut settings = self.settings.take();
        settings["remember"] = json!(false);
        settings["notificationSession"] = Value::Null;
        *self = Self {
            settings,
            handle: self.handle.take(),
            device: self.device.take(),
            tray: std::mem::take(&mut self.tray),
            taskbar: std::mem::take(&mut self.taskbar),
            frame: std::mem::take(&mut self.frame),
            own_titlebar: self.own_titlebar,
            keyring: self.keyring.take(),
            session: self.session + 1,
            demo: self.demo,
            build: self.build.clone(),
            update_check: self.update_check,
            focused: self.focused,
            hidden: self.hidden,
            ..Default::default()
        };
        self.form.set("server", string(&self.settings["server"]));
        self.form
            .set("username", string(&self.settings["username"]));
        self.persist();
    }

    pub(super) fn session_store(&self, remember: bool) -> Option<Arc<dyn SessionStore>> {
        if !remember {
            return None;
        }
        let keyring = self.keyring.clone()?;
        Some(match self.settings["sessionSlot"].as_str() {
            Some(id) => Arc::new(SessionSlot {
                keyring,
                id: id.to_owned(),
            }),
            None => keyring,
        })
    }

    pub(super) fn check_server(&mut self) {
        if !matches!(self.chat.auth, Auth::Server | Auth::Unreachable) {
            return;
        }
        let server = self.form.get("server").trim().to_owned();
        let known = blabbrr_core::same_server(string(&self.settings["server"]), &server);
        let login = Login {
            client: "rune",
            autobrr_dialogs: true,
            script: Script::DESKTOP,
            server: server.clone(),
            preferred: if known {
                self.settings["active"].as_u64()
            } else {
                None
            },
            store: self.session_store(known && self.settings["remember"] == true),
            build: self.build.clone(),
        };
        self.session += 1;
        self.refresh_permission();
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
                if !self.demo
                    && !cfg!(test)
                    && let Some(config) = config()
                {
                    let dir = config.with_file_name("upload-approvals");
                    if let Err(error) = chat.upload_store(move |key, version, save| {
                        blabbrr_core::upload_approval(&dir, &key, &version, save)
                    }) {
                        eprintln!("Couldn’t load upload approvals: {error}");
                    }
                }
                self.chat = chat;
                self.form.set("server", server);
                self.form.error.clear();
            }
            Err(e) => self.form.error = e,
        }
    }

    pub(super) fn auth_changed(&mut self, previous: Auth, tx: &mut Tx) {
        let signed_in = matches!(self.chat.auth, Auth::Open | Auth::Outdated);
        let left = previous == Auth::Outdated && self.chat.username.is_some();
        if !signed_in && (previous == Auth::Open || left) {
            self.session_expired();
            return;
        }
        match self.chat.auth {
            Auth::Setup | Auth::Locked => {
                self.sign_in = SignIn::Idle;
                if self.chat.auth == Auth::Setup
                    && blabbrr_core::same_server(
                        string(&self.settings["server"]),
                        self.form.get("server"),
                    )
                {
                    self.drafts.clear();
                    self.interrupted_sends.clear();
                }
                self.form.set("remember", "yes");
                if self.demo && !self.form.get("password").is_empty() {
                    self.submit_gate(tx);
                } else {
                    tx.focus("username", false);
                }
            }
            Auth::Outdated => {
                if previous == Auth::Open {
                    self.close_chat(tx);
                } else if self.chat.username.is_some() {
                    self.keep_account();
                }
                self.sign_in = SignIn::Idle;
                if self.chat.username.is_some() {
                    self.form = Form::default();
                    self.form.set("server", string(&self.settings["server"]));
                }
            }
            Auth::Open => {
                self.keep_account();
                self.sign_in = SignIn::Idle;
                self.form = Form::default();
            }
            Auth::Unreachable => self.sign_in = SignIn::Idle,
            _ => {}
        }
    }

    fn close_chat(&mut self, tx: &mut Tx) {
        self.overlay = None;
        self.viewer = None;
        self.show(Screen::None, tx);
    }

    pub(super) fn client_outdated(&self) -> bool {
        self.chat
            .outdated
            .as_ref()
            .is_some_and(|panel| panel.side == OutdatedSide::Client)
    }

    pub(super) fn recheck_versions(&mut self) {
        if self.chat.auth == Auth::Outdated && self.signing_out.is_none() {
            self.chat.recheck();
        }
    }

    fn keep_account(&mut self) {
        let server = self.form.get("server");
        let username = self.chat.username.clone().unwrap_or_default();
        let sends = std::mem::take(&mut self.interrupted_sends);
        let same = !username.is_empty()
            && blabbrr_core::same_server(string(&self.settings["server"]), server)
            && self.settings["username"] == username;
        if !same {
            self.drafts.clear();
            self.settings["folded"] = json!([]);
            self.settings["active"] = Value::Null;
        } else if !sends.is_empty() {
            self.chat.apply(json!({"op":"restoreSends","sends":sends}));
        }
        self.settings["server"] = json!(server);
        self.settings["username"] = json!(username);
        if !same || self.submitting() || !self.settings["notificationSession"].is_string() {
            self.reset_notification_session();
        } else {
            self.restore_notification();
        }
        if self.submitting() {
            self.settings["remember"] = json!(self.form.on("remember"));
            self.persist();
        }
    }

    pub(super) fn submit_gate(&mut self, tx: &mut Tx) {
        if !matches!(self.sign_in, SignIn::Idle) {
            return;
        }
        if matches!(self.chat.auth, Auth::Server | Auth::Unreachable) {
            self.check_server();
            return;
        }
        let store = self.session_store(self.form.on("remember"));
        match self.chat.authenticate(
            self.form.get("username"),
            self.form.get("password"),
            self.form.get("again"),
            store,
        ) {
            Ok(()) => {
                self.sign_in = SignIn::Submitting;
                self.form.error.clear();
            }
            Err(error) => {
                self.form.error = error.reason;
                tx.focus(error.field.key(), false);
                tx.scroll_into_view(error.field.key());
            }
        }
    }
}
pub fn notifications(handle: rune::AppHandle<Window>) {
    let _ = rune_notify::register(&rune_notify::Identity::new(APP_ID, "blabbrr"));
    let observer = handle.clone();
    rune_notify::on_permission_change(move |_| {
        observer.update(|s, tx| s.check_device(tx));
    });
    rune_notify::on_click(move |click: rune_notify::Click| {
        let get = |key: &str| click.get(key).and_then(|v| v.parse::<u64>().ok());
        if let (Some(session), Some(room), Some(id)) =
            (click.get("session"), get("room"), get("id"))
        {
            if let Some(token) = click.activation_token() {
                handle.activate(token)
            } else {
                handle.focus()
            }
            let session = session.to_owned();
            handle.update(move |s, _| s.open_notification(&session, room, id));
        }
    });
}
