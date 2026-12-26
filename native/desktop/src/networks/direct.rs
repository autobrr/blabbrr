use super::*;
use blabbrr_core::{DirectControl, DirectDraft};
use settings::{body_text, settings_button};

impl Window {
    pub(crate) fn certificate_prompt(&self) -> bool {
        self.screen == Screen::Soju && !self.form.get("direct-certificate").is_empty()
    }

    fn direct_draft(&self) -> DirectDraft {
        DirectDraft {
            review: self.form.data["review"].clone(),
            fields: self
                .form
                .fields
                .iter()
                .filter(|(key, _)| key.starts_with("direct-"))
                .map(|(key, edit)| (key.clone(), edit.text.clone()))
                .collect(),
        }
    }

    pub(super) fn review_direct(&mut self, data: Value, tx: &mut Tx) {
        let Ok(draft) = serde_json::from_value::<DirectDraft>(data) else {
            self.form.error = "Could not read the soju network.".into();
            return;
        };
        self.open_direct_step(draft, tx);
    }

    fn open_direct_step(&mut self, draft: DirectDraft, tx: &mut Tx) {
        self.form
            .fields
            .retain(|key, _| !key.starts_with("direct-"));
        self.form.data["review"] = draft.review;
        for (key, value) in draft.fields {
            self.form.set(&key, value);
        }
        tx.scroll_to_instant("drawer", 0., 0.);
        tx.focus("back", false);
    }

    fn direct_step(&mut self, stage: &str, tx: &mut Tx) {
        self.form.error.clear();
        if stage.is_empty() {
            self.form.data["review"] = Value::Null;
            self.form
                .fields
                .retain(|key, _| !key.starts_with("direct-"));
            tx.focus("another-login", false);
            tx.scroll_to_instant("drawer", 0., 0.);
        } else if let Some(draft) = self.chat.direct_step(&self.direct_draft(), stage) {
            self.open_direct_step(draft, tx);
        }
    }

    pub(crate) fn switching_direct(&self) -> bool {
        self.screen == Screen::Soju
            && self.form.busy.is_some()
            && self.form.data["review"].is_object()
    }

    pub(super) fn setup_back(&mut self, tx: &mut Tx) {
        if self.screen == Screen::Soju && self.form.data["review"].is_object() {
            if let Some(panel) = self.chat.direct_panel(&self.direct_draft(), false) {
                self.direct_step(&panel.previous, tx);
            }
        } else if self.screen == Screen::Soju && self.form.data["draft"]["source"] == "retry" {
            self.form.busy = None;
            self.soju_progress(tx);
        } else {
            self.show(Screen::Add, tx);
        }
    }

    pub(super) fn submit_direct(&mut self, tx: &mut Tx) {
        let draft = self.direct_draft();
        let Some(panel) = self.chat.direct_panel(&draft, self.form.busy.is_some()) else {
            return;
        };
        if panel.disabled {
            return;
        }
        if panel.next.is_empty() {
            self.fetch(Call::MoveSoju(draft), |s, mut result, tx| {
                if result["draft"].is_object() {
                    s.review_direct(result["draft"].take(), tx);
                } else {
                    s.finish(result, tx);
                }
            });
        } else {
            self.direct_step(&panel.next, tx);
        }
    }

    pub(super) fn direct_drawer(&self, drawer: El, small: bool) -> El {
        let busy = self.form.busy.is_some();
        let Some(panel) = self.chat.direct_panel(&self.direct_draft(), busy) else {
            return drawer;
        };
        let drawer = self.network_header(
            drawer.label(&panel.title),
            "soju-header",
            &panel.title,
            small,
            Some(&panel.back),
        );
        let rem = self.rem();
        let mut body = stack().key("drawer-top").padding(rem).gap(0.75 * rem);
        let mut choices = Vec::new();
        for field in panel.controls {
            let item = match field {
                DirectControl::Input(input) => self.setup_input(input, small, busy),
                DirectControl::Hint { key, text } if key == "certificate" => {
                    certificate_notice(&text, rem, 0.875 * rem, dim())
                }
                DirectControl::Hint { key, text } => body_text(&text, 0.875 * rem, 400., dim())
                    .key(format!("hint-{key}"))
                    .w_full()
                    .wrap(),
                DirectControl::Check {
                    key,
                    label,
                    checked,
                } => self
                    .form_check(&key, &label, checked)
                    .disabled(busy)
                    .on_press(move |s: &mut Window| {
                        s.form.error.clear();
                        s.form.set(&key, if checked { "" } else { "yes" });
                    }),
                DirectControl::Choice {
                    key,
                    label,
                    value,
                    checked,
                } => {
                    choices.push(
                        chrome::radio(&key, &label, checked)
                            .w_full()
                            .center_y()
                            .gap(0.6 * rem)
                            .cursor(Cursor::Pointer)
                            .child(self.check_mark(checked).radius(rem))
                            .child(
                                body_text(&label, 0.875 * rem, 500., foreground())
                                    .min_w(0.)
                                    .wrap(),
                            )
                            .disabled(busy)
                            .on_press(move |s: &mut Window| {
                                s.form.set("direct-target", value.clone())
                            }),
                    );
                    continue;
                }
            };
            body = body.child(item);
        }
        if !choices.is_empty() {
            body = body.child(
                chrome::radios("direct-target", &panel.title)
                    .w_full()
                    .focus_follows()
                    .child(stack().gap(0.75 * rem).children(choices)),
            );
        }
        if !panel.issue.is_empty() {
            body = body.child(
                body_text(&panel.issue, 0.875 * rem, 400., danger())
                    .key("direct-issue")
                    .w_full()
                    .wrap(),
            );
        }
        let save = settings_button("direct-next", &panel.action, true, rem)
            .disabled(panel.disabled)
            .on_press(Self::submit_direct);
        self.network_form(drawer, body, save, "direct", small)
    }
}
