use super::*;
use blabbrr_core::ModerationDraft;
use rune_kit_core::{Kit, Menu, MenuItem};

pub enum Overlay {
    Network {
        id: u64,
        point: Option<rune::PointerPress>,
    },
    Room {
        id: u64,
        point: rune::PointerPress,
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
    },
}

fn menu(key: String) -> Menu {
    Menu::new(key)
        .open(true)
        .min_width(160.)
        .surface_fill(panel())
        .border_color(edge())
        .on_close(|s: &mut Window| s.overlay = None)
}

pub fn commands<C: Copy + std::fmt::Debug + 'static>(
    mut menu: Menu,
    name: &str,
    groups: Vec<Vec<blabbrr_core::CommandItem<C>>>,
    icon: fn(C) -> &'static rune::Icon,
    run: impl Fn(&mut Window, C, &mut Tx) + Copy + 'static,
) -> Menu {
    for (index, group) in groups.into_iter().enumerate() {
        if index != 0 {
            menu = menu.separator();
        }
        for item in group {
            let command = item.command;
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
    pub fn overlay_layer(&self, root: El, width: f32, height: f32) -> El {
        let menu = match &self.overlay {
            None => return root,
            Some(Overlay::Confirm { room, nick, draft }) => {
                let prompt = self.chat.moderation_prompt(*room, nick, draft);
                return root.child(self.confirmation(width, height, prompt));
            }
            Some(Overlay::Member { room, nick, point }) => {
                self.member_menu(menu(format!("moderate-{nick}")), *room, nick, *point)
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
            Some(Overlay::Network { id, point }) => {
                self.network_menu(menu(format!("manage-{id}")), *id, *point)
            }
        };
        let mut kit = Kit::neutral(scheme(selected(&self.settings)) == "dark");
        kit.c.text_base = foreground();
        kit.c.icon_base = dim();
        kit.c.danger.fg = danger();
        kit.c.hover = hover();
        let mut layer = Vec::new();
        menu.build_overlay(&kit, &mut layer);
        root.children(layer)
    }
}
