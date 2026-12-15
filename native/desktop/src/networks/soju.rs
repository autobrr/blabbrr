use super::*;
use blabbrr_core::{SojuBody, SojuField, SojuPanel, SojuRow};
use settings::{body_text, settings_button};

impl Window {
    pub(crate) fn soju_panel(&self) -> Option<SojuPanel> {
        let form = &self.form;
        self.chat.soju_panel(
            &form.data["networks"],
            form.get("username"),
            &form.skipped,
            form.busy.is_some(),
        )
    }

    pub(crate) fn open_soju(&mut self, tx: &mut Tx) {
        if let Some(SojuPanel {
            body: SojuBody::Login { tls: true, .. },
            ..
        }) = self.soju_panel()
        {
            self.form.set("tls", "yes");
        }
        tx.focus("address", false);
    }

    pub(super) fn soju_login(&self) -> SojuLogin {
        let form = &self.form;
        SojuLogin {
            address: form.get("address").to_owned(),
            username: form.get("username").to_owned(),
            password: form.get("password").to_owned(),
            tls: form.on("tls"),
        }
    }

    pub(super) fn submit_soju(&mut self, tx: &mut Tx) {
        if self.form.data["review"].is_object() {
            self.submit_direct(tx);
            return;
        }
        let Some(panel) = self.soju_panel() else {
            return;
        };
        if panel.disabled {
            return;
        }
        match panel.body {
            SojuBody::Login { fields, .. } => {
                for field in fields {
                    if let SojuField::Input(input) = field
                        && input.required
                        && self.form.get(&input.key).is_empty()
                    {
                        tx.focus(input.key.clone(), false);
                        tx.scroll_into_view(input.key);
                        return;
                    }
                }
                self.fetch(Call::Soju(self.soju_login()), Self::found_soju);
            }
            SojuBody::Picker { names, .. } => {
                self.fetch(Call::Import(self.soju_login(), names), Self::finish);
            }
        }
    }

    fn found_soju(&mut self, data: Value, tx: &mut Tx) {
        self.form.data = data;
        if let Some(password) = self.form.fields.get_mut("password") {
            password.set_revealed(false);
        }
        tx.scroll_to_instant("drawer", 0., 0.);
        if let Some(SojuPanel {
            body: SojuBody::Picker { names, .. },
            ..
        }) = self.soju_panel()
        {
            tx.focus(
                names
                    .first()
                    .map_or_else(|| "another-login".to_owned(), |name| format!("soju-{name}")),
                false,
            );
        }
    }

    fn another_login(&mut self, tx: &mut Tx) {
        self.form.data = Value::Null;
        self.form.error.clear();
        self.form.skipped.clear();
        tx.scroll_to_instant("drawer", 0., 0.);
        tx.focus("address", false);
    }

    pub(crate) fn soju_drawer(&self, drawer: El, small: bool) -> El {
        if self.form.data["review"].is_object() {
            return self.direct_drawer(drawer, small);
        }
        let Some(panel) = self.soju_panel() else {
            return drawer.child(chrome::close());
        };
        let rem = self.rem();
        let drawer = self.network_header(
            drawer.label(&panel.title),
            "soju-header",
            &panel.title,
            small,
            Some(&panel.back),
        );
        let mut body = stack()
            .key("drawer-top")
            .padding(rem)
            .gap(0.75 * rem)
            .child(
                body_text(&panel.hint, 0.875 * rem, 400., dim())
                    .w_full()
                    .wrap()
                    .key("soju-hint"),
            );
        let busy = self.form.busy.is_some();
        let key = match panel.body {
            SojuBody::Login { fields, .. } => {
                for field in fields {
                    body = body.child(match field {
                        SojuField::Input(input) => self.setup_input(input, small, busy),
                        SojuField::Check { key, label } => self
                            .form_check(&key, &label, self.form.on(&key))
                            .disabled(busy)
                            .on_press(move |s: &mut Window| s.form.flip(&key)),
                    });
                }
                "discover"
            }
            SojuBody::Picker {
                rows,
                list,
                another,
                ..
            } => {
                let mut options = col()
                    .key("soju-list")
                    .role("list")
                    .label(list)
                    .w_full()
                    .padding(1.)
                    .border(1., edge())
                    .radius(0.375 * rem);
                for (i, network) in rows.into_iter().enumerate() {
                    if i > 0 {
                        options = options.child(el().w_full().h(1.).fill(edge()));
                    }
                    if let Some(id) = network.id.clone()
                        && !network.move_label.is_empty()
                    {
                        let name = network.name.clone();
                        let link = editor::edit_link(
                            &format!("move-soju-{id}"),
                            &network.move_label,
                            false,
                            rem,
                        )
                        .label(format!("{} · {name}", network.move_label))
                        .disabled(busy)
                        .on_press(move |s: &mut Window| {
                            s.fetch(
                                Call::ReviewSoju(s.soju_login(), id.clone(), name.clone()),
                                Self::review_direct,
                            );
                        });
                        options = options
                            .child(self.soju_option(network, rem, busy))
                            .child(group().pl(2.55 * rem).pb(0.7 * rem).child(link));
                    } else {
                        options = options.child(self.soju_option(network, rem, busy));
                    }
                }
                let back = editor::edit_link("another-login", &another, false, rem)
                    .disabled(busy)
                    .on_press(Self::another_login);
                body = body.child(options).child(group().child(back));
                "import"
            }
        };
        let submit = settings_button(key, &panel.action, true, rem)
            .disabled(panel.disabled)
            .on_press(Self::submit_soju);
        self.network_form(drawer, body, submit, "soju", small)
    }

    fn soju_option(&self, network: SojuRow, rem: f32, busy: bool) -> El {
        let name = network.name;
        let disabled = busy || network.added;
        let mut info = col()
            .grow(1.)
            .min_w(0.)
            .gap(0.1 * rem)
            .child(body_text(&name, 0.9375 * rem, 650., foreground()).wrap())
            .child(
                body_text(&network.host, 0.8125 * rem, 400., dim())
                    .key(format!("host-{name}"))
                    .wrap(),
            );
        if !network.detail.is_empty() {
            info = info.child(
                body_text(&network.detail, 0.8125 * rem, 400., dim())
                    .key(format!("detail-{name}"))
                    .wrap(),
            );
        }
        let mark = self
            .check_mark(network.checked)
            .key(format!("check-{name}"));
        row()
            .key(format!("soju-{name}"))
            .role("checkbox")
            .label(&name)
            .checked(network.checked)
            .disabled(disabled)
            .focusable(!disabled)
            .cursor(if disabled {
                Cursor::Default
            } else {
                Cursor::Pointer
            })
            .w_full()
            .px(0.8 * rem)
            .py(0.7 * rem)
            .gap(0.75 * rem)
            .child(
                col()
                    .pt((0.9375 * layout::LINEHEIGHT - 1.) * rem / 2.)
                    .child(mark),
            )
            .child(info)
            .on_press(move |s: &mut Window| {
                if !s.form.skipped.remove(&name) {
                    s.form.skipped.insert(name.clone());
                }
            })
    }
}
