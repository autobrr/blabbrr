use super::*;
use blabbrr_core::{NetworkEditor, NetworkField, NetworkForm, NetworkInvite};
use settings::{body_text, feedback, settings_button};

impl Form {
    fn network_draft(&self) -> NetworkDraft {
        let password =
            |key: &str| (!self.on(&format!("clear-{key}"))).then(|| self.get(key).to_owned());
        NetworkDraft {
            address: self.get("address").into(),
            nick: self.get("nick").into(),
            tls: self.on("tls"),
            account: self.get("account").into(),
            website: self.get("website").into(),
            account_password: password("accountPassword"),
            server_password: password("serverPassword"),
            invite_base: self.invite_base.clone(),
            invite_revision: self.invite_revision.clone(),
            invites: self
                .invite_keys
                .iter()
                .map(|&key| NetworkInvite {
                    key,
                    value: self.get(&format!("invite-{key}")).into(),
                    id: self
                        .fields
                        .get(&format!("invite-id-{key}"))
                        .map(|id| id.text.clone()),
                })
                .collect(),
            secrets: self
                .fields
                .keys()
                .filter_map(|key| {
                    key.strip_prefix("clear-")
                        .unwrap_or(key)
                        .strip_prefix("secret-")
                })
                .map(|name| (name.to_owned(), password(&format!("secret-{name}"))))
                .collect(),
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
        self.form.set("address", draft.address);
        self.form.set("account", draft.account);
        self.form.set("nick", draft.nick);
        self.form.set("website", draft.website);
        self.form.set("tls", if draft.tls { "yes" } else { "" });
        self.form.invite_base = draft.invite_base;
        self.form.invite_revision = draft.invite_revision;
        for NetworkInvite { key, value, id } in draft.invites {
            self.form.invite_keys.push(key);
            self.form.set(&format!("invite-{key}"), value);
            if let Some(id) = id {
                self.form.set(&format!("invite-id-{key}"), id);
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
            Screen::Blowfish(_) => self.submit_blowfish(),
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
        self.fetch(Call::Edit(id, self.form.network_draft()), Self::finish)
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
        let save = if self.form.busy.is_some() {
            save.disabled(true)
        } else {
            save
        };
        footer = footer.child(if small {
            save.w_full()
        } else {
            group().justify_end().child(save)
        });
        let mut body = col()
            .key("drawer")
            .w_full()
            .min_h(0.)
            .shrink()
            .scroll(ScrollSpec::default())
            .child(fields);
        if (small && self.screen != Screen::Operator) || matches!(self.screen, Screen::Network(_)) {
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
        if matches!(self.screen, Screen::Blowfish(_)) {
            input = input.on_input_change(|s: &mut Window, _| s.form.error.clear());
        }
        if !secret {
            return input;
        }
        input = input.secure();
        if matches!(self.screen, Screen::Network(_)) {
            let field = key.to_owned();
            input = input.on_input_change(move |s: &mut Window, _| {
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
        col().min_w(0.).grow(1.).child(input.pr(2.75 * rem)).child(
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
            let (key, name, help, placeholder, secret, disabled, toggle) = match field {
                NetworkField::Check { key, label } => {
                    body = body.child(
                        self.form_check(&key, &label, self.form.on(&key))
                            .on_press(move |s: &mut Window| s.form.flip(&key)),
                    );
                    continue;
                }
                NetworkField::Invites {
                    label,
                    hint,
                    add,
                    rows,
                } => {
                    let mut list = stack()
                        .key("edit-invites")
                        .gap(0.5 * rem)
                        .role("group")
                        .label(&label)
                        .child(body_text(&label, 0.875 * rem, 650., foreground()).pb(0.25 * rem))
                        .child(help_text(&hint, rem));
                    for row in rows {
                        let i = row.key;
                        let key = format!("invite-{i}");
                        list = list.child(
                            group()
                                .key(format!("invite-row-{i}"))
                                .gap(0.25 * rem)
                                .child({
                                    let input = self.network_input(
                                        &key,
                                        &row.label,
                                        &row.placeholder,
                                        row.masked,
                                        false,
                                        small,
                                    );
                                    if row.masked {
                                        input
                                    } else {
                                        col().min_w(0.).grow(1.).child(input)
                                    }
                                })
                                .child(
                                    chrome::button(
                                        &format!("remove-invite-{i}"),
                                        &row.remove,
                                        &chrome::CLOSE,
                                    )
                                    .size(2.25 * rem, 2.25 * rem)
                                    .on_press(
                                        move |s: &mut Window| {
                                            s.form.invite_keys.retain(|k| *k != i);
                                            s.form.fields.remove(&key);
                                            s.form.fields.remove(&format!("invite-id-{i}"));
                                        },
                                    ),
                                ),
                        );
                    }
                    body = body.child(list.child(group().key("add-invite-row").child(
                        edit_link("add-invite", &add, true, rem).on_press(|s: &mut Window| {
                            let key = s.form.invite_keys.last().map_or(0, |k| k + 1);
                            s.form.invite_keys.push(key);
                        }),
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
                ),
                NetworkField::Secret {
                    key,
                    label,
                    hint,
                    placeholder,
                    disabled,
                    toggle,
                } => (key, label, hint, placeholder, true, disabled, toggle),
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
            if key.starts_with("secret-") {
                group_box = group_box
                    .pl(0.75 * rem)
                    .border_sides([0., 0., 0., 1.], edge());
            }
            let mut field = self.network_input(&key, &name, &placeholder, secret, disabled, small);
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
                            s.form.flip(&format!("clear-{key}"));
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
