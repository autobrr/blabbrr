use super::*;
use rune::{Icon, icon};

macro_rules! glyph {
    ($id:ident,$body:literal) => {
        pub static $id:Icon=Icon{name:stringify!($id),view:24.,body:concat!(r#"<g fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round">"#,$body,"</g>")};
    };
}
glyph!(
    FIND,
    r#"<circle cx="10.5" cy="10.5" r="7.8"/><path d="m16.2 16.2 5 5"/>"#
);
glyph!(
    AT,
    r#"<circle cx="12" cy="12" r="4"/><path d="M16 8v5.5c0 4 6 3.4 6-1.5A10 10 0 1 0 16 21"/>"#
);
glyph!(ARROW, r#"<path d="M4 4v8q0 3 3 3h14m-6-6 6 6-6 6"/>"#);
glyph!(
    PANEL,
    r#"<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M9 3v18m7-12-3 3 3 3"/>"#
);
glyph!(CLOSE, r#"<path d="M6 6l12 12M18 6 6 18"/>"#);
glyph!(PLUS, r#"<path d="M4 12h16M12 4v16"/>"#);
glyph!(DOWN, r#"<path d="m6 9 6 6 6-6"/>"#);
glyph!(RIGHT, r#"<path d="m9 6 6 6-6 6"/>"#);
glyph!(
    PEOPLE,
    r#"<circle cx="9" cy="7" r="4"/><path d="M2 21v-2q0-4 4-4h6q4 0 4 4v2M16 3q6 4 0 8m3 4q3 1 3 6"/>"#
);
glyph!(
    MUTE,
    r#"<path d="M3 3l18 18M6 6c-2 4 0 8-3 11h14M10 4c4-2 8 2 8 6v3m-8 7q2 2 4 0"/>"#
);
glyph!(
    SEND,
    r#"<path d="M4 3q-2-1-1 2l3 7-3 7q-1 3 1 2l17-8q2-1 0-2zM6 12h7"/>"#
);
glyph!(
    GEAR,
    r#"<circle cx="12" cy="12" r="3"/><path d="M10 2h4l.6 2.6 2.2 1.3 2.5-.8 2 3.5-1.9 1.9v3l1.9 1.9-2 3.5-2.5-.8-2.2 1.3L14 22h-4l-.6-2.6-2.2-1.3-2.5.8-2-3.5 1.9-1.9v-3L2.7 8.6l2-3.5 2.5.8 2.2-1.3z"/>"#
);
glyph!(
    PALETTE,
    r#"<path d="M12 22a10 10 0 1 1 10-10q0 5-6 4h-2q-2 0-1 3 1 3-1 3Z"/><circle cx="7" cy="11" r=".8"/><circle cx="11" cy="7" r=".8"/><circle cx="16" cy="9" r=".8"/>"#
);
glyph!(REPLY, r#"<path d="m10 5-7 7 7 7M4 12h10q7 0 7 7"/>"#);
pub fn button(key: &str, title: &str, glyph: &'static Icon) -> El {
    row()
        .key(key.to_owned())
        .label(title.to_owned())
        .role("button")
        .cursor(Cursor::Pointer)
        .help(title.to_owned())
        .focusable(true)
        .size(36., 36.)
        .center()
        .hover(hover())
        .radius(8.)
        .child(icon(glyph, 16.).color(foreground()))
}
pub fn close() -> El {
    button("close", "Close", &CLOSE)
        .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx))
}
fn tool(key: &str, name: &str, glyph: &'static Icon, shortcut: &str) -> El {
    let ink = mix(panel(), foreground(), 0.84);
    let mut item = group()
        .key(key.to_owned())
        .role("button")
        .label(name.to_owned())
        .focusable(true)
        .h(28.)
        .px(8.)
        .gap(10.)
        .radius(8.)
        .hover(hover())
        .cursor(Cursor::Pointer)
        .child(icon(glyph, 15.).color(ink))
        .child(label(name, 15., 400., ink));
    if !shortcut.is_empty() {
        let key = if cfg!(target_os = "macos") {
            format!("⌘{shortcut}")
        } else {
            format!("Ctrl {shortcut}")
        };
        item = item.child(spacer()).child(
            label(key, 11., 400., dim())
                .border(1., edge())
                .px(5.)
                .py(2.)
                .radius(4.),
        )
    }
    item
}
pub fn sidebar(s: &Window) -> El {
    let mut list = col()
        .w(layout::SIDEBAR * s.rem() - 1.)
        .h_full()
        .fill(panel())
        .px(10.)
        .py(12.)
        .child(label("blabbrr", 25.6, 800., mix(blue(), dim(), 0.68)).px(8.))
        .child(
            col()
                .pt(12.)
                .gap(2.)
                .child(
                    tool("jump-to", "Jump to", &ARROW, "K")
                        .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Jump, tx)),
                )
                .child(
                    tool("search", "Search history", &FIND, "F")
                        .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Search, tx)),
                )
                .child(tool("mentions", "Mentions", &AT, "").on_press(Window::mentions)),
        )
        .child(
            col()
                .key("rooms")
                .pt(12.)
                .grow(1.)
                .min_h(0.)
                .scroll(ScrollSpec::default())
                .child(s.sidebar_rooms()),
        );
    if s.chat.link != Link::Live {
        list = list.child(hint(if s.chat.link == Link::Reconnecting {
            "Reconnecting…"
        } else {
            "Connecting…"
        }))
    }
    list.child(
        group()
            .gap(4.)
            .child(
                tool("add-network", "Add a network", &PLUS, "")
                    .w(163.)
                    .border(1., edge())
                    .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Add, tx)),
            )
            .child(
                button("appearance", "Theme", &PALETTE)
                    .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Themes, tx)),
            )
            .child(
                button("settings", "Settings", &GEAR)
                    .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Settings, tx)),
            ),
    )
}

pub fn header(s: &Window, can_dock: bool, wide: bool) -> El {
    let mut head = group()
        .h(layout::HEADER * s.rem() - 1.)
        .px(8.)
        .gap(4.)
        .child(button("channels", "Toggle channel list", &PANEL).on_press(
            move |s: &mut Window, tx: &mut Tx| {
                if !wide {
                    return s.show(Screen::Channels, tx);
                }
                s.settings["hideChannels"] = json!(s.settings["hideChannels"] != true);
                s.persist()
            },
        ));
    let Some(c) = s.chat.channel() else {
        return head.child(heading("blabbrr"));
    };
    let room = c.id;
    let network = s.chat.network().map_or("", |n| n.name.as_str());
    let topic = c
        .topic
        .as_ref()
        .map_or_else(|| network.to_owned(), |t| format!("{network} · {}", t.text));
    head = head.child(
        col()
            .grow(1.)
            .min_w(0.)
            .gap(1.)
            .px(6.)
            .key("details")
            .label("Conversation details")
            .role("button")
            .cursor(Cursor::Pointer)
            .child(
                label(
                    if c.kind == "server" { network } else { &c.name },
                    18.,
                    700.,
                    foreground(),
                )
                .truncate(),
            )
            .child(
                label(&topic, 12., 400., dim())
                    .truncate()
                    .help_when_truncated(&topic),
            )
            .on_press(move |s: &mut Window, tx: &mut Tx| s.show(Screen::Room(room), tx)),
    );
    if s.chat.history_failed {
        head = head.child(
            action("retry-history", "Retry history")
                .on_press(|s: &mut Window| s.chat.retry_history()),
        )
    }
    if c.kind == "channel" {
        let count = items(&s.members["members"]).len();
        head = head.child(
            button("members", "Toggle people", &PEOPLE)
                .w(54.)
                .gap(6.)
                .child(label(count.to_string(), 14., 400., dim()))
                .on_press(move |s: &mut Window, tx: &mut Tx| {
                    if can_dock {
                        s.settings["hidePeople"] = json!(s.settings["hidePeople"] != true);
                        s.persist()
                    } else {
                        s.show(Screen::Members(room), tx)
                    }
                }),
        );
    }
    head.child(button("find", "Search this conversation", &FIND).on_press(
        |s: &mut Window, tx: &mut Tx| {
            s.show(Screen::Search, tx);
            s.form.set("scope", "yes")
        },
    ))
    .child(button("pings", "Mentions", &AT).on_press(Window::mentions))
}

pub fn people(s: &Window) -> El {
    let field = text_input(&s.people_filter, TextStyle::new(16., 400.))
        .key("people-filter")
        .label("Find someone")
        .placeholder("Find someone", dim())
        .color(foreground())
        .grow(1.)
        .min_w(0.)
        .h(36.)
        .py(8.)
        .on_edit(|s: &mut Window| &mut s.people_filter);
    let room = s.chat.active.unwrap_or_default();
    col()
        .w(layout::PEOPLE * s.rem() - 1.)
        .h_full()
        .fill(bg())
        .child(
            group()
                .h(layout::HEADER * s.rem() - 1.)
                .px(12.)
                .gap(10.)
                .child(icon(&FIND, 17.).color(dim()))
                .child(field)
                .child(
                    button("close-people", "Hide the people list", &CLOSE).on_press(
                        |s: &mut Window| {
                            s.settings["hidePeople"] = json!(true);
                            s.persist()
                        },
                    ),
                ),
        )
        .child(el().w_full().h(1.).fill(edge()))
        .child(
            col()
                .key("people")
                .grow(1.)
                .min_h(0.)
                .scroll(ScrollSpec::default())
                .child(s.people_rows(room, &s.people_filter.text).padding(15.)),
        )
}
