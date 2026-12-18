use super::*;

#[derive(Default)]
pub enum Editor {
    #[default]
    Closed,
    Edit {
        saved: Value,
        service: String,
    },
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

    fn set_destination(&mut self, draft: Value) {
        self.close_destination();
        for field in [
            "name",
            "uploadBase",
            "readBase",
            "bucket",
            "region",
            "addressing",
        ] {
            self.form
                .set(&format!("destination-{field}"), string(&draft[field]));
        }
        self.form.destination = Editor::Edit {
            saved: draft["saved"].clone(),
            service: string(&draft["service"]).to_owned(),
        };
    }

    fn edit_destination(&mut self, draft: Value, tx: &mut Tx) {
        self.set_destination(draft);
        tx.focus("destination-name", false);
        tx.scroll_into_view("destination-name");
    }

    fn submit_destination(&mut self, tx: &mut Tx) {
        let call = match &self.form.destination {
            Editor::Closed => return,
            Editor::Remove(saved) => Call::RemoveDestination(saved["version"].clone()),
            Editor::Edit { saved, service } => Call::SaveDestination(json!({
                "service":service,
                "saved":saved,
                "name":self.form.get("destination-name"),
                "uploadBase":self.form.get("destination-uploadBase"),
                "readBase":self.form.get("destination-readBase"),
                "bucket":self.form.get("destination-bucket"),
                "region":self.form.get("destination-region"),
                "addressing":self.form.get("destination-addressing"),
                "accessKeyId":self.form.get("destination-accessKeyId"),
                "sessionToken":self.form.get("destination-sessionToken"),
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

    pub(super) fn destination_settings(
        &self,
        p: &blabbrr_core::DestinationPanel,
        small: bool,
    ) -> El {
        let rem = self.rem();
        let mut section = titled(
            "destination-list",
            "destination-heading",
            false,
            match &self.form.destination {
                Editor::Edit { saved, .. } if saved.is_null() => &p.new_title,
                Editor::Edit { service, .. } => p
                    .forms
                    .iter()
                    .find(|f| f.id == *service)
                    .map_or(&p.title, |f| &f.edit_title),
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
                    let mut heading = row().w_full().center_y().gap(0.5 * rem).child(
                        body_text(&item.name, rem, 700., foreground())
                            .min_w(0.)
                            .shrink()
                            .wrap_anywhere(),
                    );
                    if item.selected {
                        heading = heading.child(
                            row()
                                .center_y()
                                .gap(0.25 * rem)
                                .child(rune::icon(&chrome::CHECK, rem).color(primary()))
                                .child(body_text(&p.selected, 0.875 * rem, 500., primary())),
                        );
                    }
                    let target = item.target.as_ref().filter(|_| !item.selected);
                    let mut info = stack().gap(0.).child(heading);
                    for line in
                        std::iter::once(item.status.as_str()).chain(saved["uploadBase"].as_str())
                    {
                        info = info.child(
                            row().w_full().pl(rem).child(
                                body_text(line, 0.8125 * rem, 400., dim())
                                    .w_full()
                                    .wrap_anywhere(),
                            ),
                        );
                    }
                    let mut card = stack()
                        .key(format!("destination-row-{i}"))
                        .label(item.name.clone())
                        .padding(0.75 * rem + 1.)
                        .gap(0.375 * rem)
                        .border(1., edge())
                        .radius(radius_md(rem))
                        .child(info);
                    let mut buttons = row().flex_wrap().gap(0.25 * rem).mx(-0.5 * rem);
                    if let Some(version) = target {
                        let version = version.clone();
                        buttons = buttons.child(
                            network_button(
                                &format!("destination-default-{i}"),
                                &p.set_default,
                                &chrome::ROOM_PIN,
                                foreground(),
                                rem,
                            )
                            .disabled(busy)
                            .on_press(
                                move |s: &mut Window, tx: &mut Tx| {
                                    tx.focus(format!("destination-row-{i}"), false);
                                    s.fetch(Call::SetUploadDefault(version.clone()), |_, _, _| {});
                                },
                            ),
                        );
                    }
                    if item.editable {
                        let edit = item.draft.clone();
                        buttons = buttons.child(
                            network_button(
                                &format!("destination-edit-{i}"),
                                &p.edit,
                                chrome::network_icon(NetworkCommand::Edit),
                                foreground(),
                                rem,
                            )
                            .disabled(busy)
                            .on_press(
                                move |s: &mut Window, tx: &mut Tx| {
                                    s.edit_destination(edit.clone(), tx)
                                },
                            ),
                        );
                    }
                    if !saved.is_null() {
                        let remove = saved.clone();
                        buttons = buttons.child(
                            network_button(
                                &format!("destination-remove-{i}"),
                                &p.remove,
                                chrome::network_icon(NetworkCommand::Remove),
                                danger(),
                                rem,
                            )
                            .disabled(busy)
                            .on_press(
                                move |s: &mut Window, tx: &mut Tx| {
                                    s.form.destination = Editor::Remove(remove.clone());
                                    tx.focus("destination-cancel", false);
                                },
                            ),
                        );
                    }
                    if target.is_some() || !saved.is_null() {
                        card = card.child(buttons);
                    }
                    section = section.child(card);
                }
                if !self.form.error.is_empty() {
                    section = section.child(feedback("destination-error", &self.form.error, rem));
                }
                if let (Some(add), Some(first)) = (&p.add, p.forms.first()) {
                    let draft = first.initial.clone();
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
                            .disabled(busy)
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
            Editor::Edit { saved, service } => {
                let Some(form) = p.forms.iter().find(|f| f.id == *service) else {
                    return section.child(
                        settings_button("destination-cancel", &p.cancel, false, rem)
                            .on_press(|s: &mut Window| s.close_destination()),
                    );
                };
                let segment = |key: &str, label: &str, active, index, count| {
                    let choice = chrome::Segment::Preference
                        .render(key, label, active, rem, index, count)
                        .disabled(busy);
                    if active {
                        choice
                            .pl(1.5 * rem)
                            .pr(0.)
                            .gap(0.5 * rem)
                            .child(rune::icon(&chrome::CHECK, rem).color(primary()))
                    } else {
                        choice.px(0.75 * rem)
                    }
                };
                let mut picker = stack().gap(0.25 * rem);
                if saved.is_null() && p.forms.len() > 1 {
                    let columns = if small && p.forms.len() >= 4 {
                        2
                    } else {
                        p.forms.len()
                    };
                    let mut rows = stack().gap(0.25 * rem);
                    for options in p.forms.chunks(columns) {
                        let mut choices = row().w_full().h(9. * layout::SPACING * rem);
                        for (i, option) in options.iter().enumerate() {
                            let active = option.id == *service;
                            let initial = option.initial.clone();
                            let choice = segment(
                                &format!("destination-service-{}", option.id),
                                &option.label,
                                active,
                                i,
                                options.len(),
                            );
                            choices = choices.child(choice.on_press(move |s: &mut Window| {
                                if !active {
                                    let mut draft = initial.clone();
                                    draft["name"] = json!(s.form.get("destination-name"));
                                    s.set_destination(draft);
                                }
                            }));
                        }
                        rows = rows.child(choices);
                    }
                    picker = picker.child(
                        chrome::radios("destination-services", &p.service_label)
                            .w_full()
                            .child(rows.w_full()),
                    );
                }
                if saved.is_null() && (p.forms.len() > 1 || form.note.is_some()) {
                    if let Some(hint) = &form.note {
                        picker =
                            picker.child(body_text(hint, 0.7 * rem, 400., dim()).w_full().wrap());
                    }
                    fields = fields.child(picker);
                }
                for field in &form.fields {
                    let key = format!("destination-{}", field.id);
                    if !field.choices.is_empty() {
                        let mut choices = chrome::radios(&key, &field.label)
                            .w_full()
                            .h(9. * layout::SPACING * rem);
                        for (i, (value, text)) in field.choices.iter().enumerate() {
                            let active = self.form.get(&key) == value;
                            let choice = segment(
                                &format!("{key}-{value}"),
                                text,
                                active,
                                i,
                                field.choices.len(),
                            );
                            let key = key.clone();
                            let value = value.clone();
                            choices =
                                choices.child(choice.on_press(move |s: &mut Window| {
                                    s.form.set(&key, value.clone())
                                }));
                        }
                        fields = fields.child(
                            stack()
                                .gap(0.25 * rem)
                                .child(label(&field.label, 0.875 * rem, 500., foreground()))
                                .child(choices),
                        );
                        continue;
                    }
                    let mut input = self.form_input(&key, &field.label, small);
                    if field.secret {
                        input = input.secure();
                        if saved["credential"] == "saved" && !self.form.on("destination-clear") {
                            input = input.placeholder(&form.placeholder, dim());
                        }
                    }
                    let mut heading = row().w_full().center_y().flex_wrap().gap(0.75 * rem).child(
                        label(&field.label, 0.875 * rem, 500., foreground())
                            .font(TextStyle::new(0.875 * rem, 500.).lh(0.875 * rem))
                            .grow(1.),
                    );
                    if field.clear && !saved.is_null() && saved["credential"] != "none" {
                        heading = heading.child(
                            self.form_check(
                                "destination-clear",
                                &form.clear,
                                self.form.on("destination-clear"),
                            )
                            .w_fit()
                            .disabled(busy)
                            .on_press(|s: &mut Window| {
                                s.form.flip("destination-clear");
                                for id in ["apiKey", "accessKeyId", "sessionToken"] {
                                    s.form.fields.remove(&format!("destination-{id}"));
                                }
                            }),
                        );
                    }
                    let mut group = stack().gap(0.25 * rem).child(heading).child(
                        input
                            .disabled(busy || field.secret && self.form.on("destination-clear"))
                            .on_submit(Self::submit_destination),
                    );
                    let hint = if saved.is_null() {
                        field.hint.as_ref()
                    } else {
                        field.edit_hint.as_ref().or(field.hint.as_ref())
                    };
                    if let Some(hint) = hint {
                        group =
                            group.child(body_text(hint, 0.7 * rem, 400., dim()).w_full().wrap());
                    }
                    fields = fields.child(group);
                }
                if let Some(hint) = &form.reset_hint
                    && !saved.is_null()
                    && saved["credential"] != "none"
                {
                    fields = fields.child(
                        stack()
                            .gap(0.25 * rem)
                            .child(
                                self.form_check(
                                    "destination-clear",
                                    &form.clear,
                                    self.form.on("destination-clear"),
                                )
                                .w_fit()
                                .disabled(busy)
                                .on_press(|s: &mut Window| {
                                    s.form.flip("destination-clear");
                                }),
                            )
                            .child(body_text(hint, 0.7 * rem, 400., dim()).w_full().wrap()),
                    );
                }
                &p.save
            }
        };
        let mut footer = stack()
            .pt(0.75 * rem + 1.)
            .pb(0.75 * rem)
            .gap(0.6 * rem)
            .border_sides(TOP_DIVIDER, edge());
        if !self.form.error.is_empty() {
            footer = footer.child(feedback("destination-error", &self.form.error, rem));
        }
        let button = |key, name, primary| {
            let item = settings_button(key, name, primary, rem).disabled(busy);
            if small { item.w(0.).grow(1.) } else { item }
        };
        let actions = group()
            .gap(0.5 * rem)
            .justify_end()
            .child(
                button("destination-cancel", &p.cancel, false)
                    .on_press(|s: &mut Window| s.close_destination()),
            )
            .child(button("destination-save", submit, true).on_press(Self::submit_destination));
        section
            .pb(0.)
            .child(fields.pb(0.25 * rem))
            .child(footer.child(actions))
    }
}
