use super::*;
use blabbrr_core::{AccountPanel, PasswordCheck, PasswordField};

#[derive(Default)]
pub struct AccountForm {
    fields: [TextEdit; 3],
    change: Change,
    pub logout_error: String,
}

#[derive(Default)]
enum Change {
    #[default]
    Idle,
    Saving {
        ticket: u64,
        success: String,
    },
    Refused(String),
}

impl Window {
    pub fn password_response(
        &mut self,
        id: u64,
        result: &Result<Value, String>,
        tx: &mut Tx,
    ) -> bool {
        let account = &mut self.form.account;
        let Change::Saving { ticket, success } = &account.change else {
            return false;
        };
        if id != *ticket {
            return false;
        }
        match result {
            Ok(_) => {
                let message = success.clone();
                self.show_success(message, tx);
                self.form.account = AccountForm::default();
            }
            Err(reason) => {
                account.change = Change::Refused(reason.clone());
                tx.scroll_into_view("password-feedback");
            }
        }
        true
    }
}

impl Form {
    pub(super) fn choose_section(&mut self, section: Option<Section>) {
        if self.section != section {
            self.account = AccountForm::default();
            self.section = section;
        }
    }
}

fn input_key(field: PasswordField) -> String {
    format!("password-input-{}", field as usize)
}

impl Window {
    fn change_password(&mut self, tx: &mut Tx) {
        let account = &mut self.form.account;
        if matches!(account.change, Change::Saving { .. }) {
            return;
        }
        let current = &account.fields[PasswordField::Current as usize].text;
        let next = &account.fields[PasswordField::Next as usize].text;
        let again = &account.fields[PasswordField::Again as usize].text;
        match self.chat.check_password(current, next, again) {
            Some(PasswordCheck::Invalid { field, reason }) => {
                account.change = Change::Refused(reason);
                tx.focus(input_key(field), false);
                tx.scroll_into_view("password-feedback");
            }
            Some(PasswordCheck::Valid { success }) => {
                self.ticket += 1;
                account.change = Change::Saving {
                    ticket: self.ticket,
                    success,
                };
                self.chat
                    .request(self.ticket, Call::Password(current.clone(), next.clone()));
            }
            None => account.change = Change::Refused("That did not work. Try again.".into()),
        }
    }

    pub(super) fn account_settings(&self, panel: &AccountPanel) -> El {
        let account = &self.form.account;
        let rem = self.rem();
        let mut fields = stack()
            .key("account-fields")
            .max_w(24. * rem)
            .gap(0.75 * rem);
        for (i, field) in panel.fields.iter().enumerate() {
            let name = field.name;
            let input = text_input(
                &account.fields[name as usize],
                TextStyle::new(0.875 * rem, 400.),
            )
            .secure()
            .single_line()
            .key(input_key(name))
            .label(&field.label)
            .color(foreground())
            .w_full()
            .h(2.25 * rem)
            .px(0.75 * rem + 1.)
            .py(0.5 * rem)
            .radius(0.375 * rem)
            .fill(super::panel())
            .border(1., edge())
            .focus_border(blue())
            .on_edit(move |s: &mut Window| &mut s.form.account.fields[name as usize])
            .on_submit(Self::change_password);
            let mut group = stack()
                .gap(0.25 * rem)
                .child(
                    label(&field.label, 0.875 * rem, 500., foreground())
                        .key(format!("password-label-{i}"))
                        .font(TextStyle::new(0.875 * rem, 500.).lh(0.875 * rem))
                        .w_full()
                        .on_press(move |_: &mut Window, tx: &mut Tx| {
                            tx.focus(input_key(name), false)
                        }),
                )
                .child(input);
            if let Some(hint) = &field.hint {
                group = group.child(
                    body_text(hint, 0.7 * rem, 400., dim())
                        .key(format!("password-hint-{i}"))
                        .w_full()
                        .wrap(),
                );
            }
            fields = fields.child(group);
        }
        let saving = matches!(account.change, Change::Saving { .. });
        if let Change::Refused(reason) = &account.change {
            fields = fields.child(feedback("password-feedback", reason, rem));
        }
        let save = if saving {
            &panel.changing
        } else {
            &panel.change
        };
        fields = fields.child(
            row().w_full().child(
                account_button("save-password", save, true, rem)
                    .disabled(saving)
                    .on_press(Self::change_password),
            ),
        );
        let mut device = setting(1, &panel.device, &panel.signed_in, rem);
        if !account.logout_error.is_empty() {
            device = device.child(feedback("logout-error", &account.logout_error, rem));
        }
        let leaving = self.signing_out.is_some();
        let logout = if leaving {
            &panel.leaving
        } else {
            &panel.logout
        };
        device = device.child(
            account_button("logout", logout, false, rem)
                .w_full()
                .help(string(&self.settings["server"]).to_owned())
                .disabled(leaving)
                .on_press(|s: &mut Window| {
                    if s.signing_out.is_none() {
                        s.form.account.logout_error.clear();
                        s.ticket += 1;
                        s.signing_out = Some(s.ticket);
                        s.chat.request(s.ticket, Call::Logout);
                    }
                }),
        );
        if self.settings["background"] == true {
            device = device.child(
                account_button("quit", "Quit blabbrr", false, rem)
                    .w_full()
                    .on_press(|_: &mut Window, tx: &mut Tx| tx.quit()),
            );
        }
        stack()
            .gap(0.)
            .child(setting_group(0, &panel.password, rem).child(fields))
            .child(device)
    }
}

fn feedback(key: &str, value: &str, rem: f32) -> El {
    body_text(value, 0.875 * rem, 400., danger_ink())
        .key(key.to_owned())
        .role("alert")
        .w_full()
        .wrap()
}

fn account_button(key: &str, value: &str, primary: bool, rem: f32) -> El {
    let ink = if primary { bg() } else { foreground() };
    let mut button =
        row()
            .key(key.to_owned())
            .role("button")
            .label(value.to_owned())
            .focusable(true)
            .cursor(Cursor::Pointer)
            .h(2.25 * rem)
            .px(rem)
            .center()
            .radius(0.375 * rem)
            .fill(if primary { blue() } else { panel() })
            .hover(if primary {
                mix(blue(), foreground(), 0.14)
            } else {
                hover()
            })
            .child(text(value.to_owned()).color(ink).font(
                TextStyle::new(0.875 * rem, 500.).tracking(if cfg!(target_os = "macos") {
                    -0.012 * rem
                } else {
                    -0.03 * rem
                }),
            ));
    if !primary {
        button = button.border(1., edge());
    }
    button
}
