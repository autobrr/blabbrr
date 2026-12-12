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
            invites: self
                .invite_keys
                .iter()
                .map(|&key| NetworkInvite {
                    key,
                    value: self.get(&format!("invite-{key}")).into(),
                })
                .collect(),
        }
    }
}

impl Window {
    pub fn load_network(&mut self, settings: Value, _: &mut Tx) {
        for key in ["address", "account", "nick", "website"] {
            self.form.set(key, string(&settings[key]));
        }
        if settings["tls"] == true {
            self.form.set("tls", "yes")
        }
        for (i, command) in items(&settings["inviteCommands"]).iter().enumerate() {
            self.form.invite_keys.push(i);
            self.form.set(&format!("invite-{i}"), string(command));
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
            .child(
                el().h(1.)
                    .fill(edge())
                    .pin(Some(0.), Some(0.), Some(0.), None),
            );
        if !self.form.error.is_empty() {
            footer = footer.child(feedback(&format!("{prefix}-error"), &self.form.error, rem));
        }
        let save = if self.form.busy.is_some() {
            save.disabled(true)
        } else {
            save
        }
        .press_on_return();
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
        if small || matches!(self.screen, Screen::Network(_)) {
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
        let empty = TextEdit::default();
        let field = key.to_owned();
        let mut input = text_input(
            self.form.fields.get(key).unwrap_or(&empty),
            TextStyle::new(if small { rem.max(16.) } else { 0.875 * rem }, 400.),
        )
        .single_line()
        .key(key.to_owned())
        .label(name.to_owned())
        .placeholder(placeholder.to_owned(), dim())
        .disabled(disabled)
        .w_full()
        .h(2.25 * rem)
        .px(0.75 * rem + 1.)
        .py(0.5 * rem)
        .radius(0.375 * rem)
        .color(foreground())
        .fill(panel())
        .border(1., edge())
        .focus_border(blue())
        .on_edit(move |s: &mut Window| s.form.fields.entry(field.clone()).or_default())
        .on_submit(Self::submit_network);
        if self.screen == Screen::Setup {
            let field = key.to_owned();
            input = input.on_input_change(move |s: &mut Window, _| s.update_setup(&field));
        }
        if !secret {
            return input;
        }
        input = input.secure();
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

    pub(super) fn check_mark(&self, on: bool) -> El {
        let rem = self.rem();
        let mut check = row()
            .size(rem, rem)
            .center()
            .radius(0.25 * rem)
            .border(1., edge())
            .fill(if on { blue() } else { bg() });
        if on {
            check = check.child(rune::icon(&chrome::CHECK, rem).color(bg()))
        }
        check
    }

    pub(super) fn network_check(&self, key: &str, label: &str, on: bool) -> El {
        let rem = self.rem();
        group()
            .key(key.to_owned())
            .gap(0.6 * rem)
            .role("checkbox")
            .checked(on)
            .label(label)
            .focusable(true)
            .cursor(Cursor::Pointer)
            .child(self.check_mark(on))
            .child(
                body_text(label, 0.875 * rem, 500., foreground())
                    .font(TextStyle::new(0.875 * rem, 500.).lh(0.875 * rem))
                    .min_w(0.)
                    .wrap(),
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
                        self.network_check(&key, &label, self.form.on(&key))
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
                                .child(self.network_input(&key, &row.label, "", true, false, small))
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
                )
                .child(self.network_input(&key, &name, &placeholder, secret, disabled, small));
            if let Some(help) = help {
                group_box = group_box.child(help_text(&help, rem))
            }
            if let Some(toggle) = toggle {
                group_box = group_box.child(group().child(
                    edit_link(&format!("clear-{key}"), &toggle, false, rem).on_press(
                        move |s: &mut Window| {
                            s.form.fields.remove(&key);
                            s.form.flip(&format!("clear-{key}"));
                        },
                    ),
                ));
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
    let tracking = if cfg!(target_os = "macos") {
        -0.014
    } else {
        -0.03
    };
    button.child(
        label(name, 0.875 * rem, 400., blue())
            .font(TextStyle::new(0.875 * rem, 400.).tracking(tracking * rem)),
    )
}
