use super::*;

#[derive(Clone, Copy, PartialEq)]
pub(crate) enum Removal {
    Disconnect,
    Remove,
}

impl Window {
    fn submit_removal(&mut self, action: Removal) {
        let Screen::Remove(id) = self.screen else {
            return;
        };
        let call = match action {
            Removal::Disconnect => Call::Connect(id, false),
            Removal::Remove => Call::Remove(id),
        };
        self.start_request(call, Completion::Removal(action));
    }

    pub(crate) fn removal_dialog(&self, id: u64, width: f32, height: f32) -> El {
        let Some(network) = self.chat.networks.iter().find(|n| n.id == id) else {
            return el();
        };
        let prompt = &network.controls.removal;
        let pending = match self.form.busy {
            Some((_, Completion::Removal(action))) => Some(action),
            _ => None,
        };
        let rem = self.rem();
        let dismiss = |s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx);
        let cancel =
            settings::settings_button("cancel", &prompt.cancel, false, rem).on_press(dismiss);
        let disconnect = prompt.disconnect.as_ref().map(|button| {
            let label = if pending == Some(Removal::Disconnect) {
                &button.pending
            } else {
                &button.label
            };
            settings::settings_button("disconnect-instead", label, false, rem)
                .on_press(|s: &mut Window| s.submit_removal(Removal::Disconnect))
        });
        let label = if pending == Some(Removal::Remove) {
            &prompt.remove.pending
        } else {
            &prompt.remove.label
        };
        let dark = scheme(selected(&self.settings)) == "dark";
        let remove = settings::destructive_button("confirm", label, rem, dark)
            .on_press(|s: &mut Window| s.submit_removal(Removal::Remove));
        self.alert_dialog(
            "remove-network",
            [width, height],
            &prompt.title,
            &prompt.warning,
            dismiss,
        )
        .finish(cancel, disconnect, Some(remove))
    }
}
