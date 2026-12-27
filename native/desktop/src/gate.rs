use super::*;
use blabbrr_core::{AppearanceAnswer, AppearanceOffer, BuildVersion, GateField, OutdatedPanel};
use settings::{body_text, feedback, settings_button};

pub(super) fn offer_key(answer: AppearanceAnswer) -> &'static str {
    match answer {
        AppearanceAnswer::Keep => "appearance-keep",
        AppearanceAnswer::Later => "appearance-later",
        AppearanceAnswer::Decline => "appearance-decline",
    }
}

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
            .disabled(self.submitting())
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
            .child(chrome::brand(rem, blue()).key("gate-brand").w_full());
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
        if let Some(panel) = &self.chat.outdated {
            return self.outdated_card(card, panel);
        }
        let (action, disabled, oidc) = if self.chat.auth == Auth::Server {
            card = card.child(self.gate_field("server", "Server URL", false, None, small));
            (Some("Continue".to_owned()), false, None)
        } else if let Some(panel) = self.chat.gate_panel(self.submitting()) {
            card = card.child(
                text(panel.title)
                    .key("gate-title")
                    .role("heading")
                    .w_full()
                    .color(foreground())
                    .font(TextStyle::new(1.25 * rem, 700.).lh(1.5 * rem)),
            );
            if matches!(self.sign_in, SignIn::Browser(_))
                && let Some(provider) = &panel.oidc
            {
                return card
                    .child(
                        body_text(&provider.browser_waiting, 0.875 * rem, 400., dim())
                            .key("gate-oidc")
                            .role("status")
                            .wrap()
                            .w_full(),
                    )
                    .child(
                        settings_button("cancel-oidc", &provider.cancel, false, rem)
                            .w_full()
                            .on_press(|s: &mut Window| s.sign_in = SignIn::Idle),
                    );
            }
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
            (panel.action, panel.disabled, panel.oidc)
        } else {
            return card.child(feedback("gate-feedback", layout::ACTION_FAILED, rem));
        };
        if !self.form.error.is_empty() {
            card = card.child(feedback("gate-feedback", &self.form.error, rem).color(danger()));
        } else if action.is_some() && oidc.is_none() {
            card = card.child(el().key("gate-feedback").w_full().h(1.3 * 0.875 * rem));
        }
        if let Some(title) = &action {
            card = card.child(
                settings_button("login", title, true, rem)
                    .w_full()
                    .disabled(disabled)
                    .on_press(Self::submit_gate),
            );
        }
        if let Some(provider) = oidc {
            if let Some(message) = &provider.unavailable {
                card = card.child(
                    body_text(message, 0.875 * rem, 400., dim())
                        .key("gate-oidc")
                        .role("status")
                        .wrap()
                        .w_full(),
                );
            }
            let retry = provider.unavailable.is_some();
            let key = if retry {
                "retry-provider"
            } else {
                "sign-in-oidc"
            };
            card = card.child(
                settings_button(key, &provider.action, action.is_none(), rem)
                    .w_full()
                    .disabled(disabled)
                    .on_press(move |s: &mut Window, tx: &mut Tx| {
                        if retry {
                            s.chat.apply(json!({"op":"retryProvider"}));
                        } else {
                            s.start_provider(tx);
                        }
                    }),
            );
        }
        card
    }

    fn offer_card(&self, width: f32, offer: &AppearanceOffer) -> El {
        let rem = self.rem();
        let mut card = col()
            .key("gate-card")
            .label(&offer.title)
            .gap(rem)
            .w((layout::GATEWIDTH * rem).min((width - 2. * rem).max(0.)))
            .child(chrome::brand(rem, blue()).key("gate-brand").w_full())
            .child(
                text(&offer.title)
                    .key("gate-title")
                    .role("heading")
                    .w_full()
                    .color(foreground())
                    .font(TextStyle::new(1.25 * rem, 700.).lh(1.5 * rem))
                    .wrap(),
            )
            .child(
                body_text(&offer.hint, 0.875 * rem, 400., dim())
                    .key("gate-hint")
                    .wrap()
                    .w_full(),
            );
        for action in &offer.actions {
            let answer = action.answer;
            let key = offer_key(answer);
            card = card.child(
                settings_button(key, &action.label, answer == AppearanceAnswer::Keep, rem)
                    .w_full()
                    .on_press(move |s: &mut Window, tx: &mut Tx| s.answer_appearance(answer, tx)),
            );
        }
        card
    }

    fn outdated_card(&self, card: El, panel: &OutdatedPanel) -> El {
        let rem = self.rem();
        let leaving = self.signing_out.is_some();
        let versions: Vec<_> = panel
            .versions
            .iter()
            .map(|BuildVersion { label, version }| format!("{label}: {version}"))
            .collect();
        let mut versions = body_text(&versions.join(" · "), 0.8125 * rem, 400., dim())
            .key("gate-versions")
            .wrap()
            .w_full();
        let problem = panel.problem.as_deref().map(|problem| {
            body_text(problem, rem, 400., foreground())
                .role("alert")
                .key("gate-feedback")
                .absolute(0., 0.)
        });
        if problem.is_some() {
            versions = versions.inert().opacity(0.);
        }
        let mut card = card
            .child(
                body_text(&panel.message, rem, 400., foreground())
                    .role("alert")
                    .key("gate-error")
                    .wrap(),
            )
            .child(
                row()
                    .w_full()
                    .center_y()
                    .min_h(layout::LINEHEIGHT * rem)
                    .child(versions)
                    .children(problem),
            );
        card = card.child(
            settings_button("recheck-server", &panel.retry, true, rem)
                .w_full()
                .disabled(panel.checking || leaving)
                .on_press(Self::recheck_versions),
        );
        if let Some(sign_out) = &panel.sign_out {
            card = card.child(
                settings_button("gate-sign-out", sign_out, false, rem)
                    .w_full()
                    .disabled(leaving)
                    .on_press(Self::start_sign_out),
            );
        }
        card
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
        if self.asking()
            && let Some(offer) = &self.chat.appearance.offer
        {
            return root
                .on_escape(|s: &mut Window, tx: &mut Tx| {
                    s.answer_appearance(AppearanceAnswer::Later, tx)
                })
                .child(page.py(rem).child(self.offer_card(width, offer)));
        }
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
            .items_center()
            .w((layout::GATEWIDTH * rem).min((width - 2. * rem).max(0.)))
            .h(2.5 * rem)
            .pt(0.5 * rem)
            .disabled(self.submitting() || self.signing_out.is_some())
            .child(
                label(server, 0.8125 * rem, 400., dim())
                    .truncate()
                    .min_w(0.),
            )
            .child(label("Change server", 0.8125 * rem, 500., blue()).shrink_by(0.))
            .on_press(|s: &mut Window, tx: &mut Tx| {
                let server = s.form.get("server").to_owned();
                s.keep_unsent();
                s.sign_in = SignIn::Idle;
                s.session += 1;
                s.chat = Chat::default();
                s.leave_server();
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
                    .min_h(2.5 * rem)
                    .w_full()
                    .justify_center()
                    .child(change),
            );
        root.child(page)
    }
}
