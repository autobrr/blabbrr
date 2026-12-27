use super::*;
mod arrange;
mod drag;
pub(super) use arrange::RoomDrag;
pub(super) use drag::NetworkDrag;
mod chats;
mod direct;
mod editor;
mod picker;
mod removal;
mod reset;
mod start;
pub(super) use removal::Removal;
mod setup;
mod soju;
use blabbrr_core::{NetworkCommand, NetworkSection};
use menus::{NetworkContext, Overlay};
use rune_kit_core::{Kit, Menu, Placement, SortableItem, SortableKeyboardMode, SortableList};

const FOLLOWING: &str = "following-networks";
const QUIET: &str = "quiet-networks";
const DIRECT: &str = "directClosed";

const GROUP_GAP: f32 = 0.375;
const NAME_START: f32 = layout::FOLDWIDTH + layout::ROOMGAP;

pub(super) fn phase_dot_color(dot: blabbrr_core::NetworkDot, sidebar: bool) -> Color {
    match dot {
        blabbrr_core::NetworkDot::None => Color::TRANSPARENT,
        blabbrr_core::NetworkDot::Problem => danger(),
        blabbrr_core::NetworkDot::Busy if sidebar => sidebar_colors().brand,
        blabbrr_core::NetworkDot::Busy => blue(),
        blabbrr_core::NetworkDot::Off if sidebar => sidebar_colors().quiet,
        blabbrr_core::NetworkDot::Off => dim(),
    }
}

fn fingerprint(pin: &str, size: f32) -> El {
    let lines = match pin.split_at_checked(32) {
        Some((first, second)) => format!("{first}\n{second}"),
        None => pin.to_owned(),
    };
    text(lines)
        .font(
            TextStyle::new(size, 400.)
                .mono()
                .lh(size * layout::LINEHEIGHT),
        )
        .color(foreground())
        .min_w(0.)
        .wrap()
}

fn certificate_notice(value: &str, rem: f32, size: f32, color: Color) -> El {
    let Some((message, pin)) = value.rsplit_once('\n') else {
        return settings::body_text(value, size, 400., color)
            .w_full()
            .wrap();
    };
    let (message, label) = message.rsplit_once('\n').unwrap_or((message, ""));
    let pin_size = if size == layout::SIDENOTE * rem {
        0.65 * rem
    } else {
        0.8125 * rem
    };
    col()
        .w_full()
        .child(
            settings::body_text(message, size, 400., color)
                .key("certificate-message")
                .w_full()
                .wrap(),
        )
        .child(
            settings::body_text(label, size, 500., foreground())
                .key("certificate-label")
                .mt(0.75 * rem)
                .w_full()
                .wrap(),
        )
        .child(fingerprint(pin, pin_size).key("certificate-pin"))
}

fn placed(menu: Menu, context: Option<&NetworkContext>, placement: Placement) -> Menu {
    match context {
        Some(context) => menu
            .at(context.point.x, context.point.y)
            .focus_return(&context.trigger),
        None => menu.placement(placement).gutter(4.),
    }
}

fn options_button(
    key: &str,
    name: &str,
    open: bool,
    rem: f32,
    menu: impl Fn() -> Overlay + Copy + 'static,
) -> El {
    let button = chrome::button(key, &format!("{name} options"), &chrome::OPTIONS)
        .size(layout::SIDEROW * rem, layout::SIDEROW * rem)
        .radius(radius_lg(rem))
        .on_key(move |s: &mut Window, event, _| {
            if event.mods.alt && matches!(event.key, Key::Up | Key::Down) {
                if event.key == Key::Down {
                    s.overlay = Some(menu());
                }
                return true;
            }
            false
        })
        .on_press(move |s: &mut Window| s.overlay = Some(menu()));
    if open { button.fill(hover()) } else { button }
}

fn sidebar_note(value: &str, rem: f32) -> El {
    let size = layout::SIDENOTE * rem;
    col().w_full().pl(NAME_START * rem).pr(0.5 * rem).child(
        text(value.to_owned())
            .font(TextStyle::new(size, 400.).lh(size * layout::LINEHEIGHT))
            .color(sidebar_colors().quiet)
            .wrap(),
    )
}

fn group_heading(title: &str, unread: bool, rem: f32) -> El {
    let color = if unread {
        sidebar_colors().unread
    } else {
        sidebar_colors().quiet
    };
    group().h(layout::SIDEROW * rem).px(0.5 * rem).child(
        text(title.to_uppercase())
            .font(TextStyle::new(0.6875 * rem, 650.).lh(rem))
            .color(color)
            .grow(1.),
    )
}

fn group_arrow(closed: bool) -> El {
    let arrow = if closed {
        &chrome::RIGHT
    } else {
        &chrome::DOWN
    };
    rune::icon(arrow, 14.).color(sidebar_colors().quiet)
}

impl Window {
    fn fold_network(&mut self, id: u64) {
        if !self.folded.remove(&id) {
            self.folded.insert(id);
        }
        self.settings["folded"] = json!(self.folded);
        self.persist();
    }
    fn move_network(&mut self, id: u64, over: u64) {
        if let Some(order) = self.chat.network_order(id, over) {
            self.ticket += 1;
            self.chat.request(self.ticket, Call::Order(order));
        }
    }
    pub fn network_menu(&self, menu: Menu, id: u64, context: Option<&NetworkContext>) -> Menu {
        menus::commands(
            placed(menu, context, Placement::BottomStart),
            "network",
            self.chat.network_menu(id, self.folded.contains(&id)),
            chrome::network_icon,
            move |s, command, tx| s.network_command(id, command, tx),
        )
    }
    pub(super) fn network_command(&mut self, id: u64, command: NetworkCommand, tx: &mut Tx) {
        use NetworkCommand::*;
        let trigger = match self.overlay.take() {
            Some(Overlay::Network {
                context: Some(context),
                ..
            }) => context.trigger,
            _ => format!("manage-{id}-trigger"),
        };
        let Some(section) = self.chat.sidebar.section(id) else {
            return;
        };
        match command {
            Join | Chat => self.show(
                Screen::Conversation {
                    network: id,
                    private_chat: command == Chat,
                },
                tx,
            ),
            Server => {
                if let Some(room) = section.server {
                    self.open(room, tx)
                }
            }
            Collapse | Expand => {
                if self.folded.contains(&id) != (command == Collapse) {
                    self.fold_network(id)
                }
            }
            Read => self.chat.mark_read(&section.unread.clone()),
            Mute | Unmute => self.fetch(Call::Mute(id, command == Mute), Self::finish),
            Notices => {
                let server = section.server;
                let included = self
                    .chat
                    .network_menu(id, false)
                    .into_iter()
                    .flatten()
                    .find(|item| item.command == Notices)
                    .and_then(|item| item.checked);
                if let Some((room, included)) = server.zip(included) {
                    self.fetch(Call::ExcludeMentions(room, included), Self::finish)
                }
            }
            Up | Down => {
                if let Some(over) = if command == Up {
                    section.up
                } else {
                    section.down
                } {
                    self.move_network(id, over)
                }
            }
            Manage => self.show(Screen::Chats, tx),
            Reset => self.ask_reset(Some(id), trigger, tx),
            Edit => self.show(Screen::Network(id), tx),
            Connect | Disconnect if self.screen == Screen::Settings => {
                if self.form.switching.contains_key(&id) {
                    return;
                }
                self.ticket += 1;
                self.form.error.clear();
                self.form.switching.insert(id, self.ticket);
                self.chat
                    .request(self.ticket, Call::Connect(id, command == Connect));
            }
            Connect | Disconnect => self.fetch(Call::Connect(id, command == Connect), Self::finish),
            Remove => self.show(Screen::Remove(id), tx),
        }
    }
    fn sortable_networks(&self, quiet: bool, sections: &[NetworkSection], kit: &Kit) -> El {
        let state = if quiet {
            &self.quiet_sort
        } else {
            &self.following_sort
        };
        let mut ids = Vec::new();
        let mut list = SortableList::new(if quiet { QUIET } else { FOLLOWING })
            .gap(0.375 * self.rem())
            .scroll_viewport_key("rooms")
            .keyboard_mode(SortableKeyboardMode::AltArrowsOnly)
            .state(state, move |s: &mut Window| {
                if quiet {
                    &mut s.quiet_sort
                } else {
                    &mut s.following_sort
                }
            });
        for section in sections {
            if quiet && self.settings["showMuted"] != true && !section.holds_active {
                continue;
            }
            if let Some(item) = self.network_section(section, quiet) {
                ids.push(section.id);
                list = list.item(item);
            }
        }
        let list = list
            .on_move(move |s, change| {
                if let (Ok(id), Some(&over)) = (change.item_id.parse(), ids.get(change.to_index)) {
                    s.move_network(id, over)
                }
            })
            .build(kit);
        if state.is_active() {
            list.on_drawn_layout_tx(|s: &mut Window, _, tx| {
                tx.recheck_held_drag(&s.network_drag.key);
                tx.live_only();
            })
        } else {
            list
        }
    }
    fn sidebar_group(
        &self,
        key: &'static str,
        title: &'static str,
        badge: Option<&blabbrr_core::Badge>,
        waiting: bool,
        contents: impl FnOnce() -> El,
    ) -> El {
        let rem = self.rem();
        let closed = self.settings[key] == true;
        let heading = group_heading(title, closed && waiting, rem);
        if key == DIRECT && self.chat.sidebar.direct.is_empty() {
            let head = self.slide(format!("head-{key}"), self.direct_head(heading));
            return arrange::tracked(arrange::DIRECT_ZONE.to_owned(), col().w_full().child(head));
        }
        let mut button = heading
            .key(key)
            .role("button")
            .label(title)
            .expanded(!closed)
            .focusable(true)
            .cursor(Cursor::Pointer)
            .radius(radius_lg(rem))
            .hover(hover())
            .on_press(move |s: &mut Window| {
                s.settings[key] = json!(!closed);
                s.persist();
            });
        if closed && let Some(badge) = badge {
            button = button.child(chrome::sidebar_badge(badge, rem));
        } else if closed && waiting {
            button = button.description(layout::TOOL_UNREAD);
        }
        let arrow = group_arrow(closed);
        let head = if key == DIRECT && !self.chat.sidebar.direct_menu.is_empty() {
            self.direct_head(button.child(arrow.ml(layout::SIDEROW * rem)))
        } else {
            button.child(arrow)
        };
        let head = self.slide(format!("head-{key}"), head);
        let head = if self.room_drag.leaves(match key {
            "pinnedClosed" => arrange::PINNED_ZONE,
            DIRECT => arrange::DIRECT_ZONE,
            _ => "",
        }) {
            head.opacity(0.).opacity_motion(rune::Anim::INSTANT)
        } else {
            head
        };
        let mut group = col()
            .key(format!("sidebar-group-{key}"))
            .w_full()
            .role("region")
            .label(title)
            .child(head);
        if !closed {
            group = group.child(contents());
        }
        match key {
            "pinnedClosed" => arrange::tracked(arrange::PINNED_ZONE.to_owned(), group),
            DIRECT => arrange::tracked(arrange::DIRECT_ZONE.to_owned(), group),
            _ => group,
        }
    }
    pub fn sidebar_rooms(&self) -> El {
        let sidebar = &self.chat.sidebar;
        let rem = self.rem();
        let mut kit = Kit::neutral(scheme(selected(&self.look)) == "dark");
        kit.c.layer_02 = sidebar_colors().bg;
        kit.c.bg_accent = blue();
        let mut list = chat_list("rooms")
            .mx(-layout::SIDEINSET * rem)
            .px(layout::SIDEINSET * rem)
            .gap(GROUP_GAP * rem)
            .scroll(ScrollSpec::default())
            .children(self.empty_zone(arrange::PINNED_ZONE, &sidebar.pinned));
        for (key, title, rooms, badge, waiting) in [
            (
                "pinnedClosed",
                layout::GROUP_PINNED,
                &sidebar.pinned,
                &sidebar.pinned_badge,
                sidebar.unread_groups.pinned,
            ),
            (
                DIRECT,
                layout::GROUP_DIRECT,
                &sidebar.direct,
                &sidebar.direct_badge,
                sidebar.unread_groups.direct,
            ),
        ] {
            if !rooms.is_empty() || (key == DIRECT && !sidebar.direct_menu.is_empty()) {
                list = list.child(self.sidebar_group(key, title, badge.as_ref(), waiting, || {
                    col().w_full().children(
                        rooms
                            .iter()
                            .map(|&index| self.room_button(&self.chat.channels[index], true)),
                    )
                }));
            }
        }
        if sidebar.direct_menu.is_empty() {
            list = list.children(self.empty_zone(arrange::DIRECT_ZONE, &sidebar.direct));
        }
        if !sidebar.following.is_empty() {
            list = list.child(self.sidebar_group(
                "networksClosed",
                layout::GROUP_FOLLOWING,
                sidebar.networks_badge.as_ref(),
                sidebar.unread_groups.following,
                || self.sortable_networks(false, &sidebar.following, &kit),
            ));
        }
        if !sidebar.quiet.is_empty() {
            let open = self.settings["showMuted"] == true;
            let mut muted = col()
                .key("muted-group")
                .role("region")
                .label(layout::GROUP_MUTED)
                .w_full()
                .gap(0.375 * rem)
                .child(
                    self.slide(
                        "muted-networks".to_owned(),
                        group()
                            .key("muted-networks")
                            .label(format!("Muted {}", sidebar.quiet.len()))
                            .expanded(open)
                            .role("button")
                            .focusable(true)
                            .cursor(Cursor::Pointer)
                            .h(layout::SIDEROW * rem)
                            .gap(0.5 * rem)
                            .hover(hover())
                            .radius(7.)
                            .child(
                                rune::icon(if open { &chrome::DOWN } else { &chrome::RIGHT }, rem)
                                    .color(sidebar_colors().quiet),
                            )
                            .child(rune::icon(&chrome::MUTE, 13.).color(sidebar_colors().quiet))
                            .child(label("Muted", 0.875 * rem, 700., sidebar_colors().quiet))
                            .child(hint(sidebar.quiet.len().to_string()))
                            .on_press(|s: &mut Window| {
                                s.settings["showMuted"] = json!(s.settings["showMuted"] != true);
                                s.persist()
                            }),
                    ),
                );
            if open || sidebar.quiet.iter().any(|section| section.holds_active) {
                muted = muted.child(self.sortable_networks(true, &sidebar.quiet, &kit));
            }
            list = list.child(muted);
        }
        let scroll = self.network_drag.scroll.clone();
        list.on_scroll_offset(move |at| scroll.set(at))
            .on_layout_tx(|s: &mut Window, rect, tx| {
                s.network_drag.viewport = rect;
                tx.live_only();
            })
    }
    fn network_section(&self, section: &NetworkSection, quiet: bool) -> Option<SortableItem> {
        let id = section.id;
        let n = self.chat.networks.iter().find(|n| n.id == id)?;
        let rem = self.rem();
        let folded = self.folded.contains(&id);
        let folding = self.chat.preferences["networkClick"] == "fold";
        let server = section.server;
        let selected = server.is_some() && server == self.chat.active;
        let open =
            matches!(self.overlay, Some(Overlay::Network { id: target, .. }) if target == id);
        let sort_key = id.to_string();
        let lifted = [&self.following_sort, &self.quiet_sort]
            .iter()
            .any(|sort| sort.dragging_id() == Some(sort_key.as_str()));
        let inset = layout::SIDEINSET * rem;
        let grip = rune::icon(&chrome::GRIP, inset)
            .key(format!("network-grip-{id}"))
            .pin(
                Some(-inset),
                Some((layout::SIDEROW * rem - inset) * 0.5),
                None,
                None,
            )
            .color(sidebar_colors().quiet)
            .group_opacity(if lifted { 1. } else { 0. }, 1.);
        let grip_control = drag::Grip { id, quiet };
        let row_key = arrange::header_key(id);
        let scope = row_key.clone();
        let mut header = group()
            .key(row_key.clone())
            .on_secondary_press(move |s: &mut Window, point, tx| {
                let trigger = tx
                    .focused()
                    .filter(|_| tx.focus_within(&scope))
                    .map(str::to_owned)
                    .unwrap_or_else(|| {
                        if folding || server.is_some() {
                            format!("network-{id}")
                        } else {
                            format!("fold-{id}")
                        }
                    });
                s.overlay = Some(Overlay::Network {
                    id,
                    context: Some(NetworkContext { point, trigger }),
                })
            })
            .h(layout::SIDEROW * rem)
            .hover_group_pointer()
            .child(grip)
            .gap(0.125 * rem);
        let arrow = rune::icon(
            if folded {
                &chrome::RIGHT
            } else {
                &chrome::DOWN
            },
            rem,
        )
        .color(sidebar_colors().quiet);
        let mut name = row()
            .grow(1.)
            .min_w(0.)
            .h_full()
            .center_y()
            .pl(0.25 * rem)
            .pr(0.5 * rem)
            .gap(0.5 * rem)
            .key(format!("network-{id}"))
            .role("button")
            .label(n.name.clone())
            .focusable(true)
            .cursor(Cursor::Pointer)
            .radius(7.);
        let activate = move |s: &mut Window, tx: &mut Tx| {
            if folding {
                s.fold_network(id)
            } else if let Some(room) = server {
                s.open(room, tx)
            }
        };
        if selected {
            name = name.fill(sidebar_colors().active);
        } else {
            name = name.hover(hover());
        }
        if folding {
            name = name.expanded(!folded).child(arrow);
        } else {
            header = header.child(
                grip_control.button(
                    row()
                        .size(layout::FOLDWIDTH * rem, layout::SIDEROW * rem)
                        .center()
                        .key(format!("fold-{id}"))
                        .role("button")
                        .label(format!("{} channels", n.name))
                        .expanded(!folded)
                        .help(if folded { "Expand" } else { "Collapse" })
                        .focusable(true)
                        .cursor(Cursor::Pointer)
                        .radius(7.)
                        .hover(hover())
                        .child(arrow),
                    move |s: &mut Window, _| s.fold_network(id),
                ),
            );
            name = name.disabled(server.is_none());
        }
        if let Some(tooltip) = &section.tooltip {
            name = name.help(tooltip.clone());
        }
        if let Some(mark) = self.network_mark(n.id, sidebar_colors().bg) {
            name = name.child(mark);
        }
        name = name
            .child(
                label(
                    &n.name,
                    0.875 * rem,
                    700.,
                    if selected {
                        sidebar_colors().active_fg
                    } else if n.muted {
                        sidebar_colors().quiet
                    } else {
                        sidebar_colors().fg
                    },
                )
                .min_w(0.)
                .truncate(),
            )
            .child(
                el().key(format!("sidebar-phase-{id}"))
                    .size(0.55 * rem, 0.55 * rem)
                    .radius(rem)
                    .fill(phase_dot_color(section.dot, true)),
            );
        if n.muted {
            name = name
                .child(spacer())
                .child(rune::icon(&chrome::MUTE, 13.).color(sidebar_colors().quiet));
        }
        if let Some(badge) = &section.server_badge {
            name = name
                .child(spacer())
                .child(chrome::sidebar_badge(badge, rem));
        }
        let options = options_button(
            &format!("manage-{id}-trigger"),
            &n.name,
            open,
            rem,
            move || Overlay::Network { id, context: None },
        );
        let mut rooms = Vec::new();
        if let Some(detail) = &section.detail {
            let note = if section.trust.is_some() {
                certificate_notice(detail, rem, layout::SIDENOTE * rem, sidebar_colors().quiet)
                    .pl(NAME_START * rem)
                    .pr(0.5 * rem)
            } else {
                sidebar_note(detail, rem)
            };
            rooms.push(self.slide(format!("note-{id}"), note.pb(0.25 * rem)));
        }
        if let Some(trust) = &section.trust {
            let key = format!("trust-{id}");
            let link = editor::edit_link(&key, trust, false, rem)
                .pl(NAME_START * rem)
                .on_press(move |s: &mut Window, tx: &mut Tx| s.show(Screen::Network(id), tx));
            rooms.push(self.slide(key, link));
        }
        let visible = if folded {
            &section.folded_rooms
        } else {
            &section.rooms
        };
        if !visible.is_empty() {
            let [top, bottom] = self.room_drag.guide(id, visible, &self.chat.channels);
            rooms.push(
                col()
                    .w_full()
                    .children(
                        visible
                            .iter()
                            .map(|&index| self.room_button(&self.chat.channels[index], false)),
                    )
                    .child(el().w(1.).fill(sidebar_colors().border).pin(
                        Some(0.5 * layout::FOLDWIDTH * rem),
                        Some(0.125 * rem + top),
                        None,
                        Some(0.125 * rem - bottom),
                    )),
            );
        }
        let slide = self.room_drag.slide(&row_key);
        Some(SortableItem::with_handle(
            sort_key,
            &n.name,
            move |handle| {
                let row = header
                    .child(grip_control.button(name, activate))
                    .child(options);
                let header = grip_control
                    .bind(handle.bind(row))
                    .focusable(false)
                    .on_key(move |s: &mut Window, event, tx| grip_control.key(s, event, tx));
                let header = arrange::tracked(row_key, header).offset(0., slide);
                col().w_full().child(header).children(rooms).on_layout_tx(
                    move |s: &mut Window, rect, tx| {
                        s.network_drag.bounds.insert(id, rect);
                        tx.live_only();
                    },
                )
            },
        ))
    }
    fn room_button(&self, c: &blabbrr_core::Channel, grouped: bool) -> El {
        let id = c.id;
        let selected = self.chat.active == Some(id);
        let rem = self.rem();
        let name = &c.name;
        let network = if grouped {
            self.chat
                .networks
                .iter()
                .find(|n| n.id == c.network)
                .map(|n| n.name.as_str())
        } else {
            None
        };
        let drag = self.row_state(id);
        let version = (
            style_key(rem),
            &drag,
            selected,
            name,
            &c.kind,
            c.waiting,
            c.muted,
            &c.badge,
            grouped,
            network,
            c.closed,
        );
        rune::memo(format!("room-row-{id}"), version, || {
            let colors = sidebar_colors();
            let can_close = c.kind == "query" && !c.closed;
            let detail = if selected {
                colors.active_fg
            } else {
                colors.detail
            };
            let mut button = group()
                .key(format!("room-{id}"))
                .on_hover(move |s: &mut Window| s.chat.warm(id))
                .on_focus_change(move |s: &mut Window, focused, _| {
                    if focused {
                        s.chat.warm(id)
                    }
                })
                .role("button")
                .label(name.to_owned())
                .focusable(true)
                .cursor(Cursor::Pointer)
                .h(layout::SIDEROW * rem)
                .pl(if grouped { 0.5 * rem } else { NAME_START * rem })
                .gap(0.5 * rem)
                .pr(if grouped || can_close {
                    (layout::SIDEROW + 0.25) * rem
                } else {
                    0.5 * rem
                })
                .radius(radius_lg(rem))
                .fill(if selected { colors.active } else { colors.bg })
                .on_press(move |s: &mut Window, tx: &mut Tx| s.open_room(id, tx));
            button = self.drag_button(id, button, &drag);
            if c.kind == "query" {
                button = button.child(
                    rune::icon(chrome::network_icon(NetworkCommand::Chat), 15.).color(detail),
                );
            }
            button = button.child(
                label(
                    name,
                    rem,
                    if c.waiting { 600. } else { 400. },
                    if selected || c.muted {
                        detail
                    } else if c.waiting {
                        colors.unread
                    } else {
                        colors.read
                    },
                )
                .key(format!("room-{id}-name"))
                .min_w(0.)
                .grow(1.)
                .truncate(),
            );
            if !selected {
                button = button
                    .hover(colors.room_hover)
                    .group_fill(colors.room_hover);
            }
            if c.muted {
                button = button.child(rune::icon(&chrome::MUTE, 14.).color(detail))
            } else if let Some(badge) = &c.badge {
                button = button.child(chrome::sidebar_badge(badge, rem))
            } else if c.waiting {
                button = button.description(layout::TOOL_UNREAD)
            }
            if let Some(network) = network {
                button = button.child(
                    label(network, 0.6875 * rem, 500., detail)
                        .key(format!("room-{id}-network"))
                        .max_w(4.5 * rem)
                        .truncate(),
                );
            }
            let key = format!("room-row-{id}");
            let mut line = row()
                .key(key.clone())
                .w_full()
                .hover_group_pointer()
                .on_secondary_press(move |s: &mut Window, point, _| {
                    s.overlay = Some(Overlay::Room { id, point })
                })
                .child(button.min_w(0.).grow(1.));
            if can_close {
                line = line.child(close_room(id, name, selected, rem).group_focus_within(key));
            }
            self.drag_row(id, line, &drag)
        })
    }
    fn network_header(
        &self,
        mut drawer: El,
        key: &'static str,
        name: &str,
        small: bool,
        back: Option<&str>,
    ) -> El {
        let rem = self.rem();
        if small {
            drawer = drawer.child(
                row()
                    .key("network-handle")
                    .w_full()
                    .h(rem + 1.)
                    .pt(0.625 * rem + 1.)
                    .center()
                    .child(el().w(3. * rem).h(0.375 * rem).radius(rem).fill(edge())),
            );
        } else {
            drawer = drawer.padding(1.);
        }
        drawer.child(
            group()
                .key(key)
                .h(if small {
                    3. * rem + 1.
                } else {
                    3.25 * rem + 1.
                })
                .gap(0.5 * rem)
                .pl(rem)
                .pr(0.5 * rem)
                .pb(if small { 0.25 * rem + 1. } else { 1. })
                .children(back.map(|label| {
                    chrome::button("back", label, &chrome::BACK)
                        .size(2.25 * rem, 2.25 * rem)
                        .disabled(self.switching_direct())
                        .on_press(Self::setup_back)
                }))
                .child(
                    settings::title(name, rem)
                        .key("panel-title")
                        .min_w(0.)
                        .grow(1.)
                        .truncate(),
                )
                .child(
                    chrome::close()
                        .disabled(self.switching_direct())
                        .size(2.25 * rem, 2.25 * rem),
                )
                .border_sides(BOTTOM_DIVIDER, edge()),
        )
    }
}

fn close_room(id: u64, name: &str, selected: bool, rem: f32) -> El {
    let colors = sidebar_colors();
    let size = layout::SIDEROW * rem - 4.;
    let (ink, hovered) = if selected {
        (colors.active_fg, colors.active_fg)
    } else {
        (colors.detail, colors.unread)
    };
    row()
        .key(format!("room-{id}-close"))
        .role("button")
        .label(format!("{} with {name}", layout::CLOSE_CHAT))
        .help(layout::CLOSE_CHAT)
        .focusable(true)
        .cursor(Cursor::Pointer)
        .pin(None, Some(2.), Some(2.), None)
        .size(size, size)
        .center()
        .radius(radius_lg(rem))
        .group_opacity(0., 1.)
        .hover_group_pointer()
        .child(
            rune::icon(chrome::room_icon(blabbrr_core::RoomCommand::Close), 15.)
                .key(format!("room-{id}-close-icon"))
                .color(ink)
                .group_color(hovered),
        )
        .on_press(move |s: &mut Window, tx: &mut Tx| {
            if tx.touch_tap() {
                s.open(id, tx)
            } else {
                s.room_command(id, blabbrr_core::RoomCommand::Close, tx)
            }
        })
}
