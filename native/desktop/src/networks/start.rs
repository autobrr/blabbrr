use super::*;
use blabbrr_core::ConversationForm;
use settings::{feedback, settings_button};

impl Window {
    fn conversation_form(&self, network: u64, private_chat: bool) -> Option<ConversationForm> {
        self.chat.conversation(
            network,
            private_chat,
            self.form.get("conversation-name"),
            self.form.get("conversation-key"),
            self.form.busy.is_some(),
        )
    }

    pub(super) fn submit_conversation(&mut self) {
        if let Screen::Conversation {
            network,
            private_chat,
        } = self.screen
            && let Some(form) = self.conversation_form(network, private_chat)
            && let Some(command) = form.command
        {
            self.fetch(Call::OpenConversation(form.server, command), Self::finish);
        }
    }

    pub fn focus_operator(&self, tx: &mut Tx) {
        let field = if self.form.get("operator-name").trim().is_empty() {
            "operator-name"
        } else {
            "operator-password"
        };
        tx.focus(field, false);
    }

    fn operator_ready(&self) -> bool {
        self.chat.operator.as_ref().is_some_and(|form| !form.busy)
            && !self.form.get("operator-name").trim().is_empty()
            && !self.form.get("operator-password").is_empty()
    }

    fn submit_operator(&mut self, tx: &mut Tx) {
        if !self.operator_ready() {
            return;
        }
        let password = self
            .form
            .fields
            .remove("operator-password")
            .unwrap_or_default();
        self.chat
            .sign_in_operator(self.form.get("operator-name"), &password.text);
        if self.chat.operator.as_ref().is_some_and(|form| !form.busy) {
            self.focus_operator(tx);
        }
    }

    pub fn operator_drawer(&self, drawer: El, small: bool) -> El {
        let Some(form) = &self.chat.operator else {
            return drawer;
        };
        let rem = self.rem();
        let drawer = self.network_header(drawer, "operator-header", &form.title, small, None);
        let field = |key: &'static str, name: &str, secret: bool| {
            let input = self
                .form_input(key, name, small)
                .disabled(form.busy)
                .on_submit(Self::submit_operator);
            labeled_input(key, name, if secret { input.secure() } else { input }, rem)
        };
        let mut fields = stack()
            .key("drawer-top")
            .padding(rem)
            .gap(0.75 * rem)
            .child(field("operator-name", &form.name_label, false))
            .child(field("operator-password", &form.password_label, true));
        if let Some(error) = &form.error {
            fields = fields.child(feedback("operator-error", error, rem));
        }
        let actions = group()
            .gap(0.5 * rem)
            .justify_end()
            .child(
                settings_button("operator-cancel", &form.cancel, false, rem)
                    .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx)),
            )
            .child(
                settings_button("operator-submit", &form.action, true, rem)
                    .disabled(!self.operator_ready())
                    .on_press(Self::submit_operator),
            );
        self.network_form(drawer, fields, actions, "operator", small)
    }

    pub fn conversation_drawer(
        &self,
        drawer: El,
        network: u64,
        private_chat: bool,
        small: bool,
    ) -> El {
        let Some(form) = self.conversation_form(network, private_chat) else {
            return drawer
                .child(chrome::close())
                .child(hint("Network unavailable"));
        };
        let rem = self.rem();
        let drawer = self.network_header(drawer, "conversation-header", &form.title, small, None);
        let field = |key: &'static str, name: &str, placeholder: &str, secret: bool| {
            let input = self.network_input(
                key,
                name,
                placeholder,
                secret,
                self.form.busy.is_some(),
                small,
            );
            labeled_input(key, name, input, rem)
        };
        let mut fields = stack()
            .key("drawer-top")
            .padding(rem)
            .gap(0.75 * rem)
            .child(field(
                "conversation-name",
                &form.label,
                &form.placeholder,
                false,
            ));
        if let Some(key_label) = &form.key_label {
            fields = fields.child(field("conversation-key", key_label, "", true));
        }
        if let Some(error) = &form.error {
            fields = fields.child(feedback("conversation-invalid", error, rem));
        }
        let save = settings_button("open-conversation", &form.action, true, rem)
            .disabled(form.command.is_none())
            .on_press(Self::submit_conversation);
        self.network_form(drawer, fields, save, "conversation", small)
    }
}

fn labeled_input(key: &'static str, name: &str, input: El, rem: f32) -> El {
    stack()
        .gap(0.25 * rem)
        .child(
            label(name, 0.875 * rem, 500., foreground())
                .font(TextStyle::new(0.875 * rem, 500.).lh(0.875 * rem))
                .on_press(move |_: &mut Window, tx: &mut Tx| tx.focus(key, false))
                .tab_index(-1),
        )
        .child(input)
}
