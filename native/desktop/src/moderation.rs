use super::*;
use blabbrr_core::{ModerationDraft, NickCommand};
use menus::Overlay;
use rune_kit_core::{Menu, MenuItem};

impl Window {
    pub fn member_actions(
        &self,
        room: u64,
        nick: String,
        button: El,
        moderates: bool,
        rem: f32,
        height: f32,
    ) -> El {
        let target = nick.clone();
        let mention = button.on_secondary_press(move |s: &mut Window, point, _| {
            s.overlay = Some(Overlay::Member {
                room,
                nick: target.clone(),
                point: Some(point),
            });
        });
        if !moderates {
            return mention;
        }
        let open = matches!(&self.overlay, Some(Overlay::Member { room: id, nick: target, point: None }) if *id == room && target == &nick);
        let more = chrome::button(
            &format!("moderate-{nick}-trigger"),
            &format!("Moderate {nick}"),
            &chrome::OPTIONS,
        )
        .size(height, height)
        .radius(radius_lg(rem))
        .on_press(move |s: &mut Window| {
            s.overlay = Some(Overlay::Member {
                room,
                nick: nick.clone(),
                point: None,
            });
        });
        group()
            .h(height)
            .gap(0.125 * rem)
            .hover_group()
            .child(mention.min_w(0.).grow(1.))
            .child(if open {
                more.fill(hover())
            } else {
                more.group_opacity(0., 1.)
            })
    }

    pub fn nickname_menu(&self, mut menu: Menu, room: u64, nick: &str) -> Menu {
        for entry in self.chat.nick_actions(nick) {
            let command = entry.command;
            let value = entry.value;
            let key = match command {
                NickCommand::Mention => "mention",
                NickCommand::Message => "message-nick",
                NickCommand::Search => "search-nick",
                NickCommand::Whois => "whois-nick",
                NickCommand::Ignore => "ignore-nick",
                NickCommand::Unignore => "unignore-nick",
            };
            menu = menu.item(
                MenuItem::new(entry.label)
                    .key(key)
                    .icon(chrome::nick_icon(command))
                    .on_select_tx(move |s: &mut Window, tx| {
                        s.overlay = None;
                        if s.chat.active != Some(room) {
                            return;
                        }
                        match command {
                            NickCommand::Mention => s.mention_member(&value, tx),
                            NickCommand::Message
                            | NickCommand::Whois
                            | NickCommand::Ignore
                            | NickCommand::Unignore => {
                                s.chat.command(room, &value);
                                s.show(Screen::None, tx);
                            }
                            NickCommand::Search => {
                                s.show(Screen::Search, tx);
                                s.form.set("filter", &value);
                                s.search(false);
                            }
                        }
                    }),
            );
        }
        menu
    }

    pub fn member_menu(
        &self,
        mut menu: Menu,
        room: u64,
        nick: &str,
        point: Option<rune::PointerPress>,
    ) -> Menu {
        if let Some(point) = point {
            menu = self.nickname_menu(
                menu.at(point.x, point.y)
                    .focus_return(format!("member-{nick}")),
                room,
                nick,
            );
        }
        let mut separator = point.is_some();
        for group in self.chat.member_moves(room, nick) {
            if separator {
                menu = menu.separator();
            }
            separator = true;
            for choice in group {
                let target = nick.to_owned();
                let kind = choice.kind;
                menu = menu.item(
                    MenuItem::new(choice.label)
                        .key(format!("move-{kind}"))
                        .icon(chrome::member_icon(&kind))
                        .danger(choice.asks)
                        .on_select_tx(move |s: &mut Window, tx| {
                            s.choose_move(room, &target, &kind, tx)
                        }),
                );
            }
        }
        menu
    }

    pub fn choose_move(&mut self, room: u64, nick: &str, kind: &str, tx: &mut Tx) {
        self.overlay = None;
        if self.form.busy.is_some() {
            return;
        }
        let Some(choice) = self
            .chat
            .member_moves(room, nick)
            .into_iter()
            .flatten()
            .find(|v| v.kind == kind)
        else {
            return;
        };
        if !choice.asks {
            self.fetch(
                Call::Moderate(room, json!({"kind":kind,"nick":nick})),
                Self::moderated,
            );
            return;
        }
        let draft = ModerationDraft {
            action: choice.kind,
            ..Default::default()
        };
        let Some(prompt) = self.chat.moderation_prompt(room, nick, &draft) else {
            return;
        };
        self.form.error.clear();
        self.form.set("reason", "");
        self.overlay = Some(Overlay::Confirm {
            room,
            nick: nick.to_owned(),
            draft,
            restore_header: false,
        });
        tx.focus_when_shown(
            if prompt.reason.is_some() {
                "reason"
            } else {
                "cancel-move"
            },
            false,
        );
    }

    fn cancel_move(&mut self, tx: &mut Tx) {
        if self.form.busy.is_none() {
            if matches!(
                self.overlay.take(),
                Some(Overlay::Confirm {
                    restore_header: true,
                    ..
                })
            ) {
                tx.focus("members", false);
            }
            self.form.error.clear();
            self.form.fields.remove("reason");
        }
    }

    fn submit_move(&mut self, _: &mut Tx) {
        let Some(Overlay::Confirm {
            room, nick, draft, ..
        }) = &mut self.overlay
        else {
            return;
        };
        draft.reason = self.form.get("reason").to_owned();
        let room = *room;
        if let Some(request) = self
            .chat
            .moderation_prompt(room, nick, draft)
            .and_then(|v| v.request)
        {
            self.fetch(Call::Moderate(room, request), Self::moderated)
        }
    }

    fn moderated(&mut self, data: Value, tx: &mut Tx) {
        if matches!(self.overlay, Some(Overlay::Confirm { .. })) {
            self.cancel_move(tx);
        }
        self.notices.note(string(&data["note"]), tx);
    }

    pub fn confirmation(
        &self,
        width: f32,
        height: f32,
        prompt: Option<blabbrr_core::ModerationPrompt>,
    ) -> El {
        let rem = self.rem();
        let busy = self.form.busy.is_some();
        let cancel = settings::settings_button("cancel-move", "Cancel", false, rem)
            .on_press(Self::cancel_move);
        let Some(prompt) = prompt else {
            return self
                .alert_dialog(
                    "moderate",
                    [width, height],
                    "This action is no longer available.",
                    "",
                    Self::cancel_move,
                )
                .finish(cancel, None, None);
        };
        let mut dialog = self.alert_dialog(
            "moderate",
            [width, height],
            &prompt.title,
            &prompt.about,
            Self::cancel_move,
        );
        if let Some(scope) = prompt.scope {
            let mut options = chrome::radios("moderation-scope", &scope.label)
                .w_full()
                .center_y()
                .gap(0.375 * rem)
                .flex_wrap();
            let count = scope.choices.len();
            for (i, choice) in scope.choices.into_iter().enumerate() {
                let value = choice.value;
                let active = value == scope.reach;
                options = options.child(
                    chrome::Segment::Moderation
                        .render(
                            &format!("reach-{value}"),
                            &choice.label,
                            active,
                            rem,
                            i,
                            count,
                        )
                        .opacity(if choice.enabled { 1. } else { 0.5 })
                        .disabled(busy || !choice.enabled)
                        .on_press(move |s: &mut Window| {
                            if let Some(Overlay::Confirm { draft, .. }) = &mut s.overlay {
                                draft.reach = Some(value.clone());
                            }
                        }),
                );
            }
            let mono = scope.mask.is_some();
            let size = if mono { 0.8125 } else { 0.7 } * rem;
            let font = TextStyle::new(size, 400.).lh(size * layout::LINEHEIGHT);
            let mut target = stack()
                .gap(0.25 * rem)
                .child(settings::body_text(
                    &scope.label,
                    0.875 * rem,
                    650.,
                    foreground(),
                ))
                .child(options)
                .child(
                    text(scope.mask.unwrap_or(scope.unknown))
                        .key("move-mask")
                        .w_full()
                        .wrap()
                        .color(if mono { foreground() } else { dim() })
                        .font(if mono { font.mono() } else { font }),
                );
            if let Some(note) = scope.note {
                target = target.child(
                    settings::body_text(&note, 0.7 * rem, 400., dim())
                        .w_full()
                        .wrap(),
                );
            }
            dialog = dialog.field(target);
        }
        if let Some(reason) = prompt.reason {
            let small = dialog.small();
            dialog = dialog.field(
                stack()
                    .gap(0.25 * rem)
                    .child(
                        label(&reason.label, 0.875 * rem, 500., foreground())
                            .font(TextStyle::new(0.875 * rem, 500.).lh(0.875 * rem)),
                    )
                    .child(
                        self.form_input("reason", &reason.label, small)
                            .placeholder(reason.placeholder, dim())
                            .input_budget(rune::InputBudget::utf16_user(reason.limit))
                            .disabled(busy)
                            .on_submit(Self::submit_move),
                    ),
            );
        }
        if let Some(kick) = prompt.kick {
            let checked = kick.checked;
            dialog = dialog.field(
                self.form_check("kick-too", &kick.label, checked)
                    .disabled(busy)
                    .on_press(move |s: &mut Window| {
                        if let Some(Overlay::Confirm { draft, .. }) = &mut s.overlay {
                            draft.kick = Some(!checked);
                        }
                    }),
            );
        }
        let title = if busy { prompt.acting } else { prompt.act };
        let dark = scheme(selected(&self.look)) == "dark";
        let submit = settings::destructive_button("submit-move", &title, rem, dark)
            .disabled(prompt.request.is_none())
            .on_press(Self::submit_move);
        dialog.finish(cancel, None, Some(submit))
    }
}
