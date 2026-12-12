use super::*;
use blabbrr_core::{MuteTarget, RoomCommand, RoomMute};

fn allowed(data: &Value, kind: &str) -> bool {
    items(&data["may"]).iter().any(|v| v == kind)
}

impl Window {
    fn mute_room(&mut self, mute: &RoomMute) {
        let call = match mute.target {
            MuteTarget::Network(network) => Call::Mute(network, mute.muted),
            MuteTarget::Buffer(room) => Call::MuteRoom(room, mute.muted),
        };
        self.fetch(call, Self::finish)
    }

    pub fn room_command(&mut self, id: u64, command: RoomCommand, tx: &mut Tx) {
        self.overlay = None;
        let Some(menu) = self.chat.room_menu(id) else {
            return;
        };
        if !menu
            .groups
            .iter()
            .flatten()
            .any(|entry| entry.command == command)
        {
            return;
        }
        match command {
            RoomCommand::Read => self.chat.mark_read(&[id]),
            RoomCommand::Mute | RoomCommand::Unmute => self.mute_room(&menu.mute),
            RoomCommand::Hide | RoomCommand::Show => {
                self.ticket += 1;
                self.chat.request(
                    self.ticket,
                    Call::Previews(id, menu.preview.choice.unwrap_or_default()),
                );
                self.chat.notice = menu.preview.notice;
                self.version += 1;
                self.load_media();
            }
            RoomCommand::Settings => self.show(Screen::Modes(id), tx),
            RoomCommand::Leave => {
                self.chat.command(id, "/part");
            }
        }
    }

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
    }
    pub fn person_from_message(&mut self, id: u64, tx: &mut Tx) {
        if let Some(m) = self.chat.lines.iter().find(|m| m.id == id) {
            self.person(m.buffer, &m.nick.clone(), tx)
        }
    }
    pub fn mention_member(&mut self, nick: &str, tx: &mut Tx) {
        if let Some(text) = self.chat.append_mention(&self.draft.text, nick) {
            self.reset_completion();
            self.draft.replace_text_recorded(text);
            self.show(Screen::None, tx);
        }
    }
    pub fn toggle_people(&mut self) {
        self.people_filter.clear();
        self.settings["hidePeople"] = json!(self.settings["hidePeople"] != true);
        self.version += 1;
        self.persist();
    }
    pub fn people_rows(&self, room: u64, people: std::rc::Rc<blabbrr_core::People>) -> El {
        let rem = self.rem();
        if self.members.is_null() {
            return if self.roster.is_some() {
                col()
            } else {
                stack()
                    .padding(rem)
                    .child(hint("The member list did not load."))
                    .child(action("reload", "Try again").on_press(Window::roster))
            };
        }
        if people.rows.is_empty() {
            return hint(&people.empty).padding(rem);
        }
        let keys = people.clone();
        col()
            .w_full()
            .px(0.5 * rem)
            .pb(12.)
            .growth(rune::GrowthSpec::default())
            .virtual_rows(
                people.rows.len(),
                40.,
                move |_: &Window, i| keys.rows[i].key.clone().into(),
                move |_: &Window, i| Self::member_row(room, &people.rows[i], rem),
            )
    }
    fn member_row(room: u64, row: &blabbrr_core::MemberRow, rem: f32) -> El {
        use blabbrr_core::MemberContent;
        let line = group().h(row.height).px(0.5 * rem);
        match &row.content {
            MemberContent::Heading { title, count } => line
                .items_end()
                .gap(0.5 * rem)
                .pb(0.375 * rem)
                .child(label(title, 0.8125 * rem, 650., dim()))
                .child(label(count.to_string(), 0.8125 * rem, 450., dim())),
            MemberContent::Member {
                nick,
                symbol,
                role,
                mine,
                moderates,
            } => {
                let mut item = line.gap(0.3 * rem).radius(0.375 * rem);
                if !symbol.is_empty() {
                    let color = if matches!(role.as_deref(), Some("owner" | "op" | "admin")) {
                        blue()
                    } else {
                        dim()
                    };
                    item = item.child(label(symbol, rem, 650., color));
                }
                item = item.child(
                    label(nick, rem, 650., nick_color(nick))
                        .min_w(0.)
                        .truncate(),
                );
                if *mine {
                    return item
                        .child(spacer())
                        .child(label("you", 0.75 * rem, 400., dim()));
                }
                let nick = nick.clone();
                let target = nick.clone();
                let button = item
                    .hover(hover())
                    .cursor(Cursor::Pointer)
                    .role("button")
                    .label(format!("Mention {nick}"))
                    .focusable(true)
                    .on_press(move |s: &mut Window, tx: &mut Tx| s.mention_member(&nick, tx));
                Self::member_actions(room, target, button, *moderates, rem, row.height)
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
        for choice in self.chat.member_moves(room, &nick).into_iter().flatten() {
            let target = nick.clone();
            let kind = choice.kind;
            body = body.child(action(&kind, &choice.label).on_press(
                move |s: &mut Window, tx: &mut Tx| {
                    s.choose_move(room, &target, &kind, tx);
                },
            ));
        }
        body
    }
    pub fn load_modes(&mut self, data: Value, _: &mut Tx) {
        let Screen::Modes(room) = self.screen else {
            return;
        };
        if let Some(topic) = self.chat.channel_topic(room, &data, None) {
            self.form.set("topic", topic.current);
            self.form.set("channel-title", topic.title);
        }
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
    fn save_topic(&mut self) {
        let Screen::Modes(room) = self.screen else {
            return;
        };
        if let Some(request) = self
            .chat
            .channel_topic(room, &self.form.data, Some(self.form.get("topic")))
            .and_then(|v| v.request)
        {
            self.fetch(Call::Moderate(room, request), |s, result, _| {
                s.chat.notice = string(&result["note"]).to_owned();
            });
        }
    }

    fn modes(&self, room: u64) -> El {
        let f = &self.form;
        let vals = &f.data["settings"];
        let mut body = stack();
        if !vals.is_object() {
            return body;
        }
        if let Some(topic) = self.chat.channel_topic(room, &f.data, Some(f.get("topic"))) {
            body = body.child(heading("Topic"));
            if topic.locked {
                let text = if topic.current.is_empty() {
                    topic.placeholder
                } else {
                    topic.current
                };
                body = body
                    .child(
                        label(text, 14., 400., foreground())
                            .wrap()
                            .selectable(true)
                            .key("locked-topic")
                            .w_full()
                            .padding(10.)
                            .border(1., edge())
                            .radius(7.),
                    )
                    .child(hint(topic.hint));
            } else {
                body = body
                    .child(
                        f.input("topic", &topic.placeholder, false)
                            .label("Topic")
                            .disabled(f.busy.is_some())
                            .on_submit(|s: &mut Window, _| s.save_topic()),
                    )
                    .child(
                        action("apply-topic", &topic.action)
                            .disabled(f.busy.is_some() || topic.request.is_none())
                            .on_press(Self::save_topic),
                    );
            }
        }
        if let Some(note) = vals["note"].as_str() {
            body = body.child(hint(note))
        }
        for (kind, title) in [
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
                        data["on"] = json!(!value.is_empty());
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
                if let Some(menu) = self.chat.room_menu(id) {
                    body = body.child(
                        action("mute", &menu.mute.label)
                            .on_press(move |s: &mut Window| s.mute_room(&menu.mute)),
                    );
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
