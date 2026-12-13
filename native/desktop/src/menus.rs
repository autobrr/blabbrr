use super::*;
use blabbrr_core::ModerationDraft;
use rune_kit_core::{Kit, Menu, MenuItem, PopupRowMetrics};

pub struct NetworkContext {
    pub point: rune::PointerPress,
    pub trigger: String,
}

pub enum Overlay {
    Relay {
        id: u64,
        room: u64,
        action: blabbrr_core::RelayAction,
        point: rune::PointerPress,
    },
    Network {
        id: u64,
        context: Option<NetworkContext>,
    },
    Room {
        id: u64,
        point: rune::PointerPress,
    },
    Preview {
        room: u64,
        id: u64,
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
            menu = menu.item(
                MenuItem::new(item.label)
                    .key(format!("{name}-action-{command:?}"))
                    .icon(icon(command))
                    .danger(item.destructive)
                    .on_select_tx(move |s: &mut Window, tx| run(s, command, tx)),
            );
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
            Some(Overlay::Room { id, .. }) => {
                !self.chat.channels.iter().any(|c| c.id == *id && !c.closed)
            }
            Some(Overlay::Relay {
                id, room, action, ..
            }) => self.relay_target(*id) != Some((*room, action)),
            _ => false,
        };
        if stale {
            self.overlay = None;
        }
    }

    pub(super) fn relay_target(&self, id: u64) -> Option<(u64, &blabbrr_core::RelayAction)> {
        let row = self
            .chat
            .rows
            .iter()
            .find(|row| row.lead && self.chat.lines[row.first].id == id)?;
        let room = self.chat.lines[row.first].buffer;
        Some((room, row.relay.as_ref()?))
    }

    pub fn overlay_layer(&self, root: El, width: f32, height: f32) -> El {
        let menu = match &self.overlay {
            None => return root,
            Some(Overlay::Confirm {
                room, nick, draft, ..
            }) => {
                let prompt = self.chat.moderation_prompt(*room, nick, draft);
                return root.child(self.confirmation(width, height, prompt));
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
                    return root;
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
            Some(Overlay::Relay {
                id,
                room,
                action,
                point,
            }) => {
                let (id, room, action) = (*id, *room, action.clone());
                menu(format!("relay-{id}"))
                    .at(point.x, point.y)
                    .focus_return(format!("author-{id}"))
                    .item(
                        MenuItem::new(action.label.clone())
                            .key("relay-action")
                            .icon(if action.enable {
                                &chrome::RELAY_ON
                            } else {
                                &chrome::RELAY_OFF
                            })
                            .on_select_tx(move |s: &mut Window, _| {
                                s.overlay = None;
                                if s.relay_target(id) == Some((room, &action)) {
                                    s.fetch(
                                        Call::Relay(room, action.nick.clone(), action.enable),
                                        Self::finish,
                                    );
                                }
                            }),
                    )
            }
            Some(Overlay::Room { id, point }) => {
                let id = *id;
                let Some(actions) = self.chat.room_menu(id) else {
                    return root;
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
        };
        let rem = self.rem();
        let mut kit =
            Kit::neutral(scheme(selected(&self.settings)) == "dark").with_text_scale(rem / 14.);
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
        root.children(layer)
    }
}
