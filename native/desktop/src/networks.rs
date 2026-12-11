use super::*;

impl Window {
    fn fold_network(&mut self, id: u64) {
        if !self.folded.remove(&id) {
            self.folded.insert(id);
        }
        self.settings["folded"] = json!(self.folded);
        self.persist();
    }
    pub fn sidebar_rooms(&self) -> El {
        let mut list = col().w_full();
        let prefs = &self.chat.preferences;
        let mut networks: Vec<_> = self.chat.networks.iter().collect();
        let gather = prefs["gatherMuted"] != false;
        if gather {
            networks.sort_by_key(|n| n.muted)
        }
        let mut grouped = false;
        for n in networks {
            if gather && n.muted {
                if !grouped {
                    grouped = true;
                    list = list.child(action("muted-networks", "Muted networks").on_press(
                        |s: &mut Window| {
                            s.settings["showMuted"] = json!(s.settings["showMuted"] != true);
                            s.persist()
                        },
                    ));
                }
                if self.settings["showMuted"] != true
                    && self.chat.channel().is_none_or(|c| c.network != n.id)
                {
                    continue;
                }
            }
            let id = n.id;
            let folded = self.folded.contains(&id);
            let server = self
                .chat
                .channels
                .iter()
                .find(|c| c.network == id && c.kind == "server")
                .map(|c| c.id);
            let fold = move |s: &mut Window| s.fold_network(id);
            let mut header = group()
                .on_secondary_press(move |s: &mut Window, _, tx| s.show(Screen::Network(id), tx))
                .h(28.)
                .pl(4.)
                .hover_group()
                .gap(8.)
                .child(
                    rune::icon(
                        if folded {
                            &chrome::RIGHT
                        } else {
                            &chrome::DOWN
                        },
                        16.,
                    )
                    .color(dim())
                    .key(format!("fold-{id}"))
                    .cursor(Cursor::Pointer)
                    .on_press(fold),
                );
            if prefs["networkIcons"] != false {
                header = header.child(self.icon(n).unwrap_or_else(|| {
                    let ink = nick_color(&n.name);
                    row()
                        .size(16., 16.)
                        .center()
                        .radius(4.)
                        .fill(mix(panel(), ink, 0.18))
                        .child(label(
                            n.name
                                .chars()
                                .next()
                                .unwrap_or('?')
                                .to_uppercase()
                                .to_string(),
                            10.,
                            650.,
                            ink,
                        ))
                }))
            }
            let color = if n.phase == "ready" && self.chat.link == Link::Live {
                Color::srgb(0x38d480)
            } else {
                dim()
            };
            list = list.child(
                header
                    .child(
                        label(
                            &n.name,
                            14.,
                            700.,
                            if n.muted { dim() } else { foreground() },
                        )
                        .truncate()
                        .key(format!("network-{id}"))
                        .cursor(Cursor::Pointer)
                        .on_press(move |s: &mut Window, tx: &mut Tx| {
                            if s.chat.preferences["networkClick"] == "fold" || server.is_none() {
                                fold(s)
                            } else if let Some(room) = server {
                                s.open(room, tx)
                            }
                        }),
                    )
                    .child(el().size(8., 8.).radius(4.).fill(color))
                    .child(spacer())
                    .child(
                        chrome::button(&format!("manage-{id}"), "Network settings", &chrome::GEAR)
                            .size(28., 26.)
                            .group_opacity(0., 1.)
                            .on_press(move |s: &mut Window, tx: &mut Tx| {
                                s.show(Screen::Network(id), tx)
                            }),
                    ),
            );
            if n.phase != "ready" {
                list = list.child(hint(format!("{} {}", n.phase, n.detail)))
            }

            let mut private = false;
            for c in self.chat.channels.iter().filter(|c| {
                c.network == id
                    && !c.closed
                    && (!folded || self.chat.active == Some(c.id) || c.waiting)
            }) {
                if c.kind == "server" && prefs["networkClick"] != "fold" {
                    continue;
                }
                if c.kind == "query" && !private {
                    private = true;
                    list = list.child(hint("Private messages").pt(6.))
                }
                list = list.child(self.room_button(c, n.muted))
            }
        }
        list
    }
    fn room_button(&self, c: &blabbrr_core::Channel, network_muted: bool) -> El {
        let id = c.id;
        let selected = self.chat.active == Some(id);
        let name = if c.kind == "server" {
            "Server messages"
        } else {
            &c.name
        };
        let mut button = group()
            .key(format!("room-{id}"))
            .on_secondary_press(move |s: &mut Window, _, tx: &mut Tx| s.show(Screen::Room(id), tx))
            .role("button")
            .label(name.to_owned())
            .focusable(true)
            .cursor(Cursor::Pointer)
            .h(28.)
            .pl(30.)
            .pr(8.)
            .radius(7.)
            .fill(if selected { hover() } else { panel() })
            .hover(hover())
            .on_press(move |s: &mut Window, tx: &mut Tx| s.open(id, tx))
            .child(
                label(
                    name,
                    16.,
                    if c.waiting { 650. } else { 400. },
                    if selected {
                        foreground()
                    } else if c.muted || network_muted {
                        dim()
                    } else {
                        mix(panel(), foreground(), 0.84)
                    },
                )
                .min_w(0.)
                .grow(1.)
                .truncate(),
            );
        if c.muted || network_muted {
            button = button.child(rune::icon(&chrome::MUTE, 14.).color(dim()))
        } else if c.mentions > 0 {
            button = button.child(label(format!("@{}", c.mentions), 12., 700., blue()))
        } else if c.unread > 0 {
            button = button.child(label(c.unread.to_string(), 12., 600., dim()))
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
        let mut commands = group();
        if let Some(room) = self
            .chat
            .channels
            .iter()
            .find(|c| c.kind == "server" && c.network == id)
            .map(|c| c.id)
        {
            commands = commands.child(
                action("server-messages", "Open server messages")
                    .on_press(move |s: &mut Window, tx: &mut Tx| s.open(room, tx)),
            );
        }
        let fold = if self.folded.contains(&id) {
            "Expand channels"
        } else {
            "Collapse channels"
        };
        body = body.child(commands.child(action("fold-network", fold).on_press(
            move |s: &mut Window, tx: &mut Tx| {
                s.fold_network(id);
                s.show(Screen::None, tx)
            },
        )));
        if !f.data.is_object() {
            return body;
        }
        let unread: Vec<_> = self
            .chat
            .channels
            .iter()
            .filter(|c| c.network == id && c.behind)
            .map(|c| c.id)
            .collect();
        if !unread.is_empty() {
            body = body.child(
                action("mark-all", "Mark all as read")
                    .on_press(move |s: &mut Window| s.chat.mark_read(&unread)),
            )
        }
        let connected = f.data["connected"] == true;
        let muted = n.muted;
        body = body.child(
            group()
                .child(
                    action("connect", if connected { "Disconnect" } else { "Connect" }).on_press(
                        move |s: &mut Window| s.fetch(Call::Connect(id, !connected), Self::finish),
                    ),
                )
                .child(
                    action("mute-network", if muted { "Unmute" } else { "Mute" }).on_press(
                        move |s: &mut Window| s.fetch(Call::Mute(id, !muted), Self::finish),
                    ),
                ),
        );
        let ids: Vec<_> = self.chat.networks.iter().map(|n| n.id).collect();
        if ids.len() > 1 {
            let pos = ids.iter().position(|v| *v == id).unwrap();
            let mut order = group();
            for (key, title, to) in [
                ("up", "Move up", pos.saturating_sub(1)),
                ("down", "Move down", (pos + 1).min(ids.len() - 1)),
            ] {
                if to == pos {
                    continue;
                }
                let mut new = ids.clone();
                new.swap(pos, to);
                order = order.child(action(key, title).on_press(move |s: &mut Window| {
                    s.fetch(Call::Order(new.clone()), Self::finish)
                }));
            }
            body = body.child(order)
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
            .child(nav("remove-network", "Remove network…", Screen::Remove(id)))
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
    fn soju_view(&self) -> El {
        let f = &self.form;
        let mut body = stack()
            .child(nav("back", "Back", Screen::Add))
            .child(f.field("address", "soju address", false))
            .child(f.toggle("tls", "TLS"))
            .child(f.field("username", "Username", false))
            .child(f.field("password", "Password", true))
            .child(action("discover", "Find networks").on_press(|s: &mut Window| s.soju(false)));
        for (i, n) in items(&f.data["networks"]).iter().enumerate() {
            let name = string(&n["name"]);
            body = body.child(if n["added"] == true {
                hint(format!("{name} · Already added"))
            } else {
                f.toggle(&format!("choice-{i}"), name)
            })
        }
        if f.data.is_object() {
            body = body
                .child(action("import", "Import selected").on_press(|s: &mut Window| s.soju(true)))
        }
        body
    }
    fn soju(&mut self, import: bool) {
        let f = &self.form;
        let data = json!({"address":f.get("address"),"tls":f.on("tls"),"username":f.get("username"),"password":f.get("password")});
        if import {
            let names = items(&f.data["networks"])
                .iter()
                .enumerate()
                .filter(|(i, n)| n["added"] != true && f.on(&format!("choice-{i}")))
                .map(|(_, n)| string(&n["name"]).to_owned())
                .collect();
            self.fetch(Call::Import(data, names), Self::finish)
        } else {
            self.fetch(Call::Soju(data), Self::store)
        }
    }
    pub fn network_view(&self) -> El {
        match self.screen {
            Screen::Network(id) => self.network_settings(id),
            Screen::Remove(id) => stack()
                .child(heading(
                    self.chat
                        .networks
                        .iter()
                        .find(|n| n.id == id)
                        .map_or("", |n| &n.name),
                ))
                .child(hint("This deletes the network and its history."))
                .child(nav("cancel", "Cancel", Screen::Network(id)))
                .child(
                    action("confirm", "Delete network and history")
                        .on_press(move |s: &mut Window| s.fetch(Call::Remove(id), Self::finish)),
                ),
            Screen::Setup => self.setup_view(),
            Screen::Soju => self.soju_view(),
            _ => self.add_network(),
        }
    }
}
