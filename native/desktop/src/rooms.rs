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
        let Some(menu) = self.chat.room_menu(id, &self.collapsed()) else {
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
            RoomCommand::Pause => self.show(Screen::Quiet(Some(id)), tx),
            RoomCommand::Pin => self.chat.order_buffer(id, true, None),
            RoomCommand::Unpin => self.chat.order_buffer(id, false, None),
            RoomCommand::Up => self.chat.order_buffer(id, menu.pinned, menu.up),
            RoomCommand::Down => self.chat.order_buffer(id, menu.pinned, menu.down),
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
            RoomCommand::Exclude | RoomCommand::Include => self.fetch(
                Call::ExcludeMentions(id, command == RoomCommand::Exclude),
                Self::finish,
            ),
            RoomCommand::Settings => self.show(Screen::Modes(id), tx),
            RoomCommand::Close => {
                self.chat.command(id, "/close");
            }
            RoomCommand::Leave => {
                self.chat.command(id, "/part");
            }
            RoomCommand::Delete => self.ask_deletion(id, Some(format!("room-{id}")), tx),
        }
    }

    pub(super) fn pinned(&self, id: u64) -> Option<bool> {
        let room = self.chat.channels.iter().find(|room| room.id == id);
        room.filter(|room| !room.closed).map(|room| room.pinned)
    }

    pub(super) fn focused_row(&self, tx: &Tx) -> Option<(u64, bool)> {
        let key = tx.focused().filter(|_| tx.focus_visible())?;
        let id = key.strip_prefix("room-")?.parse().ok()?;
        Some((id, self.pinned(id)?))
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
                    .child(hint(layout::PEOPLE_FAILED))
                    .child(
                        action("reload", layout::ACTION_RETRY)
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
            .virtual_rows_version((
                self.session,
                room,
                self.chat.roster_version(),
                &self.people_filter.text,
            ))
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
                mark,
                mine,
                moderates,
            } => {
                let mut item = line.gap(0.3 * rem).radius(radius_sm(rem));
                if let Some(mark) = mark {
                    item = item.child(
                        rune::row()
                            .w(1.125 * rem)
                            .center()
                            .child(role_label(mark, rem).key(format!("member-role-{nick}"))),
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
    fn message_actions(&self, id: u64) -> El {
        let Some(m) = self.chat.lines.iter().find(|m| m.id == id) else {
            return stack();
        };
        let room = m.buffer;
        let mut body = stack()
            .child(heading(&m.nick))
            .child(hint(&m.text).selectable_text(true));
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
                )),
        );
        let Some(row) = self
            .chat
            .rows
            .iter()
            .find(|r| self.chat.lines[r.first].id == id)
        else {
            return body;
        };
        if let Some(actions) = &row.actions {
            let save = actions.save;
            let link = self.chat.message_link(&actions.link);
            body = body
                .child(action("bookmark", &actions.bookmark).on_press(
                    move |s: &mut Window, tx: &mut Tx| {
                        s.ticket += 1;
                        s.chat.request(s.ticket, Call::Bookmark(id, save));
                        s.show(Screen::None, tx);
                    },
                ))
                .child(action("message-link", layout::MESSAGE_LINK).on_press(
                    move |s: &mut Window, tx: &mut Tx| {
                        s.show(Screen::None, tx);
                        let Some(url) = link.clone() else {
                            s.notices.note(layout::MESSAGE_COPYFAILED, tx);
                            return;
                        };
                        tx.copy_then(url, |s: &mut Window, result, tx| {
                            s.notices.note(
                                if result.is_ok() {
                                    layout::MESSAGE_LINKED
                                } else {
                                    layout::MESSAGE_COPYFAILED
                                },
                                tx,
                            );
                        });
                    },
                ));
            if let Some(label) = &actions.unread {
                body = body.child(action("mark-unread", label).on_press(
                    move |s: &mut Window, tx: &mut Tx| {
                        s.ticket += 1;
                        s.chat.request(s.ticket, Call::MarkUnread(room, id));
                        s.show(Screen::None, tx);
                    },
                ));
            }
        }
        for (i, url) in row.urls().enumerate() {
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
            Screen::Shortcuts => self.shortcuts(),
            Screen::Quiet(room) => {
                let panel = self.chat.quiet_panel(room);
                let mut options = stack().child(hint(panel.hint));
                for choice in panel.choices {
                    let minutes = choice.minutes;
                    options = options.child(
                        settings::settings_button(
                            &format!("pause-{minutes}"),
                            &choice.label,
                            minutes == 0,
                            self.rem(),
                        )
                        .w_full()
                        .on_press(move |s: &mut Window, tx: &mut Tx| {
                            s.chat.pause(room, minutes);
                            s.show(Screen::None, tx);
                        }),
                    );
                }
                options
            }
            Screen::Modes(room) => self.modes(room),
            Screen::Message(id) => self.message_actions(id),
            Screen::Preview(room) => {
                let mut body = stack()
                    .child(heading(string(&f.data["title"])))
                    .child(hint(string(&f.data["description"])))
                    .child(hint(f.get("url")).selectable_text(true))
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
                if let Some(menu) = self.chat.room_menu(id, &self.collapsed()) {
                    body = body.child(
                        action("mute", &menu.mute.label)
                            .on_press(move |s: &mut Window| s.mute_room(&menu.mute)),
                    );
                }
                if c.kind != "server" && c.previews != "unknown" {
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
                    .child(nav(
                        "join",
                        "Join a channel…",
                        Screen::Conversation {
                            network: c.network,
                            private_chat: false,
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
