use super::*;
use blabbrr_core::{Choice, Destination};

impl Window {
    fn choices(&self, width: f32) -> Vec<Choice> {
        let channels = self.settings["hideChannels"] != true;
        let people = (can_dock(width / 16., channels)
            && self.chat.channel().is_some_and(|c| c.kind == "channel"))
        .then_some(self.settings["hidePeople"] != true);
        self.chat.choices(
            self.form.get("filter"),
            (width >= layout::WIDE * 16.).then_some((channels, people)),
        )
    }
    fn pick(&mut self, choice: &Choice, tx: &mut Tx) {
        use Destination::*;
        match choice.target {
            Room => {
                if let Some(room) = choice.room {
                    self.open(room, tx)
                }
            }
            SearchFor | Search => {
                let query = self.form.get("filter").trim().to_owned();
                self.show(Screen::Search, tx);
                if choice.target == SearchFor {
                    self.form.set("place", "everywhere");
                    self.form.set("filter", query);
                    self.search(false);
                }
            }
            Mentions => self.mentions(tx),
            Modes => {
                if let Some(id) = self.chat.active {
                    self.show(Screen::Modes(id), tx)
                }
            }
            Themes => self.show(Screen::Themes, tx),
            Add => self.show(Screen::Add, tx),
            Settings | Chat | Interface | Notifications => {
                self.show(Screen::Settings, tx);
                self.form.set(
                    "section",
                    match choice.target {
                        Interface => "Interface",
                        Notifications => "Notifications",
                        _ => "Chat",
                    },
                );
            }
            Channels | People => {
                let key = if choice.target == Channels {
                    "hideChannels"
                } else {
                    "hidePeople"
                };
                self.settings[key] = json!(self.settings[key] != true);
                self.persist();
                self.show(Screen::None, tx)
            }
        }
    }
    pub fn palette_key(&mut self, ev: &KeyEvent, tx: &mut Tx, width: f32) -> bool {
        if !matches!(ev.key, Key::Enter | Key::Down | Key::Up) {
            return false;
        }
        let choices = self.choices(width);
        let n = choices.len();
        if n == 0 {
            return false;
        }
        if ev.key == Key::Enter {
            if let Some(choice) = choices.get(self.form.selected) {
                self.pick(choice, tx)
            }
        } else {
            self.form.selected =
                (self.form.selected + if ev.key == Key::Up { n - 1 } else { 1 }) % n;
            tx.scroll_into_view(choices[self.form.selected].key.clone());
        }
        true
    }
    pub fn palette(&self, width: f32) -> El {
        use Destination::*;
        let mut list = col().w_full().gap(2.);
        let mut actions = false;
        for (i, c) in self.choices(width).into_iter().enumerate() {
            if c.target != Room && !actions {
                actions = true;
                list = list.child(heading("Do").px(8.))
            } else if i == 0 {
                list = list.child(heading("Go to").px(8.))
            }
            let glyph = match c.target {
                Room => &chrome::ARROW,
                SearchFor | Search => &chrome::FIND,
                Mentions => &chrome::AT,
                Add => &chrome::PLUS,
                Themes => &chrome::PALETTE,
                People => &chrome::PEOPLE,
                Channels | Interface => &chrome::PANEL,
                Chat => &chrome::REPLY,
                Notifications => &chrome::AT,
                Modes | Settings => &chrome::GEAR,
            };
            let mut item = group()
                .key(c.key.clone())
                .h(36.)
                .px(10.)
                .radius(6.)
                .fill(if self.form.selected == i {
                    tint()
                } else {
                    bg()
                })
                .hover(hover())
                .cursor(Cursor::Pointer)
                .child(rune::icon(glyph, 16.).color(dim()))
                .child(label(&c.title, 15., 500., foreground()).truncate());
            if let Some(detail) = &c.detail {
                item = item.child(hint(detail))
            }
            item = item.child(spacer());
            if let Some(key) = &c.shortcut {
                item = item.child(hint(format!("Ctrl {key}")))
            }
            if c.muted {
                item = item.child(rune::icon(&chrome::MUTE, 14.).color(dim()))
            } else if c.badge > 0 {
                item = item.child(hint(c.badge.to_string()))
            }
            list = list.child(item.on_press(move |s: &mut Window, tx: &mut Tx| s.pick(&c, tx)));
        }
        list
    }
}
