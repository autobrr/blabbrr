#![forbid(unsafe_code)]
#![cfg_attr(windows, windows_subsystem = "windows")]

use blabbrr_core::{
    Auth, Chat, DirectDraft, Event, Message, NetworkDraft, RosterState, SetupDraft, SojuDraft,
    SojuLogin,
};
use chrono::Local;
use rune::{
    App, AppSpec, Color, Cursor, Cx, El, Key, KeyEvent, PointerButton, ScrollSpec, TextEdit,
    TextStyle, Tx, col, el, row, spacer, text,
};
use std::{collections::HashMap, env};

mod account;
mod activity;
mod alerts;
mod appearance;
mod attention;
mod channel;
mod chrome;
mod composer;
mod confirmation;
mod conversation;
mod deletion;
mod drawer;
mod emoji;
mod frame;
mod gate;
mod history;
mod margin;
mod media;
mod mentions;
mod menus;
mod message;
mod moderation;
mod networks;
mod notices;
mod oidc;
mod palette;
mod pending;
mod picker;
mod presence;
mod rooms;
mod search;
mod settings;
mod stage;
mod theme;
mod titlebar;
mod topic;
mod tray;
mod version;
mod viewer;
use blabbrr_core::{
    PendingReply, QuoteMode, RoleMark,
    layout::{self, Placement},
};
use drawer::*;
use picker::PickerKey;
use serde_json::{Value, json};
use theme::*;

include!(concat!(env!("BLABBRR__BINDINGS"), "/desktop.rs"));

const ICON: &[u8] = include_bytes!("../../../web/public/icon-512.png");

#[derive(Default)]
enum SignIn {
    #[default]
    Idle,
    Browser(oidc::Attempt),
    Submitting,
}

#[derive(Default)]
struct Window {
    chat: Chat,
    media: media::Media,
    hovered_link: Option<(conversation::LinkSource, usize)>,
    focused_link: Option<(conversation::LinkSource, usize)>,
    handle: Option<rune::AppHandle<Window>>,
    sign_in: SignIn,
    keyring: Option<std::sync::Arc<dyn blabbrr_core::SessionStore>>,
    demo: bool,
    build: blabbrr_core::Build,
    /// Looks for a newer Rune once the server no longer accepts this one. Issue #205 supplies it.
    update_check: Option<fn(&mut Window, &mut Tx)>,
    session: u64,
    signing_out: Option<(u64, Option<String>)>,
    changing_password: Option<(u64, String)>,
    alerts: alerts::Alerts,
    device: Option<Box<dyn alerts::Device>>,
    tray: tray::Tray,
    taskbar: attention::Count,
    frame: frame::Watch,
    /// Whether this window opened asking Rune for blabbrr's own title bar.
    own_titlebar: bool,
    notices: notices::Notices,
    copied: HashMap<u64, f64>,
    flash: Option<message::Flash>,
    draft: TextEdit,
    cycle: Value,
    mentions: blabbrr_core::MentionCursor,
    emoji_typed: bool,
    people_filter: TextEdit,
    drafts: HashMap<u64, (TextEdit, Option<PendingReply>, QuoteMode)>,
    interrupted_sends: Vec<Value>,
    away: bool,
    seen_divider: Option<u64>,
    anchors: HashMap<u64, (u64, f32)>,
    timeline_top: f32,
    timeline_height: f32,
    mentions_shown: history::MentionsShown,
    paging: history::Paging,

    focused: bool,
    hidden: bool,
    presence: presence::Presence,
    form: Form,
    screen: Screen,
    overlay: Option<menus::Overlay>,
    viewer: Option<viewer::Viewer>,
    /// Counts viewer openings and closings, so a full-size load can tell it is no longer wanted.
    viewer_openings: std::sync::Arc<std::sync::atomic::AtomicU64>,
    ticket: u64,
    settings: Value,
    look: Value,
    session_look: Option<(u64, Value)>,
    folded: std::collections::HashSet<u64>,
    network_drag: networks::NetworkDrag,
    room_drag: networks::RoomDrag,
    following_sort: rune_kit_core::SortableState,
    quiet_sort: rune_kit_core::SortableState,
    reply: Option<PendingReply>,
    quote: QuoteMode,
    prefix: String,
    plan_id: Option<u64>,
    expanded: std::collections::HashSet<u64>,
    margin: margin::Bar,
    version: u64,
}

impl Window {
    fn focus_changed(&mut self, focused: bool, tx: &mut Tx) {
        self.focused = focused;
        if focused {
            self.check_device(tx);
            self.recheck_versions();
        } else {
            self.save_frame();
        }
        self.read();
    }

    fn set_away(&mut self, away: bool) -> bool {
        if self.away == away {
            return false;
        }
        self.away = away;
        self.read();
        true
    }
    fn following_live(&self) -> bool {
        !self.away && !self.chat.has_newer && self.chat.target.is_none()
    }

    fn attending(&self) -> bool {
        self.focused && !self.hidden && !self.asking()
    }

    fn asking(&self) -> bool {
        self.chat.auth == Auth::Open
            && self
                .chat
                .appearance
                .offer
                .as_ref()
                .is_some_and(|offer| offer.gate)
    }

    fn chatting(&self) -> bool {
        self.chat.auth == Auth::Open && !self.asking()
    }

    fn read(&mut self) {
        self.chat.read(self.following_live(), self.attending());
    }
    fn receive(&mut self, event: Event, tx: &mut Tx) {
        let input = match event {
            Event::Response(id, result) => {
                if let Some((_, warning)) = self.signing_out.take_if(|(ticket, _)| *ticket == id) {
                    if warning.is_some() {
                        self.settings["sessionSlot"] = json!(uuid::Uuid::new_v4().to_string());
                    }
                    let notice = result
                        .err()
                        .into_iter()
                        .chain(warning)
                        .collect::<Vec<_>>()
                        .join("\n\n");
                    if notice.is_empty() {
                        self.sign_out();
                    } else {
                        self.clear_local_session();
                        self.form.error = notice;
                        tx.focus("server", false);
                    }
                } else if self.notification_response(id, result.is_ok(), tx) {
                    return;
                } else if let Some(request) = self.media_response(id) {
                    self.finish_card(request, result)
                } else {
                    self.respond(id, result, tx);
                }
                return;
            }
            Event::LoginFailed(reason) => {
                if self.chat.auth == Auth::Open {
                    self.session_expired();
                }
                self.sign_in = SignIn::Idle;
                self.form.error = reason;
                if !self.chat.secure() {
                    self.form.set("password", "");
                    self.form.set("again", "");
                }
                tx.scroll_into_view("gate-feedback");
                return;
            }
            Event::Notice(reason) => {
                if let Some((_, warning)) = &mut self.signing_out {
                    *warning = Some(reason);
                } else {
                    self.chat.problem = reason;
                }
                return;
            }
            Event::Input(input) => input,
        };
        let auth = self.chat.auth;
        let replaced = self.client_outdated();
        let previous = self.chat.active;
        let had_autobrr = self.chat.autobrr.is_some();
        let signing_in_operator = self.chat.operator.as_ref().is_some_and(|form| form.busy);
        let synced = self.chat.synced;
        let was_live = self.chat.link == blabbrr_core::Link::Live;
        let asking = self.asking();
        let searched = matches!(self.screen, Screen::Search).then(|| self.search_revision());
        let row = self.focused_row(tx);
        let Some(change) = self.chat.apply(input) else {
            return;
        };
        self.follow_appearance();
        if let Some((id, pinned)) = row
            && self.pinned(id).is_some_and(|now| now != pinned)
        {
            tx.focus(format!("room-{id}"), true);
        }
        if auth != self.chat.auth {
            self.auth_changed(auth, tx);
        }
        if !replaced
            && self.client_outdated()
            && let Some(check) = self.update_check
        {
            check(self, tx);
        }
        if self.chat.auth != Auth::Open {
            return;
        }
        if asking != self.asking() {
            tx.focus(
                if asking {
                    "composer"
                } else {
                    "appearance-keep"
                },
                false,
            );
        }
        if !had_autobrr && self.chat.autobrr.is_some() {
            tx.focus("autobrr-cancel", false);
        }
        if self.screen == Screen::Operator {
            if let Some(form) = &self.chat.operator {
                if signing_in_operator && !form.busy {
                    self.focus_operator(tx);
                }
            } else {
                self.show(Screen::None, tx);
            }
        }
        if matches!(self.screen, Screen::Search)
            && searched.is_some_and(|version| version != self.search_revision())
        {
            self.history_changed(tx);
        }
        if let Screen::Remove(id) = self.screen
            && !self.chat.networks.iter().any(|network| network.id == id)
        {
            self.show(Screen::None, tx);
        }
        if let Screen::Topic(room) = self.screen
            && (self.chat.active != Some(room) || self.chat.sidebar.topic.is_none())
        {
            self.show(Screen::None, tx);
        }
        if let Screen::Modes(room) = self.screen {
            self.sync_modes(room, tx);
        }
        if self.screen == Screen::Chats && self.direct_chats().is_none() {
            self.show(Screen::None, tx);
        }
        self.reconcile_menu();
        if let Some(cmd) = change.completed {
            if previous == Some(cmd.room) && self.draft.text == cmd.text {
                self.draft.clear();
                self.clear_reply();
                self.quote = QuoteMode::Auto;
            } else if self
                .drafts
                .get(&cmd.room)
                .is_some_and(|(draft, _, _)| draft.text == cmd.text)
            {
                self.drafts.remove(&cmd.room);
            }
        }
        for note in change.notifications {
            self.notify(note, tx);
        }
        if change.preferences {
            self.invalidate_cards()
        }
        if !synced && self.chat.synced {
            self.persist();
            self.mentions.recent = items(&self.settings["recentEmoji"])
                .iter()
                .filter_map(Value::as_str)
                .take(32)
                .map(str::to_owned)
                .collect();
            self.folded = items(&self.settings["folded"])
                .iter()
                .filter_map(Value::as_u64)
                .collect();
        }
        if previous != self.chat.active {
            self.switch(previous, tx)
        }
        for link in change.attached {
            self.place_link(link);
        }
        let reconnected = !was_live && self.chat.link == blabbrr_core::Link::Live;
        if reconnected {
            self.retry_media();
        }
        if change.media || reconnected {
            self.load_media()
        }
        self.land(tx);
        if self.chat.rows.is_empty() {
            self.paging.fetch(&mut self.chat);
        }
        if change.opened_notification {
            self.choose_section(None);
            self.show(Screen::None, tx);
        } else {
            self.read();
        }
        if !self.arranging() {
            tx.instant();
        }
    }
    fn land(&mut self, tx: &mut Tx) {
        if let Some(target) = self.chat.target.take() {
            self.paging = history::Paging::default();
            let id = target.id;
            self.start_flash(tx);
            let key = if target.unread {
                format!("msg-{id}")
            } else {
                format!("msg-{id}/line-{id}")
            };
            tx.scroll_key_to(key, self.timeline_height * layout::TARGETOFFSETRATIO);
            self.away = true;
        }
    }
    fn park_draft(&mut self, previous: Option<u64>) {
        if let Some(previous) = previous {
            self.drafts.insert(
                previous,
                (
                    std::mem::take(&mut self.draft),
                    self.reply.take(),
                    std::mem::take(&mut self.quote),
                ),
            );
        }
    }
    fn switch(&mut self, previous: Option<u64>, tx: &mut Tx) {
        self.paging = history::Paging::default();
        self.retry_media();
        self.overlay = None;
        if self.screen == Screen::Emoji {
            self.show(Screen::None, tx);
        }
        self.emoji_typed = false;
        self.park_draft(previous);
        let (draft, reply, quote) = self
            .chat
            .active
            .and_then(|v| self.drafts.remove(&v))
            .unwrap_or_default();
        self.draft = draft;
        self.reset_completion();
        self.settings["active"] = json!(self.chat.active);
        self.persist();
        self.people_filter.clear();
        tx.scroll_to_instant("people", 0., 0.);
        self.away = false;
        self.clear_reply();
        self.quote = quote;
        if let Some(target) = reply {
            self.restore_reply(target, tx)
        }
        self.seen_divider = None;
        self.expanded.clear();
        self.margin.clear();
        self.copied.clear();
        let anchor = self.chat.active.and_then(|id| self.anchors.remove(&id));
        if self.chat.target.is_none() {
            if !self.chat.following
                && let Some((id, offset)) = anchor
                && let Some(id) = self.chat.anchor_row(id)
            {
                tx.scroll_key_to(format!("msg-{id}"), offset);
                self.away = true;
            } else {
                tx.scroll_to_bottom_instant("timeline");
            }
        }
    }
    fn open(&mut self, id: u64, tx: &mut Tx) {
        let previous = self.chat.active;
        if previous != Some(id) {
            self.chat.open(id);
            self.switch(previous, tx)
        }
        self.show(Screen::None, tx);
    }
    /// Dialogs, menus and upload prompts keep the conversation where it is.
    fn travels(&self) -> bool {
        self.chatting()
            && self.screen == Screen::None
            && self.overlay.is_none()
            && self.viewer.is_none()
            && self.chat.autobrr.is_none()
            && self.chat.upload.is_none()
    }
    fn can_travel(&self, back: bool) -> bool {
        self.travels()
            && if back {
                self.chat.can_back
            } else {
                self.chat.can_forward
            }
    }
    fn travel(&mut self, back: bool, tx: &mut Tx) -> bool {
        if !self.travels() {
            return false;
        }
        let previous = self.chat.active;
        self.chat.travel(back);
        if self.chat.active != previous {
            self.switch(previous, tx)
        }
        true
    }
    fn jump(&mut self, room: u64, id: u64, tx: &mut Tx) {
        let previous = self.chat.active;
        self.chat.jump(room, Some(id));
        if previous != Some(room) {
            self.switch(previous, tx)
        }
        self.land(tx);
        self.show(Screen::None, tx);
    }
    fn latest(&mut self, tx: &mut Tx) {
        self.paging = history::Paging::default();
        if let Some(id) = self.chat.active {
            self.chat.jump(id, None);
        }
        self.away = false;
        tx.scroll_to_bottom_instant("timeline");
        self.read();
    }
    fn submit(&mut self, tx: &mut Tx) {
        self.edit_emoji(blabbrr_core::EmojiAction::Send);
        if self.chat.send_reply(
            &self.draft.text,
            self.reply.as_ref().map(|target| (target, self.quote)),
        ) && !self.chat.running
        {
            self.draft.clear();
            self.clear_reply();
            self.quote = QuoteMode::Auto;
            self.latest(tx);
        }
        if self.chat.operator.is_some() {
            self.show(Screen::Operator, tx);
        } else {
            tx.focus("composer", false);
        }
    }
}
fn label(value: impl Into<String>, size: f32, weight: f32, color: Color) -> El {
    Typeface::default().label(value, size, weight, color)
}

fn action(key: &str, title: &str) -> El {
    let primary = matches!(
        key,
        "login" | "create" | "save-network" | "import" | "discover"
    );
    row()
        .key(key.to_owned())
        .role("button")
        .label(title.to_owned())
        .focusable(true)
        .cursor(Cursor::Pointer)
        .h(30.0)
        .px(11.0)
        .center()
        .radius(7.0)
        .fill(if primary { blue() } else { panel() })
        .hover(if primary {
            mix(blue(), foreground(), 0.14)
        } else {
            hover()
        })
        .child(label(
            title,
            14.,
            500.,
            if primary { bg() } else { foreground() },
        ))
}

fn role_ink(mark: &RoleMark) -> Color {
    if mark.accent { blue() } else { dim() }
}

fn role_label(mark: &RoleMark, size: f32) -> El {
    label(&mark.symbol, size, 650., role_ink(mark))
        .label(&mark.title)
        .help(&mark.title)
}

fn speaker_ink(nick: &str, mine: bool) -> Color {
    if mine { foreground() } else { nick_color(nick) }
}

fn nick_color(nick: &str) -> Color {
    let hash = nick
        .to_lowercase()
        .chars()
        .fold(0u32, |n, c| n.wrapping_mul(31).wrapping_add(c as u32));
    rune::oklch(
        foreground().to_oklab()[0].clamp(0.45, 0.82),
        0.11,
        (20 + (hash % 12) * 28) as f32,
    )
}

struct TranscriptLine {
    compact: bool,
    lead: bool,
    rem: f32,
    size: f32,
    gap: f32,
}

fn timestamp(ts: i64, rem: f32, saved: bool) -> El {
    let clock = blabbrr_core::clock_time(ts);
    let length = clock.len();
    let time = label(clock, 0.75 * rem, 400., dim()).help(blabbrr_core::full_time(ts));
    if saved {
        time.color(primary())
            .spans(vec![rune::Span::new(0, length).underline(primary())])
    } else {
        time
    }
}

fn grid_length(px: f32) -> f32 {
    (px * 64.).floor() / 64.
}

impl TranscriptLine {
    fn new(s: &Window, compact: bool, lead: bool) -> Self {
        let rem = s.rem();
        let size = if compact { rem } else { s.text_size() };
        let gap = if compact {
            layout::COMPACTGAP
        } else {
            layout::GAP
        } * rem;
        Self {
            compact,
            lead,
            rem,
            size,
            gap: grid_length(gap),
        }
    }

    fn style(&self, size: f32, weight: f32) -> TextStyle {
        TextStyle::new(size, weight).lh((self.size * layout::LINEHEIGHT).round())
    }

    fn render(&self, time: El, author: El, body: El) -> El {
        let Self {
            compact,
            lead,
            rem,
            gap,
            ..
        } = *self;
        let time = time.font(self.style(0.75 * rem, 400.));
        let entry = row()
            .w_full()
            .pl(layout::GUTTER * rem)
            .pr(layout::GUTTER * rem + gap)
            .mt(if !lead {
                0.
            } else if compact {
                9.
            } else {
                3.
            })
            .py(1.)
            .gap(gap);
        if compact {
            let mut block = col().key("compact-line").grow(1.).min_w(0.);
            if lead {
                block = block.child(row().items_baseline().gap(gap).child(author).child(time));
            }
            entry.child(block.child(body.w_full()))
        } else {
            let time = time.mt(if cfg!(target_os = "macos") && rem == 16. {
                2.
            } else {
                1.
            });
            let time = if lead {
                time
            } else {
                time.group_opacity(0., 1.)
            };
            entry
                .child(time.w(grid_length(layout::TIME * rem)))
                .child(author.w(grid_length(layout::NICK * rem)).justify_end())
                .child(body.grow(1.).self_start())
        }
    }
}

fn line(
    s: &Window,
    m: &Message,
    item: &blabbrr_core::Row,
    compact: bool,
    device: media::Device,
) -> El {
    let entry = plain_line(s, m, item, compact, device, theme::chat_font());
    match &item.actions {
        Some(actions) => entry.child(message::buttons(s, m, actions, s.rem())),
        None => entry,
    }
}

fn plain_line(
    s: &Window,
    m: &Message,
    item: &blabbrr_core::Row,
    compact: bool,
    device: media::Device,
    font: Typeface,
) -> El {
    let id = m.id;
    let layout = TranscriptLine::new(s, compact, item.lead);
    let size = layout.size;
    let rem = layout.rem;
    let mut author = row().min_w(0.);
    let action = item.inline_author.is_some();
    if item.lead && (compact || !action) {
        if let Some(via) = m.via.as_ref().filter(|_| !compact) {
            author = author.child(
                row()
                    .key(format!("via-mark-{id}"))
                    .label(format!("via {via}"))
                    .help(format!("via {via}"))
                    .h((size * layout::LINEHEIGHT).round())
                    .items_center()
                    .pr(0.25 * rem)
                    .child(rune::icon(&chrome::RELAY_ON, 0.75 * rem).color(dim())),
            );
        }
        if let Some(mark) = &item.mark {
            author = author.child(
                role_label(mark, size)
                    .font(layout.style(size, 650.))
                    .key(format!("author-role-{id}"))
                    .selectable_text(!action),
            );
        }
        author = author.child(
            label(&m.nick, size, 700., speaker_ink(&m.nick, m.mine))
                .font(layout.style(size, 700.))
                .key(format!("author-{id}"))
                .truncate()
                .help_when_truncated(&m.nick)
                .selectable_text(!action),
        );
        if action {
            author = author.inert().opacity(0.);
        } else if !m.mine || item.relay.is_some() {
            author = author.on_secondary_press(move |s: &mut Window, point, _| {
                if let Some(author) = s.author_target(id) {
                    s.overlay = Some(menus::Overlay::Author { id, author, point });
                }
            });
        }
        if let Some(via) = m.via.as_ref().filter(|_| compact) {
            author = author.child(
                label(format!("via {via}"), 0.75 * rem, 500., dim())
                    .key(format!("via-{id}"))
                    .selectable_text(!action)
                    .ml(0.4 * rem)
                    .pt(3.)
                    .truncate(),
            );
        }
    }
    let body = s
        .message_text(m, item, size, device, font)
        .key(format!("body-{id}"))
        .min_w(0.);
    let time = timestamp(
        m.ts,
        rem,
        item.actions.as_ref().is_some_and(|actions| !actions.save),
    );
    let entry = layout
        .render(
            time.key(format!("message-time-{id}"))
                .selectable_text(item.lead),
            author,
            body,
        )
        .key(format!("line-{id}"))
        .hover_group()
        .on_secondary_press(move |s: &mut Window, _, tx| s.show(Screen::Message(id), tx));
    s.paint_line(entry, m)
}

fn chat_list(key: &'static str) -> El {
    col()
        .key(key)
        .grow(1.)
        .min_h(0.)
        .hover_motion_within(rune::Anim::INSTANT, rune::Anim::INSTANT)
}

fn timeline(s: &Window, compact: bool, device: media::Device) -> El {
    let list = chat_list("timeline")
        .on_wheel(|s: &mut Window, wheel, _| {
            if !wheel.cancelled
                && !wheel.mods.ctrl
                && !wheel.mods.shift
                && wheel.dy.abs() > wheel.dx.abs()
            {
                s.paging.scroll(&mut s.chat, wheel.dy > 0.);
            }
            false
        })
        .on_layout_tx(|s: &mut Window, [_, top, _, height], tx| {
            s.timeline_top = top;
            s.timeline_height = height;
            s.show_mentions();
            tx.live_only();
        })
        .w_full()
        .scroll(ScrollSpec {
            stick_bottom: !s.away,
        })
        .on_scroll_tail_gap_if(layout::FOLLOWSLACKPX.next_down(), |s: &mut Window, far| {
            far && s.set_away(true)
        })
        .child(history::content(s, compact, device));
    let Some(handle) = s.handle.clone().filter(|_| s.away) else {
        return list;
    };
    let room = s.chat.active;
    list.on_scroll_offset(move |position| {
        if position.max[1] - position.offset[1] < layout::FOLLOWSLACKPX {
            handle.update_if(move |s, _| s.chat.active == room && s.set_away(false));
        }
    })
}

enum Dock {
    Channels,
    People,
}

impl Window {
    fn side_panels(&self, width: f32) -> layout::SidePanels {
        layout::side_panels(
            width / 16.,
            self.settings["hideChannels"] != true,
            self.settings["hidePeople"] != true,
            !matches!(self.chat.roster.state, RosterState::None),
        )
    }
}

fn view(s: &Window, cx: &mut Cx<Window>) -> El {
    cx.press_on_return();
    let appearance = (s.screen == Screen::Themes)
        .then(|| {
            s.chat
                .appearance(&s.look, s.form.picker.preview, cx.system_dark())
        })
        .flatten();
    let fonts = theme::use_theme(&s.look, cx.system_dark(), appearance.as_ref());
    // Rune reports a height only where its frame replaced the desktop's title bar.
    let bar = cx.chrome_insets();
    let strip = bar.height > 0.;
    let (width, height) = (cx.window_size().0, cx.window_size().1 - bar.height);
    if strip {
        cx.titlebar_height(titlebar::height(s.rem()));
        cx.caption_color(sidebar_colors().fg);
    }
    let outlined = strip && !cx.is_maximized() && !cx.is_full_screen();
    let framed = |body: El| {
        if !strip {
            return body;
        }
        let frame = col()
            .w_full()
            .h_full()
            .child(titlebar::view(s, bar, width))
            .child(body);
        if outlined {
            frame.child(titlebar::outline())
        } else {
            frame
        }
    };
    if !s.chatting() {
        return framed(s.gate((width, height)).h(height)).child(fonts);
    }
    let drawer = s.screen != Screen::None;
    let sides = s.side_panels(width);
    let channels = sides.channels == Placement::Dock;
    let people = sides.people == Placement::Dock;
    let transcript = width / s.rem()
        - if channels { layout::SIDEBAR } else { 0. }
        - if people { layout::PEOPLE } else { 0. };
    let compact = transcript < layout::TRANSCRIPT;
    let header = rune::memo(
        "header",
        (
            s.session,
            style_key(s.rem()),
            s.chat.header_version(),
            s.chat.roster_version(),
            sides.channels as u8,
            sides.people as u8,
        ),
        || chrome::header(s, sides).key("header"),
    );
    let mut main = col()
        .h_full()
        .min_w(0.0)
        .grow(1.0)
        .child(header)
        .child(el().w_full().h(1.0).fill(edge()));
    if let Some(banner) = &s.chat.banner {
        main = main.child(stage::banner(banner, s.rem()));
    }
    main = match &s.chat.stage {
        blabbrr_core::Stage::Conversation => {
            let suggestions = s.suggestions();
            let expanded = suggestions
                .as_ref()
                .is_some_and(|panel| !panel.options.is_empty());
            let device = media::Device {
                reduced_motion: cx.system_reduced_motion(),
                touch: cx.hover_none() || width < layout::SPLIT * s.rem(),
            };
            let mut chat = col()
                .key("transcript")
                .grow(1.)
                .min_h(0.)
                .w_full()
                .child(s.margin_scroll(timeline(s, compact, device)));
            chat = s.timeline_jumps(s.margin_bar(chat));
            if let Some((spot, callout)) = s.margin_spot().zip(s.margin_callout(compact)) {
                chat = chat.child(spot).child(callout);
            }
            if let Some(panel) = suggestions {
                chat = chat.child(mentions::popup(panel, transcript, height, s.rem()));
            }
            main.on_drop_files(|s: &mut Window, paths, _| s.drop_files(paths))
                .child(chat)
                .child(el().key("composer-border").w_full().h(1.0).fill(edge()))
                .child(composer::view(s, transcript, expanded).key("compose-area"))
        }
        blabbrr_core::Stage::Welcome {
            title,
            description,
            action,
        } => main.child(stage::welcome(
            title,
            description,
            action,
            width,
            transcript,
            s.rem(),
        )),
        blabbrr_core::Stage::Waiting => main.child(stage::blank(true)),
        blabbrr_core::Stage::Blank => main.child(stage::blank(false)),
    };
    let mut root = row()
        .w_full()
        .h(height)
        .fill(bg())
        .on_key_preview(Window::key)
        .on_key(Window::conversation_key)
        .on_button(|s: &mut Window, button, tx| match button {
            PointerButton::Back => s.travel(true, tx),
            PointerButton::Forward => s.travel(false, tx),
            _ => false,
        });
    if !drawer
        && s.chat.autobrr.is_none()
        && s.chat.upload.is_none()
        && sides.channels == Placement::Pane
        && s.overlay.is_none()
        && s.viewer.is_none()
    {
        root = root.on_wheel(Window::wheel_pane);
    }
    if channels {
        root = root
            .child(chrome::sidebar(s, !strip).key("sidebar"))
            .child(el().w(1.).h_full().fill(sidebar_colors().border))
    }
    let side = if drawer {
        s.side_overlay(width, sides, strip)
    } else {
        None
    };
    if let Some((offset, _)) = &side
        && *offset != 0.
    {
        main = main.w(width).pin(Some(*offset), Some(0.), None, Some(0.));
    }
    root = root.child(main.key("conversation"));
    if people && let Some(room) = s.chat.active {
        let menu = match &s.overlay {
            Some(menus::Overlay::Member {
                room,
                nick,
                point: None,
            }) => Some((room, nick)),
            _ => None,
        };
        let version = (
            s.session,
            style_key(s.rem()),
            room,
            s.chat.roster_version(),
            &s.people_filter,
            menu,
        );
        root = root.child(rune::memo("people-panel", version, || {
            chrome::people(s, room, chrome::PeoplePanel::Dock)
        }))
    }
    if let Some(panel) = appearance {
        root = root.child(s.appearance_panel(&panel, width, height))
    } else if let Some((_, panel)) = side {
        root = root.child(panel);
    } else if drawer {
        root = root.child(s.dialog(width, height, sides))
    }
    if !drawer
        && s.overlay.is_none()
        && let Some(prompt) = &s.chat.upload
    {
        root = root.child(s.upload_dialog(prompt, [width, height]));
    }
    if let Some(viewer) = s.viewer_layer(width, height) {
        root = root.child(viewer);
    }
    if let Some(region) = s.notices.view(width, s.rem()) {
        root = root.child(region);
    }
    s.overlay_layer(root, framed, width, height).child(fonts)
}

fn app() -> App<Window> {
    let saved = account::opening_settings();
    let opening = frame::Frame::opening(&saved);
    let app = App::new(AppSpec {
        fonts: theme::FONTS,
        poll: Some(|s: &mut Window, now, tx| {
            let permission = s.poll_permission(now, tx);
            let preview = s.poll_preview(now, tx);
            let copied = s.poll_copies(now, tx);
            let search = s.poll_search(now, tx);
            let zoom = s.poll_viewer(now, tx);
            s.poll_flash(now, tx);
            s.poll_notices(now, tx) || preview || copied || permission || search || zoom
        }),
        ..AppSpec::new("blabbrr", opening.size, Window::default, view)
    })
    .on_focus(Window::focus_changed)
    .on_visibility(|s, visible, _| {
        s.hidden = !visible;
        if !visible {
            s.save_frame();
        }
        if s.chat.auth == Auth::Open {
            s.chat.apply(json!({"op":"visibility","visible":visible}));
            s.read();
        } else if visible {
            s.recheck_versions();
        }
    })
    .on_power(|s, event, _| s.power_changed(event))
    .on_network_change(|s, _, _| {
        if s.chat.auth == Auth::Open {
            s.chat.apply(json!({"op":"network"}));
        } else {
            s.recheck_versions();
        }
    })
    .on_key_capture(Window::panel_shortcut)
    .maximized(opening.maximized)
    .on_window_geometry(Window::window_geometry)
    .on_close_request(Window::close_requested)
    .on_quit(|s, _| s.save_frame())
    .turn_scope(
        |_| {},
        |s| {
            s.refresh_tray();
            s.refresh_taskbar();
        },
    )
    .chrome(rune::Chrome {
        full_size_content: false,
        ..rune::Chrome::DEFAULT
    });
    let app = match titlebar::declared(&saved) {
        Some(titlebar) => app.titlebar(titlebar),
        None => app,
    };
    let handle = app.handle();
    if !cfg!(test) && account::demo().is_none() {
        account::notifications(handle.clone());
        presence::watch(handle.clone());
    }
    let state = handle.clone();
    app.on_window(move |window| {
        let window = window.clone();
        state.update(move |s, _| s.taskbar.attach(window));
    })
    .init(move || Window::initialize(handle, saved))
}

const APP_ID: &str = "org.autobrr.blabbrr";

fn main() {
    if env::args_os().nth(1).as_deref() == Some("--version".as_ref()) {
        print!("{}", version::text());
        return;
    }
    #[cfg(not(target_os = "macos"))]
    if env::args_os().nth(1).as_deref() == Some("--heic-licenses".as_ref()) {
        print!("{}", include_str!("../../../web/public/heic-licenses.txt"));
        return;
    }
    if env::args_os().nth(1).as_deref() == Some("--webp-licenses".as_ref()) {
        print!("{}", include_str!("../../../web/public/webp-licenses.txt"));
        return;
    }
    if env::args_os().nth(1).as_deref() == Some("--emoji-licenses".as_ref()) {
        print!("{}", include_str!("../../../web/public/emoji-licenses.txt"));
        return;
    }
    if env::args_os().nth(1).as_deref() == Some("--font-licenses".as_ref()) {
        print!("{}", theme::LICENSES);
        return;
    }
    rune::set_app_id(APP_ID);
    #[cfg(any(target_os = "linux", windows))]
    if !rune::is_headless() && account::demo().is_none() && !rune::single_instance(APP_ID) {
        return;
    }
    #[cfg(not(target_os = "macos"))]
    rune::set_app_icon(ICON).expect("bundled blabbrr icon");
    app().run();
}

#[cfg(test)]
mod tests;
