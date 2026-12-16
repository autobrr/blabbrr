use super::*;
use blabbrr_core::BlowfishForm;
use settings::{body_text, feedback, settings_button};

impl Window {
    fn blowfish_form(&self, room: u64) -> Option<BlowfishForm> {
        let step = if self.form.busy.is_some() {
            self.form.get("blowfish-step")
        } else {
            ""
        };
        self.chat.blowfish(
            room,
            self.form.get("blowfish-key"),
            self.form.get("blowfish-mode"),
            step,
        )
    }

    pub fn blowfish_title(&self) -> Option<String> {
        let Screen::Blowfish(room) = self.screen else {
            return None;
        };
        self.blowfish_form(room).map(|form| form.title)
    }

    fn run_blowfish(&mut self, room: u64, step: &str, command: Option<String>) {
        if let Some(command) = command {
            self.form.set("blowfish-step", step);
            self.fetch(Call::RunCommand(room, command), Self::finish);
        }
    }

    fn choose_blowfish(&mut self, mode: &str, typed: &str) {
        self.form.error.clear();
        self.form.set("blowfish-mode", mode);
        if self.form.get("blowfish-key") != typed
            && let Some(field) = self.form.fields.get_mut("blowfish-key")
        {
            field.replace_text(typed);
        }
    }

    pub(super) fn submit_blowfish(&mut self) {
        if let Screen::Blowfish(room) = self.screen
            && let Some(form) = self.blowfish_form(room)
        {
            self.run_blowfish(room, "save", form.save.command);
        }
    }

    pub fn blowfish_drawer(&self, drawer: El, room: u64, small: bool) -> El {
        let Some(form) = self.blowfish_form(room) else {
            return drawer
                .child(chrome::close())
                .child(hint("Conversation unavailable"));
        };
        let rem = self.rem();
        let busy = form.busy;
        let drawer = self.network_header(drawer, "blowfish-header", &form.title, small, None);
        let note = |key: &'static str, value: &str, size: f32| {
            body_text(value, size * rem, 400., dim())
                .key(key)
                .w_full()
                .wrap()
        };
        let name = |key: &'static str, value: &str| {
            label(value, 0.875 * rem, 500., foreground())
                .font(TextStyle::new(0.875 * rem, 500.).lh(0.875 * rem))
                .key(key)
        };
        let mut modes = chrome::radios("blowfish-modes", &form.mode_label)
            .w_full()
            .h(9. * layout::SPACING * rem);
        let count = form.modes.len();
        for (i, mode) in form.modes.into_iter().enumerate() {
            let (value, typed) = (mode.value, mode.typed);
            let active = value == form.mode;
            let mut choice = chrome::Segment::Preference
                .render(
                    &format!("blowfish-mode-{value}"),
                    &mode.label,
                    active,
                    rem,
                    i,
                    count,
                )
                .disabled(busy);
            if !busy {
                choice = choice.on_press(move |s: &mut Window| {
                    if !active {
                        s.choose_blowfish(&value, &typed);
                    }
                });
            }
            modes = modes.child(choice);
        }
        let mut fields = stack()
            .key("drawer-top")
            .padding(rem)
            .gap(0.75 * rem)
            .child(note("blowfish-status", &form.status, 0.875))
            .child(
                stack()
                    .gap(0.25 * rem)
                    .child(
                        name("blowfish-key-label", &form.label)
                            .on_press(|_: &mut Window, tx: &mut Tx| tx.focus("blowfish-key", false))
                            .tab_index(-1),
                    )
                    .child(self.network_input(
                        "blowfish-key",
                        &form.label,
                        &form.placeholder,
                        true,
                        busy,
                        small,
                    )),
            )
            .child(
                stack()
                    .gap(0.25 * rem)
                    .child(name("blowfish-mode-label", &form.mode_label))
                    .child(modes)
                    .child(note("blowfish-mode-hint", &form.mode_hint, 0.7)),
            );
        if form.exchange.is_some() || form.remove.is_some() {
            let mut more = row().w_full().wrap().center_y().gap(0.5 * rem);
            let mut explain = None;
            for (key, step, action) in [
                ("blowfish-exchange", "exchange", form.exchange),
                ("blowfish-remove", "remove", form.remove),
            ] {
                let Some(action) = action else {
                    continue;
                };
                let command = action.command;
                more = more.child(
                    settings_button(key, &action.label, false, rem)
                        .h(2. * rem)
                        .disabled(command.is_none())
                        .on_press(move |s: &mut Window| {
                            s.run_blowfish(room, step, command.clone())
                        }),
                );
                if !action.hint.is_empty() {
                    explain = Some(action.hint);
                }
            }
            let mut block = stack().gap(0.5 * rem).child(more);
            if let Some(hint) = explain {
                block = block.child(note("blowfish-exchange-hint", &hint, 0.7));
            }
            fields = fields.child(block);
        }
        fields = fields.child(note("blowfish-limits", &form.limits, 0.875));
        if let Some(error) = &form.error {
            fields = fields.child(feedback("blowfish-invalid", error, rem));
        }
        let save = settings_button("save-blowfish", &form.save.label, true, rem)
            .disabled(form.save.command.is_none())
            .on_press(Self::submit_blowfish);
        self.network_form(drawer, fields, save, "blowfish", small)
    }
}
