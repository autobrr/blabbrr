use super::*;
use rune::{Icon, icon};

macro_rules! glyph {
    ($id:ident,$body:expr) => {
        pub static $id: Icon = Icon {
            name: stringify!($id),
            view: 24.,
            body: $body,
        };
    };
}
blabbrr_core::each_glyph!(glyph);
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
        .child(
            button(
                "channels",
                "Toggle channel list",
                if !wide {
                    &MENU
                } else if s.settings["hideChannels"] == true {
                    &OPEN
                } else {
                    &PANEL
                },
            )
            .on_press(move |s: &mut Window, tx: &mut Tx| {
                if !wide {
                    return s.show(Screen::Channels, tx);
                }
                s.settings["hideChannels"] = json!(s.settings["hideChannels"] != true);
                s.persist()
            }),
        );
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
    if c.kind == "channel" && !c.closed {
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
