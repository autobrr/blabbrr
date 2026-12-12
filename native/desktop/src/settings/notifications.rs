use super::*;
use blabbrr_core::{AlertsPanel, PingAction, PingHit};

impl Window {
    fn edit_pings(&mut self, action: PingAction<'_>, tx: &mut Tx) {
        let typing = matches!(action, PingAction::Type(_));
        self.chat.ping(action);
        let draft = self.chat.ping_draft();
        if self.form.get("ping-input") != draft {
            self.form.set("ping-input", draft);
        } else if typing {
            return;
        }
        tx.focus("ping-input", false);
    }

    fn toggle_device(&mut self) {
        let on = self.settings["notifications"] == true;
        #[cfg(target_os = "macos")]
        if !on && !self.demo && !cfg!(test) {
            let Some(handle) = self.handle.clone() else {
                return;
            };
            let session = self.session;
            self.requesting_notifications = true;
            self.form.error.clear();
            rune_notify::request_permission(move |status| {
                handle.update(move |s, _| {
                    if s.session != session {
                        return;
                    }
                    s.requesting_notifications = false;
                    if status.is_allowed() {
                        s.settings["notifications"] = json!(true);
                        s.version += 1;
                        s.persist();
                    } else {
                        let message = "Allow notifications for blabbrr in System Settings.".into();
                        if s.form.section == Some(Section::Notifications) {
                            s.form.error = message;
                        } else {
                            s.chat.problem = message;
                        }
                    }
                });
            });
            return;
        }
        self.settings["notifications"] = json!(!on);
        self.version += 1;
        self.persist()
    }

    pub(super) fn notification_settings(&self, alerts: &AlertsPanel) -> El {
        let rem = self.rem();
        let labels = &alerts.labels;
        let mut words = setting(0, &labels.title, &labels.hint, rem)
            .child(word_chips(alerts, rem))
            .child(self.ping_input(alerts));
        if let Some(note) = &alerts.undo {
            words = words.child(
                group()
                    .key("ping-undo-row")
                    .gap(0.25 * rem)
                    .child(
                        body_text(note, 0.875 * rem, 400., dim())
                            .key("ping-removed")
                            .role("status")
                            .min_w(0.)
                            .wrap(),
                    )
                    .child(
                        body_text(&labels.undo, 0.875 * rem, 500., blue())
                            .key("ping-undo")
                            .label(&labels.undo)
                            .role("button")
                            .focusable(true)
                            .cursor(Cursor::Pointer)
                            .px(0.75 * rem)
                            .py(0.35 * rem)
                            .on_press(|s: &mut Window, tx: &mut Tx| {
                                s.edit_pings(PingAction::Undo, tx);
                            }),
                    ),
            );
        }
        if let Some(problem) = &alerts.problem {
            words = words.child(feedback("ping-error", problem, rem));
        }
        if let Some(summary) = &alerts.summary {
            let mut examples = col().mx(-0.5 * rem);
            for (i, hit) in alerts.hits.iter().enumerate() {
                examples = examples.child(example_hit(hit, i, &labels.jump, rem));
            }
            let mut preview = stack().key("ping-preview").gap(0.25 * rem).child(
                body_text(summary, 0.8125 * rem, 400., dim())
                    .key("ping-summary")
                    .role("status")
                    .w_full()
                    .wrap(),
            );
            if !alerts.hits.is_empty() {
                preview = preview.child(examples);
            }
            words = words.child(preview);
        }
        let on = self.settings["notifications"] == true;
        let mut device = setting_group(1, &labels.device, rem)
            .child(
                body_text(&alerts.device.hint, rem, 400., foreground())
                    .key("device-hint")
                    .w_full()
                    .wrap(),
            )
            .child(
                settings_button("notifications", &alerts.device.action, !on, rem)
                    .w_full()
                    .disabled(self.requesting_notifications)
                    .on_press(Window::toggle_device),
            );
        for (key, title) in [("silent", "Silent"), ("background", "Minimize on close")] {
            let enabled = self.settings[key] == true;
            device = device.child(
                settings_button(
                    key,
                    &format!("{}  {title}", if enabled { "✓" } else { "○" }),
                    false,
                    rem,
                )
                .w_full()
                .on_press(move |s: &mut Window| {
                    s.settings[key] = json!(!enabled);
                    s.version += 1;
                    s.persist()
                }),
            );
        }
        stack().gap(0.).child(words).child(device)
    }

    fn ping_input(&self, alerts: &AlertsPanel) -> El {
        let rem = self.rem();
        let submit = |s: &mut Window, tx: &mut Tx| s.edit_pings(PingAction::Submit, tx);
        let input = self
            .form
            .input("ping-input", &alerts.labels.input, false)
            .placeholder(&alerts.labels.placeholder, dim())
            .disabled(!alerts.ready)
            .description(&alerts.labels.hint)
            .min_w(0.)
            .grow(1.)
            .h(2.25 * rem)
            .px(0.75 * rem + 1.)
            .py(0.25 * rem)
            .on_input_paste(|s: &mut Window, content, tx| {
                if !s.chat.is_word_list(content.text()) {
                    return false;
                }
                s.edit_pings(PingAction::Paste(content.text()), tx);
                true
            })
            .on_input_change(|s: &mut Window, tx: &mut Tx| {
                let text = s.form.get("ping-input").to_owned();
                s.edit_pings(PingAction::Type(&text), tx);
            })
            .on_submit(submit);
        group().key("ping-form").gap(0.5 * rem).child(input).child(
            settings_button("ping-add", &alerts.labels.add, false, rem)
                .disabled(!alerts.can_add)
                .on_press(submit),
        )
    }
}

fn word_chips(alerts: &AlertsPanel, rem: f32) -> El {
    let mut chips = row()
        .key("ping-list")
        .role("list")
        .label(&alerts.labels.list)
        .w_full()
        .flex_wrap()
        .gap(0.375 * rem);
    let chip = || {
        row()
            .max_w_frac(1.)
            .role("listitem")
            .center_y()
            .h(2. * rem)
            .radius(rem)
    };
    for (i, nick) in alerts.nicks.iter().enumerate() {
        chips = chips.child(
            chip()
                .key(format!("ping-nick-{i}"))
                .pl(0.625 * rem)
                .pr(0.75 * rem)
                .gap(0.25 * rem)
                .fill(blue().alpha(0.14))
                .help(&alerts.labels.always)
                .child(rune::icon(&chrome::AT, 13.).color(blue()))
                .child(
                    label(nick, 0.875 * rem, 600., blue())
                        .key(format!("ping-self-{i}"))
                        .min_w(0.)
                        .truncate(),
                ),
        );
    }
    for (i, entry) in alerts.words.iter().enumerate() {
        let word = entry.word.clone();
        let remove = row()
            .key(format!("ping-remove-{i}"))
            .role("button")
            .label(&entry.remove)
            .focusable(true)
            .disabled(!alerts.ready)
            .cursor(Cursor::Pointer)
            .size(1.5 * rem, 1.5 * rem)
            .center()
            .radius(rem)
            .hover(hover())
            .child(rune::icon(&chrome::CLOSE, 14.).color(dim()))
            .on_press(move |s: &mut Window, tx: &mut Tx| {
                s.edit_pings(PingAction::Remove(&word), tx);
            });
        chips = chips.child(
            chip()
                .key(format!("ping-word-{i}"))
                .min_w(0.)
                .pl(0.75 * rem)
                .pr(0.25 * rem)
                .gap(0.125 * rem)
                .fill(foreground().alpha(0.08))
                .child(
                    label(&entry.word, 0.875 * rem, 600., foreground())
                        .key(format!("ping-text-{i}"))
                        .min_w(0.)
                        .truncate(),
                )
                .child(remove),
        );
    }
    chips
}

fn example_hit(hit: &PingHit, i: usize, jump: &str, rem: f32) -> El {
    let (buffer, id) = (hit.buffer, hit.id);
    let content = format!("{}{}{}", hit.before, hit.r#match, hit.after);
    let mut mark = rune::Span::new(hit.before.len(), hit.before.len() + hit.r#match.len());
    mark.bg = Some(blue().alpha(0.24));
    mark.weight = Some(650.);
    stack()
        .key(format!("ping-hit-{i}"))
        .role("button")
        .focusable(true)
        .help(jump)
        .label(format!("{} {} {content}", hit.r#where, hit.nick))
        .padding(0.5 * rem)
        .gap(0.125 * rem)
        .radius(0.375 * rem)
        .cursor(Cursor::Pointer)
        .hover(hover())
        .child(
            group()
                .gap(0.5 * rem)
                .child(body_text(&hit.r#where, 0.75 * rem, 400., dim()))
                .child(body_text(
                    &hit.nick,
                    0.75 * rem,
                    650.,
                    nick_color(&hit.nick),
                )),
        )
        .child(
            body_text(&content, layout::MESSAGE * rem, 400., foreground())
                .key(format!("ping-snippet-{i}"))
                .w_full()
                .spans(vec![mark])
                .wrap()
                .wrap_anywhere()
                .max_lines(3),
        )
        .on_press(move |s: &mut Window, tx: &mut Tx| s.jump(buffer, id, tx))
}
