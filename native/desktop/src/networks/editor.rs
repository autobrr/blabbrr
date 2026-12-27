use super::*;
use blabbrr_core::{NetworkCommandRow, NetworkEditor, NetworkField, NetworkForm};
use settings::{body_text, dimmed, feedback, settings_button};

impl Form {
    fn row_keys(&mut self, prefix: &str) -> &mut Vec<usize> {
        if prefix == "command" {
            &mut self.command_keys
        } else {
            &mut self.invite_keys
        }
    }

    fn network_draft(&self) -> NetworkDraft {
        let password =
            |key: &str| (!self.on(&format!("clear-{key}"))).then(|| self.get(key).to_owned());
        let rows = |prefix: &str, keys: &[usize]| {
            keys.iter()
                .map(|&key| NetworkCommandRow {
                    key,
                    value: self.get(&format!("{prefix}-{key}")).into(),
                    id: self
                        .fields
                        .get(&format!("{prefix}-id-{key}"))
                        .map(|id| id.text.clone()),
                })
                .collect()
        };
        let secrets = |prefix: &str| {
            self.fields
                .keys()
                .filter_map(|key| {
                    key.strip_prefix("clear-")
                        .unwrap_or(key)
                        .strip_prefix(prefix)
                })
                .map(|name| (name.to_owned(), password(&format!("{prefix}{name}"))))
                .collect()
        };
        NetworkDraft {
            pins: self.pins.clone(),
            pin_base: self.pin_base.clone(),
            pin_text: self.get("pinText").into(),
            untrusted: string(&self.data["untrusted"]).into(),
            original_address: string(&self.data["address"]).into(),
            trust_certificate: self.on("trustCertificate"),
            name: self.get("name").into(),
            address: self.get("address").into(),
            nick: self.get("nick").into(),
            tls: self.on("tls"),
            account: self.get("account").into(),
            website: self.get("website").into(),
            account_password: password("accountPassword"),
            server_password: password("serverPassword"),
            invite_base: self.invite_base.clone(),
            invite_revision: self.invite_revision.clone(),
            invites: rows("invite", &self.invite_keys),
            secrets: secrets("secret-"),
            connect_revision: self.data["onConnect"]["revision"]
                .as_str()
                .map(str::to_owned),
            connect_enabled: self.on("connectEnabled"),
            save_operator: self.on("saveOperator"),
            confirm_destination: self.on("confirmDestination"),
            commands: rows("command", &self.command_keys),
            connect_secrets: secrets("connect-"),
            legacy: self.on("legacy"),
        }
    }
}

impl Window {
    pub fn load_network(&mut self, settings: Value, _: &mut Tx) {
        let Some(draft) = self.chat.initial_network(&settings) else {
            self.form.error = "Network unavailable".into();
            return;
        };
        self.form.set("name", draft.name);
        self.form.set("address", draft.address);
        self.form.set("account", draft.account);
        self.form.set("nick", draft.nick);
        self.form.set("website", draft.website);
        self.form.set("tls", if draft.tls { "yes" } else { "" });
        self.form.pins = draft.pins;
        self.form.pin_base = draft.pin_base;
        self.form.invite_base = draft.invite_base;
        self.form.invite_revision = draft.invite_revision;
        if draft.connect_enabled {
            self.form.set("connectEnabled", "yes");
        }
        if draft.save_operator {
            self.form.set("saveOperator", "yes");
        }
        for (prefix, rows) in [("invite", draft.invites), ("command", draft.commands)] {
            for NetworkCommandRow { key, value, id } in rows {
                self.form.row_keys(prefix).push(key);
                self.form.set(&format!("{prefix}-{key}"), value);
                if let Some(id) = id {
                    self.form.set(&format!("{prefix}-id-{key}"), id)
                }
            }
        }
        if draft.legacy {
            self.form.set("legacy", "yes");
        }
        self.form.data = settings;
    }

    pub fn network_editor(&self, id: u64) -> Option<NetworkEditor> {
        let name = &self.chat.networks.iter().find(|n| n.id == id)?.name;
        self.chat.network_editor(
            name,
            &self.form.data,
            self.form.network_draft(),
            self.form.busy.is_some(),
        )
    }

    fn submit_network(&mut self, tx: &mut Tx) {
        match self.screen {
            Screen::Conversation { .. } => self.submit_conversation(),
            Screen::Setup => self.create(tx),
            Screen::Soju => self.submit_soju(tx),
            _ => self.save_network(tx),
        }
    }

    fn save_network(&mut self, tx: &mut Tx) {
        let Screen::Network(id) = self.screen else {
            return;
        };
        if self.form.busy.is_some() {
            return;
        }
        let Some(form) = self.network_editor(id).and_then(|panel| panel.form) else {
            return;
        };
        if let Some(missing) = form.invalid {
            self.form.error = missing.reason;
            tx.focus(missing.field.clone(), false);
            tx.scroll_into_view(missing.field);
            return;
        }
        self.fetch(
            Call::Edit(id, Box::new(self.form.network_draft())),
            |s, saved, tx| {
                if saved == true {
                    s.finish(saved, tx);
                } else {
                    tx.focus("save-network", false);
                }
            },
        )
    }

    pub fn edit_drawer(
        &self,
        mut drawer: El,
        id: u64,
        editor: Option<NetworkEditor>,
        small: bool,
    ) -> El {
        let rem = self.rem();
        let Some(editor) = editor else {
            return drawer
                .child(chrome::close())
                .child(hint("Network unavailable"));
        };
        drawer = self.network_header(drawer, "edit-header", &editor.title, small, None);
        let Some(form) = editor.form else {
            if self.form.busy.is_some() {
                return drawer.child(
                    hint(editor.loading)
                        .key("edit-loading")
                        .role("status")
                        .padding(rem),
                );
            }
            return drawer.child(
                stack()
                    .padding(rem)
                    .child(feedback("edit-error", &self.form.error, rem))
                    .child(
                        settings_button("edit-retry", &editor.retry, false, rem).on_press(
                            move |s: &mut Window| s.fetch(Call::Network(id), Self::load_network),
                        ),
                    ),
            );
        };
        let save =
            settings_button("save-network", &form.action, true, rem).on_press(Self::save_network);
        self.network_form(drawer, self.edit_fields(form, small), save, "edit", small)
    }

    pub(super) fn network_form(
        &self,
        drawer: El,
        fields: El,
        save: El,
        prefix: &str,
        small: bool,
    ) -> El {
        let save = dimmed(save, self.form.busy.is_some());
        self.form_with_actions(drawer, fields, save, prefix, small)
    }

    /// A form whose actions decide for themselves what works while it is busy.
    pub(super) fn form_with_actions(
        &self,
        drawer: El,
        fields: El,
        actions: El,
        prefix: &str,
        small: bool,
    ) -> El {
        let rem = self.rem();
        let mut footer = stack()
            .key(format!("{prefix}-footer"))
            .px(rem)
            .pt(0.75 * rem + 1.)
            .pb(0.75 * rem)
            .gap(0.6 * rem)
            .border_sides(TOP_DIVIDER, edge());
        if !self.form.error.is_empty() {
            footer = footer.child(feedback(&format!("{prefix}-error"), &self.form.error, rem));
        }
        footer = footer.child(if small {
            actions.w_full()
        } else {
            group().justify_end().child(actions)
        });
        let mut body = col()
            .key("drawer")
            .w_full()
            .min_h(0.)
            .shrink()
            .scroll(ScrollSpec::default())
            .child(fields);
        if (small && self.screen != Screen::Operator && !self.certificate_prompt())
            || matches!(self.screen, Screen::Network(_))
        {
            body = body.grow(1.);
        }
        drawer.child(body).child(footer)
    }

    pub(super) fn network_input(
        &self,
        key: &str,
        name: &str,
        placeholder: &str,
        secret: bool,
        disabled: bool,
        small: bool,
    ) -> El {
        let rem = self.rem();
        let show = format!("show-{key}");
        let revealed = self.form.fields.get(key).is_some_and(TextEdit::is_revealed);
        let mut input = self
            .form_input(key, name, small)
            .placeholder(placeholder.to_owned(), dim())
            .disabled(disabled)
            .on_submit(Self::submit_network);
        if self.screen == Screen::Setup {
            let field = key.to_owned();
            input = input.on_input_change(move |s: &mut Window, _| s.update_setup(&field));
        }
        if self.screen == Screen::Soju {
            input = input.on_input_change(|s: &mut Window, _| s.edited_soju());
        }
        if let Some(problem) = self.soju_problem(key) {
            input = input
                .invalid(true)
                .description(problem)
                .border(1., danger_ink())
                .focus_border(danger_ink());
        }
        let moves = key.starts_with("command-") && self.form.command_keys.len() > 1 && !small;
        if key.starts_with("command-") {
            if small {
                let size = rem.max(16.);
                input = input.font(TextStyle::new(size, 400.).tracking(-0.025 * size));
            } else if moves {
                input = input.pr(5. * rem);
            }
            input = input.on_input_paste(|s: &mut Window, content, _| {
                if !content.text().contains(['\r', '\n']) {
                    return false;
                }
                if let Screen::Network(id) = s.screen
                    && let Some(form) = s.network_editor(id).and_then(|panel| panel.form)
                {
                    s.form.error = form.paste_error;
                }
                true
            });
        }
        if !secret {
            return input;
        }
        input = input.secure();
        if matches!(self.screen, Screen::Network(_)) {
            let field = key.to_owned();
            input = input.on_input_change(move |s: &mut Window, _| {
                if s.form.on("confirmDestination")
                    && let Screen::Network(id) = s.screen
                    && let Some(form) = s.network_editor(id).and_then(|panel| panel.form)
                    && let Some(clear) = form.clears.get(&field)
                {
                    s.form.fields.remove(clear);
                }
                if let Some(value) = s.form.fields.get_mut(&field)
                    && value.text.is_empty()
                {
                    value.set_revealed(false);
                }
            });
            if self.form.get(key).is_empty() {
                return col().min_w(0.).grow(1.).child(input);
            }
        }
        let field = key.to_owned();
        let icon = if revealed {
            &chrome::EYE_OFF
        } else {
            &chrome::EYE
        };
        col()
            .min_w(0.)
            .grow(1.)
            .child(input.pr(if moves { 7.25 * rem } else { 2.75 * rem }))
            .child(
                chrome::button(&show, "Show", icon)
                    .checked(revealed)
                    .size(2.25 * rem, 2.25 * rem)
                    .pin(None, Some(0.), Some(0.), None)
                    .on_press(move |s: &mut Window| {
                        let input = s.form.fields.entry(field.clone()).or_default();
                        input.set_secure(true);
                        input.set_revealed(!input.is_revealed());
                    }),
            )
    }

    fn edit_fields(&self, form: NetworkForm, small: bool) -> El {
        let rem = self.rem();
        let mut body = stack()
            .key("drawer-top")
            .padding(rem)
            .gap(0.75 * rem)
            .child(
                body_text(&form.hint, 0.875 * rem, 400., dim())
                    .key("edit-hint")
                    .w_full()
                    .wrap(),
            );
        let mut index = 0;
        for field in form.fields {
            let (key, name, help, placeholder, secret, disabled, toggle, consent) = match field {
                NetworkField::Check {
                    key,
                    label,
                    hint,
                    attached,
                } => {
                    let clear = form.clears.get(&key).cloned();
                    let trust = key == "trustCertificate";
                    let check = self.form_check(&key, &label, self.form.on(&key)).on_press(
                        move |s: &mut Window| {
                            s.form.flip(&key);
                            if let Some(clear) = &clear {
                                s.form.fields.remove(clear);
                            }
                        },
                    );
                    let row = match hint {
                        Some(hint) if trust => stack()
                            .gap(0.5 * rem)
                            .child(certificate_notice(&hint, rem, 0.875 * rem, dim()))
                            .child(check),
                        Some(hint) => stack()
                            .gap(0.25 * rem)
                            .child(check)
                            .child(help_text(&hint, rem).pl(1.6 * rem)),
                        None => check,
                    };
                    body = body.child(if attached {
                        row.mt(-0.75 * rem)
                            .pt(0.5 * rem)
                            .pl(0.75 * rem)
                            .border_sides([0., 0., 0., 1.], edge())
                    } else {
                        row
                    });
                    continue;
                }
                NetworkField::Pin {
                    key,
                    title,
                    label,
                    remove,
                } => {
                    body = body.child(
                        col()
                            .w_full()
                            .child(body_text(&title, 0.875 * rem, 500., foreground()))
                            .child(
                                group()
                                    .gap(0.5 * rem)
                                    .child(fingerprint(&label, 0.8125 * rem))
                                    .child(
                                        chrome::button(&key, &remove, &chrome::CLOSE)
                                            .size(2.25 * rem, 2.25 * rem)
                                            .on_press(move |s: &mut Window| {
                                                s.form.pins.retain(|p| p != &label)
                                            }),
                                    ),
                            ),
                    );
                    continue;
                }
                NetworkField::Rows {
                    key,
                    label,
                    hint,
                    add,
                    rows,
                } => {
                    let prefix = if key == "commands" {
                        "command"
                    } else {
                        "invite"
                    };
                    let mut list = stack()
                        .key(format!("edit-{key}"))
                        .gap(0.5 * rem)
                        .role("group")
                        .label(&label)
                        .child(body_text(&label, 0.875 * rem, 650., foreground()).pb(0.25 * rem))
                        .child(help_text(&hint, rem));
                    let count = rows.len();
                    for row in rows {
                        let i = row.key;
                        let key = format!("{prefix}-{i}");
                        let input = self.network_input(
                            &key,
                            &row.label,
                            &row.placeholder,
                            row.masked,
                            false,
                            small,
                        );
                        let mut controls = group().key(format!("{prefix}-row-{i}")).gap(0.25 * rem);
                        let mut input = if row.masked {
                            input
                        } else {
                            col().min_w(0.).grow(1.).child(input)
                        };
                        if small
                            && count > 1
                            && self.form.command_options != Some(i)
                            && let Some(options) = row.options
                        {
                            list = list.child(
                                controls.child(input).child(
                                    chrome::button(
                                        &format!("options-command-{i}"),
                                        &options,
                                        &chrome::OPTIONS,
                                    )
                                    .size(2.25 * rem, 2.25 * rem)
                                    .on_press(
                                        move |s: &mut Window| s.form.command_options = Some(i),
                                    ),
                                ),
                            );
                            continue;
                        }
                        if count > 1
                            && let (Some(up), Some(down)) = (row.up, row.down)
                        {
                            let mut arrows = group();
                            for (name, action, icon) in [
                                ("up", up, &chrome::ARROW_UP),
                                ("down", down, &chrome::ARROW_DOWN),
                            ] {
                                arrows = arrows.child(
                                    chrome::button(
                                        &format!("{name}-command-{i}"),
                                        &action.label,
                                        icon,
                                    )
                                    .size(2.25 * rem, 2.25 * rem)
                                    .disabled(action.order.is_none())
                                    .on_press(
                                        move |s: &mut Window| {
                                            if let Some(order) = &action.order {
                                                s.form.command_keys.clone_from(order);
                                                s.form.command_options = None;
                                            }
                                        },
                                    ),
                                );
                            }
                            if small {
                                controls = controls.child(arrows);
                            } else {
                                let right = if row.masked && !self.form.get(&key).is_empty() {
                                    2.25 * rem
                                } else {
                                    0.
                                };
                                input = input.child(arrows.pin(None, Some(0.), Some(right), None));
                            }
                        }
                        controls = controls.child(input).child(
                            chrome::button(
                                &format!("remove-{prefix}-{i}"),
                                &row.remove,
                                &chrome::CLOSE,
                            )
                            .size(2.25 * rem, 2.25 * rem)
                            .on_press(move |s: &mut Window| {
                                s.form.command_options = None;
                                s.form.row_keys(prefix).retain(|k| *k != i);
                                s.form.fields.remove(&key);
                                s.form.fields.remove(&format!("{prefix}-id-{i}"));
                            }),
                        );
                        list = list.child(controls);
                    }
                    body = body.child(list.child(group().key(format!("add-{prefix}-row")).child(
                        edit_link(&format!("add-{prefix}"), &add, true, rem).on_press(
                            move |s: &mut Window| {
                                let keys = s.form.row_keys(prefix);
                                let key = keys.iter().max().map_or(0, |k| k + 1);
                                keys.push(key);
                            },
                        ),
                    )));
                    continue;
                }
                NetworkField::Text {
                    key,
                    label,
                    hint,
                    placeholder,
                    ..
                } => (
                    key,
                    label,
                    hint,
                    placeholder.unwrap_or_default(),
                    false,
                    false,
                    None,
                    None,
                ),
                NetworkField::Secret {
                    key,
                    label,
                    hint,
                    placeholder,
                    disabled,
                    toggle,
                    consent,
                } => (
                    key,
                    label,
                    hint,
                    placeholder,
                    true,
                    disabled,
                    toggle,
                    consent,
                ),
            };
            let target = key.clone();
            let mut group_box = stack()
                .key(format!("edit-field-{key}"))
                .gap(0.25 * rem)
                .child(
                    label(&name, 0.875 * rem, 500., foreground())
                        .font(TextStyle::new(0.875 * rem, 500.).lh(0.875 * rem))
                        .key(format!("edit-label-{index}"))
                        .w_full()
                        .on_press(move |_: &mut Window, tx: &mut Tx| {
                            tx.focus(target.clone(), false)
                        }),
                );
            if key.starts_with("secret-") || key.starts_with("connect-") {
                group_box = group_box
                    .pl(0.75 * rem)
                    .border_sides([0., 0., 0., 1.], edge());
            }
            let mut field = self.network_input(&key, &name, &placeholder, secret, disabled, small);
            let clear = form.clears.get(&key).cloned();
            if !secret && let Some(clear) = clear.clone() {
                field = field.on_input_change(move |s: &mut Window, _| {
                    s.form.fields.remove(&clear);
                });
            }
            if let Some(toggle) = toggle {
                let icon = if disabled {
                    &chrome::REPLY
                } else {
                    &chrome::CLOSE
                };
                field = group().gap(0.25 * rem).child(field).child(
                    chrome::button(&format!("clear-{key}"), &toggle, icon)
                        .size(2.25 * rem, 2.25 * rem)
                        .on_press(move |s: &mut Window| {
                            s.form.fields.remove(&key);
                            if let Some(clear) = &clear {
                                s.form.fields.remove(clear);
                            }
                            if let Some(check) = &consent {
                                s.form.flip(check);
                            } else {
                                s.form.flip(&format!("clear-{key}"));
                            }
                        }),
                );
            }
            group_box = group_box.child(field);
            if let Some(help) = help {
                group_box = group_box.child(help_text(&help, rem))
            }
            body = body.child(group_box);
            index += 1;
        }
        body
    }
}

fn help_text(value: &str, rem: f32) -> El {
    body_text(value, 0.7 * rem, 400., dim()).w_full().wrap()
}
pub(super) fn edit_link(key: &str, name: &str, plus: bool, rem: f32) -> El {
    let mut button = row()
        .key(key.to_owned())
        .role("button")
        .label(name.to_owned())
        .focusable(true)
        .cursor(Cursor::Pointer)
        .center_y()
        .h(1.25 * rem)
        .gap(0.5 * rem);
    if plus {
        button = button.child(rune::icon(&chrome::PLUS, rem).color(blue()))
    }
    button.child(label(name, 0.875 * rem, 400., blue()).font(TextStyle::new(0.875 * rem, 400.)))
}
