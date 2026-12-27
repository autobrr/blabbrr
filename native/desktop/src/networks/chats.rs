use super::*;
use blabbrr_core::{ChatNetworks, ChatView, DirectChat, DirectChats};
use settings::{body_text, settings_button};

impl Window {
    fn drafted(&self) -> Vec<u64> {
        let unsent = |text: &TextEdit, reply: &Option<PendingReply>| {
            !text.text.is_empty() || reply.is_some()
        };
        self.drafts
            .iter()
            .filter(|(_, (text, reply, _))| unsent(text, reply))
            .map(|(&room, _)| room)
            .chain(
                self.chat
                    .active
                    .filter(|_| unsent(&self.draft, &self.reply)),
            )
            .collect()
    }

    pub(crate) fn direct_chats(&self) -> Option<DirectChats> {
        let view = ChatView {
            network: self.form.get("chats-network").parse().ok(),
            text: self.form.get("chats-filter").to_owned(),
            accepted: self.accepted_drafts().to_vec(),
        };
        self.chat.direct_chats(&self.drafted(), &view)
    }

    fn accepted_drafts(&self) -> &[u64] {
        match &self.overlay {
            Some(Overlay::CloseChats { accepted }) => accepted,
            _ => &[],
        }
    }

    fn ask_close_chats(&mut self, tx: &mut Tx) {
        if self
            .direct_chats()
            .is_some_and(|panel| panel.prompt.is_some() && !panel.disabled)
        {
            self.overlay = Some(Overlay::CloseChats { accepted: vec![] });
            tx.focus_when_shown("cancel-close-chats", false);
        }
    }

    fn cancel_close_chats(&mut self, tx: &mut Tx) {
        self.overlay = None;
        tx.focus("close-chats", false);
    }

    fn submit_close_chats(&mut self, tx: &mut Tx) {
        let prompt = self.direct_chats().and_then(|panel| panel.prompt);
        if prompt.is_none_or(|prompt| prompt.disabled) {
            return;
        }
        let accepted = self.accepted_drafts().to_vec();
        self.overlay = None;
        self.chat.close_chats(&self.drafted(), &accepted);
        tx.focus("close", false);
    }

    pub(crate) fn close_chats_dialog(&self, width: f32, height: f32) -> El {
        let Some(prompt) = self.direct_chats().and_then(|panel| panel.prompt) else {
            return el();
        };
        let rem = self.rem();
        let cancel = settings_button("cancel-close-chats", &prompt.cancel, false, rem)
            .on_press(Self::cancel_close_chats);
        let confirm = settings_button("confirm-close-chats", &prompt.confirm, true, rem)
            .disabled(prompt.disabled)
            .opacity(if prompt.disabled { 0.5 } else { 1. })
            .on_press(Self::submit_close_chats);
        let mut dialog = self
            .alert_dialog(
                "close-chats-prompt",
                [width, height],
                &prompt.title,
                &prompt.warning,
                Self::cancel_close_chats,
            )
            .field(
                body_text(&prompt.counts, 0.875 * rem, 400., foreground())
                    .key("close-chats-counts")
                    .w_full()
                    .wrap(),
            );
        if let Some(drafts) = prompt.drafts {
            let accepted = if drafts.checked { vec![] } else { drafts.rooms };
            dialog = dialog.field(
                self.form_check("close-drafts", &drafts.label, drafts.checked)
                    .on_press(move |s: &mut Window| {
                        s.overlay = Some(Overlay::CloseChats {
                            accepted: accepted.clone(),
                        });
                    }),
            );
        }
        dialog.finish(cancel, None, Some(confirm))
    }

    pub(crate) fn chats_drawer(&self, drawer: El, small: bool) -> El {
        let Some(panel) = self.direct_chats() else {
            return drawer.child(chrome::close());
        };
        let rem = self.rem();
        let drawer = self.network_header(drawer, "chats-header", &panel.title, small, None);
        let hint = if panel.empty.is_empty() {
            &panel.hint
        } else {
            &panel.empty
        };
        let mut body = stack()
            .key("drawer-top")
            .padding(rem)
            .gap(0.75 * rem)
            .child(
                body_text(hint, 0.875 * rem, 400., dim())
                    .w_full()
                    .wrap()
                    .key("chats-hint"),
            );
        if panel.empty.is_empty() {
            body = body.child(
                self.form_input("chats-filter", &panel.find, small)
                    .placeholder(panel.find, dim()),
            );
            if let Some(networks) = panel.networks {
                body = body.child(self.chat_networks(networks, rem));
            }
            let choose = |key, group: blabbrr_core::ChatSelection, chosen| {
                settings_button(key, &group.label, false, rem)
                    .h(2. * rem)
                    .px(0.75 * rem + 1.)
                    .disabled(group.disabled)
                    .opacity(if group.disabled { 0.5 } else { 1. })
                    .on_press(move |s: &mut Window| s.chat.choose_chats(&group.rooms, chosen))
            };
            body = body.child(
                row()
                    .w_full()
                    .flex_wrap()
                    .gap(0.5 * rem)
                    .child(choose("choose-read-chats", panel.all, true))
                    .child(choose("clear-chats", panel.clear, false)),
            );
            for (key, note) in [("chats-hidden", panel.hidden), ("chats-none", panel.none)] {
                if !note.is_empty() {
                    body = body.child(
                        body_text(&note, 0.875 * rem, 400., dim())
                            .w_full()
                            .wrap()
                            .key(key),
                    );
                }
            }
        }
        if !panel.rows.is_empty() {
            let mut list = col()
                .key("chats-list")
                .role("list")
                .label(&panel.list)
                .w_full()
                .padding(1.)
                .border(1., edge())
                .radius(0.375 * rem);
            for (index, chat) in panel.rows.into_iter().enumerate() {
                if index > 0 {
                    list = list.child(el().w_full().h(1.).fill(edge()));
                }
                list = list.child(self.chat_option(chat, rem));
            }
            body = body.child(list);
        }
        let submit = settings_button("close-chats", &panel.action, true, rem)
            .disabled(panel.disabled)
            .opacity(if panel.disabled { 0.5 } else { 1. })
            .on_press(Self::ask_close_chats);
        let mut footer = stack().gap(0.5 * rem);
        if !panel.result.is_empty() {
            footer = footer.child(
                body_text(&panel.result, 0.875 * rem, 400., dim())
                    .key("chats-result")
                    .role("status")
                    .w_full()
                    .wrap(),
            );
        }
        let footer = footer.child(if small {
            submit.w_full()
        } else {
            group().justify_end().child(submit)
        });
        self.network_form(drawer, body, footer, "chats", small)
    }

    fn chat_networks(&self, networks: ChatNetworks, rem: f32) -> El {
        let count = networks.choices.len();
        let mut options = chrome::radios("chats-networks", &networks.label)
            .w_full()
            .center_y()
            .gap(0.375 * rem)
            .flex_wrap();
        for (index, choice) in networks.choices.into_iter().enumerate() {
            let value = choice.id.map(|id| id.to_string()).unwrap_or_default();
            let key = format!("chats-network-{value}");
            options = options.child(
                chrome::Segment::Moderation
                    .render(&key, &choice.label, choice.checked, rem, index, count)
                    .on_press(move |s: &mut Window| s.form.set("chats-network", &value)),
            );
        }
        options
    }

    fn chat_option(&self, chat: DirectChat, rem: f32) -> El {
        let DirectChat {
            id,
            name,
            network,
            activity,
            detail,
            checked,
            disabled,
        } = chat;
        let origin = [network, activity]
            .into_iter()
            .filter(|part| !part.is_empty())
            .collect::<Vec<_>>()
            .join(" · ");
        let label = [name.as_str(), &origin, &detail]
            .into_iter()
            .filter(|part| !part.is_empty())
            .collect::<Vec<_>>()
            .join(" ");
        let mut info = col()
            .grow(1.)
            .min_w(0.)
            .gap(0.1 * rem)
            .child(body_text(&name, 0.9375 * rem, 650., foreground()).wrap());
        for (key, value) in [("network", &origin), ("detail", &detail)] {
            if !value.is_empty() {
                info = info.child(
                    body_text(value, 0.8125 * rem, 400., dim())
                        .key(format!("chat-{key}-{id}"))
                        .wrap(),
                );
            }
        }
        row()
            .key(format!("chat-choice-{id}"))
            .role("checkbox")
            .label(label)
            .checked(checked)
            .disabled(disabled)
            .focusable(!disabled)
            .cursor(if disabled {
                Cursor::Default
            } else {
                Cursor::Pointer
            })
            .w_full()
            .px(0.8 * rem)
            .py(0.7 * rem)
            .gap(0.75 * rem)
            .child(
                col()
                    .pt((0.9375 * layout::LINEHEIGHT - 1.) * rem / 2.)
                    .child(
                        self.check_mark(checked)
                            .key(format!("chat-check-{id}"))
                            .opacity(if disabled { 0.5 } else { 1. }),
                    ),
            )
            .child(info)
            .on_press(move |s: &mut Window| s.chat.choose_chats(&[id], !checked))
    }
}
