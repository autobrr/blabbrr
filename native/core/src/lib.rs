pub mod layout {
    include!(concat!(env!("OUT_DIR"), "/layout.rs"));
    pub const THEMES: &str = include_str!(concat!(env!("OUT_DIR"), "/themes.json"));
}
include!(concat!(env!("OUT_DIR"), "/calls.rs"));
include!(concat!(env!("OUT_DIR"), "/questions.rs"));
mod dates;
mod images;
pub use dates::{clock_time, full_time};
mod presentation;
pub use presentation::{
    AccountPanel, AlertsPanel, Appearance, AttachControl, Badge, BuildVersion, ChannelPanel,
    ChatNetworks, ChatSelection, ChatView, Choice, ClosePrompt, Collapsed, CommandItem,
    ComposerBody, ComposerPanel, Control, ConversationDrag, ConversationDrop, ConversationForm,
    DeletionPrompt, Destination, DestinationPanel, DeviceState, DirectChat, DirectChats,
    DirectControl, DirectDraft, DirectPanel, DropTarget, Edit, EmojiAction, EmojiEdit, EmojiPicker,
    GateField, GatePanel, GateProblem, GifInput, GifState, ImageViewer, MemberContent, MemberRow,
    MentionAction, MentionCursor, MentionOption, MentionPanel, MentionPoint, ModeField, ModeList,
    ModeStatus, ModeToggle, ModerationDraft, ModerationPrompt, MuteTarget, NetworkCommand,
    NetworkCommandRow, NetworkDraft, NetworkEditor, NetworkField, NetworkForm, NetworkSection,
    NickAction, NickCommand, OutdatedPanel, OutdatedSide, Palette, PaletteGlyph, Pane,
    PasswordCheck, PasswordField, People, PingAction, PingHit, Placed, PreviewCommand,
    PreviewExceptions, PreviewTarget, ReplyBar, RoomCommand, RoomMute, SearchAction, SearchBody,
    SearchIcon, SearchPanel, SettingsPanel, SettingsView, SetupCommand, SetupControl, SetupDraft,
    SetupInput, SetupPanel, SetupSegment, Sidebar, SojuBody, SojuCheck, SojuControl, SojuDraft,
    SojuField, SojuItem, SojuLogin, SojuPanel, SojuPicker, SojuProgress, SojuRow, SojuSection,
    SojuWays, TextSetting, ThemeMode, TrackerPicker, Trackers, TransferControls, Unavailable,
    ViewerCommand, ViewerNotices,
};
pub mod storage;
mod transport;
mod version;
pub use version::{Build, VERSION};

use rquickjs::{CatchResultExt, Context, Function, Object, Runtime, convert::List};
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use std::sync::{Arc, Mutex};
use transport::Connection;
pub use transport::{Login, SessionStore, same_server, site_of, upload_approval};
use uuid::Uuid;

#[derive(Deserialize, Debug, Clone, Default)]
#[serde(rename_all = "camelCase")]
pub struct Message {
    pub id: u64,
    pub buffer: u64,
    pub ts: i64,
    pub nick: String,
    pub text: String,
    pub kind: String,
    pub client_tag: Option<String>,
    #[serde(default)]
    pub highlight: bool,
    #[serde(default, rename = "self")]
    pub mine: bool,
    pub via: Option<String>,
    pub role: Option<String>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct MessageActions {
    pub reply_label: String,
    pub bookmark: String,
    pub save: bool,
    pub unread: Option<String>,
    pub link: String,
    pub context: Option<ReplyContext>,
}

#[derive(Deserialize)]
pub struct ReplyContext {
    #[serde(default)]
    pub unavailable: bool,
    pub to: u64,
    pub nick: String,
    pub snippet: String,
    pub hint: String,
    pub certainty: String,
}

#[derive(Clone, Deserialize, PartialEq)]
pub struct RelayAction {
    pub nick: String,
    pub enable: bool,
    pub label: String,
}

#[derive(Deserialize, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct Channel {
    pub history_version: u64,
    pub id: u64,
    pub network: u64,
    pub name: String,
    pub kind: String,
    pub newest: u64,
    pub read_up_to: u64,
    pub unread: u64,
    pub mentions: u64,
    pub pinned: bool,
    pub muted: bool,
    pub closed: bool,
    pub previews: String,
    pub previews_shown: bool,
    pub behind: bool,
    pub badge: Option<Badge>,
    pub waiting: bool,
}
#[derive(Deserialize, Debug)]
pub struct Topic {
    pub title: String,
    pub line: String,
    pub credit: String,
    pub tooltip: String,
    pub edit: Option<String>,
    pub motd: bool,
    pub pieces: Vec<Piece>,
    pub links: Vec<TextLink>,
}

#[derive(Deserialize, Debug, Default)]
#[serde(default)]
pub struct Network {
    pub id: u64,
    pub name: String,
    pub nick: String,
    pub phase: String,
    pub detail: String,
    pub muted: bool,
    pub revision: u64,
    pub icon: String,
    pub initial: String,
    pub controls: NetworkControls,
}
#[derive(Deserialize, Debug, Clone, Copy, PartialEq, Eq, Default)]
#[serde(rename_all = "lowercase")]
pub enum NetworkDot {
    #[default]
    None,
    Problem,
    Busy,
    Off,
}
#[derive(Deserialize, Debug, Default)]
pub struct NetworkControls {
    pub stopped: bool,
    pub dot: NetworkDot,
    pub tooltip: Option<String>,
    pub status: String,
    pub actions: Vec<CommandItem<NetworkCommand>>,
    pub removal: RemovalPrompt,
}
#[derive(Deserialize, Debug, Default)]
pub struct RemovalPrompt {
    pub title: String,
    pub warning: String,
    pub cancel: String,
    pub disconnect: Option<RemovalButton>,
    pub remove: RemovalButton,
}
#[derive(Deserialize, Debug, Default)]
pub struct RemovalButton {
    pub label: String,
    pub pending: String,
}
#[derive(Debug, Clone, PartialEq, Eq, Hash)]
pub enum Picture {
    Icon(u64, String),
    Preview(String),
}

#[derive(Deserialize, Debug, Clone, Copy, PartialEq, Default)]
#[serde(rename_all = "lowercase")]
pub enum Auth {
    #[default]
    #[serde(skip)]
    Server,
    Checking,
    Setup,
    Locked,
    Unreachable,
    Outdated,
    Open,
}

pub enum Input {
    Command(Value),
    Response { id: u64, status: i32, body: String },
    Frames { id: u64, inbox: Inbox },
}

/// Stream events that wait together until the window reads them.
#[derive(Clone, Default)]
pub struct Inbox(Arc<Mutex<Vec<(String, String)>>>);

impl Inbox {
    /// Returns whether the inbox was empty, so the window needs one wake for each time it reads.
    fn push(&self, kind: String, data: String) -> bool {
        let mut waiting = self.0.lock().unwrap_or_else(|e| e.into_inner());
        waiting.push((kind, data));
        waiting.len() == 1
    }

    fn take(&self) -> Vec<(String, String)> {
        std::mem::take(&mut self.0.lock().unwrap_or_else(|e| e.into_inner()))
    }
}

impl From<Value> for Input {
    fn from(value: Value) -> Self {
        Self::Command(value)
    }
}

pub enum Event {
    Input(Input),
    LoginFailed(String),
    Response(u64, Result<Value, String>),
    Notice(String),
}

#[derive(Deserialize, Default, PartialEq, Debug)]
#[serde(rename_all = "lowercase")]
pub enum Link {
    #[default]
    #[serde(alias = "idle")]
    Connecting,
    Live,
    Reconnecting,
}

#[derive(Deserialize, Debug, Clone, PartialEq)]
pub struct Pending {
    pub ts: i64,
    pub nick: String,
    pub text: String,
    pub tag: String,
    pub quote: QuoteMode,
    pub reply: Option<PendingReply>,
    #[serde(flatten)]
    pub delivery: Delivery,
}

#[derive(Deserialize, Debug, Clone, PartialEq)]
#[serde(tag = "status", rename_all = "lowercase")]
pub enum Delivery {
    Sending {
        note: String,
    },
    Waiting {
        note: String,
    },
    Sent,
    Failed {
        note: String,
        actions: Vec<PendingAction>,
    },
}

#[derive(Deserialize, Debug, Clone, PartialEq)]
pub struct PendingAction {
    pub command: PendingCommand,
    pub label: String,
}

#[derive(Deserialize, Debug, Clone, Copy, PartialEq)]
#[serde(rename_all = "lowercase")]
pub enum PendingCommand {
    Retry,
    Edit,
    Discard,
}

#[derive(Deserialize, serde::Serialize, Debug, Clone, PartialEq)]
pub struct PendingReply {
    pub to: u64,
    pub nick: String,
    pub snippet: String,
    #[serde(default, rename = "audienceUnknown")]
    pub audience_unknown: bool,
}

#[derive(Deserialize, Debug)]
#[serde(
    tag = "kind",
    rename_all = "lowercase",
    rename_all_fields = "camelCase"
)]
enum Effect {
    Image {
        id: u64,
        handle: String,
        size: u64,
        job: images::Job,
        output: String,
    },
    Inspect {
        id: u64,
        handle: String,
    },
    Http {
        id: u64,
        method: String,
        path: String,
        body: Option<Value>,
        file: Option<String>,
        size: Option<u64>,
        media_type: Option<String>,
        provider: Option<transport::ProviderUpload>,
        timeout_ms: u64,
        session: Option<transport::SessionChange>,
    },
    Attached(Attached),
    Released {
        paths: Vec<String>,
    },
    Stream {
        id: u64,
        path: String,
    },
    Hangup,
    Refused {
        error: String,
    },
    Result {
        id: u64,
        error: Option<String>,
        #[serde(default)]
        value: Value,
    },
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct AutobrrDialog {
    pub title: String,
    pub warning: String,
    pub cancel: String,
    pub action: Option<String>,
    pub busy: bool,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct OperatorPanel {
    pub title: String,
    pub name: String,
    pub name_label: String,
    pub password_label: String,
    pub action: String,
    pub cancel: String,
    pub busy: bool,
    pub error: Option<String>,
}

#[derive(Deserialize)]
pub struct ImageChoice {
    pub mode: String,
    pub label: String,
}

#[derive(Deserialize)]
pub struct UploadRoute {
    pub selected: Option<String>,
    pub address: Option<String>,
    pub name: String,
    pub detail: String,
}

#[derive(Deserialize)]
pub struct UploadDialog {
    pub original: Option<String>,
    pub routes: Vec<UploadRoute>,
    pub id: u64,
    pub title: String,
    pub warning: String,
    pub details: Vec<UploadDetail>,
    pub choices: Vec<ImageChoice>,
    pub cancel: String,
    pub action: String,
}

#[derive(Deserialize)]
pub struct UploadDetail {
    pub label: String,
    pub value: String,
}

#[derive(Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct View {
    pub auth: Auth,
    pub appearance: WornAppearance,
    pub outdated: Option<OutdatedPanel>,
    /// Whether the server has each feature that came after the first stable release.
    pub support: std::collections::HashMap<String, bool>,
    pub autobrr: Option<AutobrrDialog>,
    pub operator: Option<OperatorPanel>,
    pub upload: Option<UploadDialog>,
    pub username: Option<String>,
    pub link: Link,
    pub synced: bool,
    pub stage: Stage,
    pub banner: Option<String>,
    pub session_notice: Option<String>,
    pub active: Option<u64>,
    pub jumps: TimelineJumps,
    pub pending: Vec<Pending>,
    pub loading: bool,
    pub history: HistoryPanel,
    pub has_newer: bool,
    pub full_window: bool,
    pub following: bool,
    near_older: bool,
    near_newer: bool,
    pub unseen: usize,
    /// Whether a conversation opened earlier, or one left by going back, can be returned to.
    pub can_back: bool,
    pub can_forward: bool,
}

#[derive(Deserialize, Default, Clone, Debug, PartialEq)]
#[serde(default)]
pub struct WornAppearance {
    pub owner: u64,
    pub theme: String,
    pub mode: String,
    pub variations: std::collections::BTreeMap<String, String>,
    pub font: String,
    pub size: String,
    pub offer: Option<AppearanceOffer>,
    pub share: Option<AppearanceShare>,
    pub scopes: Option<AppearanceScopes>,
}

#[derive(Deserialize, Clone, Debug, PartialEq)]
pub struct AppearanceScopes {
    pub theme: SettingScope,
    pub mode: SettingScope,
    pub accent: Option<SettingScope>,
    pub size: SettingScope,
    pub font: SettingScope,
}

#[derive(Deserialize, Clone, Debug, PartialEq)]
pub struct SettingScope {
    pub setting: AppearanceSetting,
    pub label: String,
    pub scope: AppearanceScope,
    pub choices: Vec<ScopeChoice>,
}

#[derive(Deserialize, Clone, Debug, PartialEq)]
pub struct ScopeChoice {
    pub id: AppearanceScope,
    pub label: String,
}

#[derive(Deserialize, Serialize, Clone, Debug, PartialEq)]
#[serde(rename_all = "lowercase")]
pub enum AppearanceSetting {
    Theme,
    Mode,
    Font,
    Size,
    Accent(String),
}

#[derive(Deserialize, Serialize, Clone, Copy, Debug, PartialEq)]
#[serde(rename_all = "lowercase")]
pub enum AppearanceScope {
    Device,
    Shared,
}

#[derive(Deserialize, Clone, Debug, PartialEq)]
pub struct AppearanceShare {
    pub state: AppearanceSharing,
    pub title: String,
    pub hint: String,
    pub action: Option<String>,
    pub busy: bool,
    pub status: Option<String>,
    pub problem: Option<String>,
}

#[derive(Deserialize, Clone, Copy, Debug, PartialEq)]
#[serde(rename_all = "lowercase")]
pub enum AppearanceSharing {
    Ready,
    Pending,
    Failed,
    Saved,
    Conflict,
    Shared,
    Saving,
    Unsaved,
}

#[derive(Deserialize, Clone, Debug, PartialEq)]
pub struct AppearanceOffer {
    pub gate: bool,
    pub title: String,
    pub hint: String,
    pub actions: Vec<OfferAction>,
}

#[derive(Deserialize, Clone, Debug, PartialEq)]
pub struct OfferAction {
    pub answer: AppearanceAnswer,
    pub label: String,
}

#[derive(Deserialize, Serialize, Clone, Copy, Debug, PartialEq)]
#[serde(rename_all = "lowercase")]
pub enum AppearanceAnswer {
    Keep,
    Later,
    Decline,
}

#[derive(Deserialize, Default)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum Stage {
    #[default]
    Waiting,
    Blank,
    Welcome {
        title: String,
        description: String,
        action: String,
    },
    Conversation,
}

#[derive(Deserialize, Default, PartialEq)]
pub struct HistoryPanel {
    pub before: Option<HistoryEdge>,
    pub after: Option<HistoryEdge>,
    pub settling: bool,
}

#[derive(Deserialize, PartialEq)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum HistoryEdge {
    Skeleton { widths: Vec<u8> },
    Empty { text: String },
    Quiet { text: String },
    Busy { text: String },
    Error { text: String, action: String },
}

impl HistoryPanel {
    pub fn failed(&self) -> bool {
        [&self.before, &self.after]
            .into_iter()
            .any(|edge| matches!(edge, Some(HistoryEdge::Error { .. })))
    }
}

#[derive(Deserialize, Default)]
pub struct TimelineJumps {
    pub unread: Option<UnreadJump>,
    pub latest: Option<LatestJump>,
}

#[derive(Deserialize)]
pub struct UnreadJump {
    pub id: u64,
    pub text: String,
}

#[derive(Deserialize)]
pub struct LatestJump {
    pub text: String,
    pub mentions: bool,
}

#[derive(Deserialize)]
#[serde(tag = "kind", rename_all = "lowercase")]
pub enum Activity {
    Event {
        text: String,
    },
    Single {
        text: String,
    },
    Group {
        text: String,
        lines: Vec<ActivityLine>,
    },
    Margin {
        text: String,
        lines: Vec<MarginLine>,
    },
}

#[derive(Clone, Copy, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "lowercase")]
pub enum MarginMark {
    Came,
    Left,
    Other,
}

#[derive(Deserialize)]
pub struct MarginLine {
    pub id: u64,
    pub ts: i64,
    pub mark: MarginMark,
    pub text: String,
}

#[derive(Deserialize)]
pub struct ActivityLine {
    pub id: u64,
    pub text: String,
}

#[derive(Deserialize, Default)]
#[serde(default, rename_all = "camelCase")]
pub struct Row {
    pub first: usize,
    pub day_label: Option<String>,
    pub unread: Option<String>,
    pub lead: bool,
    pub mark: Option<RoleMark>,
    pub inline_author: Option<NickReference>,
    pub actions: Option<MessageActions>,
    pub relay: Option<RelayAction>,
    pub activity: Option<Activity>,
    pub pieces: Vec<Piece>,
    pub links: Vec<TextLink>,
    pub previews: Vec<String>,
    pub quote: bool,
}

#[derive(Clone, Debug, Deserialize)]
#[serde(untagged)]
pub enum TextLink {
    Url(String),
    Channel { buffer: u64, channel: String },
}

impl TextLink {
    pub fn url(&self) -> Option<&str> {
        match self {
            Self::Url(url) => Some(url),
            Self::Channel { .. } => None,
        }
    }
}

impl Row {
    pub fn inline_author(&self) -> Option<(&NickReference, Option<&RoleMark>)> {
        self.inline_author
            .as_ref()
            .map(|author| (author, self.mark.as_ref()))
    }

    pub fn urls(&self) -> impl Iterator<Item = &str> {
        self.links.iter().filter_map(TextLink::url)
    }
}

#[derive(Deserialize)]
pub struct RoleMark {
    pub symbol: String,
    pub title: String,
    pub accent: bool,
}

#[derive(Deserialize, Debug)]
pub struct Piece {
    pub text: String,
    pub nick: Option<NickReference>,
    pub look: Option<Look>,
    pub link: i32,
}

#[derive(Deserialize, Debug)]
pub struct NickReference {
    pub name: String,
    #[serde(rename = "self")]
    pub mine: bool,
}

#[derive(Deserialize, Debug, Default)]
#[serde(default, deny_unknown_fields)]
pub struct Look {
    pub fg: Option<String>,
    pub bg: Option<String>,
    pub reverse: bool,
    pub bold: bool,
    pub italic: bool,
    pub underline: bool,
    pub strike: bool,
    pub mono: bool,
}

#[derive(Deserialize, Default)]
pub struct Roster {
    pub button: MemberButton,
    #[serde(flatten)]
    pub state: RosterState,
}

#[derive(Deserialize, Default)]
pub struct MemberButton {
    pub show: String,
    pub hide: String,
    pub count: String,
}

#[derive(Deserialize, Default)]
#[serde(tag = "state", rename_all = "lowercase")]
pub enum RosterState {
    #[default]
    None,
    Loading,
    Failed,
    Ready {
        members: Vec<Member>,
        invite: bool,
    },
}

#[derive(Deserialize)]
pub struct Member {
    pub nick: String,
    pub role: Option<String>,
}

impl Roster {
    pub fn members(&self) -> &[Member] {
        match &self.state {
            RosterState::Ready { members, .. } => members,
            _ => &[],
        }
    }
}

#[derive(Deserialize)]
pub struct Landing {
    pub id: u64,
    pub unread: bool,
}

#[derive(Deserialize)]
struct ChannelEdit {
    index: usize,
    channel: Channel,
}

#[derive(Deserialize)]
struct Update {
    edits: Option<Vec<ChannelEdit>>,
    badges: Option<presentation::SidebarBadges>,
    composer: bool,
    sidebar: Option<Sidebar>,
    controls: Option<Vec<Control>>,
    roster: Option<Roster>,
    transcript: Option<Vec<Segment>>,
    running: bool,
    refused: bool,
    completed: Option<Command>,
    effects: Vec<Effect>,
    notifications: Vec<Notification>,
    opened: bool,
    delay: Option<u64>,
    problem: Option<String>,
    #[serde(default, rename = "appearanceSaved")]
    appearance_saved: bool,
    networks: Option<Vec<Network>>,
    channels: Option<Vec<Channel>>,
    preferences: Option<Value>,
    target: Option<Landing>,
    flash: Option<u64>,
    view: Option<View>,
}

#[derive(Deserialize)]
pub struct Command {
    pub room: u64,
    pub text: String,
}
#[derive(Deserialize, Debug)]
pub struct Attached {
    pub room: u64,
    pub link: String,
}

pub enum Attachment {
    Path(std::path::PathBuf),
    Bytes { name: String, bytes: Vec<u8> },
}

#[derive(Deserialize)]
pub struct Notification {
    pub title: String,
    pub body: String,
    pub buffer: u64,
    pub message: u64,
}

pub struct Changes {
    pub completed: Option<Command>,
    pub attached: Vec<Attached>,
    pub notifications: Vec<Notification>,
    pub opened_notification: bool,
    pub media: bool,
    pub preferences: bool,
}

type Mirror = Box<dyn FnMut(&str)>;

#[derive(Clone, Copy)]
pub struct Script(&'static [u8]);

impl Script {
    pub const DESKTOP: Self = Self(include_bytes!(concat!(env!("OUT_DIR"), "/client.qjs")));
    pub const PHONE: Self = Self(include_bytes!(concat!(env!("OUT_DIR"), "/phone.qjs")));
}

#[derive(Clone)]
struct Model(Context);
impl Model {
    fn new(script: Script) -> Result<Self, String> {
        let runtime = Runtime::new().map_err(|e| e.to_string())?;
        runtime.set_max_stack_size(1024 * 1024);
        let context = Context::full(&runtime).map_err(|e| e.to_string())?;
        context.with(|ctx| {
            let parse = Function::new(ctx.clone(), |url: String| reqwest::Url::parse(&url).is_ok())
                .map_err(|e| e.to_string())?;
            ctx.globals()
                .set("canParseUrl", parse)
                .map_err(|e| e.to_string())?;
            let zone = Function::new(ctx.clone(), dates::time_zone).map_err(|e| e.to_string())?;
            ctx.globals()
                .set("timeZone", zone)
                .map_err(|e| e.to_string())?;
            let format_date =
                Function::new(ctx.clone(), dates::format_date).map_err(|e| e.to_string())?;
            ctx.globals()
                .set("formatDate", format_date)
                .map_err(|e| e.to_string())?;
            let tag = Function::new(ctx.clone(), || Uuid::new_v4().to_string())
                .map_err(|e| e.to_string())?;
            ctx.globals()
                .set("newTag", tag)
                .map_err(|e| e.to_string())?;
            // SAFETY: build.rs compiled the script with this version of QuickJS.
            unsafe { rquickjs::Module::load(ctx.clone(), script.0) }
                .and_then(rquickjs::Module::eval)
                .and_then(|(_, evaluated)| evaluated.finish::<()>())
                .catch(&ctx)
                .map_err(|e| e.to_string())
        })?;
        Ok(Self(context))
    }
    fn dispatch(&self, event: Input) -> Result<String, String> {
        self.0.with(|ctx| {
            let module: Object = ctx
                .globals()
                .get("Blabbrr")
                .map_err(|e: rquickjs::Error| e.to_string())?;
            let name = match &event {
                Input::Command(_) => "input",
                Input::Response { .. } => "response",
                Input::Frames { .. } => "frames",
            };
            let input: Function = module
                .get(name)
                .map_err(|e: rquickjs::Error| e.to_string())?;
            match event {
                Input::Command(event) => input.call::<_, ()>((event.to_string(),)),
                Input::Response { id, status, body } => input.call::<_, ()>((id, status, body)),
                Input::Frames { id, inbox } => {
                    let events: Vec<_> = inbox.take().into_iter().map(List).collect();
                    input.call::<_, ()>((id, events))
                }
            }
            .catch(&ctx)
            .map_err(|e| e.to_string())?;
            ctx.drain_jobs().map_err(|e| e.to_string())?;
            let drain: Function = module
                .get("drain")
                .map_err(|e: rquickjs::Error| e.to_string())?;
            drain.call(()).catch(&ctx).map_err(|e| e.to_string())
        })
    }

    fn appearance_record(&self) -> Option<Value> {
        self.0.with(|ctx| {
            let module: Object = ctx.globals().get("Blabbrr").ok()?;
            let record: Function = module.get("appearanceRecord").ok()?;
            serde_json::from_str(&record.call::<_, String>(()).ok()?).ok()
        })
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
enum Segment {
    Insert { lines: Vec<Message>, rows: Vec<Row> },
    Keep { start: usize, count: usize },
}

impl Chat {
    fn append_lines(&mut self, lines: Vec<Message>, rows: Vec<Row>) {
        let base = self.lines.len();
        self.lines.extend(lines);
        self.rows.extend(rows.into_iter().map(|mut row| {
            row.first += base;
            row
        }));
    }

    fn update_transcript(&mut self, segments: Vec<Segment>) {
        if let [Segment::Keep { start: 0, count }, tail @ ..] = segments.as_slice()
            && *count == self.lines.len()
            && tail
                .iter()
                .all(|part| matches!(part, Segment::Insert { .. }))
        {
            if !tail.is_empty() && (self.history.after.is_some() || !self.pending.is_empty()) {
                self.row_version += 1;
            }
            for segment in segments {
                if let Segment::Insert { lines, rows } = segment {
                    self.append_lines(lines, rows);
                }
            }
            return;
        }
        self.row_version += 1;
        let mut lines = std::mem::take(&mut self.lines)
            .into_iter()
            .enumerate()
            .peekable();
        let mut rows = std::mem::take(&mut self.rows).into_iter().peekable();
        for segment in segments {
            let base = self.lines.len();
            match segment {
                Segment::Insert { lines, rows } => self.append_lines(lines, rows),
                Segment::Keep { start, count } => {
                    while lines.next_if(|(i, _)| *i < start).is_some() {}
                    self.lines
                        .extend(lines.by_ref().take(count).map(|(_, line)| line));
                    while let Some(mut row) = rows.next_if(|row| row.first < start + count) {
                        if row.first >= start {
                            row.first = base + (row.first - start);
                            self.rows.push(row);
                        }
                    }
                }
            }
        }
    }
}

#[derive(Default)]
pub struct Chat {
    model: Option<Model>,
    pub running: bool,
    refused: bool,
    pub roster: Roster,
    connection: Option<Connection>,
    view: View,
    pub networks: Vec<Network>,
    pub sidebar: Sidebar,
    pub channels: Vec<Channel>,
    pub preferences: Value,
    pub controls: Vec<Control>,
    pub lines: Vec<Message>,
    pub rows: Vec<Row>,
    pub problem: String,
    pub target: Option<Landing>,
    pub flash: Option<u64>,
    row_version: u64,
    roster_version: u64,
    header_version: u64,
    attending: Option<bool>,
    activity: Option<&'static str>,
    started: bool,
    shown_mentions: (u64, Vec<u64>),
    composer_cache: std::cell::RefCell<Option<presentation::CachedComposer>>,
    emoji_cache: std::cell::RefCell<Option<presentation::CachedEmoji>>,
    uploads: u64,
    people_cache: std::cell::RefCell<presentation::PeopleCache>,
    mirror: Option<Mirror>,
    appearance_record: Option<Value>,
    #[cfg(test)]
    effects: Vec<Effect>,
}

impl std::ops::Deref for Chat {
    type Target = View;
    fn deref(&self) -> &View {
        &self.view
    }
}

impl Chat {
    #[cfg(any(test, feature = "test-clock"))]
    pub fn advance_clock(&self, ms: u64) {
        self.model.as_ref().unwrap().0.with(|ctx| {
            ctx.eval::<(), _>(format!(
                "Date.now = ((now) => () => now + {ms})(Date.now())"
            ))
            .unwrap();
        });
    }

    pub fn connect(
        login: Login,
        notify: impl Fn(Event) + Send + Sync + 'static,
    ) -> Result<Self, String> {
        Ok(Self {
            model: Some(Model::new(login.script)?),
            connection: Some(Connection::connect(login, notify)?),
            view: View {
                auth: Auth::Checking,
                ..View::default()
            },
            ..Self::default()
        })
    }
    pub fn mirror(&mut self, renderer: impl FnMut(&str) + 'static) {
        self.mirror = Some(Box::new(renderer));
    }
    pub fn picture(&self, key: Picture, done: impl FnOnce(Option<Vec<u8>>) + Send + 'static) {
        if let Some(connection) = &self.connection {
            connection.picture(key, done)
        }
    }
    pub fn stop_search(&mut self) {
        self.apply(json!({"op":"stopSearch"}));
    }
    pub fn request(&mut self, id: u64, call: impl Into<Call>) {
        self.apply(call.into().input(id));
    }
    pub fn channel(&self) -> Option<&Channel> {
        self.channels.iter().find(|c| Some(c.id) == self.active)
    }
    pub fn network(&self) -> Option<&Network> {
        let id = self.channel()?.network;
        self.networks.iter().find(|n| n.id == id)
    }
    pub fn header_version(&self) -> u64 {
        self.header_version
    }
    pub fn roster_version(&self) -> u64 {
        self.roster_version
    }
    pub fn row_version(&self) -> u64 {
        self.row_version
    }
    pub fn alerts_paused(&self) -> bool {
        self.preferences["doNotDisturbUntil"]
            .as_i64()
            .is_some_and(|until| until != 0)
    }
    pub fn pause(&mut self, room: Option<u64>, minutes: i64) {
        self.apply(json!({"op":"pause","room":room,"minutes":minutes}));
    }
    pub fn order_buffer(&mut self, room: u64, pinned: bool, over: Option<Value>) {
        self.apply(json!({"op":"orderBuffer","room":room,"pinned":pinned,"over":over}));
    }
    pub fn drop_conversation(&mut self, room: u64, change: &Value) {
        self.apply(json!({"op":"dropConversation","room":room,"move":change}));
    }
    pub fn manage_chats(&mut self) {
        self.apply(json!({"op":"manageChats"}));
    }
    pub fn choose_chats(&mut self, rooms: &[u64], chosen: bool) {
        self.apply(json!({"op":"chooseChats","rooms":rooms,"chosen":chosen}));
    }
    pub fn close_chats(&mut self, drafts: &[u64], accepted: &[u64]) {
        self.apply(json!({"op":"closeChats","drafts":drafts,"accepted":accepted}));
    }
    pub fn mark_mentions_read(&mut self) {
        self.apply(json!({"op":"markMentions"}));
    }
    pub fn mark_all_read(&mut self) {
        self.apply(json!({"op":"markAll","rooms":self.sidebar.unread}));
    }
    pub fn mark_read(&mut self, rooms: &[u64]) {
        self.apply(json!({"op":"mark","rooms":rooms}));
    }
    pub fn warm(&mut self, id: u64) {
        self.apply(json!({"op":"warm","room":id}));
    }
    pub fn open(&mut self, id: u64) {
        self.apply(json!({"op":"open","room":id}));
    }
    pub fn travel(&mut self, back: bool) {
        self.apply(json!({"op":"travel","back":back}));
    }
    pub fn follow_channel(&mut self, room: u64, channel: &str) {
        self.apply(json!({"op":"followChannel","room":room,"channel":channel}));
    }
    pub fn jump(&mut self, id: u64, target: Option<u64>) {
        self.apply(if let Some(target) = target {
            json!({"op":"jump","room":id,"id":target})
        } else {
            json!({"op":"latest"})
        });
    }
    pub fn jump_unread(&mut self, room: u64, id: u64) {
        self.apply(json!({"op":"jump","room":room,"id":id,"unread":true}));
    }
    pub fn near(&mut self, older: bool, newer: bool) -> bool {
        if self.near_older == older && self.near_newer == newer {
            return false;
        }
        let was = self.loading;
        self.apply(json!({"op":"near","older":older,"newer":newer}));
        !was && self.loading
    }
    pub fn retry_history(&mut self, older: bool) {
        self.apply(json!({"op":"retry"}));
        self.page_history(older);
    }
    pub fn page_history(&mut self, older: bool) {
        if !self.loading && (older || self.has_newer) {
            self.apply(json!({"op":"step","older":older}));
        }
    }
    pub fn show_mentions(&mut self, ids: Vec<u64>) {
        let Some(room) = self.active else {
            return;
        };
        if self.shown_mentions.0 != room || self.shown_mentions.1 != ids {
            self.apply(json!({"op":"showMentions","room":room,"ids":ids}));
            self.shown_mentions = (room, ids);
        }
    }
    pub fn read(&mut self, following: bool, attending: bool) {
        if self.active.is_none()
            || (self.attending == Some(attending)
                && self.following == following
                && (!attending
                    || !following
                    || self
                        .channel()
                        .is_some_and(|room| room.read_up_to >= room.newest)))
        {
            return;
        }
        if self
            .apply(json!({"op":"read","following":following,"attending":attending}))
            .is_some()
        {
            self.attending = Some(attending);
        }
    }
    pub fn upload_store(
        &self,
        approval: impl Fn(String, String, bool) -> bool + 'static,
    ) -> Result<(), String> {
        let model = self.model.as_ref().ok_or("Missing upload client")?;
        model.0.with(|ctx| {
            let store = Function::new(ctx.clone(), approval).map_err(|e| e.to_string())?;
            ctx.globals()
                .set("uploadApproval", store)
                .map_err(|e| e.to_string())
        })
    }
    pub fn choose_appearance(&mut self, change: Value) {
        self.apply(json!({"op":"chooseAppearance","change":change}));
    }
    pub fn answer_appearance(&mut self, answer: AppearanceAnswer) {
        self.apply(json!({"op":"answerAppearance","answer":answer}));
    }
    pub fn share_appearance(&mut self) {
        self.apply(json!({"op":"shareAppearance"}));
    }
    pub fn scope_appearance(&mut self, setting: &AppearanceSetting, scope: AppearanceScope) {
        self.apply(json!({"op":"scopeAppearance","setting":setting,"scope":scope}));
    }
    pub fn take_appearance_record(&mut self) -> Option<Value> {
        self.appearance_record.take()
    }
    pub fn attachment_menu(&mut self, open: bool) {
        self.apply(json!({"op":"attachmentMenu","open":open}));
    }
    pub fn image_mode(&mut self, id: u64, mode: Option<&str>) {
        if id == 0 {
            self.apply(json!({"op":"imageMode","mode":mode}));
        } else if let Some(room) = self.active {
            self.apply(json!({"op":"answerUpload", "room":room, "id":id, "accept":mode}));
        }
    }
    pub fn choose_route(&mut self, id: u64, index: usize) {
        if let Some(room) = self.active {
            self.apply(json!({"op":"answerUpload","room":room,"id":id,"accept":index}));
        }
    }
    pub fn answer_upload(&mut self, id: u64, accept: bool) {
        if let Some(room) = self.active {
            self.apply(json!({"op":"answerUpload", "room":room, "id":id, "accept":accept}));
        }
    }
    pub fn cancel_upload(&mut self, room: u64) {
        self.apply(json!({"op":"cancelUpload", "room":room}));
    }
    pub fn attach(&mut self, room: u64, files: Vec<Attachment>, retry: Option<u64>) {
        self.queue_files(room, files, retry, false);
    }
    pub fn queue_files(
        &mut self,
        room: u64,
        files: Vec<Attachment>,
        retry: Option<u64>,
        picked: bool,
    ) {
        let files: Vec<Value> = files
            .into_iter()
            .map(|file| {
                self.uploads += 1;
                let handle = format!("upload:{}", self.uploads);
                let (name, size, header) = match &file {
                    Attachment::Path(path) => (
                        path.file_name()
                            .map(|name| name.to_string_lossy().into_owned())
                            .unwrap_or_default(),
                        std::fs::metadata(path)
                            .ok()
                            .filter(|meta| meta.is_file())
                            .map_or(0, |meta| meta.len()),
                        None,
                    ),
                    Attachment::Bytes { name, bytes } => (
                        name.clone(),
                        bytes.len() as u64,
                        Some(bytes[..bytes.len().min(512)].to_vec()),
                    ),
                };
                if let Some(connection) = &mut self.connection {
                    connection.hold(handle.clone(), file);
                }
                json!({"path":handle,"name":name,"size":size,"header":header})
            })
            .collect();
        self.apply(json!({"op":"attach","room":room,"files":files,"retry":retry,"picked":picked}));
    }
    pub fn command(&mut self, room: u64, text: &str) -> bool {
        self.apply(json!({"op":"command","room":room,"text":text}))
            .is_some()
    }
    #[cfg(test)]
    fn send(&mut self, text: &str) -> bool {
        self.send_reply(text, None)
    }
    pub fn send_reply(&mut self, text: &str, reply: Option<(&PendingReply, QuoteMode)>) -> bool {
        if self.running || self.active.is_none() || text.trim().is_empty() {
            return false;
        }
        let (target, quote) = reply.map_or((None, QuoteMode::Auto), |(target, mode)| {
            (Some(target), mode)
        });
        self.apply(json!({"op":"send","text":text,"reply":target,"quote":quote}))
            .is_some_and(|change| self.running || change.completed.is_some())
    }
    pub fn sign_in_operator(&mut self, name: &str, password: &str) {
        self.apply(json!({"op":"operator","name":name,"password":password}));
    }
    pub fn answer_autobrr(&mut self, accept: bool) {
        self.apply(json!({"op":"answerAutobrr","accept":accept}));
    }
    pub fn cancel_operator(&mut self) {
        self.apply(json!({"op":"cancelOperator"}));
    }
    pub fn resume_conversation(&mut self) {
        self.apply(json!({"op":"resume"}));
    }
    pub fn edited(&mut self) {
        if self.running || self.refused {
            self.apply(json!({"op":"edited"}));
        }
    }
    pub fn retry(&mut self, tag: &str) {
        self.apply(json!({"op":"resend","tag":tag}));
    }
    pub fn discard(&mut self, tag: &str) {
        self.apply(json!({"op":"discard","tag":tag}));
    }
    pub fn retry_members(&mut self) {
        self.apply(json!({"op":"retryMembers"}));
    }
    pub fn dismiss_notice(&mut self) {
        self.apply(json!({"op":"dismiss"}));
    }
    pub fn watch_soju(&mut self, watching: bool) {
        self.apply(json!({"op":"watchSoju","watching":watching}));
    }
    pub fn note_activity(&mut self, activity: &'static str) {
        self.activity = Some(activity);
        if self.started {
            self.apply(json!({"op":"activity","activity":activity}));
        }
    }
    pub fn apply(&mut self, event: impl Into<Input>) -> Option<Changes> {
        let mut event = event.into();
        if let Input::Command(command) = &mut event
            && command["op"] == "start"
        {
            command["activity"] = json!(self.activity);
            self.started = true;
        }
        let raw = self.model.as_ref()?.dispatch(event);
        let update: Update = match raw
            .as_deref()
            .map_err(|e| e.to_string())
            .and_then(|raw| serde_json::from_str(raw).map_err(|e| e.to_string()))
        {
            Ok(update) => update,
            Err(error) => {
                self.problem = format!("Client error: {error}");
                return None;
            }
        };
        if let (Some(mirror), Ok(raw)) = (&mut self.mirror, &raw) {
            mirror(raw);
        }
        if update.appearance_saved {
            self.appearance_record = self.model.as_ref().and_then(Model::appearance_record);
        }
        self.running = update.running;
        self.refused = update.refused;
        if let Some(roster) = update.roster {
            self.roster_version += 1;
            self.roster = roster;
            self.people_cache.take();
        }
        if update.composer {
            self.composer_cache.take();
        }
        let preferences = update.preferences.is_some();
        let mut media = preferences || update.channels.is_some() || update.networks.is_some();
        if let Some(view) = update.view {
            if self.active != view.active || self.auth != view.auth {
                self.attending = None;
                self.target = None;
                media = true;
            }
            if self.pending != view.pending || self.history != view.history {
                self.row_version += 1;
            }
            self.view = view;
        }
        if update.sidebar.is_some()
            || update
                .badges
                .as_ref()
                .is_some_and(|badges| badges.mentions != self.sidebar.mentions)
        {
            self.header_version += 1;
        }
        if let Some(sidebar) = update.sidebar {
            self.sidebar = sidebar;
        }
        if let Some(badges) = update.badges {
            self.sidebar.update_badges(badges);
        }
        if let Some(networks) = update.networks {
            self.networks = networks;
        }
        if let Some(channels) = update.channels {
            self.channels = channels;
        }
        if let Some(edits) = update.edits {
            for ChannelEdit { index, channel } in edits {
                let current = &mut self.channels[index];
                assert_eq!(channel.id, current.id);
                media |= Some(channel.id) == self.view.active;
                *current = channel;
            }
        }
        if let Some(controls) = update.controls {
            self.controls = controls;
        }
        if let Some(value) = update.preferences {
            self.preferences = value;
            self.row_version += 1;
        }
        if let Some(segments) = update.transcript {
            self.update_transcript(segments);
        }
        if let Some(problem) = update.problem {
            self.problem = problem;
        }
        if self.flash != update.flash {
            self.flash = update.flash;
            self.row_version += 1;
        }
        if let Some(target) = update.target {
            self.target = Some(target);
        }
        let mut attached = Vec::new();
        for effect in update.effects {
            match (effect, &mut self.connection) {
                (Effect::Attached(link), _) => attached.push(link),
                (effect, Some(connection)) => connection.perform(effect),
                #[cfg(test)]
                (effect, None) => self.effects.push(effect),
                #[cfg(not(test))]
                (_, None) => {}
            }
        }
        if let Some(connection) = &self.connection {
            connection.schedule(update.delay);
        }
        Some(Changes {
            completed: update.completed,
            attached,
            notifications: update.notifications,
            opened_notification: update.opened,
            media,
            preferences,
        })
    }
}

#[cfg(test)]
mod tests;
