use super::*;
use blabbrr_core::{AppearanceAnswer, Login, OutdatedSide, Script, SessionStore, WornAppearance};
use rune::credentials::Credentials;
use std::{
    ffi::OsString,
    fs,
    path::{Path, PathBuf},
    sync::Arc,
};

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

const LOOK: [&str; 5] = ["theme", "light", "variations", "chatFont", "size"];
const APPEARANCE: &str = "appearance";

pub(super) fn adopt_look(settings: &mut Value) {
    let Some(fields) = settings.as_object_mut() else {
        return;
    };
    let [theme, light, variations, font, size] =
        LOOK.map(|key| fields.remove(key).unwrap_or_default());
    let edited = [&theme, &light, &variations, &font, &size]
        .iter()
        .any(|value| !value.is_null());
    let mode = match light.as_bool() {
        Some(true) => "light",
        Some(false) => "dark",
        None => "system",
    };
    let mut legacy = json!({"previous": {
        "theme": theme, "mode": mode, "variations": variations, "font": font, "size": size,
    }});
    if let Some(site) =
        blabbrr_core::site_of(string(&fields.get("server").cloned().unwrap_or_default()))
    {
        legacy["server"] = json!(site);
    }
    if let Some(username) = fields
        .get("username")
        .filter(|name| !string(name).is_empty())
    {
        legacy["username"] = username.clone();
    }
    if let Some(records) = fields.get_mut(APPEARANCE).and_then(Value::as_object_mut) {
        if let Some(username) = legacy["username"].as_str() {
            records.retain(|key, record| {
                !key.starts_with("resume:") || record["username"] == username
            });
        }
        if edited && legacy["server"].is_string() && legacy["username"].is_string() {
            records.insert("rolledBack".into(), legacy);
        }
        return;
    }
    fields.insert(APPEARANCE.into(), json!({"legacy": legacy}));
}

fn resume_key(settings: &Value) -> Option<String> {
    Some(format!(
        "resume:{}",
        blabbrr_core::site_of(string(&settings["server"]))?
    ))
}

pub(super) fn opening_look(settings: &Value) -> Value {
    if LOOK.iter().any(|key| settings.get(key).is_some()) {
        return LOOK
            .into_iter()
            .map(|key| (key.to_owned(), settings[key].clone()))
            .collect();
    }
    resume_key(settings)
        .filter(|_| settings["remember"] == true)
        .and_then(|key| serde_json::from_value(settings[APPEARANCE][key]["choices"].clone()).ok())
        .map_or_else(
            || look_of(&WornAppearance::default()),
            |choices| look_of(&choices),
        )
}

fn look_of(worn: &WornAppearance) -> Value {
    let or = |value: &str, fallback: &str| {
        if value.is_empty() {
            fallback.to_owned()
        } else {
            value.to_owned()
        }
    };
    let light = match worn.mode.as_str() {
        "light" => Some(true),
        "dark" => Some(false),
        _ => None,
    };
    let size = layout::SIZE_IDS
        .iter()
        .position(|id| *id == worn.size)
        .map_or(layout::DEFAULT_SIZE, |index| index as u64);
    json!({
        "theme": or(&worn.theme, string(&catalog()[0]["id"])), "light": light,
        "variations": worn.variations, "chatFont": or(&worn.font, "theme"), "size": size,
    })
}

fn config() -> Option<PathBuf> {
    settings_file(|name| env::var_os(name))
}

fn settings_file(var: impl Fn(&str) -> Option<OsString>) -> Option<PathBuf> {
    let folder = |name| var(name).filter(|v| !v.is_empty()).map(PathBuf::from);
    let folder = if cfg!(windows) {
        folder("LOCALAPPDATA")
    } else {
        folder("XDG_CONFIG_HOME").or_else(|| folder("HOME").map(|home| home.join(".config")))
    };
    folder.map(|p| p.join("blabbrr/desktop.json"))
}

fn write_settings(path: &Path, settings: &Value) -> std::io::Result<()> {
    let tmp = path.with_extension(format!("{}.tmp", std::process::id()));
    fs::create_dir_all(path.parent().unwrap())?;
    fs::write(&tmp, settings.to_string())?;
    fs::rename(tmp, path)
}

impl Window {
    pub(super) fn submitting(&self) -> bool {
        matches!(self.sign_in, SignIn::Submitting)
    }

    pub fn persist(&mut self) {
        if self.demo || cfg!(test) {
            return;
        }
        self.persist_to(config());
    }

    fn persist_to(&mut self, file: Option<PathBuf>) {
        if file.is_some_and(|path| write_settings(&path, &self.settings).is_ok()) {
            self.frame.wrote(&self.settings);
        } else {
            self.chat.problem = "Couldn’t save settings".into()
        }
    }
    pub(super) fn follow_appearance(&mut self) {
        if let Some(record) = self.chat.take_appearance_record() {
            self.settings[APPEARANCE] = record;
            self.persist();
        }
        let worn = &self.chat.appearance;
        if worn.theme.is_empty() {
            return;
        }
        let next = (worn.owner, look_of(worn));
        let plain = || (next.0, look_of(&WornAppearance::default()));
        let before = self.session_look.get_or_insert_with(plain);
        if *before == next {
            return;
        }
        if before.0 != next.0 {
            self.form.picker.preview = None;
        }
        if before.0 != next.0 || self.form.font_trial.as_deref() == next.1["chatFont"].as_str() {
            self.form.font_trial = None;
        }
        if before.1 != next.1 {
            self.look = next.1.clone();
        }
        self.session_look = Some(next);
        self.version += 1;
    }

    pub(super) fn wear(&mut self, change: Value) {
        self.chat.choose_appearance(change);
        self.follow_appearance();
        self.version += 1;
    }

    pub(super) fn answer_appearance(&mut self, answer: AppearanceAnswer, tx: &mut Tx) {
        let command = json!({"op":"answerAppearance","answer":answer});
        self.receive(Event::Input(command.into()), tx);
    }

    fn drop_resumed_look(&mut self) {
        if let Some(records) = self
            .settings
            .get_mut(APPEARANCE)
            .and_then(Value::as_object_mut)
        {
            records.retain(|key, _| !key.starts_with("resume:"));
        }
    }

    pub(super) fn leave_server(&mut self) {
        self.drop_resumed_look();
        self.look = opening_look(&self.settings);
        self.session_look = None;
        self.persist();
    }

    pub fn initialize(handle: rune::AppHandle<Self>, mut settings: Value) -> Self {
        if demo().is_none() && !cfg!(test) {
            adopt_look(&mut settings);
        }
        let look = opening_look(&settings);
        let resumed = LOOK.iter().all(|key| settings.get(key).is_none());
        let mut s = Self {
            handle: Some(handle),
            own_titlebar: titlebar::chosen(&settings),
            settings,
            session_look: resumed.then(|| (0, look.clone())),
            look,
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
            look: Value::Null,
            keyring: self.keyring.take(),
            session: self.session + 1,
            demo: self.demo,
            build: self.build.clone(),
            update_check: self.update_check,
            focused: self.focused,
            hidden: self.hidden,
            presence: std::mem::take(&mut self.presence),
            ..Default::default()
        };
        self.form.set("server", string(&self.settings["server"]));
        self.form
            .set("username", string(&self.settings["username"]));
        self.leave_server();
    }

    pub(super) fn session_store(&self, remember: bool) -> Option<Arc<dyn SessionStore>> {
        if !remember {
            return None;
        }
        let keyring = self.keyring.clone()?;
        let slot = self.settings["sessionSlot"]
            .as_str()
            .or(cfg!(windows).then_some("local"));
        Some(match slot {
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
            appearance: Some(match &self.settings[APPEARANCE] {
                Value::Object(records) => json!(records),
                _ => json!({}),
            }),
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
                self.tell_presence();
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
                if self.demo
                    && self
                        .session_look
                        .as_ref()
                        .is_some_and(|(_, look)| *look == look_of(&WornAppearance::default()))
                {
                    self.wear(json!({"theme": self.settings["theme"], "mode": "dark"}));
                }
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

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn settings_stay_on_this_device() {
        let file = |set: &[(&str, &str)]| {
            settings_file(|name| {
                set.iter()
                    .find(|(key, _)| *key == name)
                    .map(|(_, value)| value.into())
            })
        };
        let saved = |folder: &str| Some(Path::new(folder).join("blabbrr/desktop.json"));
        if cfg!(windows) {
            let roaming = ("APPDATA", r"C:\Users\a\AppData\Roaming");
            let local = r"C:\Users\a\AppData\Local";
            assert_eq!(file(&[roaming, ("LOCALAPPDATA", local)]), saved(local));
            assert_eq!(file(&[roaming]), None);
            assert_eq!(file(&[roaming, ("LOCALAPPDATA", "")]), None);
        } else {
            let home = ("HOME", "/home/a");
            assert_eq!(file(&[home, ("XDG_CONFIG_HOME", "/x")]), saved("/x"));
            assert_eq!(file(&[home]), saved("/home/a/.config"));
            assert_eq!(
                file(&[home, ("XDG_CONFIG_HOME", "")]),
                saved("/home/a/.config")
            );
            assert_eq!(file(&[]), None);
        }
    }

    #[test]
    fn a_missing_settings_folder_is_reported() {
        let mut window = Window {
            settings: json!({"server": "https://chat.example"}),
            ..Default::default()
        };
        window.persist_to(None);
        assert_eq!(window.chat.problem, "Couldn’t save settings");

        window.chat.problem.clear();
        let folder = env::temp_dir().join(format!("blabbrr-{}", uuid::Uuid::new_v4()));
        let file = folder.join("blabbrr/desktop.json");
        for server in ["https://chat.example", "https://other.example"] {
            window.settings["server"] = json!(server);
            window.persist_to(Some(file.clone()));
            let saved: Value = serde_json::from_slice(&fs::read(&file).unwrap()).unwrap();
            assert_eq!(saved, window.settings);
        }
        assert!(window.chat.problem.is_empty());
        fs::remove_dir_all(folder).unwrap();
    }
}
