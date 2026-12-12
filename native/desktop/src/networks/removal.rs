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
        let busy = pending.is_some();
        let rem = self.rem();
        let small = width < layout::SPLIT * 16.;
        let available = width - 2. * rem;
        let dismiss = |s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx);
        let spacing = if cfg!(target_os = "macos") {
            -0.006 * rem
        } else {
            -0.035 * rem
        };
        let cancel = settings::action_button("cancel", &prompt.cancel, false, rem, spacing)
            .on_press(dismiss);
        let disconnect = prompt.disconnect.as_ref().map(|button| {
            let label = if pending == Some(Removal::Disconnect) {
                &button.pending
            } else {
                &button.label
            };
            settings::action_button("disconnect-instead", label, false, rem, spacing)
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
        let buttons = [Some(cancel), disconnect, Some(remove)];
        let count = buttons.iter().flatten().count();
        let mut footer = if small {
            col().h((count as f32 * 2.75 - 0.5) * rem)
        } else {
            row().justify_end().gap(0.5 * rem)
        }
        .w_full();
        for (i, mut button) in buttons.into_iter().flatten().enumerate() {
            if small {
                // The web footer stacks from the bottom while Tab still starts at Cancel.
                button = button.pin(Some(0.), None, Some(0.), Some(i as f32 * 2.75 * rem));
            }
            footer = footer.child(button.disabled(busy).opacity(if busy { 0.5 } else { 1. }));
        }
        let paragraph = |key: &str, value: &str, ink| {
            text(value.to_owned())
                .key(key.to_owned())
                .w_full()
                .wrap()
                .color(ink)
                .font(TextStyle::new(0.875 * rem, 400.).lh(1.25 * rem))
        };
        let mut body = col()
            .w_full()
            .gap(rem)
            .padding(1.5 * rem + 1.)
            .scroll(ScrollSpec::default())
            .child(
                text(prompt.title.clone())
                    .key("remove-title")
                    .w_full()
                    .wrap()
                    .color(foreground())
                    .font(TextStyle::new(1.125 * rem, 600.).lh(1.75 * rem)),
            )
            .child(paragraph("remove-warning", &prompt.warning, dim()));
        if !self.form.error.is_empty() {
            body = body.child(paragraph("remove-error", &self.form.error, danger()).role("alert"));
        }
        let dialog = col()
            .key("remove-network")
            .role("alertdialog")
            .label(prompt.title.clone())
            .description(prompt.warning.clone())
            .w(if small {
                available
            } else {
                available.min(28. * rem)
            })
            .max_h(height - 2. * rem)
            .radius(0.5 * rem)
            .fill(bg())
            .border(1., edge())
            .modal_tx(false, dismiss)
            .on_escape(dismiss)
            .child(body.child(footer));
        col()
            .key("backdrop")
            .pin(Some(0.), Some(0.), Some(0.), Some(0.))
            .center()
            .fill(Color::srgb(0).alpha(0.5))
            .child(dialog)
    }
}
