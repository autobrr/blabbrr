use super::*;
use blabbrr_core::ModerationDraft;
use rune_kit_core::{Kit, Menu};

pub enum Overlay {
    Network {
        id: u64,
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
