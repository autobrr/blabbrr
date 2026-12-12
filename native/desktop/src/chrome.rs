use super::*;
use rune::{Icon, icon};

include!(concat!(env!("BLABBRR_BINDINGS"), "/icons.rs"));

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
pub fn shortcut(key: &str) -> String {
    if cfg!(target_os = "macos") {
        format!("⌘{key}")
    } else {
        format!("Ctrl {key}")
    }
}
pub fn dot(rem: f32) -> El {
    el().size(rem * 0.5, rem * 0.5)
        .radius(rem * 0.25)
        .fill(blue())
        .pin(None, Some(rem * 0.45), Some(rem * 0.45), None)
}
pub fn badge(value: &blabbrr_core::Badge, rem: f32) -> El {
    row()
        .min_w(1.35 * rem)
        .h(1.35 * rem)
        .px(0.4 * rem)
        .center()
        .radius(0.7 * rem)
        .label(value.title.clone())
        .fill(if value.mention { blue() } else { edge() })
        .child(label(
            &value.label,
            0.75 * rem,
            650.,
            if value.mention { bg() } else { foreground() },
        ))
}
fn icon_button(rem: f32, key: &str, title: &str, glyph: &'static Icon) -> El {
    let size = layout::ICONBUTTON * rem;
    button(key, title, glyph).size(size, size)
}
fn tool(rem: f32, key: &str, name: &str, glyph: &'static Icon, binding: &str) -> El {
    let ink = sidebar_colors().dim;
    let mut item = group()
        .key(key.to_owned())
        .role("button")
        .label(name.to_owned())
        .focusable(true)
        .py(layout::TOOLPAD * rem)
        .px(0.5 * rem)
        .gap(0.6 * rem)
        .radius(8.)
        .hover(hover())
        .cursor(Cursor::Pointer)
        .child(icon(glyph, 15.).color(ink))
        .child(
            text(name.to_owned())
                .font(
                    TextStyle::new(layout::TOOLTEXT * rem, 400.)
                        .lh(layout::TOOLTEXT * rem * layout::LINEHEIGHT),
                )
                .color(ink)
                .grow(1.)
                .min_w(0.)
                .truncate(),
        );
    if !binding.is_empty() {
        item = item.child(
            label(
                shortcut(binding),
                0.6875 * rem,
                400.,
                sidebar_colors().quiet,
            )
            .border(1., sidebar_colors().border)
            .px(0.3 * rem)
            .py(0.125 * rem)
            .radius(4.),
        )
    }
    item
}
pub fn sidebar(s: &Window) -> El {
    let rem = s.rem();
    let inset = layout::SIDEINSET * rem;
    let title_size = layout::BRANDSIZE * rem;
    let count = s.chat.sidebar.mentions;
    let mut mentions = tool(rem, "mentions", "Mentions", &AT, "").on_press(Window::mentions);
    if count > 0 {
        mentions = mentions.child(badge(
            &blabbrr_core::Badge {
                label: count.to_string(),
                title: format!("{count} mentions"),
                mention: true,
            },
            rem,
        ));
    }
    let mut list = col()
        .w(layout::SIDEBAR * rem - 1.)
        .h_full()
        .fill(sidebar_colors().bg)
        .px(inset)
        .pt(rem)
        .pb(inset)
        .gap(layout::SIDEGAP * rem)
        .child(
            text("blabbrr")
                .key("brand")
                .font(
                    TextStyle::new(title_size, 800.)
                        .lh(title_size)
                        .tracking(-0.02 * title_size),
                )
                .color(sidebar_colors().brand)
                .px(0.5 * rem),
        )
        .child(
            col()
                .gap(2.)
                .child(
                    tool(rem, "jump-to", "Jump to", &ARROW, "K")
                        .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Jump, tx)),
                )
                .child(
                    tool(rem, "search", "Search history", &FIND, "F")
                        .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Search, tx)),
                )
                .child(mentions),
        )
        .child(
            col()
                .key("rooms")
                .grow(1.)
                .min_h(0.)
                .scroll(ScrollSpec::default())
                .child(s.sidebar_rooms()),
        );
    if s.chat.link != Link::Live {
        list = list.child(
            hint(if s.chat.link == Link::Reconnecting {
                "Reconnecting…"
            } else {
                "Connecting…"
            })
            .key("connection-status"),
        )
    }
    list.child(
        group()
            .key("sidebar-tools")
            .gap(0.25 * rem)
            .child(
                tool(rem, "add-network", "Add a network", &PLUS, "")
                    .py(layout::TOOLPAD * rem + 1.)
                    .w(0.)
                    .grow(1.)
                    .border(1., sidebar_colors().border)
                    .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Add, tx)),
            )
            .child(
                icon_button(rem, "appearance", "Change the theme", &PALETTE)
                    .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Themes, tx)),
            )
            .child(
                icon_button(rem, "settings", "Settings", &GEAR)
                    .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Settings, tx)),
            ),
    )
}

pub fn header(s: &Window, can_dock: bool, wide: bool) -> El {
    let rem = s.rem();
    let hidden = !wide || s.settings["hideChannels"] == true;
    let mentions = s.chat.sidebar.mentions;
    let mut channels = icon_button(
        rem,
        "channels",
        if !wide {
            "Show networks and channels"
        } else if hidden {
            "Show the channel list"
        } else {
            "Hide the channel list"
        },
        if !wide {
            &MENU
        } else if hidden {
            &OPEN
        } else {
            &PANEL
        },
    );
    if hidden && mentions > 0 {
        channels = channels.child(dot(rem));
    }
    let mut head = group()
        .h(layout::HEADER * rem - 1.)
        .px(0.5 * rem)
        .gap(0.25 * rem)
        .child(channels.on_press(move |s: &mut Window, tx: &mut Tx| {
            if !wide {
                return s.show(Screen::Channels, tx);
            }
            s.settings["hideChannels"] = json!(s.settings["hideChannels"] != true);
            s.persist()
        }));
    let Some(c) = s.chat.channel() else {
        return head.child(heading("blabbrr"));
    };
    let room = c.id;
    let network = s.chat.network().map_or("", |n| n.name.as_str());
    let caption = &s.chat.sidebar.caption;
    let topic = c
        .topic
        .as_ref()
        .map_or_else(|| caption.to_owned(), |t| format!("{caption} · {}", t.text));
    head = head.child(
        col()
            .grow(1.)
            .min_w(0.)
            .gap(1.)
            .px(0.4 * rem)
            .key("details")
            .label("Conversation details")
            .role("button")
            .cursor(Cursor::Pointer)
            .child(
                label(
                    if c.kind == "server" { network } else { &c.name },
                    1.125 * rem,
                    750.,
                    foreground(),
                )
                .truncate(),
            )
            .child(
                label(&topic, 0.75 * rem, 400., dim())
                    .key("caption")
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
        let count = s.members["members"]
            .as_array()
            .map_or_else(|| "–".to_owned(), |list| list.len().to_string());
        head = head.child(
            icon_button(rem, "members", "Toggle people", &PEOPLE)
                .w(3.375 * rem)
                .gap(0.3 * rem)
                .child(label(count, 0.875 * rem, 400., dim()))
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
    let mut pings =
        icon_button(rem, "pings", "Show mentions of you", &AT).on_press(Window::mentions);
    if mentions > 0 {
        pings = pings.child(dot(rem));
    }
    head.child(
        icon_button(rem, "find", "Search history", &FIND)
            .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Search, tx)),
    )
    .child(pings)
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
