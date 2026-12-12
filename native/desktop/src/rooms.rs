use super::*;
use blabbrr_core::{MuteTarget, RoomCommand, RoomMute};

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
                self.notices.note(&menu.preview.notice, tx);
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
            self.chat.edited();
            self.draft.replace_text_recorded(text);
            self.show(Screen::None, tx);
        }
    }
    pub fn toggle_people(&mut self, room: u64, placement: Placement, tx: &mut Tx) {
        match placement {
            Placement::Dock | Placement::Hidden => self.toggle_dock(Dock::People, tx),
            Placement::Pane | Placement::Sheet => {
                self.show(Screen::Members { room, placement }, tx)
            }
            Placement::Absent => {}
        }
    }
    pub fn close_people(&mut self, tx: &mut Tx) {
        if matches!(self.screen, Screen::Members { .. }) {
            self.show(Screen::None, tx);
        } else {
            self.toggle_dock(Dock::People, tx);
        }
        tx.focus("members", false);
    }
    pub fn toggle_dock(&mut self, dock: Dock, tx: &mut Tx) {
        let key = match dock {
            Dock::Channels => "hideChannels",
            Dock::People => {
                self.people_filter.clear();
                "hidePeople"
            }
        };
        tx.instant();
        self.settings[key] = json!(self.settings[key] != true);
        self.version += 1;
        self.persist();
    }
    pub fn people_rows(&self, room: u64, people: std::rc::Rc<blabbrr_core::People>) -> El {
        let rem = self.rem();
        match self.chat.roster.state {
            RosterState::None | RosterState::Loading => return col(),
            RosterState::Failed => {
                return stack()
                    .padding(rem)
                    .child(hint("The member list did not load."))
                    .child(
                        action("reload", "Try again")
                            .on_press(|s: &mut Window| s.chat.retry_members()),
                    );
            }
            RosterState::Ready { .. } => {}
        }
        let Some(member) = people
            .rows
            .iter()
            .find(|row| matches!(row.content, blabbrr_core::MemberContent::Member { .. }))
        else {
            return hint(&people.empty).padding(rem);
        };
        let keys = people.clone();
        col()
            .w_full()
            .px(0.5 * rem)
            .pb(12.)
            .growth(rune::GrowthSpec::default())
            .virtual_rows(
                people.rows.len(),
                member.height,
                move |_: &Window, i| keys.rows[i].key.clone().into(),
                move |s: &Window, i| s.member_row(room, &people.rows[i], rem),
            )
    }
    fn member_row(&self, room: u64, row: &blabbrr_core::MemberRow, rem: f32) -> El {
        use blabbrr_core::MemberContent;
        let line = group().h(row.height).px(0.5 * rem);
        match &row.content {
            MemberContent::Heading { title, count } => line
                .items_end()
                .gap(0.5 * rem)
                .pb(0.1875 * rem)
                .child(label(title, 0.8125 * rem, 650., dim()))
                .child(label(count.to_string(), 0.8125 * rem, 450., dim())),
            MemberContent::Member {
                nick,
                symbol,
                role,
                mine,
                moderates,
            } => {
                let mut item = line.gap(0.3 * rem).radius(radius_sm(rem));
                if !symbol.is_empty() {
                    let color = if matches!(role.as_deref(), Some("owner" | "op" | "admin")) {
                        blue()
                    } else {
                        dim()
                    };
                    item = item.child(
                        rune::row()
                            .w(1.125 * rem)
                            .center()
                            .child(label(symbol, rem, 650., color)),
                    );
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
                self.member_actions(room, target, button, *moderates, rem, row.height)
            }
        }
    }
    fn member(&self, room: u64) -> El {
        let f = &self.form;
        let nick = f.get("nick").to_owned();
        let mention = nick.clone();
        let mut body = stack().child(heading(&nick));
        if let Some(person) = self.chat.roster.members().iter().find(|v| v.nick == nick) {
            for (key, value) in [
                ("role", &person.role),
                ("account", &person.account),
                ("host", &person.host),
            ] {
                if let Some(v) = value {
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
            .child(action("private", "Send privately").on_press(
                move |s: &mut Window, tx: &mut Tx| {
                    let text = s.form.get("dm").trim();
                    if !text.is_empty()
                        && s.chat
                            .command(room, &format!("/query {} {text}", s.form.get("nick")))
                    {
                        s.show(Screen::None, tx)
                    }
                },
            ));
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
    fn message_actions(&self, id: u64) -> El {
        let Some(m) = self.chat.lines.iter().find(|m| m.id == id) else {
            return stack();
        };
        let room = m.buffer;
        let mut body = stack()
            .child(heading(&m.nick))
            .child(hint(&m.text).selectable(true));
        body = body.child(
            group()
                .child(
                    action("reply", layout::MESSAGE_REPLY)
                        .on_press(move |s: &mut Window, tx: &mut Tx| s.start_reply(id, tx)),
                )
                .child(action("copy", layout::MESSAGE_IDLE).on_press(
                    move |s: &mut Window, tx: &mut Tx| {
                        s.copy_message(id, tx);
                        s.show(Screen::None, tx)
                    },
                ))
                .child(
                    action("person", "Member")
                        .on_press(move |s: &mut Window, tx: &mut Tx| s.person_from_message(id, tx)),
                ),
        );
        let Some(row) = self
            .chat
            .rows
            .iter()
            .find(|r| self.chat.lines[r.first].id == id)
        else {
            return body;
        };
        for (i, url) in row.links.iter().enumerate() {
            let link = url.to_owned();
            body = body.child(
                action(&format!("preview-{i}"), "View link")
                    .on_press(move |s: &mut Window, tx: &mut Tx| s.preview(room, &link, tx)),
            );
        }
        if let Some(action_data) = &row.relay {
            let nick = action_data.nick.clone();
            let enable = action_data.enable;
            body = body.child(action("relay", &action_data.label).on_press(
                move |s: &mut Window| {
                    s.fetch(Call::Relay(room, nick.clone(), enable), Self::finish)
                },
            ));
        }
        body
    }
    pub fn room_view(&self, sides: layout::SidePanels) -> El {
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
                    for item in options.groups.into_iter().flatten() {
                        let command = item.command;
                        let site = site.to_owned();
                        body = body.child(
                            action(&format!("preview-action-{command:?}"), &item.label).on_press(
                                move |s: &mut Window, tx: &mut Tx| {
                                    s.preview_command(room, &site, command, tx)
                                },
                            ),
                        );
                    }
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
                if self.chat.active == Some(id)
                    && let Some(topic) = &self.chat.sidebar.topic
                {
                    body = body.child(nav("read-topic", &topic.title, Screen::Topic(id)));
                }
                if c.kind == "channel" && !c.closed {
                    body = body.child(
                        group()
                            .child(action("show-members", "Members").on_press(
                                move |s: &mut Window, tx: &mut Tx| {
                                    s.show(Screen::None, tx);
                                    if sides.people != Placement::Dock {
                                        s.toggle_people(id, sides.people, tx);
                                    }
                                },
                            ))
                            .child(nav("modes", "Channel settings", Screen::Modes(id))),
                    );
                    if self.chat.active == Some(id)
                        && matches!(
                            self.chat.roster.state,
                            RosterState::Ready { invite: true, .. }
                        )
                    {
                        body = body.child(
                            group()
                                .child(f.input("invite", "Invite", false).w(0.).grow(1.).min_w(0.))
                                .child(action("apply-invite", "Invite")
                                    .disabled(f.get("invite").trim().is_empty())
                                    .on_press(move |s: &mut Window| {
                                        let invite = json!({"kind":"invite","nick":s.form.get("invite").trim()});
                                        s.fetch(Call::Moderate(id, invite), Self::finish)
                                    })),
                        )
                    }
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
                        move |s: &mut Window, tx: &mut Tx| {
                            if !s.form.get("join-name").is_empty()
                                && s.chat.command(
                                    id,
                                    &format!(
                                        "/join {} {}",
                                        s.form.get("join-name"),
                                        s.form.get("join-key")
                                    ),
                                )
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
