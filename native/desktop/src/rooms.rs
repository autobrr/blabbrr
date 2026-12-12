use super::*;

fn allowed(data: &Value, kind: &str) -> bool {
    items(&data["may"]).iter().any(|v| v == kind)
}

impl Window {
    pub fn preview(&mut self, room: u64, url: &str, tx: &mut Tx) {
        self.show(Screen::Preview(room), tx);
        self.form.set("url", url);
        let Some(c) = self.chat.channels.iter().find(|c| c.id == room) else {
            return;
        };
        if c.previews_shown {
            self.fetch(Call::Preview(room, url.into()), Self::store);
        }
    }
    fn person(&mut self, room: u64, nick: &str, tx: &mut Tx) {
        self.show(Screen::Person(room), tx);
        self.form.set("nick", nick);
        self.form.set("reach", "nick");
    }
    pub fn person_from_message(&mut self, id: u64, tx: &mut Tx) {
        if let Some(m) = self.chat.lines.iter().find(|m| m.id == id) {
            self.person(m.buffer, &m.nick.clone(), tx)
        }
    }
    fn mention_member(&mut self, nick: &str, tx: &mut Tx) {
        if let Some(text) = self.chat.append_mention(&self.draft.text, nick) {
            self.reset_completion();
            self.draft.replace_text_recorded(text);
            self.show(Screen::None, tx);
        }
    }
    fn member_list(&self, room: u64) -> El {
        stack()
            .child(self.form.input("filter", "Find someone", false))
            .child(self.people_rows(room, self.form.get("filter")))
    }
    pub fn people_rows(&self, room: u64, filter: &str) -> El {
        if self.members.is_null() {
            return if self.roster.is_some() {
                col()
            } else {
                col().child(action("reload", "Try again").on_press(Window::roster))
            };
        }
        let people = self.chat.people(filter);
        let keys = people.clone();
        let mut body = col().w_full().child(hint(&people.summary));
        if people.rows.is_empty() {
            return body.child(hint(if filter.trim().is_empty() {
                format!(
                    "blabbrr is not in {} right now, so nobody is listed.",
                    self.chat.channel().map_or("", |c| &c.name)
                )
            } else {
                format!("Nobody here has “{}” in their name.", filter.trim())
            }));
        }
        body = body.child(
            col()
                .w_full()
                .growth(rune::GrowthSpec::default())
                .virtual_rows(
                    people.rows.len(),
                    40.,
                    move |_: &Window, i| keys.rows[i].key.clone().into(),
                    move |_: &Window, i| Self::member_row(room, &people.rows[i]),
                ),
        );
        body
    }
    fn member_row(room: u64, row: &blabbrr_core::MemberRow) -> El {
        use blabbrr_core::MemberContent;
        let line = group().h(row.height);
        match &row.content {
            MemberContent::Heading { title, count } => line
                .pt(8.)
                .child(label(title, 13., 650., dim()))
                .child(hint(count.to_string())),
            MemberContent::Member {
                nick,
                symbol,
                role,
                mine,
            } => {
                let mut item = line.gap(5.).radius(6.);
                if !symbol.is_empty() {
                    let color = if matches!(role.as_deref(), Some("owner" | "op" | "admin")) {
                        blue()
                    } else {
                        dim()
                    };
                    item = item.child(label(symbol, 16., 600., color));
                }
                item = item.child(label(nick, 16., 650., nick_color(nick)).truncate());
                if *mine {
                    return item.child(spacer()).child(hint("you"));
                }
                let nick = nick.clone();
                let target = nick.clone();
                item.hover(hover())
                    .cursor(Cursor::Pointer)
                    .role("button")
                    .label(format!("Mention {nick}"))
                    .focusable(true)
                    .on_press(move |s: &mut Window, tx: &mut Tx| s.mention_member(&nick, tx))
                    .on_secondary_press(move |s: &mut Window, _, tx| s.person(room, &target, tx))
            }
        }
    }
    fn member(&self, room: u64) -> El {
        let f = &self.form;
        let nick = f.get("nick").to_owned();
        let mention = nick.clone();
        let mut body = stack().child(heading(&nick));
        if let Some(person) = items(&self.members["members"])
            .iter()
            .find(|v| v["nick"] == nick)
        {
            for key in ["role", "account", "host"] {
                if let Some(v) = person[key].as_str() {
                    body = body.child(hint(format!("{key} · {v}")))
                }
            }
        }
        body = body
            .child(
                group()
                    .child(action("mention", "Mention").on_press(
                        move |s: &mut Window, tx: &mut Tx| s.mention_member(&mention, tx),
                    ))
                    .child(action("from", "Search messages").on_press(
                        |s: &mut Window, tx: &mut Tx| {
                            let query = format!("from:{}", s.form.get("nick"));
                            s.show(Screen::Search, tx);
                            s.form.set("filter", query);
                            s.search(false)
                        },
                    )),
            )
            .child(f.input("dm", "Private message", false))
            .child(
                action("private", "Send privately").on_press(|s: &mut Window, tx: &mut Tx| {
                    let text = s.form.get("dm").trim();
                    if !text.is_empty()
                        && s.chat
                            .send(&format!("/query {} {text}", s.form.get("nick")))
                    {
                        s.show(Screen::None, tx)
                    }
                }),
            );
        let moves = self.chat.moderation(&nick, f.get("reach"));
        let by_nick = self.chat.moderation(&nick, "nick");
        if !by_nick.is_empty() {
            body = body
                .child(heading("Moderation"))
                .child(f.input("reason", "Reason", false));
            if by_nick.iter().any(|v| !v.mask.is_empty()) {
                let mut reach = group();
                for option in ["nick", "host", "account"] {
                    if !self
                        .chat
                        .moderation(&nick, option)
                        .iter()
                        .any(|v| !v.mask.is_empty())
                    {
                        continue;
                    }
                    reach = reach.child(
                        action(
                            option,
                            &format!(
                                "{}{}",
                                if f.get("reach") == option { "✓ " } else { "" },
                                option
                            ),
                        )
                        .on_press(move |s: &mut Window| s.form.set("reach", option)),
                    );
                }
                body = body
                    .child(reach)
                    .child(f.toggle("kick-too", "Kick when banning"))
            }
            for choice in moves {
                let kind = choice.kind;
                let asks = choice.asks;
                let title = if choice.mask.is_empty() {
                    choice.label
                } else {
                    format!("{} {}", choice.label, choice.mask)
                };
                let mut data = json!({"kind":kind,"nick":nick});
                if matches!(kind.as_str(), "ban" | "quiet") {
                    data["reach"] = json!(f.get("reach"))
                }
                if kind == "ban" {
                    data["kick"] = json!(f.on("kick-too"))
                }
                if matches!(kind.as_str(), "ban" | "kick") && !f.get("reason").is_empty() {
                    data["reason"] = json!(f.get("reason"))
                }
                body = body.child(action(&kind, &title).on_press(move |s: &mut Window| {
                    if !asks || s.form.get("confirm") == kind {
                        s.fetch(Call::Moderate(room, data.clone()), Self::finish)
                    } else {
                        s.form.set("confirm", &kind);
                        s.form.error =
                            format!("Press again to confirm {kind} for {}", s.form.get("nick"))
                    }
                }))
            }
        }
        body
    }
    pub fn load_modes(&mut self, data: Value, _: &mut Tx) {
        self.form.set(
            "topic",
            self.chat
                .channel()
                .and_then(|c| c.topic.as_ref())
                .map_or("", |v| &v.text),
        );
        self.form.set(
            "limit",
            data["settings"]["limit"]
                .as_u64()
                .map(|v| v.to_string())
                .unwrap_or_default(),
        );
        self.form.set("key", string(&data["settings"]["key"]));
        self.form.data = data;
    }
    fn modes(&self, room: u64) -> El {
        let f = &self.form;
        let vals = &f.data["settings"];
        let mut body = stack();
        if let Some(note) = vals["note"].as_str() {
            body = body.child(hint(note))
        }
        for (kind, title) in [
            ("topic", "Topic"),
            ("invite", "Invite"),
            ("key", "Channel key"),
            ("limit", "User limit"),
        ] {
            if !allowed(&f.data, kind) {
                continue;
            }
            body = body.child(f.field(kind, title, kind == "key")).child(
                action(
                    &format!("apply-{kind}"),
                    if kind == "invite" { "Invite" } else { "Apply" },
                )
                .on_press(move |s: &mut Window| {
                    let value = s.form.get(kind);
                    let mut data = json!({"kind":kind});
                    if kind == "invite" {
                        data["nick"] = json!(value)
                    } else {
                        data["text"] = json!(value);
                        if kind != "topic" {
                            data["on"] = json!(!value.is_empty())
                        }
                        if kind == "key" && value.is_empty() {
                            data["text"] = s.form.data["settings"]["key"].clone()
                        }
                    }
                    s.fetch(Call::Moderate(room, data), Self::finish)
                }),
            );
        }
        for (k, title) in [
            ("moderated", "Moderated"),
            ("inviteOnly", "Invite only"),
            ("topicLock", "Topic lock"),
        ] {
            let on = vals[k] == true;
            let control = action(k, &format!("{}  {title}", if on { "✓" } else { "○" }));
            body = body.child(if allowed(&f.data, k) {
                control.on_press(move |s: &mut Window| {
                    s.fetch(
                        Call::Moderate(room, json!({"kind":k,"on":!on})),
                        Self::finish,
                    )
                })
            } else {
                control.disabled(true)
            })
        }
        for list in items(&vals["lists"]) {
            let name = string(&list["name"]);
            let kind = match name {
                "bans" => "unban",
                "quiets" => "unquiet",
                "exemptions" => "unexempt",
                "invexes" => "uninvex",
                _ => continue,
            };
            body = body.child(heading(name));
            if let Some(note) = list["note"].as_str() {
                body = body.child(hint(note))
            }
            for (i, item) in items(&list["entries"]).iter().enumerate() {
                let mask = string(&item["mask"]).to_owned();
                body = body.child(hint(format!(
                    "{}  {}  {}",
                    mask,
                    string(&item["by"]),
                    string(&item["at"])
                )));
                if allowed(&f.data, kind) {
                    body = body.child(action(&format!("{kind}-{i}"), "Remove").on_press(
                        move |s: &mut Window| {
                            s.fetch(
                                Call::Moderate(room, json!({"kind":kind,"mask":mask})),
                                Self::finish,
                            )
                        },
                    ))
                }
            }
        }
        body
    }
    fn message_actions(&self, id: u64) -> El {
        let Some(m) = self.chat.lines.iter().find(|m| m.id == id) else {
            return stack();
        };
        let room = m.buffer;
        let mut body = stack()
            .child(heading(&m.nick))
            .child(hint(&m.text).selectable(true));
        let text = m.text.clone();
        body = body.child(
            group()
                .child(
                    action("reply", "Reply")
                        .on_press(move |s: &mut Window, tx: &mut Tx| s.start_reply(id, "auto", tx)),
                )
                .child(
                    action("copy", "Copy").on_press(move |s: &mut Window, tx: &mut Tx| {
                        tx.copy(&text);
                        s.show(Screen::None, tx)
                    }),
                )
                .child(
                    action("person", "Member")
                        .on_press(move |s: &mut Window, tx: &mut Tx| s.person_from_message(id, tx)),
                ),
        );
        for (i, url) in self
            .chat
            .rows
            .iter()
            .find(|r| self.chat.lines[r.first].id == m.id)
            .into_iter()
            .flat_map(|r| &r.links)
            .enumerate()
        {
            let link = url.to_owned();
            body = body.child(
                action(&format!("preview-{i}"), "View link")
                    .on_press(move |s: &mut Window, tx: &mut Tx| s.preview(room, &link, tx)),
            )
        }
        let relay = m.via.is_none();
        let nick = m.via.as_ref().unwrap_or(&m.nick).clone();
        body.child(
            action(
                "relay",
                &format!(
                    "{} {nick}",
                    if relay {
                        "Read relayed messages from"
                    } else {
                        "Stop reading relays from"
                    }
                ),
            )
            .on_press(move |s: &mut Window| {
                s.fetch(Call::Relay(room, nick.clone(), relay), Self::finish)
            }),
        )
    }
    pub fn room_view(&self) -> El {
        let f = &self.form;
        match self.screen {
            Screen::Members(room) => self.member_list(room),
            Screen::Person(room) => self.member(room),
            Screen::Modes(room) => self.modes(room),
            Screen::Message(id) => self.message_actions(id),
            Screen::Preview(room) => {
                let mut body = stack()
                    .child(heading(string(&f.data["title"])))
                    .child(hint(string(&f.data["description"])))
                    .child(hint(f.get("url")).selectable(true))
                    .child(link("open-url", "Open in browser", f.get("url")));
                if let Some(site) = f.data["site"].as_str()
                    && let Some(options) = self.chat.preview_options(room, site)
                {
                    let host = site.to_owned();
                    body = body
                        .child(action("hide-site", &options.site.label).on_press(
                            move |s: &mut Window, tx: &mut Tx| {
                                let change = s.chat.preview_site(&host, true);
                                s.change_preview(
                                    change,
                                    options.site.notice.clone(),
                                    media::Undo::Site(host.clone()),
                                    tx,
                                )
                            },
                        ))
                        .child(action("hide-here", &options.room.label).on_press(
                            move |s: &mut Window, tx: &mut Tx| {
                                let change = Call::Previews(
                                    room,
                                    options.room.choice.clone().unwrap_or_default(),
                                );
                                let undo = media::Undo::Room(
                                    room,
                                    options.room.before.clone().unwrap_or_default(),
                                );
                                s.change_preview(change, options.room.notice.clone(), undo, tx)
                            },
                        ));
                }
                body
            }
            Screen::Leave(room) => stack()
                .child(nav("cancel", "Cancel", Screen::Room(room)))
                .child(action("part", "Leave channel").on_press(
                    move |s: &mut Window, tx: &mut Tx| {
                        if s.chat.command(room, "/part") {
                            s.show(Screen::None, tx)
                        }
                    },
                )),
            Screen::Room(id) => {
                let Some(c) = self.chat.channels.iter().find(|c| c.id == id) else {
                    return stack();
                };
                let mut body = stack().child(heading(&c.name));
                if c.behind {
                    body = body.child(action("mark-read", "Mark as read").on_press(
                        move |s: &mut Window, tx: &mut Tx| {
                            s.chat.mark_read(&[id]);
                            s.show(Screen::None, tx)
                        },
                    ))
                }
                if let Some(t) = &c.topic {
                    body = body.child(hint(&t.text).selectable(true));
                    if let Some(by) = &t.by {
                        body = body.child(hint(format!("Set by {by}")))
                    }
                }
                if c.kind == "channel" {
                    body = body.child(
                        group()
                            .child(nav("show-members", "Members", Screen::Members(id)))
                            .child(nav("modes", "Channel settings", Screen::Modes(id))),
                    )
                }
                if let Some(mute) = self.chat.room_mute(id) {
                    body =
                        body.child(action("mute", &mute.label).on_press(move |s: &mut Window| {
                            use blabbrr_core::MuteTarget;
                            let call = match mute.target {
                                MuteTarget::Network(network) => Call::Mute(network, mute.muted),
                                MuteTarget::Buffer(room) => Call::MuteRoom(room, mute.muted),
                            };
                            s.fetch(call, Self::finish)
                        }));
                }
                if c.kind != "server" {
                    let mut options = group();
                    for (choice, title) in [("", "Default"), ("on", "On"), ("off", "Off")] {
                        options = options.child(
                            action(
                                &format!("preview-{choice}"),
                                &format!(
                                    "{}{}",
                                    if choice == c.previews { "✓ " } else { "" },
                                    title
                                ),
                            )
                            .on_press(move |s: &mut Window| {
                                s.fetch(Call::Previews(id, choice.into()), Self::finish)
                            }),
                        );
                    }
                    body = body.child(heading("Link previews")).child(options)
                }
                body = body
                    .child(nav(
                        "connection",
                        "Network settings",
                        Screen::Network(c.network),
                    ))
                    .child(f.input("join-name", "Channel name", false))
                    .child(f.input("join-key", "Channel key (optional)", true))
                    .child(action("join", "Join channel").on_press(
                        |s: &mut Window, tx: &mut Tx| {
                            if !s.form.get("join-name").is_empty()
                                && s.chat.send(&format!(
                                    "/join {} {}",
                                    s.form.get("join-name"),
                                    s.form.get("join-key")
                                ))
                            {
                                s.show(Screen::None, tx)
                            }
                        },
                    ));
                if c.kind == "channel" {
                    body = body.child(nav("leave", "Leave channel…", Screen::Leave(id)))
                }
                body
            }
            _ => stack(),
        }
    }
}
