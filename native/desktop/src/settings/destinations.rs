use super::*;

#[derive(Default)]
pub enum Editor {
    #[default]
    Closed,
    Edit(Value),
    Remove(Value),
}

impl Window {
    pub(crate) fn close_destination(&mut self) {
        self.form.destination = Editor::Closed;
        self.form
            .fields
            .retain(|key, _| !key.starts_with("destination-"));
        self.form.error.clear();
    }

    fn edit_destination(&mut self, draft: Value, tx: &mut Tx) {
        self.close_destination();
        for field in ["name", "uploadBase", "readBase"] {
            self.form
                .set(&format!("destination-{field}"), string(&draft[field]));
        }
        self.form.destination = Editor::Edit(draft["saved"].clone());
        tx.focus("destination-name", false);
        tx.scroll_into_view("destination-name");
    }

    fn submit_destination(&mut self, tx: &mut Tx) {
        let call = match &self.form.destination {
            Editor::Closed => return,
            Editor::Remove(saved) => Call::RemoveDestination(saved["version"].clone()),
            Editor::Edit(saved) => Call::SaveDestination(json!({
                "saved":saved,
                "name":self.form.get("destination-name"),
                "uploadBase":self.form.get("destination-uploadBase"),
                "readBase":self.form.get("destination-readBase"),
                "apiKey":self.form.get("destination-apiKey"),
                "clear":self.form.on("destination-clear"),
            })),
        };
        self.fetch(call, |s, _, tx| {
            s.close_destination();
            tx.focus("destination-add", false);
        });
        tx.scroll_into_view("destination-save");
    }

    pub(super) fn destination_settings(&self, p: &blabbrr_core::DestinationPanel) -> El {
        let rem = self.rem();
        let mut section = titled(
            "destination-list",
            "destination-heading",
            true,
            match &self.form.destination {
                Editor::Edit(saved) if saved.is_null() => &p.new_title,
                Editor::Edit(_) => &p.edit_title,
                _ => &p.title,
            },
            rem,
        );
        let note = |value: &str| {
            body_text(value, 0.875 * rem, 400., dim())
                .wrap_anywhere()
                .w_full()
        };
        let mut fields = stack().gap(0.75 * rem);
        let busy = self.form.busy.is_some();
        let submit = match &self.form.destination {
            Editor::Closed => {
                section = section.child(note(&p.hint));
                for (i, item) in p.rows.iter().enumerate() {
                    let saved = &item.draft["saved"];
                    let mut buttons = group().gap(0.25 * rem);
                    if saved["allowed"] == true {
                        let edit = item.draft.clone();
                        buttons = buttons.child(
                            network_button(
                                &format!("destination-edit-{i}"),
                                &p.edit,
                                chrome::network_icon(NetworkCommand::Edit),
                                foreground(),
                                rem,
                            )
                            .on_press(
                                move |s: &mut Window, tx: &mut Tx| {
                                    s.edit_destination(edit.clone(), tx)
                                },
                            ),
                        );
                    }
                    let remove = saved.clone();
                    buttons = buttons.child(
                        network_button(
                            &format!("destination-remove-{i}"),
                            &p.remove,
                            chrome::network_icon(NetworkCommand::Remove),
                            danger(),
                            rem,
                        )
                        .on_press(move |s: &mut Window, tx: &mut Tx| {
                            s.form.destination = Editor::Remove(remove.clone());
                            tx.focus("destination-cancel", false);
                        }),
                    );
                    section = section.child(
                        stack()
                            .key(format!("destination-row-{i}"))
                            .px(0.25 * rem + 1.)
                            .py(0.75 * rem + 1.)
                            .gap(0.375 * rem)
                            .border(1., edge())
                            .radius(radius_md(rem))
                            .child(
                                stack()
                                    .px(0.5 * rem)
                                    .gap(0.)
                                    .child(
                                        body_text(string(&saved["name"]), rem, 700., foreground())
                                            .wrap_anywhere(),
                                    )
                                    .child(
                                        group()
                                            .gap(0.375 * rem)
                                            .child(
                                                el().size(0.55 * rem, 0.55 * rem).radius(rem).fill(
                                                    if item.ready {
                                                        Color::TRANSPARENT
                                                    } else {
                                                        dim()
                                                    },
                                                ),
                                            )
                                            .child(
                                                body_text(&item.status, 0.8125 * rem, 400., dim())
                                                    .min_w(0.)
                                                    .grow(1.)
                                                    .wrap_anywhere(),
                                            ),
                                    ),
                            )
                            .child(buttons),
                    );
                }
                if let Some(add) = &p.add {
                    let draft = p.initial.clone();
                    section = section.child(
                        row().w_full().child(
                            network_button(
                                "destination-add",
                                add,
                                &chrome::PLUS,
                                foreground(),
                                rem,
                            )
                            .h(2.25 * rem)
                            .gap(0.5 * rem)
                            .px(0.75 * rem + 1.)
                            .border(1., edge())
                            .on_press(
                                move |s: &mut Window, tx: &mut Tx| {
                                    s.edit_destination(draft.clone(), tx)
                                },
                            ),
                        ),
                    );
                }
                return section;
            }
            Editor::Remove(saved) => {
                fields = fields.child(note(&format!("{} {}", p.confirm, string(&saved["name"]))));
                &p.remove
            }
            Editor::Edit(saved) => {
                for field in &p.fields {
                    let key = format!("destination-{}", field.id);
                    if field.id == "uploadBase" {
                        fields = fields.child(
                            body_text(&p.editor, 0.8125 * rem, 400., dim())
                                .w_full()
                                .wrap(),
                        );
                    }
                    let mut input = self.form_input(&key, &field.label, false);
                    if field.id == "apiKey" {
                        input = input.secure();
                        if saved["credential"] == "saved" && !self.form.on("destination-clear") {
                            input = input.placeholder(&p.placeholder, dim());
                        }
                    }
                    fields = fields.child(
                        stack()
                            .gap(0.25 * rem)
                            .child(
                                label(&field.label, 0.875 * rem, 500., foreground())
                                    .font(TextStyle::new(0.875 * rem, 500.).lh(0.875 * rem)),
                            )
                            .child(
                                input
                                    .disabled(
                                        busy || field.id == "apiKey"
                                            && self.form.on("destination-clear"),
                                    )
                                    .on_submit(Self::submit_destination),
                            ),
                    );
                    let hint = match field.id.as_str() {
                        "apiKey" => Some(&p.access),
                        _ => field.hint.as_ref(),
                    };
                    if let Some(hint) = hint {
                        fields = fields
                            .child(body_text(hint, 0.8125 * rem, 400., dim()).w_full().wrap());
                    }
                }
                if !saved.is_null() && saved["credential"] != "none" {
                    fields = fields.child(
                        self.form_check(
                            "destination-clear",
                            &p.clear,
                            self.form.on("destination-clear"),
                        )
                        .disabled(busy)
                        .on_press(|s: &mut Window| {
                            s.form.flip("destination-clear");
                            s.form.fields.remove("destination-apiKey");
                        }),
                    );
                }
                &p.save
            }
        };
        if !self.form.error.is_empty() {
            fields = fields.child(feedback("destination-error", &self.form.error, rem));
        }
        fields = fields.child(
            group()
                .child(
                    settings_button("destination-save", submit, true, rem)
                        .disabled(busy)
                        .on_press(Self::submit_destination),
                )
                .child(
                    settings_button("destination-cancel", &p.cancel, false, rem)
                        .disabled(busy)
                        .on_press(|s: &mut Window| s.close_destination()),
                ),
        );
        section.child(fields)
    }
}
