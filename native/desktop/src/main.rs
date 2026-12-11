#![forbid(unsafe_code)]

use blabbrr_core::{Chat, Event, Link, Message};
use chrono::{DateTime, Local};
use rune::{
    App, AppSpec, Color, Cursor, Cx, El, Key, KeyEvent, ScrollSpec, TextEdit, TextStyle, Tx, col,
    el, row, spacer, text, text_input,
};
use std::{collections::HashMap, env};

fn bg() -> Color {
    Color::srgb(0x101010)
}
fn panel() -> Color {
    Color::srgb(0x171717)
}
fn edge() -> Color {
    Color::srgb(0x2b2b2b)
}
fn foreground() -> Color {
    Color::srgb(0xe8e8e8)
}
fn dim() -> Color {
    Color::srgb(0xa4a4a4)
}
fn blue() -> Color {
    Color::srgb(0x80aaff)
}
fn hover() -> Color {
    Color::srgb(0x242424)
}

#[derive(Default)]
struct Window {
    chat: Chat,
    draft: TextEdit,
    drafts: HashMap<u64, TextEdit>,
    away: bool,
    unseen: usize,
}

impl Window {
    fn receive(&mut self, event: Event, tx: &mut Tx) {
        let incoming = matches!(&event, Event::Incoming(m) if Some(m.buffer) == self.chat.active);
        if matches!(event, Event::Reset) {
            self.unseen = 0;
            self.away = false;
            tx.scroll_to_bottom_instant("timeline");
        }
        let old_len = self.chat.lines.len();
        self.chat.apply(event);
        if self.away && incoming && self.chat.lines.len() > old_len {
            self.unseen += 1;
        }
        tx.instant();
    }

    fn open(&mut self, id: u64, tx: &mut Tx) {
        if self.chat.active != Some(id) {
            if let Some(previous) = self.chat.active {
                self.drafts
                    .insert(previous, std::mem::take(&mut self.draft));
            }
            self.draft = self.drafts.remove(&id).unwrap_or_default();
            self.chat.open(id);
            self.away = false;
            self.unseen = 0;
        }
        tx.instant();
        tx.focus("composer", false);
    }

    fn submit(&mut self, tx: &mut Tx) {
        if self.chat.send(&self.draft.text) {
            self.draft.clear();
            tx.scroll_to_bottom_instant("timeline");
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
        .fill(Color::srgb(0x202b40))
        .hover(Color::srgb(0x2c3c59))
        .child(label(title, 13.0, 600.0, blue()))
}

fn sidebar(s: &Window, compact: bool) -> El {
    let logo = row()
        .center()
        .size(30.0, 30.0)
        .gap(3.0)
        .radius(8.0)
        .fill(blue())
        .children([9.0, 18.0, 13.0, 7.0].map(|h| el().size(3.0, h).radius(1.5).fill(bg())));
    let mut rooms = col().w_full().gap(3.0);
    for channel in &s.chat.channels {
        let id = channel.id;
        let selected = Some(id) == s.chat.active;
        let fg = if selected { blue() } else { dim() };
        rooms = rooms.child(
            row()
                .key(format!("room-{id}"))
                .role("button")
                .label(channel.name.clone())
                .focusable(true)
                .cursor(Cursor::Pointer)
                .w_full()
                .h(36.0)
                .center_y()
                .gap(10.0)
                .px(12.0)
                .radius(7.0)
                .fill(if selected {
                    Color::srgb(0x222d40)
                } else {
                    panel()
                })
                .hover(if selected {
                    Color::srgb(0x26334b)
                } else {
                    hover()
                })
                .child(label("#", 17.0, 500.0, fg))
                .child(
                    label(
                        channel.name.trim_start_matches('#'),
                        14.0,
                        550.0,
                        if selected { Color::WHITE } else { foreground() },
                    )
                    .truncate(),
                )
                .on_press(move |s: &mut Window, tx: &mut Tx| s.open(id, tx)),
        );
    }
    let (status, color) = match s.chat.link {
        Link::Live => ("Connected", Color::srgb(0x56ce91)),
        Link::Reconnecting => ("Reconnecting…", Color::srgb(0xf2bc63)),
        Link::Connecting => ("Connecting…", dim()),
        Link::Refused => ("Offline", Color::srgb(0xff8686)),
    };
    col()
        .w(if compact { 165.0 } else { 220.0 })
        .h_full()
        .fill(panel())
        .child(
            row()
                .h(66.0)
                .px(18.0)
                .center_y()
                .gap(10.0)
                .child(logo)
                .child(label("blabbrr", 21.0, 750.0, foreground())),
        )
        .child(el().w_full().h(1.0).fill(edge()))
        .child(
            col()
                .padding(12.0)
                .gap(8.0)
                .child(
                    label(s.chat.network.name.to_uppercase(), 11.5, 700.0, dim())
                        .px(10.0)
                        .pt(10.0),
                )
                .child(rooms),
        )
        .child(spacer())
        .child(el().w_full().h(1.0).fill(edge()))
        .child(
            row()
                .h(74.0)
                .px(20.0)
                .gap(10.0)
                .center_y()
                .child(el().size(9.0, 9.0).radius(4.5).fill(color))
                .child(
                    col()
                        .gap(2.0)
                        .child(label(&s.chat.network.nick, 14.0, 600.0, foreground()))
                        .child(label(status, 12.0, 450.0, dim())),
                ),
        )
}

fn nick_color(nick: &str) -> Color {
    let palette = [
        0x9bb5ff, 0xe9a1e6, 0xa4d181, 0xeac575, 0x76d7ca, 0xb9a6ff, 0xffad79, 0x75ccf8,
    ];
    let hash = nick
        .bytes()
        .fold(0usize, |n, c| n.wrapping_mul(31).wrapping_add(c as usize));
    Color::srgb(palette[hash % palette.len()])
}

fn line(m: &Message, compact: bool) -> El {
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
    let mut entry = row()
        .w_full()
        .px(if compact { 10.0 } else { 20.0 })
        .py(5.0)
        .gap(12.0)
        .hover(Color::srgb(0x1b1b1b));
    if m.highlight {
        entry = entry.fill(Color::srgb(0x1c273b));
    }
    if !compact {
        entry = entry.child(label(when, 12.0, 450.0, dim()).pt(2.0).w(44.0));
    }
    entry
        .child(
            row().w(112.0).justify_end().child(
                label(&m.nick, 14.0, 650.0, nick_color(&m.nick))
                    .truncate()
                    .help_when_truncated(&m.nick)
                    .selectable(true),
            ),
        )
        .child(
            label(body, 14.0, 400.0, if status { dim() } else { foreground() })
                .min_w(0.0)
                .grow(1.0)
                .wrap()
                .selectable(true),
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
            s.chat.lines.len(),
            30.0,
            |s: &Window, i| format!("msg-{}", s.chat.lines[i].id).into(),
            move |s: &Window, i| line(&s.chat.lines[i], compact),
        )
        .virtual_rows_version(s.chat.row_version())
        .virtual_rows_append_only()
        .on_visible_rows(|s: &mut Window, range| {
            !range.is_empty() && range.start < 15 && !s.chat.history_failed && s.chat.load_older()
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
            changed
        })
        .child(rows)
}

fn header(s: &Window) -> El {
    let channel = s.chat.channel();
    let name = channel.map_or("blabbrr", |c| c.name.as_str());
    let topic = channel
        .and_then(|c| c.topic.as_ref())
        .map_or("", |t| t.text.as_str());
    let mut head = row().w_full().h(66.0).px(20.0).gap(12.0).center_y().child(
        col()
            .min_w(0.0)
            .grow(1.0)
            .gap(3.0)
            .child(label(name, 17.0, 650.0, foreground()))
            .child(
                label(topic, 12.5, 400.0, dim())
                    .truncate()
                    .help_when_truncated(topic),
            ),
    );
    if s.chat.history_failed {
        head = head.child(
            action("retry-history", "Retry history").on_press(|s: &mut Window| {
                s.chat.load_older();
            }),
        );
    } else if s.chat.loading {
        head = head.child(label("Loading history…", 13.0, 450.0, dim()).key("loading"));
    }
    if s.away {
        let jump = if s.unseen == 0 {
            "Jump to latest".to_owned()
        } else {
            format!("{} new · Jump to latest", s.unseen)
        };
        head = head.child(
            action("jump", &jump)
                .on_press(|_: &mut Window, tx: &mut Tx| tx.scroll_to_bottom_instant("timeline")),
        );
    }
    head
}

fn composer(s: &Window) -> El {
    let name = s.chat.channel().map_or("", |c| c.name.as_str());
    let enabled =
        s.chat.link == Link::Live && s.chat.pending.is_none() && !s.draft.text.trim().is_empty();
    let mut send = action("send", "Send");
    if enabled {
        send = send.on_press(Window::submit);
    } else {
        send = send.disabled(true).opacity(0.55);
    }
    let editor = text_input(&s.draft, TextStyle::new(14.0, 400.0))
        .key("composer")
        .label("Message")
        .placeholder(format!("Message {name}"), dim())
        .color(foreground())
        .grow(1.0)
        .min_w(0.0)
        .h(44.0)
        .py(13.0)
        .px(13.0)
        .radius(9.0)
        .fill(panel())
        .border(1.0, edge())
        .focus_border(blue())
        .autofocus()
        .on_edit(|s: &mut Window| &mut s.draft)
        .on_submit(Window::submit);
    let mut footer = col().w_full().gap(8.0).px(18.0).py(15.0);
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
            label(format!("{status}  {room}  {}", p.text), 13.0, 450.0, dim())
                .grow(1.0)
                .truncate(),
        );
        if p.failed {
            pending = pending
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
    footer.child(
        row()
            .key("compose-row")
            .w_full()
            .center_y()
            .gap(12.0)
            .child(editor)
            .child(send),
    )
}

fn view(s: &Window, cx: &mut Cx<Window>) -> El {
    let compact = cx.window_size().0 < 840.0;
    let mut main = col()
        .h_full()
        .min_w(0.0)
        .grow(1.0)
        .child(header(s))
        .child(el().w_full().h(1.0).fill(edge()));
    if s.chat.link != Link::Refused && s.chat.channel().is_some() {
        main = main
            .child(timeline(s, compact))
            .child(el().w_full().h(1.0).fill(edge()))
            .child(composer(s));
    } else {
        let info = match s.chat.link {
            Link::Refused => "Couldn’t sign in. Restart the demo.",
            Link::Live => "No channels",
            _ => "Connecting to the demo…",
        };
        main = main.child(
            col()
                .grow(1.0)
                .center()
                .child(label(info, 15.0, 500.0, dim())),
        );
    }
    row()
        .w_full()
        .h_full()
        .fill(bg())
        .on_key(|_: &mut Window, ev: &KeyEvent, tx: &mut Tx| {
            match ev.key {
                Key::PageUp => tx.scroll_page("timeline", -1),
                Key::PageDown => tx.scroll_page("timeline", 1),
                _ => return false,
            }
            true
        })
        .child(sidebar(s, compact))
        .child(el().w(1.0).h_full().fill(edge()))
        .child(main)
}

fn app() -> App<Window> {
    let app = App::new(AppSpec::new(
        "blabbrr",
        (1140.0, 760.0),
        Window::default,
        view,
    ));
    let handle = app.handle();
    let password =
        env::var("BLABBRR_DEMO_PASSWORD").expect("Start the local demo with make rune-demo");
    let port =
        env::var("BLABBRR_DEMO_PORT").map_or(7495, |s| s.parse().expect("Invalid demo port"));
    app.init(move || Window {
        chat: Chat::demo(port, password, move |event| {
            handle.update(move |s, tx| s.receive(event, tx));
        }),
        ..Window::default()
    })
}

fn main() {
    app().run();
}

#[cfg(test)]
mod tests;
