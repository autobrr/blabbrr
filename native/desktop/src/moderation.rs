use super::*;
use blabbrr_core::ModerationDraft;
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

    pub fn member_menu(
        &self,
        mut menu: Menu,
        room: u64,
        nick: &str,
        point: Option<rune::PointerPress>,
    ) -> Menu {
        if let Some(point) = point {
            let target = nick.to_owned();
            menu = menu
                .at(point.x, point.y)
                .focus_return(format!("member-{nick}"))
                .item(
                    MenuItem::new("Mention")
                        .key("mention")
                        .icon(&chrome::AT)
                        .on_select_tx(move |s: &mut Window, tx| s.mention_member(&target, tx)),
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

    fn cancel_move(&mut self, _: &mut Tx) {
        if self.form.busy.is_none() {
            self.overlay = None;
            self.form.error.clear();
            self.form.fields.remove("reason");
        }
    }

    fn submit_move(&mut self, _: &mut Tx) {
        let Some(Overlay::Confirm { room, nick, draft }) = &mut self.overlay else {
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
        let mut dialog = col()
            .key("moderate")
            .role("alertdialog")
            .w((28. * rem).min(width - 2. * rem))
            .max_h(height - 2. * rem)
            .radius(12.)
            .fill(bg())
            .border(1., edge())
            .modal_tx(false, Self::cancel_move)
            .on_escape(Self::cancel_move);
        let mut content = stack()
            .gap(rem)
            .padding(1.5 * rem)
            .scroll(ScrollSpec::default());
        let mut footer = group().justify_end().child(
            action("cancel-move", "Cancel")
                .border(1., edge())
                .disabled(busy)
                .on_press(Self::cancel_move),
        );
        if let Some(prompt) = prompt {
            dialog = dialog.label(prompt.title.clone());
            content = content.child(
                stack()
                    .gap(6.)
                    .child(
                        label(prompt.title, 1.125 * rem, 600., foreground())
                            .key("move-title")
                            .wrap(),
                    )
                    .child(hint(prompt.about)),
            );
            if let Some(scope) = prompt.scope {
                let mut options = chrome::radios("moderation-scope", &scope.label)
                    .w_full()
                    .center_y()
                    .gap(6.)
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
                let mut target = stack()
                    .gap(6.)
                    .child(heading(scope.label))
                    .child(options)
                    .child(
                        label(scope.mask.unwrap_or(scope.unknown), 13., 450., foreground())
                            .key("move-mask")
                            .wrap(),
                    );
                if let Some(note) = scope.note {
                    target = target.child(hint(note));
                }
                content = content.child(target);
            }
            if let Some(reason) = prompt.reason {
                content = content.child(
                    stack().gap(6.).child(heading(&reason.label)).child(
                        self.form
                            .input("reason", &reason.placeholder, false)
                            .label(reason.label)
                            .input_budget(rune::InputBudget::utf16_user(reason.limit))
                            .disabled(busy)
                            .on_submit(Self::submit_move),
                    ),
                );
            }
            if let Some(kick) = prompt.kick {
                let checked = kick.checked;
                content = content.child(
                    group()
                        .key("kick-too")
                        .focusable(true)
                        .role("checkbox")
                        .label(kick.label.clone())
                        .checked(checked)
                        .cursor(Cursor::Pointer)
                        .disabled(busy)
                        .child(
                            row()
                                .size(16., 16.)
                                .center()
                                .radius(4.)
                                .border(1., edge())
                                .fill(if checked { blue() } else { bg() })
                                .child(
                                    label(if checked { "✓" } else { "" }, 13., 650., bg())
                                        .key("kick-check"),
                                ),
                        )
                        .child(label(kick.label, 14., 500., foreground()).wrap())
                        .on_press(move |s: &mut Window| {
                            if let Some(Overlay::Confirm { draft, .. }) = &mut s.overlay {
                                draft.kick = Some(!checked);
                            }
                        }),
                );
            }
            let title = if busy { prompt.acting } else { prompt.act };
            footer = footer.child(
                row()
                    .key("submit-move")
                    .role("button")
                    .label(title.clone())
                    .focusable(true)
                    .cursor(Cursor::Pointer)
                    .h(32.)
                    .px(12.)
                    .center()
                    .radius(7.)
                    .fill(danger())
                    .hover(mix(danger(), foreground(), 0.1))
                    .child(label(title, 14., 550., danger_ink()))
                    .disabled(busy || prompt.request.is_none())
                    .on_press(Self::submit_move),
            );
        } else {
            content = content.child(hint("This action is no longer available."));
        }
        if !self.form.error.is_empty() {
            content = content.child(hint(&self.form.error).color(danger()));
        }
        col()
            .key("moderate-backdrop")
            .pin(Some(0.), Some(0.), Some(0.), Some(0.))
            .center()
            .fill(Color::srgb(0).alpha(0.52))
            .child(dialog.child(content.child(footer)))
    }
}
