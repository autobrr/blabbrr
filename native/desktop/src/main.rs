#![forbid(unsafe_code)]

use blabbrr_core::{Chat, Event, Link, Message, NetworkDraft, SetupDraft, SojuLogin};
use chrono::{DateTime, Local};
use rune::{
    App, AppSpec, Color, Cursor, Cx, El, Key, KeyEvent, ScrollSpec, TextEdit, TextStyle, Tx, col,
    el, row, spacer, text, text_input,
};
use std::{collections::HashMap, env};

mod account;
mod appearance;
mod channel;
mod chrome;
mod conversation;
mod drawer;
mod media;
mod menus;
mod moderation;
mod networks;
mod palette;
mod rooms;
mod search;
mod settings;
mod theme;
mod topic;
use blabbrr_core::layout;
use drawer::*;
use serde_json::{Value, json};
use theme::*;

include!(concat!(env!("BLABBRR_BINDINGS"), "/desktop.rs"));

#[derive(Default)]
struct Window {
    chat: Chat,
    media: media::Media,
    handle: Option<rune::AppHandle<Window>>,
    connected: bool,
    demo: bool,
    session: u64,
    signing_out: Option<u64>,
    requesting_notifications: bool,
    success: Option<chrome::Success>,
    draft: TextEdit,
    cycle: Value,
    pointed: usize,
    dismissed: Option<String>,
    people_filter: TextEdit,
    drafts: HashMap<u64, (TextEdit, Option<u64>, String)>,
    away: bool,
    anchors: HashMap<u64, (u64, f32)>,
    timeline_top: f32,
    timeline_height: f32,

    focused: bool,
    form: Form,
    screen: Screen,
    overlay: Option<menus::Overlay>,
    ticket: u64,
    roster: Option<u64>,
    members: Value,
    settings: Value,
    folded: std::collections::HashSet<u64>,
    following_sort: rune_kit_core::SortableState,
    quiet_sort: rune_kit_core::SortableState,
    reply: Option<u64>,
    quote: String,
    prefix: String,
    plan_id: Option<u64>,
    expanded: std::collections::HashSet<u64>,
    version: u64,
}

impl Window {
    fn read(&mut self) {
        self.chat
            .read(!self.away && !self.chat.has_newer, self.focused);
    }
    fn receive(&mut self, event: Event, tx: &mut Tx) {
        let input = match event {
            Event::Response(id, result) => {
                if self.signing_out == Some(id) {
                    self.signing_out = None;
                    match result {
                        Ok(_) => self.sign_out(),
                        Err(reason) => {
                            if self.form.section == Some(layout::Section::Account) {
                                self.form.account.logout_error = reason;
                            } else {
                                self.chat.notice = reason;
                            }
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
            Event::Notice(reason) => {
                self.chat.notice = reason;
                return;
            }
            Event::Input(input) => input,
        };
        let previous = self.chat.active;
        let synced = self.chat.synced;
        let roster = self.chat.roster.clone();
        let Some(change) = self.chat.apply(input) else {
            return;
        };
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
        if let Some(menus::Overlay::Room { id, .. }) = self.overlay
            && !self.chat.channels.iter().any(|c| c.id == id && !c.closed)
        {
            self.overlay = None;
        }
        if let Some(cmd) = change.completed {
            if previous == Some(cmd.room) && self.draft.text == cmd.text {
                self.draft.clear();
                self.clear_reply();
            } else if self
                .drafts
                .get(&cmd.room)
                .is_some_and(|(draft, _, _)| draft.text == cmd.text)
            {
                self.drafts.remove(&cmd.room);
            }
        }
        for note in change.notifications {
            self.notify(note);
        }
        if change.preferences {
            self.invalidate_cards()
        }
        if !synced && self.chat.synced {
            self.persist();
            self.folded = items(&self.settings["folded"])
                .iter()
                .filter_map(Value::as_u64)
                .collect();
        }
        if previous != self.chat.active {
            self.switch(previous, tx)
        } else if roster != self.chat.roster {
            self.roster()
        }
        if change.media {
            self.load_media()
        }
        self.land(tx);
        self.read();
        tx.instant();
    }
    fn land(&mut self, tx: &mut Tx) {
        if !self.chat.loading
            && !self.chat.history_failed
            && let Some(id) = self.chat.target.take()
            && let Some(m) = self.chat.lines.iter().find(|m| m.id >= id)
        {
            tx.scroll_key_to(
                format!("msg-{}", m.id),
                self.timeline_height * layout::TARGETOFFSETRATIO,
            );
            self.away = true;
        }
    }
    fn switch(&mut self, previous: Option<u64>, tx: &mut Tx) {
        self.overlay = None;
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
        if let Some(id) = reply {
            self.start_reply(id, &quote, tx)
        }
        self.expanded.clear();
        self.members = Value::Null;
        self.roster = None;
        self.roster();
        let anchor = self.chat.active.and_then(|id| self.anchors.remove(&id));
        if self.chat.target.is_none() {
            if !self.chat.following
                && let Some((id, offset)) = anchor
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
        if self.chat.has_newer
            && let Some(id) = self.chat.active
        {
            self.chat.jump(id, None);
        }
        self.away = false;
        tx.scroll_to_bottom_instant("timeline");
        self.read();
    }
    fn submit(&mut self, tx: &mut Tx) {
        if self.chat.send_reply(
            &self.draft.text,
            self.reply.map(|id| (id, self.quote.clone())),
        ) && !self.chat.running
        {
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

fn line(s: &Window, m: &Message, item: &blabbrr_core::Row, compact: bool) -> El {
    let id = m.id;
    let when = DateTime::from_timestamp_millis(m.ts)
        .map(|d| d.with_timezone(&Local).format("%H:%M").to_string())
        .unwrap_or_default();
    let rem = s.rem();
    let size = if compact { rem } else { s.text_size() };
    let gap = if compact {
        layout::COMPACTGAP
    } else {
        layout::GAP
    } * rem;
    let mut entry = row()
        .key(format!("line-{id}-{compact}"))
        .w_full()
        .pl(layout::GUTTER * rem)
        .pr(layout::GUTTER * rem + gap)
        .hover_group()
        .pt(if !item.lead {
            1.
        } else if compact {
            10.
        } else {
            4.
        })
        .pb(1.)
        .gap(gap)
        .on_secondary_press(move |s: &mut Window, _, tx| s.show(Screen::Message(id), tx))
        .hover(hover());
    if m.highlight || s.chat.flash == Some(id) {
        entry = entry.fill(tint());
    }
    let time = label(when, 0.75 * rem, 400., dim()).pt(2.);
    let mut author = row().min_w(0.);
    if item.lead && m.kind != "action" {
        author = author.child(
            label(
                &item.author,
                size,
                700.,
                if m.mine {
                    foreground()
                } else {
                    nick_color(&m.nick)
                },
            )
            .key(format!("author-{id}"))
            .cursor(Cursor::Pointer)
            .on_press(move |s: &mut Window, tx: &mut Tx| s.person_from_message(id, tx))
            .truncate()
            .help_when_truncated(&m.nick)
            .selectable(true),
        );
        if let Some(via) = &m.via {
            author = author.child(
                label(format!(" via {via}"), 0.75 * rem, 500., dim())
                    .pt(3.)
                    .truncate(),
            );
        }
    }
    let body = s
        .message_text(m, item, size)
        .key(format!("body-{id}"))
        .min_w(0.);
    entry = if compact {
        let mut block = col().grow(1.).min_w(0.);
        if item.lead {
            block = block.child(row().gap(gap).child(author).child(time));
        }
        entry.child(block.child(body.w_full()))
    } else {
        let time = if item.lead {
            time
        } else {
            time.group_opacity(0., 1.)
        };
        entry
            .child(time.w(layout::TIME * rem))
            .child(author.w(layout::NICK * rem).justify_end())
            .child(body.grow(1.))
    };
    let original = m.text.clone();
    entry.child(
        row()
            .pin(None, Some(-0.7 * rem), Some(layout::GUTTER * rem), None)
            .group_opacity(0., 1.)
            .padding(2.)
            .gap(1.)
            .border(1., edge())
            .radius(8.)
            .fill(panel())
            .child(
                chrome::button(&format!("fast-reply-{id}"), "Reply", &chrome::REPLY)
                    .size(1.9 * rem, 1.9 * rem)
                    .on_press(move |s: &mut Window, tx: &mut Tx| s.start_reply(id, "auto", tx)),
            )
            .child(
                chrome::button(&format!("copy-{id}"), "Copy message text", &chrome::COPY)
                    .size(1.9 * rem, 1.9 * rem)
                    .on_press(move |_: &mut Window, tx: &mut Tx| tx.copy(&original)),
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
            s.chat.rows.len(),
            30.0,
            |s: &Window, i| format!("msg-{}", s.chat.lines[s.chat.rows[i].first].id).into(),
            move |s: &Window, i| s.render_row(i, compact),
        )
        .virtual_rows_version((s.version + s.chat.row_version()) * 2 + u64::from(compact))
        .virtual_rows_append_only()
        .on_visible_rows(|s: &mut Window, range| {
            s.media.visible = range.clone();
            s.load_media();
            if range.is_empty() || s.chat.history_failed {
                return false;
            }
            s.chat
                .near(range.start < 15, range.end + 8 >= s.chat.rows.len())
        });
    col()
        .key("timeline")
        .on_layout_tx(|s: &mut Window, [_, top, _, height], tx| {
            s.timeline_top = top;
            s.timeline_height = height;
            tx.live_only();
        })
        .grow(1.0)
        .min_h(0.0)
        .w_full()
        .scroll(ScrollSpec {
            stick_bottom: !s.away,
        })
        .scroll_anchor()
        .on_scroll_tail_gap_if(layout::FOLLOWSLACKPX.next_down(), |s: &mut Window, away| {
            let changed = s.away != away;
            s.away = away;
            if changed {
                s.read()
            }
            changed
        })
        .child(rows)
}

fn composer(s: &Window) -> El {
    let Some(channel) = s.chat.channel() else {
        return col();
    };
    let name = &channel.name;
    let id = channel.id;
    let network = channel.network;
    if s.chat.network().is_some_and(|n| n.phase == "stopped") {
        return group().padding(12.).child(hint("Disconnected")).child(
            action("connect", "Connect").on_press(move |s: &mut Window| {
                s.fetch(Call::Connect(network, true), Window::finish)
            }),
        );
    }
    if channel.closed {
        let command = format!("/join {name}");
        return group()
            .padding(12.)
            .child(hint(format!("You left {name}.")))
            .child(
                action("rejoin", "Join again").on_press(move |s: &mut Window| {
                    s.chat.command(id, &command);
                }),
            );
    }
    let placeholder = if channel.kind == "server" {
        "Type a command, like /join".to_owned()
    } else {
        format!("Message {name}")
    };
    let enabled = !s.chat.running && s.chat.link == Link::Live && !s.draft.text.trim().is_empty();
    let rem = s.rem();
    let mut send = chrome::button("send", "Send", &chrome::SEND)
        .size(2.75 * rem, 2.75 * rem)
        .radius(12.)
        .fill(if enabled { blue() } else { panel() });
    if enabled {
        send = send.on_press(Window::submit);
    } else {
        send = send.disabled(true).opacity(0.8);
    }
    let editor = text_input(&s.draft, TextStyle::new(rem, 400.))
        .key("composer")
        .label("Message")
        .placeholder(placeholder, dim())
        .color(foreground())
        .grow(1.0)
        .min_w(0.0)
        .min_h(2.75 * rem)
        .py(0.70 * rem)
        .px(0.80 * rem)
        .radius(12.)
        .fill(panel())
        .border(1.0, edge())
        .focus_border(blue())
        .autofocus()
        .on_edit(|s: &mut Window| {
            s.reset_completion();
            &mut s.draft
        })
        .on_submit(Window::submit);
    let editor = rune::auto_grow(editor, 1, 7).grow(1.).min_w(0.);
    let mut footer = s
        .composer_tools()
        .w_full()
        .gap(rem * 0.5)
        .px(layout::GUTTER * rem)
        .pt(0.5 * rem)
        .pb(0.6 * rem);
    for p in &s.chat.pending {
        let status = match p.status.as_str() {
            "failed" => p.error.as_deref().unwrap_or("Send unconfirmed"),
            "waiting" => "Waiting to retry…",
            "sent" => "Sent",
            _ => "Sending…",
        };
        let mut pending = row()
            .key(format!("pending-{}", p.tag))
            .w_full()
            .center_y()
            .gap(10.)
            .child(
                label(format!("{status}  {}", p.text), 13., 450., dim())
                    .grow(1.)
                    .truncate(),
            );
        if p.status == "failed" || p.status == "waiting" {
            let edit = p.clone();
            let retry = p.tag.clone();
            let discard = p.tag.clone();
            pending = pending
                .child(
                    action(&format!("edit-{}", p.tag), "Edit")
                        .on_press(move |s: &mut Window, tx: &mut Tx| s.edit_pending(&edit, tx)),
                )
                .child(
                    action(&format!("retry-{}", p.tag), "Retry")
                        .on_press(move |s: &mut Window| s.chat.retry(&retry)),
                )
                .child(
                    action(&format!("discard-{}", p.tag), "Discard")
                        .on_press(move |s: &mut Window| s.chat.discard(&discard)),
                );
        }
        footer = footer.child(pending);
    }
    if s.away || s.chat.has_newer {
        let jump = if s.chat.unseen > 0 {
            format!("{} new · Jump to latest", s.chat.unseen)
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
            .gap(rem * 0.5)
            .child(editor)
            .child(send),
    )
}

fn can_dock(width: f32, channels: bool) -> bool {
    width >= layout::ROOMY || (!channels && width >= layout::WIDE)
}

fn view(s: &Window, cx: &mut Cx<Window>) -> El {
    let appearance = (s.screen == Screen::Themes)
        .then(|| {
            s.chat
                .appearance(&s.settings, s.form.picker.preview, cx.system_dark())
        })
        .flatten();
    theme::use_theme(&s.settings, cx.system_dark(), appearance.as_ref());
    if !s.connected {
        return s.account();
    }
    let width = cx.window_size().0;
    let drawer = s.screen != Screen::None;
    let wide = width >= layout::WIDE * 16.;
    let channels = wide && s.settings["hideChannels"] != true;
    let can_dock = can_dock(width / 16., channels);
    let people = can_dock
        && !matches!(s.screen, Screen::Members(_))
        && s.settings["hidePeople"] != true
        && s.chat
            .channel()
            .is_some_and(|c| c.kind == "channel" && !c.closed);
    let transcript = width / s.rem()
        - if channels { layout::SIDEBAR } else { 0. }
        - if people { layout::PEOPLE } else { 0. };
    let compact = transcript < layout::TRANSCRIPT;
    let mut main = col()
        .h_full()
        .min_w(0.0)
        .grow(1.0)
        .child(chrome::header(s, can_dock, wide).key("header"))
        .child(el().w_full().h(1.0).fill(edge()));
    if s.chat.channel().is_some() {
        main = main
            .child(timeline(s, compact))
            .child(el().key("composer-border").w_full().h(1.0).fill(edge()))
            .child(composer(s).key("compose-area"));
    } else {
        let info = match s.chat.link {
            Link::Live => "Add a network to get started",
            _ => "Connecting…",
        };
        main = main.child(col().key("no-conversation").grow(1.0).center().child(label(
            info,
            15.0,
            500.0,
            dim(),
        )));
    }
    let mut root = row()
        .w_full()
        .h_full()
        .fill(bg())
        .on_key_preview(move |s: &mut Window, ev: &KeyEvent, tx: &mut Tx| s.key(ev, tx, width))
        .on_window_focus(|s: &mut Window, focused, _: &mut Tx| {
            s.focused = focused;
            s.read()
        });
    if channels {
        root = root
            .child(chrome::sidebar(s).key("sidebar"))
            .child(el().w(1.).h_full().fill(sidebar_colors().border))
    }
    root = root.child(main.key("conversation"));
    if people && let Some(room) = s.chat.active {
        root = root.child(chrome::people(s, room, chrome::PeoplePanel::Dock))
    }
    if let Some(panel) = appearance {
        root = root.child(s.appearance_panel(&panel, width, cx.window_size().1))
    } else if drawer {
        root = root.child(s.dialog(width, cx.window_size().1))
    }
    if let Some(success) = &s.success {
        root = root.child(success.view(width, s.rem()));
    }
    s.overlay_layer(root, width, cx.window_size().1)
}

fn app() -> App<Window> {
    let app = App::new(AppSpec {
        poll: Some(|s: &mut Window, now, tx| {
            let preview = s.poll_preview(now, tx);
            s.poll_success(now, tx) || preview
        }),
        ..AppSpec::new("blabbrr", (1140., 760.), Window::default, view)
    })
    .chrome(rune::Chrome {
        full_size_content: false,
        ..rune::Chrome::DEFAULT
    });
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
