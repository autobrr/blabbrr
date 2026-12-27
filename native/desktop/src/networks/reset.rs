use super::*;

const TRIGGER: &str = "manage-direct-trigger";

impl Window {
    pub(super) fn direct_head(&self, title: El) -> El {
        let rem = self.rem();
        let open = matches!(self.overlay, Some(Overlay::Direct(_)));
        let options = options_button(TRIGGER, layout::GROUP_DIRECT, open, rem, || {
            Overlay::Direct(None)
        });
        row()
            .key("direct-row")
            .w_full()
            .center_y()
            .on_secondary_press(|s: &mut Window, point, tx| {
                let trigger = tx
                    .focused()
                    .filter(|_| tx.focus_within("direct-row"))
                    .unwrap_or(if s.chat.sidebar.direct.is_empty() {
                        TRIGGER
                    } else {
                        DIRECT
                    })
                    .to_owned();
                s.overlay = Some(Overlay::Direct(Some(NetworkContext { point, trigger })));
            })
            .child(title.grow(1.).min_w(0.))
            .child(if self.chat.sidebar.direct.is_empty() {
                options
            } else {
                options.pin(None, Some(0.), Some(rem + 14.), None)
            })
    }

    pub(crate) fn direct_menu(&self, menu: Menu, context: Option<&NetworkContext>) -> Menu {
        let trigger = context
            .map_or(TRIGGER, |context| &context.trigger)
            .to_owned();
        menus::commands(
            placed(menu, context, Placement::BottomEnd),
            "direct",
            self.chat.sidebar.direct_menu.clone(),
            chrome::network_icon,
            move |s, command, tx| {
                s.overlay = None;
                match command {
                    NetworkCommand::Manage => s.show(Screen::Chats, tx),
                    NetworkCommand::Reset => s.ask_reset(None, trigger.clone(), tx),
                    _ => {}
                }
            },
        )
    }

    pub(super) fn ask_reset(&mut self, channels_of: Option<u64>, trigger: String, tx: &mut Tx) {
        if self.chat.order_reset(channels_of).is_none() {
            return;
        }
        self.form.error.clear();
        self.overlay = Some(Overlay::Reset {
            channels_of,
            trigger,
        });
        tx.focus_when_shown("cancel-reset", false);
    }

    fn close_reset(&mut self, tx: &mut Tx) {
        if let Some(Overlay::Reset { trigger, .. }) = &self.overlay {
            tx.focus(trigger.clone(), false);
            self.overlay = None;
            self.form.error.clear();
        }
    }

    fn cancel_reset(&mut self, tx: &mut Tx) {
        if self.form.busy.is_none() {
            self.close_reset(tx);
        }
    }

    fn submit_reset(&mut self, _: &mut Tx) {
        if let Some(Overlay::Reset { channels_of, .. }) = self.overlay {
            self.fetch(Call::ResetConversations(channels_of), |s, _, tx| {
                s.close_reset(tx)
            });
        }
    }

    pub(crate) fn reset_dialog(&self, channels_of: Option<u64>, width: f32, height: f32) -> El {
        let Some(prompt) = self.chat.order_reset(channels_of) else {
            return el();
        };
        let rem = self.rem();
        let label = if self.form.busy.is_some() {
            &prompt.confirm.pending
        } else {
            &prompt.confirm.label
        };
        let cancel = settings::settings_button("cancel-reset", &prompt.cancel, false, rem)
            .on_press(Self::cancel_reset);
        let confirm = settings::settings_button("confirm-reset", label, true, rem)
            .on_press(Self::submit_reset);
        self.alert_dialog(
            "reset-order",
            [width, height],
            &prompt.title,
            &prompt.warning,
            Self::cancel_reset,
        )
        .finish(cancel, None, Some(confirm))
    }
}
