use super::*;
use rune::{Icon, icon};

include!(concat!(env!("BLABBRR__BINDINGS"), "/icons.rs"));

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
pub fn sidebar_badge(value: &blabbrr_core::Badge, rem: f32) -> El {
    badge(value, rem, sidebar_colors().border)
}
pub fn badge(value: &blabbrr_core::Badge, rem: f32, border: Color) -> El {
    let fill = if value.mention { primary() } else { border };
    row()
        .min_w(1.35 * rem)
        .h(1.35 * rem)
        .px(0.4 * rem)
        .center()
        .radius(radius_xl(rem))
        .label(value.title.clone())
        .fill(fill)
        .child(
            text(value.label.clone())
                .font(TextStyle::new(0.75 * rem, 650.).lh(1.35 * rem))
                .color(contrast_text(fill)),
        )
}
fn icon_button(rem: f32, key: &str, title: &str, glyph: &'static Icon) -> El {
    let size = layout::ICONBUTTON * rem;
    button(key, title, glyph).size(size, size)
}
fn tool(rem: f32, key: &str, name: &str, glyph: &'static Icon, binding: Option<char>) -> El {
    let ink = sidebar_colors().dim;
    let mut item = group()
        .key(key.to_owned())
        .role("button")
        .label(name.to_owned())
        .focusable(true)
        .py(layout::TOOLPAD * rem)
        .px(0.5 * rem)
        .gap(0.6 * rem)
        .radius(radius_lg(rem))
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
    if let Some(binding) = binding {
        item = item.child(
            label(
                shortcut(&binding.to_string()),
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
pub fn radios(key: &str, name: &str) -> El {
    row()
        .key(key.to_owned())
        .role("radiogroup")
        .label(name)
        .focus_group()
        .no_focus_follows()
}

pub fn radio(key: &str, name: &str, active: bool) -> El {
    row()
        .key(key.to_owned())
        .role("radio")
        .label(name)
        .checked(active)
        .focusable(true)
        .focus_selected(active)
}

pub fn plain_radio(key: &str, name: &str, active: bool, rem: f32) -> El {
    let unit = layout::SPACING * rem;
    let ink = if active { foreground() } else { dim() };
    radio(key, name, active)
        .center_y()
        .h(8. * unit)
        .min_w(0.)
        .px(unit)
        .gap(2. * unit)
        .radius(radius_md(rem))
        .hover_group_pointer()
        .cursor(Cursor::Pointer)
        .child(
            el().key(format!("{key}-marker"))
                .size(3.5 * unit, 3.5 * unit)
                .radius(1.75 * unit)
                .border(if active { unit } else { 1. }, ink)
                .group_border(foreground()),
        )
        .child(
            text(name.to_owned())
                .key(format!("{key}-label"))
                .font(
                    Typeface::default()
                        .style(layout::TEXTSM * rem, layout::MEDIUM)
                        .lh(5. * unit),
                )
                .color(ink)
                .group_color(foreground())
                .min_w(0.)
                .truncate(),
        )
}

pub fn segment_corners(rem: f32, index: usize, count: usize) -> [f32; 4] {
    let radius = radius_md(rem);
    let left = if index == 0 { radius } else { 0. };
    let right = if index + 1 == count { radius } else { 0. };
    [left, right, right, left]
}

pub enum Segment {
    Search(Option<&'static Icon>),
    Scheme(&'static Icon, Typeface),
    Preference,
    Quote,
    Moderation,
}

impl Segment {
    pub fn render(
        self,
        key: &str,
        name: &str,
        active: bool,
        rem: f32,
        i: usize,
        count: usize,
    ) -> El {
        let unit = layout::SPACING * rem;
        let corners = if matches!(self, Self::Moderation) {
            [radius_md(rem); 4]
        } else {
            segment_corners(rem, i, count)
        };
        let search = matches!(self, Self::Search(_));
        let ink = if active {
            selection_ink()
        } else if matches!(self, Self::Quote) {
            blue()
        } else if search {
            mix(bg(), foreground(), layout::MSGDIM)
        } else {
            foreground()
        };
        let hover_ink = if active || !search {
            selection_ink()
        } else {
            dim()
        };
        let mut item = radio(key, name, active)
            .corners(corners)
            .min_w(0.)
            .h_full()
            .center()
            .hover_group_pointer()
            .cursor(Cursor::Pointer)
            .fill(if active {
                selection()
            } else {
                Color::TRANSPARENT
            })
            .hover_fill(if active || !search {
                selection()
            } else {
                muted()
            });
        let start = if i == 0 { 1. } else { 0. };
        if matches!(self, Self::Scheme(..) | Self::Preference | Self::Quote) {
            item = item.border_sides([1., 1., 1., start], input_edge());
        }
        if matches!(self, Self::Scheme(..) | Self::Preference) {
            item = item.w(0.).grow(1.);
        }
        match self {
            Self::Search(None) => item = item.px(unit).gap(2. * unit),
            Self::Search(Some(glyph)) | Self::Scheme(glyph, _) => {
                item = item
                    .px(3. * unit)
                    .gap(if search { 2. * unit } else { 1.5 * unit })
                    .child(icon(glyph, 4. * unit).color(ink).group_color(hover_ink));
            }
            Self::Preference => item = item.px(1.5 * unit),
            Self::Quote => item = item.pl(3. * unit + start).pr(3. * unit + 1.),
            Self::Moderation => {
                item = item
                    .h(9. * unit)
                    .px(3. * unit + 1.)
                    .border(1., if active { ring() } else { edge() });
            }
        }
        let font = match self {
            Self::Scheme(_, font) => font,
            _ => Typeface::default(),
        };
        item.child(
            text(name.to_owned())
                .font(
                    font.style(layout::TEXTSM * rem, layout::MEDIUM)
                        .lh(5. * unit),
                )
                .color(ink)
                .group_color(hover_ink)
                .min_w(0.)
                .truncate(),
        )
    }
}

pub fn brand(rem: f32, ink: Color) -> El {
    let size = layout::BRANDSIZE * rem;
    row()
        .center_y()
        .gap(0.25 * size)
        .child(media::bunny(size))
        .child(
            text("blabbrr")
                .key("brand")
                .font(theme::brand(size).lh(size).tracking(-0.02 * size))
                .color(ink),
        )
}

/// `jump` leaves the Jump to row out where the title bar already offers it.
pub fn sidebar(s: &Window, jump: bool) -> El {
    let rem = s.rem();
    let inset = layout::SIDEINSET * rem;
    let count = s.chat.sidebar.mentions;
    let mut mentions =
        tool(rem, "mentions", layout::TOOL_MENTIONS, &AT, None).on_press(Window::mentions);
    if count > 0 {
        mentions = mentions.child(sidebar_badge(
            &blabbrr_core::Badge {
                label: count.to_string(),
                title: if count == 1 {
                    "1 mention".into()
                } else {
                    format!("{count} mentions")
                },
                mention: true,
            },
            rem,
        ));
    }
    let mut list = col()
        .role("navigation")
        .label(layout::GROUP_SIDEBAR)
        .w(layout::SIDEBAR * rem - 1.)
        .h_full()
        .fill(sidebar_colors().bg)
        .px(inset)
        .pt(rem)
        .pb(inset)
        .gap(layout::SIDEGAP * rem)
        .child(brand(rem, sidebar_colors().brand).px(0.5 * rem))
        .child(
            col()
                .gap(2.)
                .children(jump.then(|| {
                    tool(rem, "jump-to", "Jump to", &ARROW, Some(layout::JUMP_KEY))
                        .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Jump, tx))
                }))
                .child(
                    tool(
                        rem,
                        "search",
                        layout::TOOL_SEARCH,
                        &FIND,
                        Some(layout::SEARCH_KEY),
                    )
                    .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Search, tx)),
                )
                .child(mentions)
                .child(el().h(1.).fill(sidebar_colors().border).pin(
                    Some(0.),
                    None,
                    Some(0.),
                    Some(-0.5 * layout::SIDEGAP * rem),
                )),
        )
        .child(s.sidebar_rooms());
    if s.chat.alerts_paused() {
        list = list.child(
            tool(rem, "quiet-active", layout::QUIET_TITLE, &MUTE, None)
                .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Quiet(None), tx)),
        );
    }
    list.child(
        group()
            .key("sidebar-tools")
            .child(el().h(1.).fill(sidebar_colors().border).pin(
                Some(0.),
                Some(-0.5 * layout::SIDEGAP * rem),
                Some(0.),
                None,
            ))
            .gap(0.25 * rem)
            .child(
                tool(rem, "add-network", layout::TOOL_ADD, &PLUS, None)
                    .py(layout::TOOLPAD * rem + 1.)
                    .w(0.)
                    .grow(1.)
                    .border(1., edge())
                    .border_dash(3., 3.)
                    .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Add, tx)),
            )
            .child(
                icon_button(rem, "appearance", layout::TOOL_THEMES, &PALETTE)
                    .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Themes, tx)),
            )
            .child(
                icon_button(rem, "settings", layout::TOOL_SETTINGS, &GEAR)
                    .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Settings, tx)),
            ),
    )
}

pub fn header(s: &Window, sides: layout::SidePanels) -> El {
    let rem = s.rem();
    let wide = sides.channels != Placement::Pane;
    let hidden = sides.channels != Placement::Dock;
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
            s.toggle_dock(Dock::Channels, tx)
        }));
    let sidebar = &s.chat.sidebar;
    let title = col().grow(1.).min_w(0.).gap(1.).px(0.4 * rem);
    let name = text(sidebar.place.clone())
        .font(TextStyle::new(1.125 * rem, 750.).lh(1.35 * rem))
        .color(foreground())
        .truncate();
    let Some(c) = s.chat.channel() else {
        return header_actions(
            head.child(title.child(name.key("stage-title").role("heading"))),
            rem,
            mentions,
        );
    };
    let room = c.id;
    let size = 0.75 * rem;
    let mut caption = label(&sidebar.caption, size, 400., dim())
        .key("caption")
        .truncate();
    if sidebar.topic.is_some() && s.chat.network().is_some_and(|n| n.phase == "ready") {
        caption = caption.max_w_frac(layout::CAPTIONLIMIT);
    }
    let mut subtitle = row()
        .min_w(0.)
        .w_full()
        .center_y()
        .gap(0.35 * size)
        .child(caption);
    if let Some(topic) = &sidebar.topic {
        subtitle = subtitle.child(label("·", size, 400., dim())).child(
            label(&topic.line, size, 400., dim())
                .key("topic-line")
                .role("button")
                .label(&topic.line)
                .help(&topic.tooltip)
                .min_w(0.)
                .truncate()
                .focusable(true)
                .cursor(Cursor::Pointer)
                .hover(hover())
                .radius(4.)
                .on_press(move |s: &mut Window, tx: &mut Tx| s.show(Screen::Topic(room), tx)),
        );
    }
    head = head.child(
        title
            .child(
                name.key("details")
                    .label("Conversation details")
                    .role("button")
                    .cursor(Cursor::Pointer)
                    .on_press(move |s: &mut Window, tx: &mut Tx| s.show(Screen::Room(room), tx)),
            )
            .child(subtitle),
    );
    if sides.people != Placement::Absent {
        let button = &s.chat.roster.button;
        let title = if sides.people == Placement::Dock {
            &button.hide
        } else {
            &button.show
        };
        head = head.child(
            icon_button(rem, "members", title, &PEOPLE)
                .w(3.375 * rem)
                .gap(0.3 * rem)
                .child(label(button.count.clone(), 0.875 * rem, 400., dim()))
                .on_press(move |s: &mut Window, tx: &mut Tx| {
                    s.toggle_people(room, sides.people, tx)
                }),
        );
    }
    let head = header_actions(head, rem, mentions);
    if c.kind == "query" && !c.closed {
        return head.child(
            icon_button(rem, "close-chat", layout::CLOSE_CHAT, &CLOSE).on_press(
                move |s: &mut Window, tx: &mut Tx| {
                    s.room_command(room, blabbrr_core::RoomCommand::Close, tx);
                },
            ),
        );
    }
    head
}

fn header_actions(head: El, rem: f32, mentions: u64) -> El {
    let mut pings =
        icon_button(rem, "pings", "Show mentions of you", &AT).on_press(Window::mentions);
    if mentions > 0 {
        pings = pings.child(dot(rem));
    }
    head.child(
        icon_button(rem, "find", layout::TOOL_SEARCH, &FIND)
            .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Search, tx)),
    )
    .child(pings)
}

pub enum PeoplePanel {
    Dock,
    Overlay(f32),
}

pub fn people(s: &Window, room: u64, panel: PeoplePanel) -> El {
    let rem = s.rem();
    let name = s.chat.channel().map_or("", |c| &c.name);
    let people = s.chat.people(&s.people_filter.text);
    let docked = matches!(panel, PeoplePanel::Dock);
    let width = match panel {
        PeoplePanel::Dock => layout::PEOPLE * rem,
        PeoplePanel::Overlay(width) => width,
    };
    let mut head = group().pl(rem).pr(0.5 * rem).gap(0.5 * rem);
    head = if docked {
        head.h(layout::HEADER * rem - 1.)
    } else {
        head.py(0.5 * rem)
    };
    head = if people.searchable {
        let size = 1.0625 * rem;
        let line = size * layout::LINEHEIGHT;
        let field = text_input(&s.people_filter, TextStyle::new(size, 400.).lh(line))
            .key("people-filter")
            .label(format!("{} in {name}", layout::PEOPLE_FIND))
            .placeholder(layout::PEOPLE_FIND, dim())
            .single_line()
            .color(foreground())
            .grow(1.)
            .min_w(0.)
            .h(line + rem)
            .py(0.5 * rem)
            .px(0.25 * rem)
            .on_edit(|s: &mut Window| &mut s.people_filter);
        head.child(icon(&FIND, 18.).color(dim())).child(field)
    } else {
        head.child(
            label(name, 1.125 * rem, 750., foreground())
                .key("people-title")
                .h(1.125 * rem * layout::LINEHEIGHT)
                .grow(1.)
                .min_w(0.)
                .truncate(),
        )
    };
    let close = if docked {
        &s.chat.roster.button.hide
    } else {
        "Close"
    };
    head =
        head.child(icon_button(rem, "close-people", close, &CLOSE).on_press(Window::close_people));
    let summary = label(&people.summary, 0.8125 * rem, 400., dim())
        .key("people-total")
        .role("status")
        .w_full()
        .h(2. * rem)
        .px(rem)
        .pt(0.5 * rem);
    let body = chat_list("people")
        .w_full()
        .scroll(ScrollSpec::default())
        .child(s.people_rows(room, people));
    row()
        .key("people-panel")
        .w(width)
        .h_full()
        .fill(bg())
        .child(el().w(1.).h_full().fill(edge()))
        .child(
            col()
                .grow(1.)
                .min_w(0.)
                .h_full()
                .child(head)
                .child(el().w_full().h(1.).fill(edge()))
                .child(summary)
                .child(body),
        )
}
