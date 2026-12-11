#![forbid(unsafe_code)]

use blabbrr_core::{Chat, Event, Link, Message};
use chrono::{DateTime, Local};
use rune::{
    App, AppSpec, Color, Cursor, Cx, El, Key, KeyEvent, ScrollSpec, TextEdit, TextStyle, Tx, col,
    el, row, spacer, text, text_input,
};
use std::{collections::HashMap, env};

mod account;
mod chrome;
mod conversation;
mod drawer;
mod media;
mod networks;
mod rooms;
mod settings;
mod theme;
use blabbrr_core::Call;
use drawer::*;
use serde_json::{Value, json};
use theme::*;

#[derive(Default)]
struct Window {
    chat: Chat,
    media: media::Media,
    handle: Option<rune::AppHandle<Window>>,
    connected: bool,
    demo: bool,
    session: u64,
    signing_out: Option<u64>,
    head: u64,
    draft: TextEdit,
    people_filter: TextEdit,
    drafts: HashMap<u64, TextEdit>,
    away: bool,
    unseen: usize,
    unread_at: Option<u64>,
    row_stamp: (u64, usize),
    focused: bool,
    form: Form,
    screen: Screen,
    ticket: u64,
    roster: Option<u64>,
    members: Value,
    settings: Value,
    folded: std::collections::HashSet<u64>,
    reply: Option<u64>,
    quote: String,
    prefix: String,
    plan_id: Option<u64>,
    highlight: Option<u64>,
    expanded: std::collections::HashSet<u64>,
    rows: Vec<(usize, usize)>,
    version: u64,
}

impl Window {
    fn read(&mut self) {
        if self.focused && !self.away && self.screen == Screen::None {
            self.chat.mark_read()
        }
    }
    fn receive(&mut self, event: Event, tx: &mut Tx) {
        let failed_read = matches!(event, Event::Response(0, Err(_)));
        let initial = matches!(event, Event::Online(_)) && self.chat.link == Link::Connecting;
        let mut opened = None;
        let mut page = false;
        let mut refresh = false;
        match event {
            Event::Response(id, result) if id != 0 => {
                if self.signing_out == Some(id) {
                    self.signing_out = None;
                    match result {
                        Ok(_) => self.sign_out(),
                        Err(reason) => {
                            self.form.busy = None;
                            self.chat.notice = reason.clone();
                            self.form.error = reason
                        }
                    }
                } else if let Some(key) = self.media_response(id) {
                    self.save_card(key, result.unwrap_or_default())
                } else {
                    self.respond(id, result, tx);
                }
                return;
            }
            Event::LoginFailed(reason) => {
                self.sign_out();
                self.form.error = reason;
                return;
            }
            Event::Members(room) if Some(room) == self.chat.active => {
                self.roster();
                return;
            }
            Event::Reset => {
                self.unseen = 0;
                self.away = false;
                tx.scroll_to_bottom_instant("timeline")
            }
            Event::Online(ref snapshot) => {
                self.head = snapshot.head;
                self.persist();
                refresh = true
            }
            Event::Sent { opened: id, .. } => opened = id,
            Event::Incoming(ref m) => {
                self.notify(m);
                if Some(m.buffer) == self.chat.active
                    && (self.away || self.chat.has_newer)
                    && m.id > self.head
                {
                    self.unseen += 1
                }
                self.head = self.head.max(m.id);
            }
            Event::History { .. } => page = true,
            _ => {}
        }
        let media = matches!(
            &event,
            Event::Online(_) | Event::Preferences(_) | Event::Network(_) | Event::Buffer(_)
        );
        if matches!(&event, Event::Preferences(_) | Event::Online(_)) {
            self.invalidate_cards()
        }
        let previous = self.chat.active;
        self.chat.apply(event);
        if initial {
            if let Some(id) = self.settings["active"].as_u64()
                && self.chat.active != Some(id)
                && self.chat.channels.iter().any(|c| c.id == id && !c.closed)
            {
                self.chat.open(id)
            }
            self.folded = items(&self.settings["folded"])
                .iter()
                .filter_map(Value::as_u64)
                .collect();
        }
        if previous != self.chat.active {
            self.switch(previous, tx)
        } else if refresh {
            self.roster()
        }
        if let Some(id) = opened {
            self.open(id, tx)
        }
        let stamp = (self.chat.row_version(), self.chat.lines.len());
        if stamp != self.row_stamp {
            self.rebuild();
            self.row_stamp = stamp;
        }
        if media {
            self.load_media()
        }
        if page
            && !self.chat.loading
            && !self.chat.history_failed
            && let Some(id) = self.chat.target.take()
        {
            self.highlight = Some(id);
            if let Some(m) = self.chat.lines.iter().find(|m| m.id >= id) {
                tx.scroll_center_in_instant("timeline", format!("msg-{}", m.id));
                self.away = true;
            }
        }
        if !failed_read {
            self.read()
        }
        tx.instant();
    }
    fn switch(&mut self, previous: Option<u64>, tx: &mut Tx) {
        if let Some(previous) = previous {
            self.drafts
                .insert(previous, std::mem::take(&mut self.draft));
        }
        self.draft = self
            .chat
            .active
            .and_then(|v| self.drafts.remove(&v))
            .unwrap_or_default();
        self.settings["active"] = json!(self.chat.active);
        self.persist();
        self.unread_at = self.chat.read_marker();
        self.people_filter.clear();
        self.away = false;
        self.unseen = 0;
        self.highlight = None;
        self.clear_reply();
        self.expanded.clear();
        self.members = Value::Null;
        self.roster = None;
        self.roster();
        self.rebuild();
        tx.scroll_to_bottom_instant("timeline");
    }
    fn open(&mut self, id: u64, tx: &mut Tx) {
        let previous = self.chat.active;
        if previous != Some(id) {
            self.chat.open(id);
            self.switch(previous, tx)
        }
        self.show(Screen::None, tx);
    }
    fn jump(&mut self, room: u64, id: u64, tx: &mut Tx) {
        let previous = self.chat.active;
        self.chat.jump(room, Some(id));
        self.switch(previous, tx);
        self.show(Screen::None, tx);
    }
    fn latest(&mut self, tx: &mut Tx) {
        if self.chat.has_newer
            && let Some(id) = self.chat.active
        {
            self.chat.jump(id, None);
            self.rebuild()
        }
        self.highlight = None;
        self.away = false;
        self.unseen = 0;
        tx.scroll_to_bottom_instant("timeline");
        self.read();
    }
    fn submit(&mut self, tx: &mut Tx) {
        if self.chat.send_reply(
            &self.draft.text,
            self.reply.map(|id| (id, self.quote.clone())),
        ) {
            self.draft.clear();
            self.clear_reply();
            self.latest(tx);
        }
        tx.focus("composer", false);
    }
}
fn label(value: impl Into<String>, size: f32, weight: f32, color: Color) -> El {
    text(value.into())
        .font(TextStyle::new(size, weight))
        .color(color)
}

fn action(key: &str, title: &str) -> El {
    let primary = matches!(
        key,
        "login"
            | "create"
            | "save-network"
            | "save-password"
            | "save-words"
            | "import"
            | "discover"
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

fn line(s: &Window, m: &Message, compact: bool) -> El {
    let id = m.id;
    let when = DateTime::from_timestamp_millis(m.ts)
        .map(|d| d.with_timezone(&Local).format("%H:%M").to_string())
        .unwrap_or_default();
    let status = !matches!(m.kind.as_str(), "message" | "action" | "notice");
    let body = match m.kind.as_str() {
        "join" => "joined".to_owned(),
        "part" if m.text.is_empty() => "left".to_owned(),
        "part" => format!("left ({})", m.text),
        "quit" if m.text.is_empty() => "quit".to_owned(),
        "quit" => format!("quit ({})", m.text),
        "nick" => format!("is now {}", m.text),
        "mode" => format!("set {}", m.text),
        "kick" => format!("kicked {}", m.text),
        "topic" => format!("changed the topic to {}", m.text),
        _ => m.text.clone(),
    };
    let same = s.same_run(m);
    let mut entry = row()
        .w_full()
        .px(if compact { 10. } else { 14. })
        .hover_group()
        .py(if same { 2. } else { 4. })
        .gap(12.0)
        .hover(hover());
    if m.highlight || s.highlight == Some(id) {
        entry = entry.fill(tint());
    }
    if !compact {
        entry = entry.child(
            label(if same { String::new() } else { when }, 12.0, 450.0, dim())
                .pt(2.0)
                .w(44.0),
        );
    }
    entry
        .child(
            row()
                .w(if compact { 86. } else { 140. })
                .justify_end()
                .child(
                    label(
                        if same { String::new() } else { s.nick_label(m) },
                        s.text_size(),
                        650.0,
                        if m.mine {
                            foreground()
                        } else {
                            nick_color(&m.nick)
                        },
                    )
                    .cursor(Cursor::Pointer)
                    .on_press(move |s: &mut Window, tx: &mut Tx| s.person_from_message(id, tx))
                    .truncate()
                    .help_when_truncated(&m.nick)
                    .selectable(true),
                )
                .child(
                    if let Some(via) = &m.via
                        && !same
                    {
                        label(format!(" via {via}"), 11., 400., dim())
                            .pt(3.)
                            .truncate()
                    } else {
                        el().size(0., 0.)
                    },
                ),
        )
        .child(s.message_text(m, body, status).min_w(0.).grow(1.))
        .child(
            row()
                .group_opacity(0., 1.)
                .child(
                    chrome::button(&format!("fast-reply-{id}"), "Reply", &chrome::REPLY)
                        .size(24., 20.)
                        .on_press(move |s: &mut Window, tx: &mut Tx| s.start_reply(id, "auto", tx)),
                )
                .child(
                    label("•••", 11., 600., dim())
                        .key(format!("actions-{id}"))
                        .role("button")
                        .label("Message actions")
                        .cursor(Cursor::Pointer)
                        .px(3.)
                        .on_press(move |s: &mut Window, tx: &mut Tx| {
                            s.show(Screen::Message(id), tx)
                        }),
                ),
        )
}

fn timeline(s: &Window, compact: bool) -> El {
    let rows = col()
        .key("messages")
        .w_full()
        .py(8.0)
        .selection_group(true)
        .growth(rune::GrowthSpec::default())
        .virtual_rows(
            s.rows.len(),
            30.0,
            |s: &Window, i| format!("msg-{}", s.chat.lines[s.rows[i].0].id).into(),
            move |s: &Window, i| s.render_row(i, compact),
        )
        .virtual_rows_version(s.version)
        .virtual_rows_append_only()
        .on_visible_rows(|s: &mut Window, range| {
            s.media.visible = range.clone();
            s.load_media();
            if range.is_empty() || s.chat.history_failed {
                return false;
            }
            if range.end + 8 >= s.rows.len() && s.chat.load_newer() {
                return true;
            }
            range.start < 15 && s.chat.load_older()
        });
    col()
        .key("timeline")
        .grow(1.0)
        .min_h(0.0)
        .w_full()
        .scroll(ScrollSpec { stick_bottom: true })
        .scroll_anchor()
        .on_at_bottom_if(|s: &mut Window, at| {
            if at {
                s.unseen = 0;
            }
            let away = !at;
            let changed = s.away != away;
            s.away = away;
            if at {
                s.read()
            }
            changed
        })
        .child(rows)
}

fn composer(s: &Window) -> El {
    let name = s.chat.channel().map_or("", |c| c.name.as_str());
    let enabled =
        s.chat.link == Link::Live && s.chat.pending.is_none() && !s.draft.text.trim().is_empty();
    let mut send = chrome::button("send", "Send", &chrome::SEND)
        .size(44., 44.)
        .radius(12.)
        .fill(if enabled { blue() } else { panel() });
    if enabled {
        send = send.on_press(Window::submit);
    } else {
        send = send.disabled(true).opacity(0.8);
    }
    let editor = text_input(&s.draft, TextStyle::new(16., 400.))
        .key("composer")
        .label("Message")
        .placeholder(format!("Message {name}"), dim())
        .color(foreground())
        .grow(1.0)
        .min_w(0.0)
        .h(44.0)
        .py(13.0)
        .px(13.0)
        .radius(12.)
        .fill(panel())
        .border(1.0, edge())
        .focus_border(blue())
        .autofocus()
        .on_edit(|s: &mut Window| &mut s.draft)
        .on_submit(Window::submit);
    let mut footer = s.composer_tools().w_full().gap(8.0).px(14.).py(9.);
    if let Some(p) = &s.chat.pending {
        let room = s
            .chat
            .channels
            .iter()
            .find(|c| c.id == p.room)
            .map_or("", |c| c.name.as_str());
        let status = if p.failed {
            "Send unconfirmed"
        } else {
            "Sending…"
        };
        let mut pending = row().key("pending").w_full().center_y().gap(10.0).child(
            label(
                format!(
                    "{status}  {room}  {}",
                    if p.text.starts_with('/') {
                        "Command"
                    } else {
                        &p.text
                    }
                ),
                13.0,
                450.0,
                dim(),
            )
            .grow(1.0)
            .truncate(),
        );
        if p.failed {
            pending = pending
                .child(action("edit", "Edit").on_press(Window::edit_pending))
                .child(action("retry", "Retry").on_press(|s: &mut Window| s.chat.retry()))
                .child(
                    action("discard", "Discard").on_press(|s: &mut Window| s.chat.pending = None),
                );
        }
        footer = footer.child(pending);
    }
    if s.chat.partial {
        footer = footer.child(label(
            "Only part of your message was sent.",
            13.0,
            500.0,
            dim(),
        ));
    }
    if s.away || s.chat.has_newer {
        let jump = if s.unseen > 0 {
            format!("{} new · Jump to latest", s.unseen)
        } else {
            "Jump to latest".into()
        };
        footer = footer.child(
            row()
                .w_full()
                .justify_end()
                .child(action("jump", &jump).on_press(Window::latest)),
        )
    }
    footer.child(
        row()
            .key("compose-row")
            .w_full()
            .center_y()
            .gap(8.)
            .child(editor)
            .child(send),
    )
}

fn view(s: &Window, cx: &mut Cx<Window>) -> El {
    theme::use_theme(&s.settings);
    if !s.connected {
        return s.account();
    }
    let width = cx.window_size().0;
    let drawer = s.screen != Screen::None;
    let channels = s.settings["hideChannels"] != true;
    let can_dock = width >= 1088. || (!channels && width >= 832.);
    let people = can_dock
        && s.settings["hidePeople"] != true
        && s.chat.channel().is_some_and(|c| c.kind == "channel");
    let compact = width < 832.;
    let mut main = col()
        .h_full()
        .min_w(0.0)
        .grow(1.0)
        .child(chrome::header(s, can_dock))
        .child(el().w_full().h(1.0).fill(edge()));
    if s.chat.link != Link::Refused && s.chat.channel().is_some() {
        main = main
            .child(timeline(s, compact))
            .child(el().w_full().h(1.0).fill(edge()))
            .child(composer(s));
    } else {
        let info = match s.chat.link {
            Link::Refused => "Sign in again",
            Link::Live => "Add a network to get started",
            _ => "Connecting…",
        };
        main = main.child(
            col()
                .grow(1.0)
                .center()
                .child(label(info, 15.0, 500.0, dim())),
        );
    }
    let mut root = row()
        .w_full()
        .h_full()
        .fill(bg())
        .on_key_preview(Window::key)
        .on_window_focus(|s: &mut Window, focused, _: &mut Tx| {
            s.focused = focused;
            s.read()
        });
    if channels {
        root = root
            .child(chrome::sidebar(s).key("sidebar"))
            .child(el().w(1.).h_full().fill(edge()))
    }
    root = root.child(main.key("conversation"));
    if people {
        root = root
            .child(el().w(1.).h_full().fill(edge()))
            .child(chrome::people(s).key("people-panel"))
    }
    if drawer {
        root = root.child(s.dialog(width, cx.window_size().1))
    }
    root
}

fn app() -> App<Window> {
    let app = App::new(AppSpec::new(
        "blabbrr",
        (1140., 760.),
        Window::default,
        view,
    ));
    let app = app.on_close_request(|s: &mut Window, tx: &mut Tx| {
        if s.connected && s.settings["background"] == true {
            s.focused = false;
            tx.minimize();
            rune::CloseResponse::Defer
        } else {
            rune::CloseResponse::Close
        }
    });
    let handle = app.handle();
    if !cfg!(test) && env::var_os("BLABBRR_DEMO_PASSWORD").is_none() {
        account::notifications(handle.clone())
    }
    app.init(move || Window::initialize(handle))
}

fn main() {
    app().run();
}

#[cfg(test)]
mod tests;
