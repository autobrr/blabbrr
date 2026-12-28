use super::*;
use serde::de::DeserializeOwned;
use std::rc::Rc;

#[derive(Deserialize)]
pub struct Edit {
    pub text: String,
    pub before: String,
    pub cycle: Value,
}

#[derive(Deserialize, serde::Serialize, Clone, Copy)]
#[serde(rename_all = "lowercase")]
pub enum Pane {
    Start,
    Chat,
    End,
}

impl Chat {
    pub fn wheel_pane(&self, origin: Pane, dx: f32, at: f64) -> Option<Pane> {
        self.query(json!({"kind":"wheel","origin":origin,"dx":dx,"at":at}))
    }

    fn query<T: DeserializeOwned + Default>(&self, request: Value) -> T {
        self.model
            .as_ref()
            .map(|model| model.query(request))
            .unwrap_or_default()
    }

    pub fn answer(&self, request: &str) -> String {
        self.model
            .as_ref()
            .and_then(|model| match model.query_raw(request) {
                Ok(value) => Some(value),
                Err(reason) => {
                    eprintln!("Presentation error: {reason}");
                    None
                }
            })
            .unwrap_or_else(|| "null".into())
    }

    pub fn interrupted_sends(&self) -> Vec<Value> {
        self.query(json!({"kind":"interruptedSends"}))
    }

    pub fn begin_copy(&self, id: u64) -> u64 {
        self.query(json!({"kind":"beginCopy","id":id}))
    }

    pub fn finish_copy(&self, id: u64, attempt: u64, accepted: bool) -> Option<bool> {
        self.query(json!({"kind":"finishCopy","id":id,"attempt":attempt,"accepted":accepted}))
    }

    pub fn transcript_copy(&self) -> impl Fn(&[(&str, &str)]) -> Option<String> + use<> {
        let model = self.model.clone();
        move |parts| {
            model
                .as_ref()?
                .query(json!({"kind":"copySelection","parts":parts}))
        }
    }
}

impl Model {
    pub(crate) fn query_raw(&self, request: &str) -> Result<String, String> {
        self.0.with(|ctx| {
            let module: Object = ctx
                .globals()
                .get("Blabbrr")
                .map_err(|e: rquickjs::Error| e.to_string())?;
            let function: Function = module
                .get("query")
                .map_err(|e: rquickjs::Error| e.to_string())?;
            function
                .call::<_, String>((request,))
                .catch(&ctx)
                .map_err(|e| e.to_string())
        })
    }

    fn query<T: DeserializeOwned + Default>(&self, request: Value) -> T {
        match self
            .query_raw(&request.to_string())
            .and_then(|s| serde_json::from_str(&s).map_err(|e| e.to_string()))
        {
            Ok(v) => v,
            Err(reason) => {
                eprintln!("Presentation error: {reason}");
                T::default()
            }
        }
    }
}

impl Chat {
    pub fn append_mention(&self, text: &str, nick: &str) -> Option<String> {
        self.query(json!({"kind":"appendMention","text":text,"nick":nick}))
    }
    pub fn recall(&self, text: &str, previous: bool) -> Option<String> {
        self.composer_cache.take();
        self.query(json!({"kind":"recall","text":text,"direction":if previous { -1 } else { 1 }}))
    }
    pub fn uploads_paste(&self, text: &str, paths: &[std::path::PathBuf], image: bool) -> bool {
        let mut files: Vec<_> = paths
            .iter()
            .map(|path| {
                let name = path.file_name().unwrap_or_default().to_string_lossy();
                json!({"name":name,"path":path.to_string_lossy()})
            })
            .collect();
        if image {
            files.push(json!({"name": ""}));
        }
        self.query(json!({"kind":"composerPaste","text":text,"files":files}))
    }
    pub fn mention_trigger(&self, text: &str, pos: usize) -> Option<String> {
        self.query(
            json!({"kind":"mentionTrigger", "text":text, "caret":text[..pos].encode_utf16().count()}),
        )
    }
    fn mention_query<T: DeserializeOwned>(
        &self,
        text: &str,
        pos: usize,
        cursor: &MentionCursor,
        key: Option<&str>,
        plain: bool,
    ) -> Option<T> {
        let before = text.get(..pos)?;
        if !before.contains('@')
            && !before.starts_with('/')
            && !before
                .rsplit(char::is_whitespace)
                .next()
                .is_some_and(|word| word.starts_with(':'))
        {
            return None;
        }
        self.query(json!({
            "kind":"mentions","text":text,"caret":before.encode_utf16().count(),
            "recent":cursor.recent, "point":cursor.point, "dismissed":cursor.dismissed, "key":key, "plain":plain,
        }))
    }
    pub fn mentions(&self, text: &str, pos: usize, cursor: &MentionCursor) -> Option<MentionPanel> {
        self.mention_query(text, pos, cursor, None, true)
    }
    pub fn mention_key(
        &self,
        text: &str,
        pos: usize,
        cursor: &MentionCursor,
        key: &str,
        plain: bool,
    ) -> Option<MentionAction> {
        self.mention_query(text, pos, cursor, Some(key), plain)
    }
    pub fn complete(
        &self,
        text: &str,
        pos: usize,
        nick: Option<&str>,
        previous: &Value,
    ) -> Option<Edit> {
        self.query(json!({"kind":"complete","text":text,"caret":text[..pos].encode_utf16().count(),"nick":nick,"previous":previous}))
    }
    pub fn guard_draft(&self, text: &str) -> Option<String> {
        if !text.trim_start().starts_with('/') {
            return None;
        }
        self.query(json!({"kind":"guardDraft","text":text}))
    }
    pub fn draft_reply(&self, id: u64) -> Option<PendingReply> {
        self.query(json!({"kind":"draftReply","id":id}))
    }
    pub fn reply_target(&self, current: Option<u64>, up: bool) -> Option<u64> {
        self.query(json!({"kind":"reply","direction":if up{-1}else{1},"current":current}))
    }
}

#[derive(Default)]
pub struct MentionCursor {
    pub recent: Vec<String>,
    pub point: Option<MentionPoint>,
    pub dismissed: Option<String>,
}

#[derive(Deserialize, serde::Serialize)]
pub struct MentionPoint {
    pub key: String,
    pub keyboard: bool,
    pub index: usize,
}

#[derive(Deserialize)]
#[serde(tag = "kind", rename_all = "lowercase")]
pub enum MentionAction {
    Dismiss,
    Point(MentionPoint),
    Pick { nick: String },
    Emoji { base: String },
}

#[derive(Deserialize)]
pub struct MentionPanel {
    pub key: String,
    pub command: bool,
    pub label: String,
    pub active: Option<usize>,
    pub options: Vec<MentionOption>,
    pub note: Option<String>,
}

#[derive(Deserialize)]
pub struct MentionOption {
    pub glyph: Option<String>,
    pub base: Option<String>,
    pub nick: String,
    pub mark: Option<RoleMark>,
    pub activity: Option<String>,
    pub highlight: Option<MentionHighlight>,
}

#[derive(Deserialize)]
pub struct MentionHighlight {
    pub before: String,
    pub text: String,
}

#[derive(Deserialize, Clone)]
pub struct TransferControls {
    pub note: String,
    pub attempt: Option<u64>,
    pub compact: Option<String>,
    pub stop: String,
    pub retry: Option<String>,
}

#[derive(Deserialize, Clone)]
pub struct NextImage {
    pub note: String,
    pub cancel: String,
}

#[derive(Deserialize, Clone)]
pub struct ComposerPanel {
    pub r#override: Option<NextImage>,
    pub transfer: Option<TransferControls>,
    pub note: Option<String>,
    pub error: Option<String>,
    pub action: String,
    pub disabled: bool,
    #[serde(flatten)]
    pub body: ComposerBody,
}

#[derive(Deserialize, Clone)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum ComposerBody {
    Connect,
    Rejoin,
    Write {
        label: String,
        placeholder: String,
        hint: String,
        reply: Option<Box<ReplyBar>>,
        blocked: Option<String>,
        attach: Option<AttachControl>,
    },
}

#[derive(Deserialize, Clone)]
pub struct AttachControl {
    #[serde(default)]
    pub setup: bool,
    pub label: String,
    pub hint: String,
}

#[derive(Deserialize)]
pub struct Placed {
    pub text: String,
    pub before: String,
}

#[derive(Deserialize, Clone)]
#[serde(rename_all = "camelCase")]
pub struct ReplyExplanation {
    pub before: String,
    pub prefix: String,
    pub after: String,
}

#[derive(Deserialize, Clone)]
#[serde(rename_all = "camelCase")]
pub struct ReplyBar {
    pub target: String,
    pub plan: Option<ReplyExplanation>,
    pub label: String,
    pub cancel: String,
    pub cancel_hint: String,
    pub choices: Vec<QuoteChoice>,
}

#[derive(Deserialize, Clone)]
pub struct QuoteChoice {
    pub mode: QuoteMode,
    pub label: String,
    pub hint: String,
}

pub(super) struct CachedComposer {
    text: String,
    prefix: Option<String>,
    reply: Option<PendingReply>,
    panel: ComposerPanel,
}

impl Chat {
    pub fn composer(
        &self,
        text: &str,
        reply: Option<(&PendingReply, &str)>,
    ) -> Option<ComposerPanel> {
        let (reply, prefix) = reply.unzip();
        let mut cache = self.composer_cache.borrow_mut();
        if let Some(prior) = cache.as_ref()
            && prior.text == text
            && prior.prefix.as_deref() == prefix
            && prior.reply.as_ref() == reply
        {
            return Some(prior.panel.clone());
        }
        let panel = self.query::<Option<ComposerPanel>>(
            json!({"kind":"composer","text":text,"prefix":prefix,"reply":reply}),
        )?;
        *cache = Some(CachedComposer {
            text: text.into(),
            prefix: prefix.map(String::from),
            reply: reply.cloned(),
            panel: panel.clone(),
        });
        Some(panel)
    }
    pub fn attach_link(&self, text: &str, pos: Option<usize>, link: &str) -> Option<Placed> {
        let caret = pos.map(|pos| text[..pos].encode_utf16().count());
        self.query(json!({"kind":"attachLink","text":text,"caret":caret,"link":link}))
    }
}

include!(concat!(env!("OUT_DIR"), "/destinations.rs"));

#[derive(Deserialize, Clone, Copy, PartialEq)]
#[serde(rename_all = "lowercase")]
pub enum ThemeMode {
    System,
    Light,
    Dark,
}

#[derive(Deserialize)]
pub struct ModeButton {
    pub id: ThemeMode,
    pub label: String,
}

#[derive(Deserialize)]
pub struct ThemeModes {
    pub accents: String,
    pub selected: ThemeMode,
    pub locked: bool,
    pub restriction: Option<String>,
    pub buttons: Vec<ModeButton>,
}

#[derive(Deserialize)]
pub struct Appearance {
    pub chosen: String,
    pub shown: String,
    pub scheme: String,
    pub swatch: String,
    pub variation: Option<String>,
    pub modes: ThemeModes,
    pub scope: Option<String>,
}

impl Chat {
    pub fn themes(&self, query: &str) -> Vec<String> {
        self.query(json!({"kind":"themes","query":query}))
    }

    pub fn appearance(
        &self,
        settings: &Value,
        preview: Option<&str>,
        dark: bool,
    ) -> Option<Appearance> {
        let mode = match settings["light"].as_bool() {
            Some(true) => "light",
            Some(false) => "dark",
            None => "system",
        };
        self.query(json!({
            "kind":"appearance", "dark":dark, "preview":preview,
            "choice": {
                "mode":mode, "theme":settings["theme"].as_str().unwrap_or_default(),
                "variations":settings["variations"].as_object().cloned().unwrap_or_default()
            }
        }))
    }
}

#[derive(Deserialize, Clone)]
pub struct Choice {
    pub target: Destination,
    pub section: Option<layout::Section>,
    pub glyph: PaletteGlyph,
    pub room: Option<u64>,
    pub key: String,
    pub title: String,
    pub detail: Option<String>,
    pub network: Option<u64>,
    pub shortcut: Option<String>,
    pub badge: Option<Badge>,
    #[serde(default)]
    pub waiting: bool,
    #[serde(default)]
    pub muted: bool,
}

#[derive(Deserialize)]
pub struct ChoiceGroup {
    pub heading: String,
    pub items: Vec<Choice>,
}

#[derive(Deserialize, Default)]
#[serde(transparent)]
pub struct Palette {
    pub groups: Vec<ChoiceGroup>,
}

impl Palette {
    pub fn choices(&self) -> impl Iterator<Item = &Choice> {
        self.groups.iter().flat_map(|group| &group.items)
    }
    pub fn selected(&self, key: &str) -> usize {
        self.choices()
            .position(|choice| choice.key == key)
            .unwrap_or(0)
    }
}

#[derive(Default, serde::Serialize)]
pub struct Collapsed {
    pub pinned: bool,
    pub direct: bool,
    pub following: bool,
    pub muted: bool,
    pub networks: Vec<u64>,
}

impl Chat {
    pub fn quiet_panel(&self, room: Option<u64>) -> QuietPanel {
        self.query(json!({"kind":"quiet","room":room}))
    }
    pub fn unread_target(&self, backwards: bool) -> Option<(u64, u64)> {
        self.query(json!({"kind":"unreadTarget","backwards":backwards}))
    }
    pub fn conversation_target(&self, collapsed: &Collapsed, backwards: bool) -> Option<u64> {
        self.query(json!({"kind":"conversationTarget","collapsed":collapsed,"backwards":backwards}))
    }
    pub fn palette(&self, query: &str, docking: Option<(bool, Option<bool>)>) -> Palette {
        let docking =
            docking.map(|(channels, people)| json!({"channels":channels,"people":people}));
        self.query(json!({"kind":"jump","query":query,"docking":docking}))
    }
}

#[derive(serde::Serialize)]
pub struct SojuLogin {
    pub address: String,
    pub username: String,
    pub password: String,
    pub tls: bool,
}

#[derive(Deserialize)]
pub struct SojuPanel {
    pub title: String,
    pub back: String,
    pub hint: String,
    #[serde(default)]
    pub failed: bool,
    pub action: String,
    pub disabled: bool,
    #[serde(flatten)]
    pub body: SojuBody,
}

#[derive(Deserialize)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SojuBody {
    Login {
        fields: Vec<SojuField>,
        tls: bool,
    },
    Picker(Box<SojuPicker>),
    Progress {
        list: String,
        rows: Vec<SojuProgress>,
        another: String,
        summary: String,
        starts: bool,
    },
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SojuPicker {
    pub list: String,
    pub rows: Vec<SojuRow>,
    pub another: String,
    pub close: String,
    pub ways: Option<SojuWays>,
    pub history: Option<SojuCheck>,
    pub history_note: String,
    pub password_hint: String,
    pub issue: Option<SojuIssue>,
}

#[derive(Deserialize)]
pub struct SojuCheck {
    pub key: String,
    pub label: String,
    pub hint: String,
    pub checked: bool,
}

#[derive(Deserialize)]
pub struct SojuWays {
    pub key: String,
    pub label: String,
    pub hint: String,
    pub choices: Vec<SojuWay>,
}

#[derive(Deserialize)]
pub struct SojuWay {
    pub value: String,
    pub label: String,
    pub checked: bool,
}

#[derive(Deserialize)]
pub struct SojuIssue {
    pub field: String,
    pub section: String,
    pub reason: String,
    pub note: String,
}

#[derive(Deserialize)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SojuControl {
    Input(SetupInput),
    Check(SojuCheck),
    Hint { key: String, text: String },
    Certificate { key: String, text: String },
}

#[derive(Deserialize)]
pub struct SojuItem {
    #[serde(default)]
    pub nested: bool,
    #[serde(flatten)]
    pub control: SojuControl,
}

#[derive(Deserialize)]
pub struct SojuSection {
    pub key: String,
    pub label: String,
    pub open: bool,
    pub controls: Vec<SojuItem>,
}

#[derive(Deserialize)]
pub struct SojuReview {
    pub id: String,
    pub label: String,
}

#[derive(Deserialize)]
pub struct SojuProgress {
    pub network: u64,
    pub name: String,
    pub detail: String,
    pub notes: Vec<String>,
    pub mark: String,
    pub retry: String,
    pub moves: bool,
    pub get: String,
}

#[derive(Deserialize)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SojuField {
    Input(SetupInput),
    Check { key: String, label: String },
}

#[derive(Deserialize)]
pub struct SojuRow {
    pub key: String,
    pub name: String,
    pub network: u64,
    pub checked: bool,
    pub selectable: bool,
    pub choice: bool,
    pub detail: String,
    pub status: String,
    pub note: String,
    pub get: String,
    pub review: Option<SojuReview>,
    pub controls: Vec<SojuItem>,
    pub sections: Vec<SojuSection>,
}

#[derive(Deserialize, serde::Serialize)]
pub struct SojuDraft {
    pub source: String,
    pub offers: Value,
    pub fields: std::collections::HashMap<String, String>,
}

#[derive(Default, Deserialize, Clone)]
pub struct TrackerPicker {
    pub title: String,
    pub loading: String,
    pub error: String,
    pub retry: String,
    pub soju: String,
    pub detail: String,
    pub label: String,
    pub placeholder: String,
    pub toggle: String,
    pub hint: String,
    pub empty: String,
    pub choices: Vec<usize>,
}

#[derive(Deserialize, serde::Serialize)]
pub struct DirectDraft {
    pub review: Value,
    pub fields: std::collections::HashMap<String, String>,
}

#[derive(Deserialize)]
pub struct DirectPanel {
    pub title: String,
    pub controls: Vec<DirectControl>,
    pub previous: String,
    pub next: String,
    pub back: String,
    pub action: String,
    pub disabled: bool,
    pub issue: String,
}

#[derive(Deserialize)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum DirectControl {
    Input(SetupInput),
    Check {
        key: String,
        label: String,
        checked: bool,
    },
    Choice {
        key: String,
        label: String,
        value: String,
        checked: bool,
    },
    Hint {
        key: String,
        text: String,
    },
}

impl Chat {
    pub fn direct_step(&self, draft: &DirectDraft, stage: &str) -> Option<DirectDraft> {
        self.query(json!({"kind":"directStep","draft":draft,"stage":stage}))
    }

    pub fn direct_panel(&self, draft: &DirectDraft, working: bool) -> Option<DirectPanel> {
        self.query(json!({"kind":"directMove","draft":draft,"working":working}))
    }

    pub fn soju_progress(&self) -> Option<SojuPanel> {
        self.query(json!({"kind":"sojuProgress"}))
    }

    pub fn soju_panel(&self, draft: Option<&SojuDraft>, working: bool) -> Option<SojuPanel> {
        self.query(json!({"kind":"soju","draft":draft,"working":working}))
    }
}

#[derive(Default)]
pub struct Trackers {
    list: Vec<Value>,
    last: std::cell::RefCell<Option<(bool, String, TrackerPicker)>>,
}

impl Trackers {
    pub fn new(presets: &[Value]) -> Self {
        let list = presets
            .iter()
            .map(|preset| {
                json!({
                    "id": preset["id"], "name": preset["name"], "network": preset["network"],
                })
            })
            .collect();
        Self {
            list,
            ..Self::default()
        }
    }

    pub fn picker(&self, chat: &Chat, open: bool, query: &str) -> TrackerPicker {
        let mut last = self.last.borrow_mut();
        if let Some((shown, filter, picker)) = last.as_ref()
            && open == *shown
            && query == filter
        {
            return picker.clone();
        }
        let picker: TrackerPicker =
            chat.query(json!({"kind":"trackers","trackers":self.list,"open":open,"query":query}));
        *last = Some((open, query.into(), picker.clone()));
        picker
    }
}

#[derive(Deserialize, Default)]
pub struct People {
    pub searchable: bool,
    pub empty: String,
    pub summary: String,
    pub rows: Vec<MemberRow>,
}

#[derive(Deserialize)]
pub struct MemberRow {
    pub key: String,
    pub height: f32,
    #[serde(flatten)]
    pub content: MemberContent,
}

#[derive(Deserialize)]
#[serde(tag = "kind", rename_all = "lowercase")]
pub enum MemberContent {
    Heading {
        title: String,
        count: usize,
    },
    Member {
        nick: String,
        mark: Option<RoleMark>,
        mine: bool,
        moderates: bool,
    },
}

#[derive(Default)]
pub(super) struct PeopleCache {
    filter: String,
    result: Option<Rc<People>>,
}

#[derive(Deserialize)]
pub struct Move {
    pub kind: String,
    pub label: String,
    pub asks: bool,
}

#[derive(Default, serde::Serialize)]
pub struct ModerationDraft {
    pub action: String,
    pub reach: Option<String>,
    pub kick: Option<bool>,
    pub reason: String,
}

#[derive(Deserialize)]
pub struct ModerationPrompt {
    pub title: String,
    pub about: String,
    pub act: String,
    pub acting: String,
    pub scope: Option<Scope>,
    pub reason: Option<Reason>,
    pub kick: Option<Kick>,
    pub request: Option<Value>,
}

#[derive(Deserialize)]
pub struct Scope {
    pub label: String,
    pub reach: String,
    pub choices: Vec<Reach>,
    pub mask: Option<String>,
    pub unknown: String,
    pub note: Option<String>,
}

#[derive(Deserialize)]
pub struct Reach {
    pub value: String,
    pub label: String,
    pub enabled: bool,
}

#[derive(Deserialize)]
pub struct Reason {
    pub label: String,
    pub placeholder: String,
    pub limit: usize,
}

#[derive(Deserialize)]
pub struct Kick {
    pub label: String,
    pub checked: bool,
}

impl Chat {
    pub fn people(&self, filter: &str) -> Rc<People> {
        let mut cache = self.people_cache.borrow_mut();
        if cache.filter != filter {
            cache.filter = filter.to_owned();
            cache.result = None;
        }
        cache
            .result
            .get_or_insert_with(|| Rc::new(self.query(json!({"kind":"people","filter":filter}))))
            .clone()
    }
    pub fn member_moves(&self, room: u64, nick: &str) -> Vec<Vec<Move>> {
        self.query(json!({"kind":"moderation","room":room,"nick":nick}))
    }

    pub fn moderation_prompt(
        &self,
        room: u64,
        nick: &str,
        draft: &ModerationDraft,
    ) -> Option<ModerationPrompt> {
        self.query(json!({"kind":"moderation","room":room,"nick":nick,"draft":draft}))
    }
}

#[derive(Deserialize, PartialEq)]
#[serde(rename_all = "lowercase")]
pub enum SettingsView {
    Index,
    Section,
    Split,
}

#[derive(Deserialize)]
pub struct SettingsItem {
    pub id: layout::Section,
    pub title: String,
    pub summary: String,
}

#[derive(Deserialize)]
pub struct ChatFontPanel {
    pub choices: Vec<FontChoice>,
    pub saved: String,
    pub selected: String,
    pub shown: String,
    pub trying: bool,
    pub ready: bool,
    pub keep: String,
    pub lines: Vec<Message>,
    pub rows: Vec<Row>,
}

#[derive(Deserialize)]
pub struct FontChoice {
    pub id: String,
    pub label: String,
}

#[derive(Deserialize)]
pub struct TextSetting {
    pub title: String,
    pub hint: String,
}

#[derive(Deserialize)]
pub struct ExampleLine {
    pub nick: String,
    pub ts: i64,
    pub text: String,
    #[serde(default)]
    pub folded: bool,
    #[serde(default)]
    pub marks: Vec<MarginMark>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct AccountPanel {
    pub fields: Vec<PasswordInput>,
    pub password: String,
    pub change: String,
    pub changing: String,
    pub device: String,
    pub signed_in: String,
    pub logout: String,
    pub leaving: String,
}

#[derive(Deserialize)]
pub struct PasswordInput {
    pub name: PasswordField,
    pub label: String,
    pub hint: Option<String>,
}

#[derive(Deserialize, Clone, Copy)]
#[serde(rename_all = "lowercase")]
pub enum PasswordField {
    Current,
    Next,
    Again,
}

#[derive(Deserialize)]
#[serde(tag = "kind", rename_all = "lowercase")]
pub enum PasswordCheck {
    Invalid {
        field: PasswordField,
        reason: String,
    },
    Valid {
        success: String,
    },
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct AlertsPanel {
    pub labels: PingLabels,
    pub nicks: Vec<String>,
    pub words: Vec<PingWord>,
    pub ready: bool,
    pub can_add: bool,
    pub undo: Option<String>,
    pub problem: Option<String>,
    pub summary: Option<String>,
    pub hits: Vec<PingHit>,
    pub device: DeviceAlert,
}

#[derive(Clone, Copy, PartialEq, Eq, Debug, serde::Serialize)]
#[serde(rename_all = "lowercase")]
pub enum DeviceState {
    Checking,
    Off,
    Enabling,
    On,
    Blocked,
    Unavailable,
}

#[derive(Deserialize)]
pub struct DeviceAlert {
    pub hint: String,
    pub action: Option<String>,
}

#[derive(Deserialize)]
pub struct PingLabels {
    pub title: String,
    pub device: String,
    pub hint: String,
    pub list: String,
    pub always: String,
    pub placeholder: String,
    pub input: String,
    pub add: String,
    pub undo: String,
    pub jump: String,
}

#[derive(Deserialize)]
pub struct PingWord {
    pub word: String,
    pub remove: String,
}

#[derive(Deserialize)]
pub struct PingHit {
    pub id: u64,
    pub buffer: u64,
    pub nick: String,
    pub r#where: String,
    pub before: String,
    pub r#match: String,
    pub after: String,
}

#[derive(serde::Serialize)]
#[serde(tag = "kind", content = "text", rename_all = "lowercase")]
pub enum PingAction<'a> {
    Refresh,
    Enter,
    Leave,
    Type(&'a str),
    Paste(&'a str),
    Submit,
    Remove(&'a str),
    Undo,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PreviewExceptions {
    pub title: String,
    pub help: String,
    pub items: Vec<PreviewException>,
}

#[derive(Deserialize)]
pub struct PreviewException {
    pub name: String,
    pub remove: String,
    pub target: PreviewTarget,
}

#[derive(Deserialize)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum PreviewTarget {
    Site,
    Chat {
        buffer: u64,
        icon: RoomCommand,
        network: String,
        description: String,
    },
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SettingsPanel {
    pub destinations: Option<DestinationPanel>,
    pub exceptions: Vec<PreviewExceptions>,
    pub alerts: Option<AlertsPanel>,
    pub storage: Option<storage::StoragePanel>,
    pub account: Option<AccountPanel>,
    pub view: SettingsView,
    pub title: String,
    pub heading: String,
    pub shown: Option<layout::Section>,
    pub menu: Vec<SettingsItem>,
    pub text_setting: TextSetting,
    pub example: Vec<ExampleLine>,
    pub problem: Option<String>,
}

impl Chat {
    pub fn check_password(&self, current: &str, next: &str, again: &str) -> Option<PasswordCheck> {
        self.query(json!({
            "kind": "checkPassword",
            "lengths": {
                "current": current.chars().count(),
                "next": next.chars().count(),
                "again": again.chars().count(),
            },
            "same": next == again,
        }))
    }

    pub fn ping(&mut self, action: PingAction<'_>) {
        self.apply(json!({"op":"pings", "action": action}));
    }

    pub fn ping_draft(&self) -> String {
        self.query(json!({"kind":"pingDraft"}))
    }

    pub fn is_word_list(&self, text: &str) -> bool {
        self.query(json!({"kind":"isWordList", "text":text}))
    }

    pub fn settings_panel(
        &self,
        chosen: Option<layout::Section>,
        split: bool,
        size: usize,
        device: DeviceState,
        now: i64,
        look: &Value,
    ) -> Option<SettingsPanel> {
        self.query(
            json!({"kind":"settings", "chosen":chosen, "split":split, "size":size,
            "device":device, "now":now, "look":look}),
        )
    }

    /// Fonts come with the app, so a font on trial is ready at once.
    pub fn chat_font(&self, saved: &str, trial: Option<&str>, now: i64) -> Option<ChatFontPanel> {
        let trial = trial.map(|id| json!({"id":id, "status":"ready"}));
        self.query(json!({"kind":"chatFont", "saved":saved, "trial":trial, "now":now}))
    }
}

#[derive(Deserialize)]
pub struct Control {
    pub key: String,
    pub title: String,
    pub section: layout::Section,
    pub hint: String,
    pub choices: Vec<OptionButton>,
    pub selected: String,
}

#[derive(Deserialize)]
pub struct OptionButton {
    pub id: String,
    pub label: String,
    pub change: Value,
}

#[derive(Deserialize, Clone, Copy)]
#[serde(rename_all = "lowercase")]
pub enum MuteTarget {
    Buffer(u64),
    Network(u64),
}

#[derive(Deserialize)]
pub struct ChannelPanel {
    pub title: String,
    pub error: Option<String>,
    pub waiting: String,
    pub topic: ChannelTopic,
    pub modes: Option<Modes>,
}

#[derive(Deserialize)]
pub struct ModeStatus {
    pub sending: bool,
    pub failure: Option<String>,
}

#[derive(Deserialize)]
pub struct ChannelTopic {
    pub text: String,
    pub current: String,
    pub sync: bool,
    pub locked: bool,
    pub hint: String,
    pub placeholder: String,
    pub action: String,
    pub request: Option<Value>,
    #[serde(flatten)]
    pub status: ModeStatus,
}

#[derive(Deserialize)]
pub struct Modes {
    pub title: String,
    pub hint: Option<String>,
    pub note: Option<String>,
    pub toggles: Vec<ModeToggle>,
    pub fields: Vec<ModeField>,
    pub lists: Vec<ModeList>,
}

#[derive(Deserialize)]
pub struct ModeToggle {
    pub kind: String,
    pub label: String,
    pub hint: String,
    pub request: Option<Value>,
    pub on: bool,
    #[serde(flatten)]
    pub status: ModeStatus,
}

#[derive(Deserialize)]
pub struct ModeField {
    pub kind: String,
    pub label: String,
    pub current: String,
    pub sync: bool,
    pub placeholder: String,
    pub hint: String,
    pub allowed: bool,
    pub dirty: bool,
    pub error: Option<String>,
    pub set: Option<Value>,
    pub remove: Option<Value>,
    #[serde(flatten)]
    pub status: ModeStatus,
}

#[derive(Deserialize)]
pub struct ModeList {
    pub name: String,
    pub title: String,
    pub count: String,
    pub hint: String,
    pub empty: Option<String>,
    pub entries: Vec<ModeEntry>,
}

#[derive(Deserialize)]
pub struct ModeEntry {
    pub slot: String,
    pub label: String,
    pub mask: String,
    pub credit: String,
    pub remove: Option<Value>,
    #[serde(flatten)]
    pub status: ModeStatus,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ConversationForm {
    pub server: u64,
    pub title: String,
    pub label: String,
    pub placeholder: String,
    pub key_label: Option<String>,
    pub action: String,
    pub error: Option<String>,
    pub command: Option<String>,
}

#[derive(Deserialize)]
pub struct NickAction {
    pub command: NickCommand,
    pub label: String,
    pub value: String,
}

#[derive(Deserialize, Default)]
pub struct QuietPanel {
    pub hint: String,
    pub choices: Vec<QuietChoice>,
}

#[derive(Deserialize)]
pub struct QuietChoice {
    pub minutes: i64,
    pub label: String,
}

#[derive(Deserialize)]
pub struct RoomMenu {
    pub up: Option<Value>,
    pub down: Option<Value>,
    pub pinned: bool,
    pub groups: Vec<Vec<CommandItem<RoomCommand>>>,
    pub mute: RoomMute,
    pub preview: RoomPreview,
}

#[derive(Deserialize)]
pub struct DeletionPrompt {
    pub title: String,
    pub warning: String,
    pub cancel: String,
    pub confirm: DeletionConfirm,
    pub ready: bool,
}

#[derive(Deserialize)]
pub struct OrderReset {
    pub title: String,
    pub warning: String,
    pub cancel: String,
    pub confirm: DeletionConfirm,
}

#[derive(Deserialize)]
pub struct DirectChats {
    pub title: String,
    pub hint: String,
    pub list: String,
    pub empty: String,
    pub find: String,
    pub networks: Option<ChatNetworks>,
    pub none: String,
    pub hidden: String,
    pub rows: Vec<DirectChat>,
    pub all: ChatSelection,
    pub clear: ChatSelection,
    pub action: String,
    pub disabled: bool,
    pub result: String,
    pub prompt: Option<ClosePrompt>,
}

#[derive(Default, serde::Serialize)]
pub struct ChatView {
    pub network: Option<u64>,
    pub text: String,
    pub accepted: Vec<u64>,
}

#[derive(Deserialize)]
pub struct ChatNetworks {
    pub label: String,
    pub choices: Vec<ChatNetwork>,
}

#[derive(Deserialize)]
pub struct ChatNetwork {
    pub id: Option<u64>,
    pub label: String,
    pub checked: bool,
}

#[derive(Deserialize)]
pub struct DirectChat {
    pub id: u64,
    pub name: String,
    pub network: String,
    pub activity: String,
    pub detail: String,
    pub checked: bool,
    pub disabled: bool,
}

#[derive(Deserialize)]
pub struct ChatSelection {
    pub label: String,
    pub rooms: Vec<u64>,
    pub disabled: bool,
}

#[derive(Deserialize)]
pub struct ClosePrompt {
    pub title: String,
    pub counts: String,
    pub warning: String,
    pub drafts: Option<DraftConsent>,
    pub disabled: bool,
    pub cancel: String,
    pub confirm: String,
}

#[derive(Deserialize)]
pub struct DraftConsent {
    pub label: String,
    pub rooms: Vec<u64>,
    pub checked: bool,
}

#[derive(Deserialize)]
pub struct DeletionConfirm {
    pub label: String,
    pub pending: String,
}

#[derive(Deserialize)]
pub struct RoomPreview {
    pub choice: Option<String>,
    pub notice: String,
}

#[derive(Default, Deserialize)]
#[serde(tag = "state", rename_all = "lowercase")]
pub enum GifState {
    Playing {
        label: String,
    },
    Still {
        label: String,
    },
    #[default]
    Paused,
}

pub struct GifInput {
    pub id: u64,
    pub link: String,
    pub reduced_motion: bool,
    pub in_view: bool,
    pub shown: bool,
    pub hovered: bool,
}

#[derive(Deserialize)]
pub struct RoomMute {
    pub label: String,
    pub target: MuteTarget,
    pub muted: bool,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PreviewOptions {
    pub groups: Vec<Vec<CommandItem<PreviewCommand>>>,
    pub undo: String,
    pub site_notice: String,
    pub room_notice: String,
    pub choice: Option<String>,
    pub before: Option<String>,
}

/// The labels, commands and details web/src/core/presentation/viewer.ts gives a picture card.
#[derive(Clone, Debug, Deserialize)]
pub struct ImageViewer {
    pub label: String,
    pub file: String,
    pub width: u32,
    pub height: u32,
    pub tools: Vec<CommandItem<ViewerCommand>>,
    pub zoomed: CommandItem<ViewerCommand>,
    pub close: CommandItem<ViewerCommand>,
    pub menu: Vec<Vec<CommandItem<ViewerCommand>>>,
    pub details: Vec<String>,
    pub notices: ViewerNotices,
}

#[derive(Clone, Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ViewerNotices {
    pub image: String,
    pub link: String,
    pub image_failed: String,
    pub link_failed: String,
    pub save_failed: String,
}

impl Chat {
    pub fn channel_panel(&self, room: u64, drafts: Value) -> Option<ChannelPanel> {
        self.query(json!({"kind":"channelPanel","id":room,"drafts":drafts}))
    }
    pub fn watch_channel(&mut self, room: Option<u64>) {
        self.apply(json!({"op":"channel","room":room}));
    }
    pub fn change_mode(&mut self, room: u64, slot: &str, action: &Value) {
        self.apply(json!({"op":"changeMode","room":room,"slot":slot,"action":action}));
    }
    pub fn refresh_modes(&mut self) {
        self.apply(json!({"op":"refreshModes"}));
    }
    pub fn conversation(
        &self,
        id: u64,
        private_chat: bool,
        name: &str,
        key: &str,
        saving: bool,
    ) -> Option<ConversationForm> {
        self.query(json!({"kind":"conversation","id":id,"privateChat":private_chat,"name":name,"key":key,"saving":saving}))
    }
    pub fn nick_actions(&self, nick: &str) -> Vec<NickAction> {
        self.query(json!({"kind":"nickActions","nick":nick}))
    }
    pub fn conversation_drag(&self, id: u64, collapsed: &Collapsed) -> Option<ConversationDrag> {
        self.query(json!({"kind":"conversationDrag","id":id,"collapsed":collapsed}))
    }
    pub fn conversation_drop(
        &self,
        id: u64,
        collapsed: &Collapsed,
        list: &str,
        index: usize,
    ) -> Option<ConversationDrop> {
        self.query(json!({"kind":"conversationDrop","id":id,"collapsed":collapsed,"list":list,"index":index}))
    }
    pub fn room_menu(&self, room: u64, collapsed: &Collapsed) -> Option<RoomMenu> {
        self.query(json!({"kind":"roomMenu","id":room,"collapsed":collapsed}))
    }
    pub fn deletion(&self, room: u64, messages: Option<u64>) -> Option<DeletionPrompt> {
        self.query(json!({"kind":"deletion","id":room,"messages":messages}))
    }
    pub fn preview_site(&self, site: &str, hide: bool) -> Call {
        Call::Preferences(self.query(json!({"kind":"site","site":site,"hide":hide})))
    }
    pub fn gif(&self, input: &GifInput, toggle: bool) -> GifState {
        self.query(json!({
            "kind":"gif", "id":input.id, "link":input.link, "toggle":toggle,
            "reducedMotion":input.reduced_motion, "inView":input.in_view,
            "shown":input.shown, "hovered":input.hovered,
        }))
    }
    pub fn preview_options(&self, room: u64, site: &str) -> Option<PreviewOptions> {
        self.query(json!({"kind":"previewOptions","id":room,"site":site}))
    }
}

#[derive(Default, Deserialize)]
pub struct Search {
    #[serde(rename = "where")]
    pub place: String,
    pub asked: String,
    pub inside: Option<u64>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SearchPanel {
    #[serde(rename = "where")]
    pub place: String,
    pub tabs: Vec<SearchTab>,
    pub placeholder: String,
    pub chips: Vec<String>,
    pub unread: std::collections::HashSet<u64>,
    pub unread_label: String,
    pub mark_mentions: Option<MarkMentions>,
    pub show_place: bool,
    pub body: SearchBody,
}

#[derive(Deserialize)]
pub struct MarkMentions {
    pub label: String,
    pub disabled: bool,
}

#[derive(Deserialize)]
pub struct SearchTab {
    pub place: String,
    pub icon: SearchIcon,
    pub label: String,
    pub count: u64,
}

#[derive(Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum SearchIcon {
    Hash,
    Search,
    Globe,
    At,
}

#[derive(Clone, Deserialize)]
#[serde(tag = "kind", rename_all = "lowercase")]
pub enum SearchAction {
    Retry { label: String },
    Expand { label: String },
    Continue { label: String },
}

#[derive(Deserialize)]
#[serde(tag = "kind", rename_all = "lowercase")]
pub enum SearchBody {
    Tips {
        text: String,
    },
    Message {
        text: String,
        action: Option<SearchAction>,
    },
    Hits {
        button: Option<String>,
    },
}

impl Chat {
    pub fn search_panel(
        &self,
        text: &str,
        place: &str,
        data: &Value,
        failed: bool,
        loading_more: bool,
    ) -> Option<SearchPanel> {
        let hits: Vec<_> = data["hits"]
            .as_array()
            .into_iter()
            .flatten()
            .filter(|hit| hit["highlight"] == true)
            .map(|hit| json!({"id":hit["id"],"buffer":hit["buffer"],"highlight":true}))
            .collect();
        self.query(json!({
            "kind": "searchPanel", "text": text, "place": place,
            "status": {
                "hits": hits, "count": data["hits"].as_array().map(Vec::len),
                "query": data["query"], "empty": data["empty"] == true,
                "more": data["next"].is_number(), "loadingMore": loading_more, "failed": failed,
            },
        }))
    }
    pub fn append_search_filter(&self, text: &str, example: &str) -> Option<String> {
        self.query(json!({"kind":"appendSearchFilter","text":text,"example":example}))
    }
    pub fn search_plan(&self, text: &str, place: &str, step: i8) -> Search {
        self.query(json!({"kind":"search","text":text,"place":place,"move":step}))
    }
}

#[derive(Deserialize, Clone, Debug, Hash)]
pub struct Badge {
    pub label: String,
    pub title: String,
    pub mention: bool,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub(super) struct SidebarBadges {
    pinned_badge: Option<Badge>,
    direct_badge: Option<Badge>,
    networks_badge: Option<Badge>,
    pub mentions: u64,
    sections: std::collections::HashMap<u64, NetworkBadges>,
}

#[derive(Deserialize)]
pub struct ArrangeLabels {
    pub empty: String,
}

#[derive(Deserialize)]
pub struct DropTarget {
    pub list: String,
    pub rooms: Vec<u64>,
    pub next: Option<u64>,
}

#[derive(Deserialize)]
pub struct ConversationDrag {
    pub targets: Vec<DropTarget>,
    pub lifted: String,
    pub back: String,
}

#[derive(Deserialize, PartialEq)]
#[serde(untagged)]
pub enum ConversationDrop {
    Refused {
        refusal: String,
    },
    Move {
        #[serde(rename = "move")]
        change: Value,
        over: String,
        dropped: String,
    },
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct NetworkBadges {
    server_badge: Option<Badge>,
}

#[derive(Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct UnreadGroups {
    pub pinned: bool,
    pub direct: bool,
    pub following: bool,
}

#[derive(Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct Sidebar {
    pub unread_groups: UnreadGroups,
    pub unread: Vec<u64>,
    pub pinned: Vec<usize>,
    pub direct: Vec<usize>,
    pub direct_menu: Vec<Vec<CommandItem<NetworkCommand>>>,
    pub arrange: Option<ArrangeLabels>,
    pub pinned_badge: Option<Badge>,
    pub direct_badge: Option<Badge>,
    pub networks_badge: Option<Badge>,
    pub following: Vec<NetworkSection>,
    pub quiet: Vec<NetworkSection>,
    pub mentions: u64,
    pub caption: String,
    pub place: String,
    pub topic: Option<Topic>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct NetworkSection {
    pub trust: Option<String>,
    pub id: u64,
    pub server: Option<u64>,
    pub server_badge: Option<Badge>,
    pub detail: Option<String>,
    pub dot: NetworkDot,
    pub tooltip: Option<String>,
    pub up: Option<u64>,
    pub down: Option<u64>,
    pub unread: Vec<u64>,
    pub holds_active: bool,
    pub rooms: Vec<usize>,
    pub folded_rooms: Vec<usize>,
}

impl Sidebar {
    pub fn has_unread(&self) -> bool {
        self.unread_groups.pinned || self.unread_groups.direct || self.unread_groups.following
    }

    pub(super) fn update_badges(&mut self, mut badges: SidebarBadges) {
        self.mentions = badges.mentions;
        self.pinned_badge = badges.pinned_badge;
        self.direct_badge = badges.direct_badge;
        self.networks_badge = badges.networks_badge;
        for section in self.following.iter_mut().chain(&mut self.quiet) {
            if let Some(change) = badges.sections.remove(&section.id) {
                section.server_badge = change.server_badge;
            }
        }
    }

    pub fn section(&self, id: u64) -> Option<&NetworkSection> {
        self.following
            .iter()
            .chain(&self.quiet)
            .find(|entry| entry.id == id)
    }
}

#[derive(Clone, Debug, Deserialize)]
pub struct CommandItem<C> {
    pub command: C,
    pub label: String,
    pub destructive: bool,
    pub checked: Option<bool>,
}

impl Chat {
    pub fn anchor_row(&self, id: u64) -> Option<u64> {
        self.query(json!({"kind":"anchor", "id":id}))
    }
    pub fn network_menu(&self, id: u64, folded: bool) -> Vec<Vec<CommandItem<NetworkCommand>>> {
        self.query(json!({"kind":"networkMenu", "id":id, "folded":folded}))
    }
    pub fn order_reset(&self, channels_of: Option<u64>) -> Option<OrderReset> {
        self.query(json!({"kind":"orderReset","channelsOf":channels_of}))
    }
    pub fn direct_chats(&self, drafts: &[u64], view: &ChatView) -> Option<DirectChats> {
        self.query(json!({"kind":"directChats","drafts":drafts,"view":view}))
    }
    pub fn network_order(&self, id: u64, over: u64) -> Option<Vec<u64>> {
        self.query(json!({"kind":"order", "id":id, "over":over}))
    }
}

#[derive(serde::Serialize, Deserialize)]
pub struct NetworkCommandRow {
    pub key: usize,
    pub value: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub id: Option<String>,
}

#[derive(serde::Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct NetworkDraft {
    pub pins: Vec<String>,
    pub pin_base: Vec<String>,
    pub pin_text: String,
    pub original_address: String,
    pub untrusted: String,
    pub trust_certificate: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub connect_revision: Option<String>,
    pub connect_enabled: bool,
    pub save_operator: bool,
    pub confirm_destination: bool,
    pub commands: Vec<NetworkCommandRow>,
    pub connect_secrets: std::collections::HashMap<String, Option<String>>,
    pub name: String,
    pub address: String,
    pub tls: bool,
    pub nick: String,
    pub account: String,
    pub website: String,
    pub account_password: Option<String>,
    pub server_password: Option<String>,
    pub invites: Vec<NetworkCommandRow>,
    pub invite_base: Vec<String>,
    pub invite_revision: String,
    pub secrets: std::collections::HashMap<String, Option<String>>,
    pub legacy: bool,
}

#[derive(Deserialize)]
pub struct NetworkEditor {
    pub title: String,
    pub loading: String,
    pub retry: String,
    pub form: Option<NetworkForm>,
}

#[derive(Deserialize)]
pub struct NetworkForm {
    pub clears: std::collections::HashMap<String, String>,
    #[serde(rename = "pasteError")]
    pub paste_error: String,
    pub hint: String,
    pub action: String,
    pub fields: Vec<NetworkField>,
    pub invalid: Option<MissingField>,
}

#[derive(Deserialize)]
pub struct MissingField {
    pub field: String,
    pub reason: String,
}

#[derive(Deserialize)]
pub struct RowMove {
    pub label: String,
    pub order: Option<Vec<usize>>,
}

#[derive(Deserialize)]
pub struct CommandRow {
    pub options: Option<String>,
    pub up: Option<RowMove>,
    pub down: Option<RowMove>,
    pub key: usize,
    pub label: String,
    pub remove: String,
    pub masked: bool,
    pub placeholder: String,
}

#[derive(Deserialize)]
#[serde(tag = "kind", rename_all = "lowercase")]
pub enum NetworkField {
    Pin {
        key: String,
        title: String,
        label: String,
        remove: String,
    },
    Text {
        key: String,
        label: String,
        hint: Option<String>,
        placeholder: Option<String>,
        required: bool,
    },
    Secret {
        key: String,
        label: String,
        hint: Option<String>,
        placeholder: String,
        disabled: bool,
        toggle: Option<String>,
        consent: Option<String>,
    },
    Check {
        #[serde(default)]
        attached: bool,
        key: String,
        label: String,
        hint: Option<String>,
    },
    #[serde(rename = "invites", alias = "commands")]
    Rows {
        key: String,
        label: String,
        hint: String,
        add: String,
        rows: Vec<CommandRow>,
    },
}

impl Chat {
    pub fn initial_network(&self, settings: &Value) -> Option<NetworkDraft> {
        self.query(json!({"kind":"initialNetwork", "settings":settings}))
    }

    pub fn network_editor(
        &self,
        name: &str,
        settings: &Value,
        mut draft: NetworkDraft,
        saving: bool,
    ) -> Option<NetworkEditor> {
        for value in [&mut draft.account_password, &mut draft.server_password]
            .into_iter()
            .flatten()
        {
            if !value.is_empty() {
                *value = "*".into();
            }
        }
        for value in draft.connect_secrets.values_mut().flatten() {
            if value.contains(['\n', '\r', '\0']) {
                *value = "\n".into();
            } else {
                let trailing = value.starts_with(':') || value.contains(' ');
                *value = "*".repeat(value.len().min(511));
                if trailing {
                    value.replace_range(..1, ":")
                }
            }
        }
        for value in draft.secrets.values_mut().flatten() {
            *value = if value.trim().is_empty() { "" } else { "*" }.into();
        }
        self.query(json!({"kind":"networkEditor", "name":name,"settings":settings,"draft":draft,"saving":saving}))
    }
}

#[derive(Clone, Deserialize, serde::Serialize)]
#[serde(rename_all = "camelCase")]
pub struct SetupDraft {
    pub preset: Value,
    pub fields: std::collections::HashMap<String, String>,
    pub tls: bool,
    pub join_announce: bool,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SetupPanel {
    pub title: String,
    pub back: String,
    pub summary: String,
    pub action: String,
    pub hint: String,
    pub main: Vec<SetupControl>,
    pub more: Vec<SetupControl>,
    pub keep_open: bool,
    pub invalid: Option<MissingField>,
}

#[derive(Deserialize)]
pub struct SetupInput {
    pub key: String,
    pub label: String,
    pub secret: bool,
    pub required: bool,
    pub fallback: String,
    pub placeholder: String,
    pub hint: Option<String>,
    pub link: Option<String>,
    pub parts: Option<String>,
}

impl SetupInput {
    pub fn link_host(&self) -> Option<String> {
        let address = self.link.as_ref()?;
        Some(
            reqwest::Url::parse(address)
                .ok()
                .and_then(|url| {
                    let host = url.host_str()?;
                    Some(match url.port() {
                        Some(port) => format!("{host}:{port}"),
                        None => host.to_owned(),
                    })
                })
                .unwrap_or_else(|| address.clone()),
        )
    }
}

#[derive(Deserialize)]
pub struct SetupSegment {
    pub text: String,
    pub marked: bool,
    pub empty: bool,
}

#[derive(Deserialize)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SetupControl {
    Input(SetupInput),
    Check {
        key: SetupSwitch,
        label: String,
    },
    Invite {
        key: String,
        label: String,
        hint: Option<String>,
        preview: Vec<SetupSegment>,
        inputs: Vec<SetupInput>,
        whole: String,
    },
}

#[derive(Clone, Copy, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum SetupSwitch {
    Tls,
    JoinAnnounce,
}

impl SetupSwitch {
    pub fn name(self) -> &'static str {
        match self {
            Self::Tls => "tls",
            Self::JoinAnnounce => "joinAnnounce",
        }
    }
    pub fn checked(self, draft: &SetupDraft) -> bool {
        match self {
            Self::Tls => draft.tls,
            Self::JoinAnnounce => draft.join_announce,
        }
    }
    pub fn toggle(self, draft: &mut SetupDraft) {
        let value = match self {
            Self::Tls => &mut draft.tls,
            Self::JoinAnnounce => &mut draft.join_announce,
        };
        *value = !*value;
    }
}

#[derive(Deserialize)]
pub struct SetupCommand {
    pub key: String,
    pub value: String,
}

impl Chat {
    pub fn initial_setup(&self, preset: &Value) -> Option<SetupDraft> {
        self.query(json!({"kind":"initialSetup", "preset":preset}))
    }
    pub fn setup_panel(&self, draft: &SetupDraft, saving: bool) -> Option<SetupPanel> {
        self.query(json!({"kind":"setup","draft":draft,"saving":saving}))
    }
    pub fn setup_command(&self, draft: &SetupDraft, key: &str) -> Option<SetupCommand> {
        self.query(json!({"kind":"whole","draft":draft,"key":key}))
    }
}

#[derive(Deserialize, Debug)]
pub struct GatePanel {
    pub title: String,
    pub hint: Option<String>,
    pub fields: Vec<GateInput>,
    pub remember: Option<String>,
    pub action: Option<String>,
    pub oidc: Option<ProviderAction>,
    pub disabled: bool,
}

#[derive(Deserialize, Debug)]
#[serde(rename_all = "camelCase")]
pub struct ProviderAction {
    pub action: String,
    pub unavailable: Option<String>,
    pub browser_waiting: String,
    pub cancel: String,
    pub failed: String,
}

#[derive(Deserialize, Debug)]
pub struct GateInput {
    pub name: GateField,
    pub label: String,
    pub hint: Option<String>,
}

#[derive(Deserialize, Debug, Clone, Copy, PartialEq)]
#[serde(rename_all = "lowercase")]
pub enum GateField {
    Username,
    Password,
    Again,
}

impl GateField {
    pub fn key(self) -> &'static str {
        match self {
            Self::Username => "username",
            Self::Password => "password",
            Self::Again => "again",
        }
    }
}

#[derive(Deserialize, Debug)]
pub struct GateProblem {
    pub field: GateField,
    pub reason: String,
}

impl Default for GateProblem {
    fn default() -> Self {
        Self {
            field: GateField::Username,
            reason: layout::ACTION_FAILED.into(),
        }
    }
}

#[derive(Deserialize)]
pub struct Unavailable {
    pub message: String,
    pub retry: String,
}

#[derive(Deserialize, Clone, Copy, Debug, PartialEq)]
#[serde(rename_all = "lowercase")]
pub enum OutdatedSide {
    Client,
    Server,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct OutdatedPanel {
    pub side: OutdatedSide,
    pub message: String,
    pub versions: Vec<BuildVersion>,
    pub retry: String,
    pub checking: bool,
    pub sign_out: Option<String>,
    pub problem: Option<String>,
}

#[derive(Deserialize, Debug, PartialEq)]
pub struct BuildVersion {
    pub label: String,
    pub version: String,
}

impl Chat {
    pub fn recheck(&mut self) {
        self.apply(json!({"op":"recheck"}));
    }

    pub fn gate_panel(&self, checking: bool) -> Option<GatePanel> {
        self.query(json!({"kind":"gate","checking":checking}))
    }

    pub fn unavailable(&self) -> Option<Unavailable> {
        self.query(json!({"kind":"unavailable"}))
    }

    pub fn secure(&self) -> bool {
        self.query(json!({"kind":"secure"}))
    }

    pub(crate) fn check_gate(
        &self,
        username: &str,
        password: &str,
        again: &str,
    ) -> Result<(), GateProblem> {
        #[derive(Deserialize)]
        #[serde(rename_all = "lowercase")]
        enum Check {
            Valid,
            Invalid(GateProblem),
        }
        let checked: Option<Check> = self.query(json!({
            "kind":"gateProblem",
            "lengths": { "username":username.chars().count(), "password":password.chars().count(), "again":again.chars().count() },
            "same": password == again,
        }));
        match checked {
            Some(Check::Valid) => Ok(()),
            Some(Check::Invalid(error)) => Err(error),
            None => Err(GateProblem::default()),
        }
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DestinationPanel {
    pub set_default: String,
    pub selected: String,
    pub forms: Vec<DestinationForm>,
    pub service_label: String,
    pub new_title: String,
    pub title: String,
    pub add: Option<String>,
    pub hint: String,
    pub edit: String,
    pub remove: String,
    pub confirm: String,
    pub cancel: String,
    pub save: String,
    pub rows: Vec<DestinationRow>,
}
#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DestinationForm {
    pub reset_hint: Option<String>,
    pub note: Option<String>,
    pub edit_title: String,
    pub id: String,
    pub label: String,
    pub initial: Value,
    pub placeholder: String,
    pub clear: String,
    pub fields: Vec<DestinationField>,
}
#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DestinationField {
    #[serde(default)]
    pub choices: std::collections::BTreeMap<String, String>,
    #[serde(default)]
    pub secret: bool,
    #[serde(default)]
    pub clear: bool,
    pub edit_hint: Option<String>,
    pub hint: Option<String>,
    pub id: String,
    pub label: String,
}
#[derive(Deserialize)]
pub struct DestinationRow {
    pub name: String,
    pub selected: bool,
    pub target: Option<Value>,
    pub editable: bool,
    #[serde(default)]
    pub draft: Value,
    pub status: String,
}

#[derive(Deserialize)]
pub struct EmojiEdit {
    pub text: String,
    pub before: String,
    pub recent: Option<Vec<String>>,
}

#[derive(serde::Serialize)]
#[serde(tag = "kind", rename_all = "lowercase")]
pub enum EmojiAction<'a> {
    Input,
    Paste,
    Undo,
    Send,
    Pick { base: &'a str },
    Insert { base: &'a str, start: usize },
}

#[derive(Deserialize)]
pub struct EmojiPicker {
    pub categories: Vec<EmojiCategory>,
    pub tones: Vec<EmojiTone>,
    pub items: Vec<EmojiChoice>,
    pub heading: String,
    pub empty: String,
}
#[derive(Deserialize)]
pub struct EmojiCategory {
    pub id: usize,
    pub label: String,
    pub icon: String,
    pub selected: bool,
}
#[derive(Deserialize)]
pub struct EmojiTone {
    pub id: usize,
    pub label: String,
    pub glyph: String,
    pub selected: bool,
}
#[derive(Deserialize)]
pub struct EmojiChoice {
    pub base: String,
    pub glyph: String,
    pub title: String,
}

pub(super) struct CachedEmoji {
    query: String,
    category: usize,
    recent: Vec<String>,
    tone: u64,
    picker: std::rc::Rc<EmojiPicker>,
}

impl Chat {
    pub fn emoji_picker(
        &self,
        query: &str,
        category: usize,
        recent: &[String],
    ) -> Option<std::rc::Rc<EmojiPicker>> {
        let tone = self.preferences["emojiTone"].as_u64().unwrap_or_default();
        let mut cache = self.emoji_cache.borrow_mut();
        if let Some(last) = cache.as_ref()
            && last.query == query
            && last.category == category
            && last.recent == recent
            && last.tone == tone
        {
            return Some(last.picker.clone());
        }
        let picker = std::rc::Rc::new(self.query::<Option<EmojiPicker>>(
            json!({"kind":"emojiPicker","query":query,"category":category,"recent":recent}),
        )?);
        *cache = Some(CachedEmoji {
            query: query.into(),
            category,
            recent: recent.to_vec(),
            tone,
            picker: picker.clone(),
        });
        Some(picker)
    }

    pub fn emoji_edit(
        &self,
        text: &str,
        pos: usize,
        action: EmojiAction<'_>,
        recent: &[String],
    ) -> Option<EmojiEdit> {
        if matches!(
            action,
            EmojiAction::Input | EmojiAction::Undo | EmojiAction::Send
        ) && text.is_ascii()
            && !text.contains([':', ';', '<'])
        {
            return None;
        }
        self.query(json!({"kind":"emojiEdit","text":text,"caret":text.get(..pos)?.encode_utf16().count(),"action":action,"recent":recent}))
    }
}
