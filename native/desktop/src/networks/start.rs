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
            stack()
                .gap(0.25 * rem)
                .child(
                    label(name, 0.875 * rem, 500., foreground())
                        .font(TextStyle::new(0.875 * rem, 500.).lh(0.875 * rem))
                        .on_press(move |_: &mut Window, tx: &mut Tx| tx.focus(key, false))
                        .tab_index(-1),
                )
                .child(self.network_input(
                    key,
                    name,
                    placeholder,
                    secret,
                    self.form.busy.is_some(),
                    small,
                ))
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
