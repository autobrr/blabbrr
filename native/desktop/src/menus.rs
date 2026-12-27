use super::*;
use blabbrr_core::ModerationDraft;
use rune_kit_core::{Kit, Menu, MenuItem, PopupRowMetrics};

pub struct NetworkContext {
    pub point: rune::PointerPress,
    pub trigger: String,
}

#[derive(Clone, PartialEq)]
pub struct Author {
    room: u64,
    nick: Option<String>,
    relay: Option<blabbrr_core::RelayAction>,
}

pub enum Overlay {
    Author {
        id: u64,
        author: Author,
        point: rune::PointerPress,
    },
    Network {
        id: u64,
        context: Option<NetworkContext>,
    },
    Direct(Option<NetworkContext>),
    Reset {
        channels_of: Option<u64>,
        trigger: String,
    },
    CloseChats {
        accepted: Vec<u64>,
    },
    Room {
        id: u64,
        point: rune::PointerPress,
    },
    Preview {
        room: u64,
        id: media::CardId,
        site: String,
        point: Option<rune::PointerPress>,
    },
    Member {
        room: u64,
        nick: String,
        point: Option<rune::PointerPress>,
    },
    Confirm {
        room: u64,
        nick: String,
        draft: ModerationDraft,
        restore_header: bool,
    },
    Viewer {
        details: bool,
    },
    Delete {
        room: u64,
        messages: Option<u64>,
        count: u64,
        restore: Option<String>,
        /// The prompt as it read when Delete was pressed, kept while the request runs.
        pressed: Option<blabbrr_core::DeletionPrompt>,
    },
}

fn menu(key: String) -> Menu {
    Menu::new(key)
        .open(true)
        .surface_fill(popover())
        .inner_border(1.)
        .border_color(edge())
        .on_close(|s: &mut Window| s.overlay = None)
}

pub fn commands<C: Copy + std::fmt::Debug + 'static>(
    mut menu: Menu,
    name: &str,
    groups: Vec<Vec<blabbrr_core::CommandItem<C>>>,
    icon: fn(C) -> &'static rune::Icon,
    run: impl Fn(&mut Window, C, &mut Tx) + Clone + 'static,
) -> Menu {
    for (index, group) in groups.into_iter().enumerate() {
        if index != 0 {
            menu = menu.separator();
        }
        for item in group {
            let command = item.command;
            let run = run.clone();
            let mut entry = MenuItem::new(item.label)
                .key(format!("{name}-action-{command:?}"))
                .icon(icon(command))
                .danger(item.destructive)
                .on_select_tx(move |s: &mut Window, tx| run(s, command, tx));
            if let Some(checked) = item.checked {
                entry = entry.checked(checked);
            }
            menu = menu.item(entry);
        }
    }
    menu
}

impl Window {
    pub(super) fn reconcile_menu(&mut self) {
        let stale = match &self.overlay {
            Some(Overlay::Member { room, nick, point }) => {
                self.chat.active != Some(*room)
                    || !self
                        .chat
                        .roster
                        .members()
                        .iter()
                        .any(|person| person.nick == *nick)
                    || (point.is_none() && self.chat.member_moves(*room, nick).is_empty())
            }
            Some(Overlay::Network { id, .. }) => self.chat.sidebar.section(*id).is_none(),
            Some(Overlay::Direct(_)) => self.chat.sidebar.direct_menu.is_empty(),
            Some(Overlay::Reset { channels_of, .. }) => {
                self.chat.order_reset(*channels_of).is_none()
            }
            Some(Overlay::CloseChats { .. }) => self
                .direct_chats()
                .is_none_or(|panel| panel.prompt.is_none()),
            Some(Overlay::Room { id, .. }) => {
                !self.chat.channels.iter().any(|c| c.id == *id && !c.closed)
            }
            Some(Overlay::Author { id, author, .. }) => {
                self.author_target(*id).as_ref() != Some(author)
            }
            Some(Overlay::Delete { room, .. }) => {
                self.form.busy.is_none() && self.chat.deletion(*room, None).is_none()
            }
            _ => false,
        };
        if stale {
            if matches!(
                self.overlay,
                Some(Overlay::Delete { .. } | Overlay::Reset { .. })
            ) {
                self.form.error.clear();
            }
            self.overlay = None;
        }
    }

    pub(super) fn author_target(&self, id: u64) -> Option<Author> {
        let row = self
            .chat
            .rows
            .iter()
            .find(|row| row.lead && self.chat.lines[row.first].id == id)?;
        let line = &self.chat.lines[row.first];
        Some(Author {
            room: line.buffer,
            nick: (!line.mine && line.via.is_none()).then(|| line.nick.clone()),
            relay: row.relay.clone(),
        })
    }

    /// A confirmation covers the client area in `root`. A menu opens at a point in the window,
    /// so it goes over `frame`, which adds the title bar blabbrr draws above `root`.
    pub fn overlay_layer(
        &self,
        root: El,
        frame: impl FnOnce(El) -> El,
        width: f32,
        height: f32,
    ) -> El {
        if let Some(prompt) = &self.chat.autobrr {
            return frame(root.child(self.autobrr_dialog(prompt, [width, height])));
        }
        let menu = match &self.overlay {
            None => return frame(root),
            Some(Overlay::Confirm {
                room, nick, draft, ..
            }) => {
                let prompt = self.chat.moderation_prompt(*room, nick, draft);
                return frame(root.child(self.confirmation(width, height, prompt)));
            }
            Some(Overlay::Delete {
                room,
                messages,
                pressed,
                ..
            }) => {
                let dialog =
                    self.deletion_dialog(*room, *messages, pressed.as_ref(), width, height);
                return frame(root.child(dialog));
            }
            Some(Overlay::Reset { channels_of, .. }) => {
                return frame(root.child(self.reset_dialog(*channels_of, width, height)));
            }
            Some(Overlay::CloseChats { .. }) => {
                return frame(root.child(self.close_chats_dialog(width, height)));
            }
            Some(Overlay::Direct(context)) => {
                self.direct_menu(menu("manage-direct".to_owned()), context.as_ref())
            }
            Some(Overlay::Member { room, nick, point }) => {
                self.member_menu(menu(format!("moderate-{nick}")), *room, nick, *point)
            }
            Some(Overlay::Preview {
                room,
                id,
                site,
                point,
            }) => {
                let room = *room;
                let Some(options) = self.chat.preview_options(room, site) else {
                    return frame(root);
                };
                let menu = menu(format!("preview-{id}")).on_close(|s: &mut Window| {
                    s.overlay = None;
                    s.version += 1;
                });
                let menu = if let Some(point) = point {
                    menu.at(point.x, point.y).focus_return(format!("card-{id}"))
                } else {
                    menu.placement(rune_kit_core::Placement::BottomEnd)
                        .gutter(4.)
                };
                let site = site.clone();
                commands(
                    menu,
                    "preview",
                    options.groups,
                    chrome::preview_icon,
                    move |s, command, tx| s.preview_command(room, &site, command, tx),
                )
            }
            Some(Overlay::Author { id, author, point }) => {
                let (id, author) = (*id, author.clone());
                let mut menu = menu(format!("author-menu-{id}"))
                    .at(point.x, point.y)
                    .focus_return(format!("author-{id}"));
                if let Some(nick) = &author.nick {
                    menu = self.nickname_menu(menu, author.room, nick);
                    if author.relay.is_some() {
                        menu = menu.separator();
                    }
                }
                if let Some(action) = author.relay.clone() {
                    menu = menu.item(
                        MenuItem::new(action.label.clone())
                            .key("relay-action")
                            .icon(if action.enable {
                                &chrome::RELAY_ON
                            } else {
                                &chrome::RELAY_OFF
                            })
                            .on_select_tx(move |s: &mut Window, _| {
                                s.overlay = None;
                                if s.author_target(id) == Some(author.clone()) {
                                    s.fetch(
                                        Call::Relay(
                                            author.room,
                                            action.nick.clone(),
                                            action.enable,
                                        ),
                                        Self::finish,
                                    );
                                }
                            }),
                    );
                }
                menu
            }
            Some(Overlay::Room { id, point }) => {
                let id = *id;
                let Some(actions) = self.chat.room_menu(id, &self.collapsed()) else {
                    return frame(root);
                };
                commands(
                    menu(format!("conversation-{id}"))
                        .at(point.x, point.y)
                        .focus_return(format!("room-{id}")),
                    "room",
                    actions.groups,
                    chrome::room_icon,
                    move |s, command, tx| s.room_command(id, command, tx),
                )
            }
            Some(Overlay::Network { id, context }) => {
                self.network_menu(menu(format!("manage-{id}")), *id, context.as_ref())
            }
            Some(Overlay::Viewer { details }) => {
                let menu = menu(viewer::MENU.to_owned()).on_close(|s: &mut Window| {
                    s.overlay = None;
                    s.version += 1;
                });
                self.viewer_menu(menu, *details)
            }
        };
        let rem = self.rem();
        let mut kit =
            Kit::neutral(scheme(selected(&self.look)) == "dark").with_text_scale(rem / 14.);
        kit.ty.ui_compact = TextStyle::new(0.875 * rem, 400.).lh(1.25 * rem);
        kit.radius.md = radius_md(rem);
        kit.radius.sm = radius_sm(rem);
        kit.metrics.popup_row = Some(PopupRowMetrics {
            height: 2.25 * rem,
            ..PopupRowMetrics::kit(&kit)
        });
        kit.c.text_base = popover_ink();
        kit.c.icon_base = popover_ink();
        kit.c.border_muted = edge();
        kit.c.danger.fg = danger();
        kit.c.hover = selection();
        let mut layer = Vec::new();
        let inset = 0.25 * rem;
        menu.min_width(10. * rem)
            .padding(inset + 1.)
            .separator_spacing(inset, inset)
            .build_overlay(&kit, &mut layer);
        frame(root).children(layer)
    }
}
