use super::*;
use blabbrr_core::{ChannelPanel, ModeField, ModeList, ModeToggle};

impl Window {
    fn panel_for(&self, room: u64) -> Option<ChannelPanel> {
        let mut drafts = json!({});
        if let Some(bases) = self.form.data.as_object() {
            for (key, base) in bases {
                drafts[key] = json!({"base":base,"text":self.form.get(key)});
            }
        }
        self.chat.channel_panel(room, drafts)
    }

    pub fn sync_modes(&mut self, room: u64, tx: &mut Tx) {
        let Some(panel) = self.panel_for(room) else {
            self.show(Screen::None, tx);
            return;
        };
        let f = &mut self.form;
        if f.get("channel-title") != panel.title {
            f.set("channel-title", panel.title);
        }
        let mut sync = |key: &str, current: String| {
            if f.get(key) != current {
                f.set(key, &current);
            }
            f.data[key] = json!(current);
        };
        if panel.topic.sync {
            sync("topic", panel.topic.current);
        }
        if let Some(modes) = panel.modes {
            for field in modes.fields {
                if field.sync {
                    sync(&field.kind, field.current);
                }
            }
        }
    }

    fn submit_mode(&mut self, slot: &str) {
        let Screen::Modes(room) = self.screen else {
            return;
        };
        let Some(panel) = self.panel_for(room) else {
            return;
        };
        let request = if slot == "topic" {
            panel.topic.request
        } else {
            let Some(field) = panel
                .modes
                .and_then(|m| m.fields.into_iter().find(|f| f.kind == slot))
            else {
                return;
            };
            self.form.set(
                &format!("invalid-{slot}"),
                if field.error.is_some() { "yes" } else { "" },
            );
            field.set
        };
        if let Some(request) = request {
            self.chat.change_mode(room, slot, &request);
        }
    }

    pub fn modes(&self, room: u64) -> El {
        let Some(panel) = self.panel_for(room) else {
            return stack();
        };
        let topic = panel.topic;
        let mut body = stack().gap(14.).child(heading("Topic").key("topic-title"));
        let rem = self.rem();
        let sending = topic.status.sending;
        let readonly = topic.locked || sending;
        let empty = TextEdit::default();
        let input = text_input(
            self.form.fields.get("topic").unwrap_or(&empty),
            TextStyle::new(rem, 400.).lh(layout::LINEHEIGHT * rem),
        )
        .key("topic")
        .label("Topic")
        .placeholder(&topic.placeholder, dim())
        .color(if readonly { dim() } else { foreground() })
        .w_full()
        .min_h(layout::TOPICMINLINES * layout::LINEHEIGHT * rem)
        .py(0.5 * rem + 1.)
        .px(0.75 * rem + 1.)
        .border(1., edge())
        .radius(radius_md(rem))
        .focus_border(blue())
        .read_only(readonly)
        .on_edit(|s: &mut Window| s.form.fields.entry("topic".into()).or_default())
        .on_input_change(move |s: &mut Window, _| {
            if s.form.get("topic").contains(['\r', '\n'])
                && let Some(panel) = s.panel_for(room)
                && let Some(field) = s.form.fields.get_mut("topic")
            {
                field.amend_text(panel.topic.text);
            }
        })
        .on_submit(|s: &mut Window, _| s.submit_mode("topic"));
        body = body.child(
            rune::auto_grow(
                input,
                layout::TOPICMINLINES as usize,
                layout::TOPICMAXLINES as usize,
            )
            .key("topic-scroll"),
        );
        if topic.locked {
            body = body.child(hint(topic.hint).key("topic-hint"));
        } else {
            body = body.child(
                group().key("topic-actions").child(spacer()).child(
                    action(
                        "apply-topic",
                        if sending {
                            layout::CHANNEL_SAVING
                        } else {
                            &topic.action
                        },
                    )
                    .disabled(sending || topic.request.is_none())
                    .on_press(|s: &mut Window| s.submit_mode("topic")),
                ),
            );
        }
        body = failure(body, topic.status.failure);
        if let Some(error) = panel.error {
            body = body.child(hint(error)).child(
                action("retry-modes", layout::ACTION_RETRY)
                    .on_press(|s: &mut Window| s.chat.refresh_modes()),
            );
        } else if panel.modes.is_none() {
            return body.child(
                hint(layout::CHANNEL_ASKING)
                    .key("modes-pending")
                    .role("status"),
            );
        }
        let Some(modes) = panel.modes else {
            return body;
        };
        body = body.child(heading(modes.title).key("modes-title"));
        if let Some(note) = modes.hint {
            body = body.child(hint(note).key("modes-hint"));
        }
        if let Some(note) = modes.note {
            body = body.child(hint(note).key("modes-note"));
        }
        for toggle in modes.toggles {
            body = body.child(mode_toggle(room, toggle, &panel.waiting));
        }
        for field in modes.fields {
            body = body.child(self.mode_field(room, field, &panel.waiting));
        }
        if !modes.lists.is_empty() {
            body = body.child(heading(layout::CHANNEL_LISTS).key("mode-lists"));
            for list in modes.lists {
                body = body.child(self.mode_list(room, list));
            }
        }
        body
    }

    fn mode_field(&self, room: u64, field: ModeField, waiting: &str) -> El {
        let key = field.kind;
        let mut body = stack().key(format!("field-{key}")).gap(5.).child(label(
            &field.label,
            14.,
            550.,
            foreground(),
        ));
        let sending = field.status.sending;
        let invalid_key = format!("invalid-{key}");
        let invalid = self.form.on(&invalid_key) && field.error.is_some();
        if field.allowed {
            let submit = key.clone();
            let input = self
                .form
                .input(&key, &field.placeholder, false)
                .label(field.label)
                .w(0.)
                .grow(1.)
                .min_w(0.)
                .read_only(sending)
                .invalid(invalid)
                .on_input_change(move |s: &mut Window, _: &mut Tx| {
                    s.form.fields.remove(&invalid_key);
                })
                .on_submit(move |s: &mut Window, _| s.submit_mode(&submit));
            let submit = key.clone();
            let mut controls = group().child(input).child(
                action(&format!("apply-{key}"), "Set")
                    .disabled(sending || !field.dirty)
                    .on_press(move |s: &mut Window| s.submit_mode(&submit)),
            );
            if let Some(remove) = field.remove {
                let slot = key.clone();
                controls = controls.child(
                    action(&format!("remove-{key}"), layout::CHANNEL_REMOVE)
                        .disabled(sending)
                        .on_press(move |s: &mut Window| s.chat.change_mode(room, &slot, &remove)),
                );
            }
            body = body.child(controls);
        } else {
            let value = if field.current.is_empty() {
                field.placeholder
            } else {
                field.current
            };
            body = body.child(
                label(value, 15., 400., foreground())
                    .key(format!("value-{key}"))
                    .wrap()
                    .selectable_text(true),
            );
        }
        body = body.child(hint(if sending { waiting } else { &field.hint }));
        if invalid && let Some(error) = field.error {
            return body.child(
                label(error, 13., 500., danger())
                    .key("mode-error")
                    .role("alert")
                    .wrap(),
            );
        }
        failure(body, field.status.failure)
    }

    fn mode_list(&self, room: u64, list: ModeList) -> El {
        let key = format!("list-{}", list.name);
        let open = self.form.on(&key);
        let mut body = stack()
            .key(format!("section-{key}"))
            .gap(7.)
            .child(el().w_full().h(1.).fill(edge()))
            .child(
                group()
                    .key(key.clone())
                    .role("button")
                    .label(format!("{} {}", list.title, list.count))
                    .expanded(open)
                    .focusable(true)
                    .cursor(Cursor::Pointer)
                    .h(34.)
                    .child(hint(if open { "⌄" } else { "›" }))
                    .child(label(list.title, 15., 500., foreground()))
                    .child(spacer())
                    .child(hint(list.count))
                    .on_press(move |s: &mut Window| s.form.flip(&key)),
            );
        if !open {
            return body;
        }
        body = body.child(hint(list.hint));
        if let Some(empty) = list.empty {
            body = body.child(hint(empty).key(format!("empty-{}", list.name)));
        }
        for item in list.entries {
            let mut info = col().grow(1.).min_w(0.).child(
                label(item.mask, 14., 400., foreground())
                    .wrap()
                    .selectable_text(true),
            );
            if !item.credit.is_empty() {
                info = info.child(hint(item.credit));
            }
            let mut line = group().child(info);
            if let Some(remove) = item.remove {
                let sending = item.status.sending;
                line = line.child(
                    action(
                        &format!("remove-{}", item.slot),
                        if sending {
                            layout::CHANNEL_REMOVING
                        } else {
                            layout::CHANNEL_REMOVE
                        },
                    )
                    .label(item.label)
                    .disabled(sending)
                    .on_press(move |s: &mut Window| s.chat.change_mode(room, &item.slot, &remove)),
                );
            }
            body = failure(body.child(line), item.status.failure);
        }
        body
    }
}

fn failure(body: El, message: Option<String>) -> El {
    if let Some(message) = message {
        body.child(label(message, 13., 500., danger()).role("alert").wrap())
    } else {
        body
    }
}

fn mode_toggle(room: u64, toggle: ModeToggle, waiting: &str) -> El {
    let on = toggle.on;
    let sending = toggle.status.sending;
    let key = toggle.kind;
    let allowed = toggle.request.is_some();
    let row_key = format!("switch-{key}");
    let row = group()
        .key(key.clone())
        .gap(10.)
        .role("checkbox")
        .label(toggle.label.clone())
        .checked(on)
        .focusable(allowed)
        .disabled(!allowed || sending)
        .cursor(if allowed {
            Cursor::Pointer
        } else {
            Cursor::Default
        })
        .child(
            row()
                .size(16., 16.)
                .center()
                .radius(4.)
                .border(1., edge())
                .fill(if on { blue() } else { bg() })
                .child(
                    label(if on { "✓" } else { "" }, 13., 650., bg()).key(format!("check-{key}")),
                ),
        )
        .child(label(
            toggle.label,
            15.,
            500.,
            if allowed { foreground() } else { dim() },
        ))
        .on_press(move |s: &mut Window| {
            if let Some(request) = &toggle.request {
                s.chat.change_mode(room, &key, request);
            }
        });
    failure(
        stack()
            .key(row_key)
            .gap(4.)
            .py(5.)
            .child(row)
            .child(hint(if sending { waiting } else { &toggle.hint }).pl(26.)),
        toggle.status.failure,
    )
}
