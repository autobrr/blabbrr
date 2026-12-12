use super::*;
use blabbrr_core::GateField;
use settings::{body_text, feedback, settings_button};

impl Window {
    fn gate_field(
        &self,
        key: &'static str,
        title: &str,
        secret: bool,
        note: Option<&str>,
        small: bool,
    ) -> El {
        let rem = self.rem();
        let mut input = self
            .form_input(key, title, small)
            .disabled(self.signing_in)
            .on_submit(Self::submit_gate);
        if secret {
            input = input.secure();
        } else {
            input = input.autofocus();
        }
        let mut group = stack()
            .gap(0.25 * rem)
            .child(
                label(title, 0.875 * rem, 500., foreground())
                    .key(format!("{key}-label"))
                    .font(TextStyle::new(0.875 * rem, 500.).lh(0.875 * rem))
                    .w_full()
                    .on_press(move |_: &mut Window, tx: &mut Tx| tx.focus(key, false)),
            )
            .child(input);
        if let Some(note) = note {
            group = group.child(
                body_text(note, 0.7 * rem, 400., dim())
                    .key(format!("{key}-hint"))
                    .wrap()
                    .w_full(),
            );
        }
        group
    }

    fn gate_card(&self, width: f32) -> El {
        let rem = self.rem();
        let small = width < 40. * rem;
        let mut card = col()
            .key("gate-card")
            .gap(rem)
            .w((layout::GATEWIDTH * rem).min((width - 2. * rem).max(0.)))
            .child(
                text("blabbrr")
                    .key("gate-brand")
                    .color(blue())
                    .w_full()
                    .font(
                        TextStyle::new(1.6 * rem, 800.)
                            .lh(1.6 * rem)
                            .tracking(-0.032 * rem),
                    ),
            );
        if self.chat.auth == Auth::Unreachable
            && let Some(panel) = self.chat.unavailable()
        {
            return card
                .child(
                    body_text(&panel.message, rem, 400., foreground())
                        .role("alert")
                        .key("gate-error")
                        .wrap(),
                )
                .child(
                    settings_button("retry-server", &panel.retry, true, rem)
                        .w_full()
                        .on_press(Self::submit_gate),
                );
        }
        let (action, disabled) = if self.chat.auth == Auth::Server {
            card = card.child(self.gate_field("server", "Server URL", false, None, small));
            ("Continue".to_owned(), false)
        } else if let Some(panel) = self.chat.gate_panel(self.signing_in) {
            card = card.child(
                text(panel.title)
                    .key("gate-title")
                    .role("heading")
                    .w_full()
                    .color(foreground())
                    .font(TextStyle::new(1.25 * rem, 700.).lh(1.5 * rem)),
            );
            if let Some(hint) = &panel.hint {
                card = card.child(
                    body_text(hint, 0.875 * rem, 400., dim())
                        .key("gate-hint")
                        .wrap()
                        .w_full(),
                );
            }
            for field in &panel.fields {
                card = card.child(self.gate_field(
                    field.name.key(),
                    &field.label,
                    field.name != GateField::Username,
                    field.hint.as_deref(),
                    small,
                ));
            }
            if let Some(title) = panel.remember {
                let checked = self.form.on("remember");
                card = card.child(
                    group()
                        .key("remember")
                        .role("checkbox")
                        .label(&title)
                        .checked(checked)
                        .focusable(true)
                        .gap(0.6 * rem)
                        .cursor(Cursor::Pointer)
                        .disabled(panel.disabled)
                        .child(self.check_mark(checked))
                        .child(
                            label(title, 0.875 * rem, 500., foreground())
                                .font(TextStyle::new(0.875 * rem, 500.).lh(0.875 * rem))
                                .min_w(0.)
                                .wrap(),
                        )
                        .on_press(|s: &mut Window| s.form.flip("remember")),
                );
            }
            (panel.action, panel.disabled)
        } else {
            return card.child(feedback(
                "gate-feedback",
                "That did not work. Try again.",
                rem,
            ));
        };
        card.child(if self.form.error.is_empty() {
            el().key("gate-feedback").w_full().h(1.3 * 0.875 * rem)
        } else {
            feedback("gate-feedback", &self.form.error, rem)
        })
        .child(
            settings_button("login", &action, true, rem)
                .w_full()
                .disabled(disabled)
                .on_press(Self::submit_gate),
        )
    }

    pub(super) fn gate(&self, (width, height): (f32, f32)) -> El {
        let rem = self.rem();
        let root = col()
            .key("gate")
            .w_full()
            .h_full()
            .fill(bg())
            .scroll(ScrollSpec::default());
        if self.chat.auth == Auth::Checking {
            return root;
        }
        let mut page = col().min_h(height).w_full().center();
        let server = self.form.get("server");
        if self.chat.auth == Auth::Server {
            return root.child(page.py(rem).child(self.gate_card(width)));
        }
        let change = row()
            .key("change-server")
            .role("button")
            .label("Change server")
            .focusable(true)
            .cursor(Cursor::Pointer)
            .gap(0.5 * rem)
            .center()
            .max_w((width - 2. * rem).max(0.))
            .h(2. * rem)
            .disabled(self.signing_in)
            .child(
                label(server, 0.8125 * rem, 400., dim())
                    .truncate()
                    .min_w(0.),
            )
            .child(label("Change server", 0.8125 * rem, 500., blue()).shrink_by(0.))
            .on_press(|s: &mut Window, tx: &mut Tx| {
                let server = s.form.get("server").to_owned();
                s.session += 1;
                s.chat = Chat::default();
                s.form = Form::default();
                s.form.set("server", server);
                tx.focus("server", false);
            });
        page = page
            .child(spacer().h(0.).min_h(rem))
            .child(self.gate_card(width))
            .child(
                spacer()
                    .h(0.)
                    .min_h(2. * rem)
                    .w_full()
                    .justify_center()
                    .child(change),
            );
        root.child(page)
    }
}
