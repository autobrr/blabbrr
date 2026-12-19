use super::*;
use blabbrr_core::DeletionPrompt;
use menus::Overlay;

impl Window {
    /// Opens the confirmation and counts the messages it deletes. Focus returns to `restore`
    /// when the person cancels.
    pub(super) fn ask_deletion(&mut self, room: u64, restore: Option<String>, tx: &mut Tx) {
        if self.chat.deletion(room, None).is_none() {
            return;
        }
        self.ticket += 1;
        self.form.error.clear();
        self.chat.request(self.ticket, Call::DeletionSize(room));
        self.overlay = Some(Overlay::Delete {
            room,
            messages: None,
            count: self.ticket,
            restore,
            pressed: None,
        });
        tx.focus_when_shown("cancel-delete", false);
    }

    /// Takes the answer to the count that `ask_deletion` sent. Returns false for other requests.
    pub(super) fn counted(&mut self, id: u64, result: &Result<Value, String>) -> bool {
        let Some(Overlay::Delete {
            messages, count, ..
        }) = &mut self.overlay
        else {
            return false;
        };
        if *count != id {
            return false;
        }
        match result {
            Ok(data) => *messages = data["messages"].as_u64(),
            Err(reason) => self.form.error = reason.clone(),
        }
        true
    }

    fn cancel_deletion(&mut self, tx: &mut Tx) {
        if self.form.busy.is_some() {
            return;
        }
        if let Some(Overlay::Delete {
            restore: Some(key), ..
        }) = self.overlay.take()
        {
            tx.focus(key, false);
        }
        self.form.error.clear();
    }

    fn submit_deletion(&mut self, _: &mut Tx) {
        let Some(Overlay::Delete {
            room,
            messages: Some(messages),
            ref mut pressed,
            ..
        }) = self.overlay
        else {
            return;
        };
        *pressed = self.chat.deletion(room, Some(messages));
        self.fetch(Call::DeleteConversation(room), Self::deleted);
    }

    fn deleted(&mut self, _: Value, _: &mut Tx) {
        if matches!(self.overlay, Some(Overlay::Delete { .. })) {
            self.overlay = None;
        }
        if self.form.section() == Some(layout::Section::Storage)
            && matches!(self.screen, Screen::Settings)
        {
            self.chat
                .storage(blabbrr_core::storage::StorageAction::Deleted);
        }
    }

    pub(super) fn deletion_dialog(
        &self,
        room: u64,
        messages: Option<u64>,
        pressed: Option<&DeletionPrompt>,
        width: f32,
        height: f32,
    ) -> El {
        let current;
        let prompt = match pressed {
            Some(prompt) => prompt,
            None => match self.chat.deletion(room, messages) {
                Some(prompt) => {
                    current = prompt;
                    &current
                }
                None => return el(),
            },
        };
        let rem = self.rem();
        let cancel = settings::settings_button("cancel-delete", &prompt.cancel, false, rem)
            .on_press(Self::cancel_deletion);
        let label = if self.form.busy.is_some() {
            &prompt.confirm.pending
        } else {
            &prompt.confirm.label
        };
        let dark = scheme(selected(&self.settings)) == "dark";
        let mut confirm = settings::destructive_button("confirm-delete", label, rem, dark)
            .on_press(Self::submit_deletion);
        if !prompt.ready {
            confirm = confirm.disabled(true).opacity(0.5);
        }
        self.alert_dialog(
            "delete-conversation",
            [width, height],
            &prompt.title,
            &prompt.warning,
            Self::cancel_deletion,
        )
        .finish(cancel, None, Some(confirm))
    }
}
