use super::*;
use blabbrr_core::{NetworkCommand, NetworkSection};
use menus::Overlay;
use rune_kit_core::{
    Kit, Menu, SortableItem, SortableKeyboardMode, SortableList, sortable::watch_scroll_viewport,
};

const FOLLOWING: &str = "following-networks";
const QUIET: &str = "quiet-networks";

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
    pub fn network_menu(&self, mut menu: Menu, id: u64, point: Option<rune::PointerPress>) -> Menu {
        if let Some(point) = point {
            menu = menu
                .at(point.x, point.y)
                .focus_return(format!("network-{id}"));
        }
        menus::commands(
            menu,
            "network",
            self.chat.network_menu(id, self.folded.contains(&id)),
            chrome::network_icon,
            move |s, command, tx| s.network_command(id, command, tx),
        )
    }
    pub(super) fn network_command(&mut self, id: u64, command: NetworkCommand, tx: &mut Tx) {
        use NetworkCommand::*;
        self.overlay = None;
        let Some(section) = self.chat.sidebar.section(id) else {
            return;
        };
        match command {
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
            Up | Down => {
                if let Some(over) = if command == Up {
                    section.up
                } else {
                    section.down
                } {
                    self.move_network(id, over)
                }
            }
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
            if let Some(item) = self.network_section(section) {
                ids.push(section.id);
                list = list.item(item);
            }
        }
        list.on_move(move |s, change| {
            if let (Ok(id), Some(&over)) = (change.item_id.parse(), ids.get(change.to_index)) {
                s.move_network(id, over)
            }
        })
        .build(kit)
    }
    pub fn sidebar_rooms(&self) -> El {
        let sidebar = &self.chat.sidebar;
        let rem = self.rem();
        let mut kit = Kit::neutral(scheme(selected(&self.settings)) == "dark");
        kit.c.layer_02 = sidebar_colors().bg;
        kit.c.bg_accent = blue();
        let mut list = col()
            .key("rooms")
            .grow(1.)
            .min_h(0.)
            .gap(0.375 * rem)
            .scroll(ScrollSpec::default());
        if !sidebar.following.is_empty() {
            list = list.child(self.sortable_networks(false, &sidebar.following, &kit));
        }
        if !sidebar.quiet.is_empty() {
            let open = self.settings["showMuted"] == true;
            list = list.child(
                group()
                    .key("muted-networks")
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
            );
            if open || sidebar.quiet.iter().any(|section| section.holds_active) {
                list = list.child(self.sortable_networks(true, &sidebar.quiet, &kit));
            }
        }
        let active = if self.quiet_sort.is_held() {
            QUIET
        } else {
            FOLLOWING
        };
        watch_scroll_viewport(list, active)
    }
    fn network_section(&self, section: &NetworkSection) -> Option<SortableItem> {
        let id = section.id;
        let n = self.chat.networks.iter().find(|n| n.id == id)?;
        let rem = self.rem();
        let folded = self.folded.contains(&id);
        let folding = self.chat.preferences["networkClick"] == "fold";
        let server = section.server;
        let selected = server.is_some() && server == self.chat.active;
        let header = group()
            .key(format!("network-row-{id}"))
            .on_secondary_press(move |s: &mut Window, point, _| {
                s.overlay = Some(Overlay::Network {
                    id,
                    point: Some(point),
                })
            })
            .h(layout::SIDEROW * rem)
            .hover_group()
            .gap(0.125 * rem)
            .child(
                row()
                    .size(1.5 * rem, layout::SIDEROW * rem)
                    .center()
                    .key(format!("fold-{id}"))
                    .role("button")
                    .label(format!("{} channels", n.name))
                    .focusable(true)
                    .cursor(Cursor::Pointer)
                    .radius(7.)
                    .hover(hover())
                    .child(
                        rune::icon(
                            if folded {
                                &chrome::RIGHT
                            } else {
                                &chrome::DOWN
                            },
                            rem,
                        )
                        .color(sidebar_colors().quiet),
                    )
                    .on_press(move |s: &mut Window| s.fold_network(id)),
            );
        let mut name = row()
            .grow(1.)
            .min_w(0.)
            .h_full()
            .center_y()
            .pl(0.25 * rem)
            .gap(0.5 * rem)
            .key(format!("network-{id}"))
            .role("button")
            .label(n.name.clone())
            .focusable(true)
            .cursor(Cursor::Pointer)
            .radius(7.)
            .hover(hover())
            .on_press(move |s: &mut Window, tx: &mut Tx| {
                if folding {
                    s.fold_network(id)
                } else if let Some(room) = server {
                    s.open(room, tx)
                }
            });
        if selected && !folding {
            name = name.fill(sidebar_colors().active);
        }
        if !n.detail.is_empty() {
            name = name.help(n.detail.clone());
        }
        if self.chat.preferences["networkIcons"] != false {
            name = name.child(self.icon(n).unwrap_or_else(|| {
                let ink = nick_color(&n.name);
                row()
                    .size(rem, rem)
                    .center()
                    .radius(0.25 * rem)
                    .fill(mix(sidebar_colors().bg, ink, 0.18))
                    .child(label(&n.initial, 0.625 * rem, 650., ink))
            }));
        }
        let color = if n.phase == "ready" && self.chat.link == Link::Live {
            sidebar_colors().connected
        } else {
            sidebar_colors().quiet
        };
        name = name
            .child(
                label(
                    &n.name,
                    0.875 * rem,
                    700.,
                    if n.muted {
                        sidebar_colors().quiet
                    } else {
                        sidebar_colors().fg
                    },
                )
                .min_w(0.)
                .truncate(),
            )
            .child(
                el().size(0.5 * rem, 0.5 * rem)
                    .radius(0.25 * rem)
                    .fill(color),
            );
        if !section.label.is_empty() {
            name = name.child(hint(&section.label));
        }
        if n.muted {
            name = name
                .child(spacer())
                .child(rune::icon(&chrome::MUTE, 13.).color(sidebar_colors().quiet));
        }
        let mut actions = Vec::new();
        if folding && let Some(room) = server {
            let waiting = section.server_waiting;
            let mut button = chrome::button(
                &format!("server-{id}"),
                &format!("{} server messages", n.name),
                &chrome::TERMINAL,
            )
            .size(layout::SIDEROW * rem, layout::SIDEROW * rem)
            .on_press(move |s: &mut Window, tx: &mut Tx| s.open(room, tx));
            if selected {
                button = button.fill(sidebar_colors().active);
            } else if !waiting {
                button = button.group_opacity(0., 1.);
            }
            if waiting {
                button = button.child(chrome::dot(rem));
            }
            actions.push(button);
        }
        actions.push(
            chrome::button(
                &format!("manage-{id}-trigger"),
                &format!("{} options", n.name),
                &chrome::OPTIONS,
            )
            .size(layout::SIDEROW * rem, layout::SIDEROW * rem)
            .group_opacity(0., 1.)
            .on_press(move |s: &mut Window| s.overlay = Some(Overlay::Network { id, point: None })),
        );
        let mut rooms = Vec::new();
        if let Some(detail) = &section.detail {
            rooms.push(hint(detail));
        }
        let mut private = false;
        for entry in &section.rooms {
            if folded && !entry.pinned {
                continue;
            }
            let c = &self.chat.channels[entry.index];
            if c.kind == "query" && !private {
                private = true;
                rooms.push(hint("Private").pt(6.))
            }
            rooms.push(self.room_button(c))
        }
        Some(SortableItem::with_handle(
            id.to_string(),
            &n.name,
            move |handle| {
                let header = header.child(handle.bind(name)).children(actions);
                col().w_full().child(header).children(rooms)
            },
        ))
    }
    fn room_button(&self, c: &blabbrr_core::Channel) -> El {
        let id = c.id;
        let selected = self.chat.active == Some(id);
        let rem = self.rem();
        let name = &c.name;
        let mut button = group()
            .key(format!("room-{id}"))
            .on_hover(move |s: &mut Window| s.chat.warm(id))
            .on_focus_change(move |s: &mut Window, focused, _| {
                if focused {
                    s.chat.warm(id)
                }
            })
            .on_secondary_press(move |s: &mut Window, point, _| {
                s.overlay = Some(Overlay::Room { id, point })
            })
            .role("button")
            .label(name.to_owned())
            .focusable(true)
            .cursor(Cursor::Pointer)
            .h(layout::SIDEROW * rem)
            .pl(1.875 * rem)
            .pr(0.5 * rem)
            .radius(7.)
            .fill(if selected {
                sidebar_colors().active
            } else {
                sidebar_colors().bg
            })
            .hover(hover())
            .on_press(move |s: &mut Window, tx: &mut Tx| s.open(id, tx))
            .child(
                label(
                    name,
                    rem,
                    if c.waiting { 700. } else { 400. },
                    if c.muted {
                        sidebar_colors().quiet
                    } else if c.waiting {
                        sidebar_colors().fg
                    } else if selected {
                        sidebar_colors().active_fg
                    } else {
                        sidebar_colors().dim
                    },
                )
                .min_w(0.)
                .grow(1.)
                .truncate(),
            );
        if c.muted {
            button = button.child(rune::icon(&chrome::MUTE, 14.).color(sidebar_colors().quiet))
        } else if let Some(badge) = &c.badge {
            button = button.child(chrome::badge(badge, rem))
        }
        button
    }
    pub fn load_network(&mut self, v: Value, _: &mut Tx) {
        for key in ["address", "account", "nick", "website"] {
            self.form.set(key, string(&v[key]))
        }
        if v["tls"] == true {
            self.form.set("tls", "yes")
        }
        self.form.set(
            "commands",
            items(&v["inviteCommands"])
                .iter()
                .map(string)
                .collect::<Vec<_>>()
                .join(" | "),
        );
        self.form.data = v;
    }
    fn save_network(&mut self, id: u64) {
        let f = &self.form;
        let mut data = json!({"address":f.get("address"),"tls":f.on("tls"),"nick":f.get("nick"),"account":f.get("account"),"website":f.get("website"),
            "inviteCommands":f.get("commands").split('|').map(str::trim).filter(|v|!v.is_empty()).collect::<Vec<_>>()});
        for k in ["accountPassword", "serverPassword"] {
            if !f.get(k).is_empty() || f.on(&format!("clear-{k}")) {
                data[k] = json!(f.get(k))
            }
        }
        self.fetch(Call::Edit(id, data), Self::finish)
    }
    fn network_settings(&self, id: u64) -> El {
        let f = &self.form;
        let Some(n) = self.chat.networks.iter().find(|n| n.id == id) else {
            return stack().child(hint("Network unavailable"));
        };
        let mut body = stack()
            .child(heading(&n.name))
            .child(hint(format!("{} {}", n.phase, n.detail)));
        if !f.data.is_object() {
            return body;
        }
        body = body
            .child(f.field("address", "Server address", false))
            .child(f.toggle("tls", "TLS"))
            .child(f.field("nick", "Nickname", false))
            .child(f.field("account", "Account", false));
        for (k, title, has) in [
            ("accountPassword", "Account password", "hasAccountPassword"),
            ("serverPassword", "Server password", "hasServerPassword"),
        ] {
            body = body.child(f.field(k, title, true));
            if f.data[has] == true {
                body = body.child(f.toggle(&format!("clear-{k}"), "Remove saved password"))
            }
        }
        body.child(f.field("commands", "Invite commands · separate with |", true))
            .child(f.field("website", "Website", false))
            .child(
                action("save-network", "Save changes")
                    .on_press(move |s: &mut Window| s.save_network(id)),
            )
    }
    fn choose(&mut self, preset: Value, tx: &mut Tx) {
        self.show(Screen::Setup, tx);
        let f = &mut self.form;
        f.set("address", string(&preset["address"]));
        if preset["tls"] == true {
            f.set("tls", "yes")
        }
        f.set(
            "channels",
            items(&preset["chat"])
                .iter()
                .map(string)
                .collect::<Vec<_>>()
                .join(", "),
        );
        for field in items(&preset["fields"]) {
            if items(&field["fill"]).is_empty() {
                f.set(
                    &format!("field-{}", string(&field["name"])),
                    string(&field["default"]),
                )
            }
        }
        f.data = preset;
    }
    fn trackers(&self) -> Vec<usize> {
        self.chat.trackers(
            &self.form.data["presets"],
            self.form.on("reveal"),
            self.form.get("filter"),
        )
    }
    pub fn tracker_key(&mut self, ev: &KeyEvent, tx: &mut Tx) -> bool {
        let open = self.form.on("reveal");
        match ev.key {
            Key::Escape if open => self.form.set("reveal", ""),
            Key::Up | Key::Down | Key::Enter if !open => self.form.set("reveal", "yes"),
            Key::Up | Key::Down | Key::Enter => {
                let indices = self.trackers();
                let n = indices.len();
                if n == 0 {
                    return true;
                }
                if ev.key == Key::Enter {
                    if let Some(i) = indices.get(self.form.selected) {
                        self.choose(self.form.data["presets"][*i].clone(), tx)
                    }
                } else {
                    self.form.selected =
                        (self.form.selected + if ev.key == Key::Up { n - 1 } else { 1 }) % n;
                    tx.scroll_into_view(format!("preset-{}", self.form.selected + 1));
                }
            }
            _ => return false,
        }
        true
    }
    fn add_network(&self) -> El {
        let f = &self.form;
        let open = f.on("reveal");
        let mut body = stack().child(heading("Your tracker")).child(
            group()
                .child(
                    f.input("filter", "Find your tracker", false)
                        .grow(1.)
                        .min_w(0.)
                        .on_input_change(|s: &mut Window, _: &mut Tx| {
                            s.form.selected = 0;
                            s.form.set("reveal", "yes");
                        })
                        .on_press(|s: &mut Window| s.form.set("reveal", "yes")),
                )
                .child(
                    chrome::button(
                        "reveal",
                        if open {
                            "Hide the list"
                        } else {
                            "Show the list"
                        },
                        &chrome::DOWN,
                    )
                    .on_press(|s: &mut Window, tx: &mut Tx| {
                        s.form.flip("reveal");
                        s.form.selected = 0;
                        tx.focus("filter", false)
                    }),
                ),
        );
        if !f.data.is_object() {
            return body;
        }
        if open {
            let indices = self.trackers();
            let mut list = col()
                .key("presets")
                .w_full()
                .max_h(320.)
                .scroll(ScrollSpec::default());
            if indices.is_empty() {
                list = list.child(hint("No tracker in the list has that name."))
            }
            for (i, index) in indices.into_iter().enumerate() {
                let p = f.data["presets"][index].clone();
                list = list.child(
                    group()
                        .h(32.)
                        .px(8.)
                        .radius(5.)
                        .fill(if i == f.selected { tint() } else { panel() })
                        .hover(hover())
                        .cursor(Cursor::Pointer)
                        .key(format!("preset-{}", i + 1))
                        .child(label(string(&p["name"]), 14., 400., foreground()))
                        .child(spacer())
                        .child(hint(string(&p["network"])))
                        .on_press(move |s: &mut Window, tx: &mut Tx| s.choose(p.clone(), tx)),
                );
            }
            body = body.child(list);
        }
        let custom = f.data["custom"].clone();
        body.child(hint(format!(
            "{} trackers, each with its server already filled in.",
            items(&f.data["presets"]).len()
        )))
        .child(
            action("custom", string(&custom["name"]))
                .on_press(move |s: &mut Window, tx: &mut Tx| s.choose(custom.clone(), tx)),
        )
        .child(nav("soju", "Import from soju", Screen::Soju))
    }
    fn create(&mut self) {
        let f = &self.form;
        let mut values = json!({});
        for field in items(&f.data["fields"]) {
            let name = string(&field["name"]);
            if name == "announce_invite" && !f.on("announce") {
                continue;
            }
            let fill = items(&field["fill"]);
            let mut value = f.get(&format!("field-{name}")).to_owned();
            if !fill.is_empty() && value.is_empty() {
                let mut typed = json!({});
                for token in fill.iter().map(string) {
                    let key = format!("token-{token}");
                    if f.fields.contains_key(&key) {
                        typed[token] = json!(f.get(&key))
                    }
                }
                value = self.chat.invite(field, f.get("field-nick"), typed);
            }
            if value.is_empty() && field["required"] == true {
                self.form.error = format!("{} is required", string(&field["label"]));
                return;
            }
            if !value.is_empty() {
                values[name] = json!(value)
            }
        }
        let data = json!({"preset":f.data["id"],"values":values,"channels":f.get("channels").split(|c:char|c==','||c.is_whitespace()).filter(|v|!v.is_empty()).collect::<Vec<_>>(),"joinAnnounce":f.on("announce"),"address":f.get("address"),"tls":f.on("tls")});
        self.fetch(Call::Create(data), Self::finish)
    }
    fn setup_view(&self) -> El {
        let f = &self.form;
        let p = &f.data;
        let mut body = stack()
            .child(nav("back", "Back", Screen::Add))
            .child(heading(string(&p["name"])))
            .child(f.field("address", "Server address", false))
            .child(f.toggle("tls", "TLS"));
        if !items(&p["announce"]).is_empty() {
            body = body.child(f.toggle("announce", "Join announce channels"))
        }
        if p["keyPage"].is_string() {
            body = body.child(link("key-page", "Find your IRC key", string(&p["keyPage"])))
        }
        let mut tokens = std::collections::HashSet::new();
        for field in items(&p["fields"]) {
            let name = string(&field["name"]);
            if name == "announce_invite" && !f.on("announce") {
                continue;
            }
            let fill = items(&field["fill"]);
            if !fill.is_empty() {
                for part in self.chat.parts(&field["fill"]) {
                    if tokens.insert(part.token.clone()) {
                        body = body.child(f.field(
                            &format!("token-{}", part.token),
                            &part.label,
                            part.secret,
                        ))
                    }
                }
            }
            let title = string(&field["label"]);
            body = body.child(f.field(
                &format!("field-{name}"),
                &if fill.is_empty() {
                    format!(
                        "{title}{}",
                        if field["required"] == true { " *" } else { "" }
                    )
                } else {
                    format!("{title} · override")
                },
                field["secret"] == true || !fill.is_empty(),
            ));
            if field["help"].is_string() {
                body = body.child(hint(string(&field["help"])))
            }
        }
        body.child(f.field("channels", "Channels", false))
            .child(action("create", "Add network").on_press(Window::create))
    }
    fn soju_login(&self) -> Value {
        let f = &self.form;
        json!({"address":f.get("address").trim(),"tls":f.on("tls"),"username":f.get("username").trim(),"password":f.get("password")})
    }
    fn soju_view(&self) -> El {
        let f = &self.form;
        let busy = f.busy.is_some();
        let mut body = stack().child(nav("back", "Back", Screen::Add));
        if !f.data["networks"].is_array() {
            return body
                .child(hint("blabbrr signs in to each network through soju, so the channels and the history stay in soju."))
                .child(f.field("address", "Server", false))
                .child(hint("The address and port that soju listens on."))
                .child(f.toggle("tls", "Use an encrypted connection (TLS)"))
                .child(f.field("username", "Username", false))
                .child(hint("Your soju username alone, without a network after it."))
                .child(f.field("password", "Password", true))
                .child(action("discover", if busy { "Asking soju" } else { "Find networks" })
                    .disabled(busy || ["address", "username", "password"].iter().any(|key| f.get(key).is_empty()))
                    .on_press(|s: &mut Window| s.fetch(Call::Soju(s.soju_login()), Self::store)));
        }
        let picker = self
            .chat
            .soju_picker(&f.data["networks"], f.get("username"), &f.skipped);
        body = body.child(hint(picker.hint));
        for network in picker.rows {
            let name = network.name;
            let mark = if network.checked { "✓" } else { "○" };
            body = body.child(
                group()
                    .child(
                        action(&format!("soju-{name}"), &format!("{mark}  {name}"))
                            .disabled(busy || network.added)
                            .on_press(move |s: &mut Window| {
                                if !s.form.skipped.remove(&name) {
                                    s.form.skipped.insert(name.clone());
                                }
                            }),
                    )
                    .child(hint(network.host)),
            );
            if !network.detail.is_empty() {
                body = body.child(hint(network.detail));
            }
        }
        body.child(
            action("another-login", "Use another soju login")
                .disabled(busy)
                .on_press(|s: &mut Window, tx: &mut Tx| {
                    s.form.data = Value::Null;
                    s.form.error.clear();
                    s.form.skipped.clear();
                    tx.focus("address", false);
                }),
        )
        .child(
            action("import", if busy { "Importing" } else { &picker.action })
                .disabled(busy || picker.names.is_empty())
                .on_press(move |s: &mut Window| {
                    s.fetch(
                        Call::Import(s.soju_login(), picker.names.clone()),
                        Self::finish,
                    )
                }),
        )
    }
    pub fn network_view(&self) -> El {
        match self.screen {
            Screen::Network(id) => self.network_settings(id),
            Screen::Remove(id) => {
                let Some(network) = self.chat.networks.iter().find(|n| n.id == id) else {
                    return stack().child(hint("Network unavailable"));
                };
                let controls = &network.controls;
                let busy = self.form.busy.is_some();
                let mut actions = group()
                    .flex_wrap()
                    .justify_end()
                    .child(nav("cancel", "Cancel", Screen::None).disabled(busy));
                if !controls.stopped {
                    actions = actions.child(
                        action("disconnect-instead", "Disconnect instead")
                            .disabled(busy)
                            .on_press(move |s: &mut Window| {
                                s.fetch(Call::Connect(id, false), Self::finish)
                            }),
                    );
                }
                stack()
                    .child(heading(&controls.title))
                    .child(hint(&controls.warning))
                    .child(actions.child(
                        action("confirm", "Remove").disabled(busy).on_press(
                            move |s: &mut Window| s.fetch(Call::Remove(id), Self::finish),
                        ),
                    ))
            }
            Screen::Setup => self.setup_view(),
            Screen::Soju => self.soju_view(),
            _ => self.add_network(),
        }
    }
}
