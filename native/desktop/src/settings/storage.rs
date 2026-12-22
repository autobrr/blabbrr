use super::*;
use blabbrr_core::storage::{
    Cleanup, Logging, Picker, Review, Scope, StorageAction as Action, StoragePanel,
};

impl Window {
    pub(super) fn storage_settings(&self, panel: &StoragePanel) -> El {
        let rem = self.rem();
        let labels = &panel.labels;
        let busy = panel.busy.is_some();
        if let Some(cleanup) = &panel.cleanup {
            return self.cleanup_settings(panel, cleanup);
        }
        if let Some(logging) = &panel.logging {
            return event_settings(panel, logging, rem);
        }
        let mut info = setting_group(0, &labels.message_history, rem);
        if let Some(usage) = &panel.usage {
            info = info.child(note("storage-usage", usage, rem));
        }
        if let Some(warning) = &panel.warning {
            info = info.child(feedback("storage-pressure", warning, rem));
        }
        if let Some(problem) = &panel.problem {
            info = info.child(feedback("storage-error", problem, rem));
        }
        if let Some(unavailable) = &panel.unavailable {
            info = info.child(note("storage-unavailable", unavailable, rem).role("status"));
        }
        if let Some(status) = panel.busy.as_ref().or(panel.saved.as_ref()) {
            info = info.child(note("storage-status", status, rem).role("status"));
        }
        if panel.retry {
            info = info.child(action(
                "storage-retry",
                &labels.retry,
                Action::Enter,
                false,
                rem,
            ));
        }
        if let Some(progress) = &panel.progress
            && panel.picker.is_none()
            && panel.review.is_none()
        {
            info = info.child(
                note(
                    "storage-progress",
                    &format!("{} · {}", progress.title, progress.detail),
                    rem,
                )
                .role("status"),
            );
            if let Some(stop) = &progress.stop {
                info = info.child(action("storage-stop", stop, Action::StopCleanup, busy, rem));
            }
        }
        if panel.paused && panel.picker.is_none() && panel.review.is_none() {
            info = info
                .child(note("storage-paused", &labels.paused, rem))
                .child(action(
                    "storage-resume",
                    &labels.resume,
                    Action::Resume,
                    busy,
                    rem,
                ));
        }
        let body = stack().gap(0.).child(info);
        if let Some(picker) = &panel.picker {
            body.child(self.storage_picker(panel, picker))
        } else if let Some(review) = &panel.review {
            body.child(storage_review(
                panel,
                review,
                rem,
                scheme(selected(&self.settings)) == "dark",
            ))
        } else if let Some(scope) = &panel.scope {
            body.child(self.retention_settings(panel, scope))
        } else {
            body
        }
    }

    fn storage_picker(&self, panel: &StoragePanel, picker: &Picker) -> El {
        let rem = self.rem();
        let l = &panel.labels;
        let mut list = setting_group(1, &l.change, rem).child(self.storage_input(
            "storage-search",
            &l.find,
            &picker.search,
            |v| Action::Search(v),
        ));
        if picker.choices.is_empty() {
            list = list.child(note("storage-empty", &l.none, rem));
        }
        for (i, room) in picker.choices.iter().enumerate() {
            let key = room.key.clone();
            list = list.child(
                col()
                    .key(format!("storage-choice-{i}"))
                    .role("button")
                    .focusable(true)
                    .label(&room.label)
                    .description(&room.summary)
                    .cursor(Cursor::Pointer)
                    .border(1., edge())
                    .radius(radius_md(rem))
                    .w_full()
                    .px(rem)
                    .py(0.5 * rem)
                    .hover_fill(hover())
                    .child(
                        body_text(&room.label, 0.875 * rem, 600., foreground())
                            .w_full()
                            .truncate(),
                    )
                    .child(note(&format!("storage-rule-{i}"), &room.summary, rem))
                    .on_press(move |s: &mut Window, tx: &mut Tx| {
                        s.chat.storage(Action::Select(&key));
                        tx.scroll_to_instant("drawer", 0., 0.);
                        tx.focus("storage-choose", false);
                    }),
            );
        }
        if picker.previous {
            list = list.child(action(
                "storage-previous",
                &l.previous,
                Action::Previous,
                false,
                rem,
            ));
        }
        if picker.next {
            list = list.child(action("storage-next", &l.next, Action::Next, false, rem));
        }
        list.child(action(
            "storage-cancel",
            &l.cancel,
            Action::Back,
            false,
            rem,
        ))
    }

    fn storage_input(
        &self,
        key: &'static str,
        label: &str,
        value: &str,
        edit: for<'a> fn(&'a str) -> Action<'a>,
    ) -> El {
        let rem = self.rem();
        let initial = TextEdit::new(value);
        let field = self
            .form
            .fields
            .get(key)
            .filter(|field| field.text == value)
            .unwrap_or(&initial);
        let value = value.to_owned();
        text_input(field, TextStyle::new(0.875 * rem, 400.))
            .single_line()
            .key(key)
            .label(label)
            .placeholder(label, dim())
            .color(foreground())
            .w_full()
            .min_w(0.)
            .h(2.375 * rem)
            .px(0.75 * rem)
            .py(0.5 * rem)
            .fill(panel())
            .border(1., edge())
            .radius(radius_md(rem))
            .focus_border(blue())
            .on_mount(move |s: &mut Window, tx| {
                s.form.set(key, &value);
                if key == "storage-search" {
                    tx.focus(key, false);
                }
            })
            .on_edit(move |s: &mut Window| s.form.fields.entry(key.into()).or_default())
            .on_input_change(move |s: &mut Window, _| s.chat.storage(edit(s.form.get(key))))
    }

    fn retention_settings(&self, panel: &StoragePanel, scope: &Scope) -> El {
        let rem = self.rem();
        let busy = panel.busy.is_some();
        let l = &panel.labels;
        let mut body = stack()
            .gap(0.)
            .child(setting(1, &scope.label, &scope.current, rem).child(action(
                "storage-choose",
                &l.change,
                Action::Choose,
                busy,
                rem,
            )));
        if let Some(channel) = &scope.channel {
            let mut types = setting(
                2,
                &l.r#type,
                &format!("{} {}", channel.auto, l.type_help),
                rem,
            );
            for (value, label) in [
                ("auto", &l.auto),
                ("chat", &l.chat),
                ("announce", &l.announce),
            ] {
                types = types.child(choice(
                    value,
                    label,
                    channel.r#type == value,
                    Action::Type(value),
                    busy,
                    rem,
                ));
            }
            body = body.child(types);
        }
        let draft = &panel.draft;
        let mut rules = setting_group(3, &l.retention, rem);
        for (value, label) in [
            ("inherit", scope.inherited.as_ref()),
            ("forever", Some(&l.keep)),
            ("limited", Some(&l.limits)),
        ] {
            if let Some(label) = label {
                rules = rules.child(choice(
                    value,
                    label,
                    draft.mode == value,
                    Action::Mode(value),
                    busy,
                    rem,
                ));
            }
        }
        if let Some(next) = &scope.next {
            rules = rules.child(note("storage-inherited", next, rem));
        }
        if draft.mode == "limited" {
            let days =
                self.storage_input("storage-days", &l.days, &draft.days, |v| Action::Days(v));
            let count = self.storage_input("storage-count", &l.count, &draft.count, |v| {
                Action::Count(v)
            });
            let field = |name: &str, input: El| {
                col()
                    .min_w(0.)
                    .grow(1.)
                    .gap(0.4 * rem)
                    .child(body_text(name, 0.875 * rem, 500., foreground()).wrap())
                    .child(input.disabled(busy))
            };
            rules = rules
                .child(note("storage-help", &l.help, rem))
                .child(
                    row()
                        .key(format!("storage-limits-{}", panel.revision))
                        .w_full()
                        .gap(0.75 * rem)
                        .child(field(&l.days, days))
                        .child(field(&l.count, count)),
                )
                .child(
                    self.form_check("storage-earlier", &l.earlier, draft.earlier)
                        .disabled(busy)
                        .on_press(|s: &mut Window| s.chat.storage(Action::Earlier)),
                );
        }
        rules = rules
            .child(note("storage-protected", &l.protected, rem))
            .child(
                settings_button("storage-review", &l.review, true, rem)
                    .disabled(busy)
                    .on_press(|s: &mut Window, tx: &mut Tx| {
                        s.chat.storage(Action::Review);
                        tx.scroll_to_instant("drawer", 0., 0.);
                    }),
            );
        let mut body = body.child(rules);
        if let Some(summary) = &scope.events {
            let mut events = setting(4, &l.logging, summary, rem).child(action(
                "storage-edit-events",
                &l.edit_events,
                Action::Logging,
                busy,
                rem,
            ));
            if panel.can_clean {
                events = events.child(action(
                    "storage-clean",
                    &panel.clean,
                    Action::Cleanup,
                    busy,
                    rem,
                ));
            }
            body = body.child(events);
        }
        if let Some(deletion) = &scope.deletion {
            let room = deletion.room;
            body = body.child(
                setting(5, &deletion.title, &deletion.help, rem).child(
                    button_base("storage-delete", &deletion.action, danger(), rem)
                        .fill(theme::panel())
                        .hover(hover())
                        .px(rem + 1.)
                        .border(1., edge())
                        .disabled(busy)
                        .on_press(move |s: &mut Window, tx: &mut Tx| {
                            s.ask_deletion(room, Some("storage-delete".into()), tx)
                        }),
                ),
            );
        }
        body
    }

    fn cleanup_settings(&self, panel: &StoragePanel, cleanup: &Cleanup) -> El {
        let rem = self.rem();
        let busy = panel.busy.is_some();
        let title = cleanup
            .review
            .as_ref()
            .map_or(&cleanup.title, |r| &r.heading);
        let mut group = setting_group(0, title, rem).child(
            body_text(&cleanup.target, 0.875 * rem, 600., foreground())
                .key("cleanup-target")
                .w_full()
                .wrap(),
        );
        if let Some(problem) = &panel.problem {
            group = group.child(feedback("storage-error", problem, rem));
        }
        if let Some(status) = &panel.busy {
            group = group.child(note("storage-status", status, rem).role("status"));
        }
        let cancel = action(
            "cleanup-cancel",
            &panel.labels.cancel,
            Action::Back,
            busy,
            rem,
        );
        if let Some(review) = &cleanup.review {
            group = group.child(note("cleanup-range", &review.range, rem));
            for (i, item) in review.rows.iter().enumerate() {
                group = group.child(note(&format!("cleanup-count-{i}"), item, rem));
            }
            group = group.child(note("cleanup-protected", &cleanup.protected, rem));
            if let Some(warning) = &review.warning {
                group = group.child(note("cleanup-warning", warning, rem));
            }
            group = group
                .child(cancel.on_mount(|_: &mut Window, tx| tx.focus("cleanup-cancel", false)));
            if let Some(label) = &review.confirm {
                group = group.child(
                    destructive_button(
                        "cleanup-confirm",
                        label,
                        rem,
                        scheme(selected(&self.settings)) == "dark",
                    )
                    .disabled(busy)
                    .on_press(|s: &mut Window, tx: &mut Tx| {
                        s.chat.storage(Action::RemoveEvents);
                        tx.scroll_to_instant("drawer", 0., 0.);
                    }),
                );
            }
            return group;
        }
        group = group
            .child(note("cleanup-help", &cleanup.help, rem))
            .child(note("cleanup-protected", &cleanup.protected, rem));
        for row in &cleanup.choices {
            let key = row.key.clone();
            group = group.child(
                self.form_check(&format!("cleanup-{key}"), &row.title, row.selected)
                    .disabled(busy)
                    .on_press(move |s: &mut Window| s.chat.storage(Action::CleanupEvent(&key))),
            );
        }
        group
            .child(
                self.form_check("cleanup-earlier", &cleanup.earlier, cleanup.include_earlier)
                    .disabled(busy)
                    .on_press(|s: &mut Window| s.chat.storage(Action::CleanupEarlier)),
            )
            .child(cancel)
            .child(
                settings_button("cleanup-review", &cleanup.submit, true, rem)
                    .disabled(busy || !cleanup.can_review)
                    .on_press(|s: &mut Window, tx: &mut Tx| {
                        s.chat.storage(Action::ReviewCleanup);
                        tx.scroll_to_instant("drawer", 0., 0.);
                    }),
            )
    }
}

fn event_settings(panel: &StoragePanel, logging: &Logging, rem: f32) -> El {
    let busy = panel.busy.is_some();
    let mut group = setting_group(0, &panel.labels.logging, rem);
    if let Some(problem) = &panel.problem {
        group = group.child(feedback("storage-error", problem, rem));
    }
    if let Some(status) = &panel.busy {
        group = group.child(note("storage-status", status, rem).role("status"));
    }
    group = group
        .child(
            body_text(&logging.target, 0.875 * rem, 600., foreground())
                .key("storage-event-scope")
                .w_full()
                .wrap(),
        )
        .child(note("storage-event-help", &logging.help, rem))
        .child(note("storage-event-note", &logging.note, rem))
        .child(action(
            "storage-event-cancel",
            &panel.labels.cancel,
            Action::Back,
            busy,
            rem,
        ))
        .child(action(
            "storage-event-reset",
            &logging.reset,
            Action::ResetEvents,
            busy || !logging.can_reset,
            rem,
        ));
    for event in &logging.rows {
        let mut line = col()
            .key(format!("storage-event-{}", event.key))
            .label(&event.title)
            .role("group")
            .w_full()
            .gap(0.25 * rem)
            .child(
                body_text(&event.title, 0.875 * rem, 500., foreground())
                    .w_full()
                    .wrap(),
            );
        if let Some(detail) = &event.detail {
            line = line.child(note(
                &format!("storage-event-{}-value", event.key),
                detail,
                rem,
            ));
        }
        let mut actions = row().gap(0.25 * rem).w_full();
        for option in &event.options {
            let value = option.key.clone();
            actions = actions.child(
                settings_button(
                    &format!("storage-event-{value}"),
                    &option.label,
                    option.selected,
                    rem,
                )
                .px(0.375 * rem)
                .grow(1.)
                .checked(option.selected)
                .disabled(busy)
                .on_press(move |s: &mut Window| s.chat.storage(Action::Event(&value))),
            );
        }
        group = group.child(line.child(actions));
    }
    group
        .child(note("storage-event-summary", &logging.summary, rem).role("status"))
        .child(
            settings_button("storage-event-save", &logging.submit, true, rem)
                .disabled(busy || !logging.dirty)
                .on_press(|s: &mut Window, tx: &mut Tx| {
                    s.chat.storage(Action::SaveEvents);
                    tx.scroll_to_instant("drawer", 0., 0.);
                }),
        )
}

fn storage_review(panel: &StoragePanel, review: &Review, rem: f32, dark: bool) -> El {
    let busy = panel.busy.is_some();
    let confirm = if review.expires {
        destructive_button("storage-confirm", &review.confirm, rem, dark)
    } else {
        settings_button("storage-confirm", &review.confirm, true, rem)
    };
    let mut body = setting_group(1, &review.title, rem)
        .child(
            body_text(&review.policy, 0.875 * rem, 500., foreground())
                .key("storage-policy")
                .w_full()
                .wrap(),
        )
        .child(note("storage-summary", &review.summary, rem).role("status"));
    if !review.detail.is_empty() {
        body = body.child(note("storage-detail", &review.detail, rem));
    }
    for (i, example) in review.examples.iter().enumerate() {
        body = body.child(note(&format!("storage-example-{i}"), example, rem));
    }
    if let Some(more) = &review.remaining {
        body = body.child(note("storage-more", more, rem));
    }
    body.child(
        body_text(&review.warning, 0.875 * rem, 500., foreground())
            .key("storage-warning")
            .w_full()
            .wrap(),
    )
    .child(
        action(
            "storage-cancel",
            &panel.labels.cancel,
            Action::Back,
            busy,
            rem,
        )
        .on_mount(|_: &mut Window, tx| tx.focus("storage-cancel", false)),
    )
    .child(
        confirm
            .disabled(busy)
            .on_press(|s: &mut Window, tx: &mut Tx| {
                s.chat.storage(Action::Confirm);
                tx.scroll_to_instant("drawer", 0., 0.);
            }),
    )
}

fn note(key: &str, text: &str, rem: f32) -> El {
    body_text(text, 0.875 * rem, 400., dim())
        .key(key.to_owned())
        .w_full()
        .wrap()
}

fn action(key: &str, title: &str, action: Action<'static>, busy: bool, rem: f32) -> El {
    settings_button(key, title, false, rem)
        .disabled(busy)
        .on_press(move |s: &mut Window, tx: &mut Tx| {
            s.chat.storage(action);
            tx.scroll_to_instant("drawer", 0., 0.);
        })
}

fn choice(
    key: &str,
    title: &str,
    selected: bool,
    action: Action<'static>,
    busy: bool,
    rem: f32,
) -> El {
    let ink = if selected { bg() } else { foreground() };
    row()
        .key(format!("storage-{key}"))
        .label(title)
        .role("button")
        .checked(selected)
        .focusable(true)
        .cursor(Cursor::Pointer)
        .w_full()
        .min_h(2.25 * rem)
        .px(rem)
        .py(0.4 * rem)
        .radius(radius_md(rem))
        .border(1., if selected { blue() } else { edge() })
        .fill(if selected { blue() } else { panel() })
        .center()
        .disabled(busy)
        .child(body_text(title, 0.875 * rem, 500., ink).min_w(0.).wrap())
        .on_press(move |s: &mut Window| s.chat.storage(action))
}
