use super::*;
use blabbrr_core::{Choice, Destination, Palette};

impl Window {
    fn jump_list(&self, width: f32) -> Palette {
        let channels = self.settings["hideChannels"] != true;
        let people = (can_dock(width / 16., channels)
            && self.chat.channel().is_some_and(|c| c.kind == "channel"))
        .then_some(self.settings["hidePeople"] != true);
        self.chat.palette(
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
                self.form.section = match choice.target {
                    Interface => Some(layout::Section::Interface),
                    Notifications => Some(layout::Section::Notifications),
                    Chat => Some(layout::Section::Chat),
                    _ => None,
                };
            }
            Channels | People => {
                if choice.target == Channels {
                    self.settings["hideChannels"] = json!(self.settings["hideChannels"] != true);
                    self.persist();
                } else {
                    self.toggle_people()
                }
                self.show(Screen::None, tx)
            }
        }
    }
    pub fn palette_key(&mut self, ev: &KeyEvent, tx: &mut Tx, width: f32) -> bool {
        if !matches!(ev.key, Key::Enter | Key::Down | Key::Up) {
            return false;
        }
        let palette = self.jump_list(width);
        let choices: Vec<_> = palette.choices().collect();
        let n = choices.len();
        if n == 0 {
            return false;
        }
        let current = palette.selected(&self.form.jump_choice);
        if ev.key == Key::Enter {
            self.pick(choices[current], tx);
        } else {
            let next = (current + if ev.key == Key::Up { n - 1 } else { 1 }) % n;
            self.select_choice(&choices[next].key, choices[next].room);
            if next == 0 {
                tx.scroll_to_instant("drawer", 0., 0.);
            } else {
                tx.scroll_into_view(choices[next].key.clone());
            }
        }
        true
    }
    pub fn first_choice(&mut self, palette: Palette) {
        self.form.jump_choice.clear();
        if let Some(first) = palette.choices().next() {
            self.select_choice(&first.key, first.room);
        }
    }
    fn select_choice(&mut self, key: &str, room: Option<u64>) {
        if self.form.jump_choice == key {
            return;
        }
        self.form.jump_choice = key.to_owned();
        if let Some(id) = room {
            self.chat.warm(id);
        }
    }
    pub fn palette(&self, drawer: El, width: f32, height: f32, available: f32, small: bool) -> El {
        let rem = self.rem();
        let border = if small { 0. } else { 1. };
        let input = if width < 768. { rem } else { 0.875 * rem };
        let header = group()
            .key("jump-head")
            .h(2.25 * rem)
            .px(0.75 * rem)
            .gap(0.5 * rem)
            .pb(1.)
            .child(rune::icon(&chrome::FIND, rem).color(dim()))
            .child(
                self.filter(layout::JUMP_TITLE)
                    .on_input_change(move |s: &mut Window, tx: &mut Tx| {
                        s.first_choice(s.jump_list(width));
                        tx.scroll_to_instant("drawer", 0., 0.);
                    })
                    .role("combobox")
                    .placeholder(layout::JUMP_PLACEHOLDER, dim())
                    .description(layout::JUMP_PLACEHOLDER)
                    .font(TextStyle::new(input, 400.).lh(1.25 * rem))
                    .h(2.25 * rem - 1.)
                    .py(0.),
            )
            .child(
                el().h(1.)
                    .fill(edge())
                    .pin(None, Some(0.), Some(0.), Some(0.)),
            );
        let palette = self.jump_list(width);
        let selected = palette.selected(&self.form.jump_choice);
        let mut list = col().key("drawer-top").w_full().px(0.25 * rem);
        let mut content = 0.;
        let mut i = 0;
        for group in palette.groups {
            content += 2.25 * rem;
            let mut section = col()
                .key(format!("jump-section-{i}"))
                .role("group")
                .label(&group.heading)
                .w_full()
                .py(0.25 * rem)
                .child(
                    label(&group.heading, 0.75 * rem, 500., dim())
                        .key(format!("jump-group-{i}"))
                        .w_full()
                        .h(1.75 * rem)
                        .px(0.5 * rem)
                        .py(0.375 * rem)
                        .font(TextStyle::new(0.75 * rem, 500.).lh(rem)),
                );
            for choice in group.items {
                let row_height = if choice.badge.is_some() {
                    2.1 * rem
                } else {
                    2. * rem
                };
                content += row_height;
                section = section.child(self.jump_item(choice, i, selected == i, row_height));
                i += 1;
            }
            list = list.child(section);
        }
        let fixed = 2.25 * rem + 2. * border;
        let visible = content
            .min(layout::JUMPMAX * rem)
            .min(height * layout::JUMPPERCENT / 100.)
            .min((available - fixed).max(0.));
        drawer
            .padding(border)
            .h(if small { available } else { fixed + visible })
            .child(header)
            .child(
                col()
                    .key("drawer")
                    .role("listbox")
                    .w_full()
                    .h(visible)
                    .scroll(ScrollSpec::default())
                    .child(list),
            )
    }
    fn jump_item(&self, choice: Choice, i: usize, active: bool, row_height: f32) -> El {
        let rem = self.rem();
        let key = choice.key.clone();
        let room = choice.room;
        let mut item = group()
            .key(choice.key.clone())
            .role("option")
            .label(&choice.title)
            .focus_selected(active)
            .h(row_height)
            .px(0.5 * rem)
            .gap(0.5 * rem)
            .radius(0.25 * rem)
            .fill(if active { selection() } else { bg() })
            .on_pointer_move(move |s: &mut Window, _| s.select_choice(&key, room))
            .child(
                rune::icon(chrome::palette_icon(choice.glyph), rem)
                    .key(format!("jump-icon-{i}"))
                    .color(dim()),
            )
            .child(
                label(
                    &choice.title,
                    0.875 * rem,
                    400.,
                    if active {
                        selection_ink()
                    } else {
                        foreground()
                    },
                )
                .key(format!("jump-name-{i}"))
                .font(TextStyle::new(0.875 * rem, 400.).lh(1.25 * rem))
                .min_w(0.)
                .truncate(),
            );
        if let Some(detail) = &choice.detail {
            item = item.child(label(detail, 0.75 * rem, 400., dim()).min_w(0.).truncate())
        }
        item = item.child(spacer());
        if let Some(key) = &choice.shortcut {
            item = item.child(
                label(chrome::shortcut(key), 0.75 * rem, 400., dim())
                    .font(TextStyle::new(0.75 * rem, 400.).tracking(0.075 * rem)),
            )
        }
        if choice.muted {
            item = item.child(rune::icon(&chrome::MUTE, rem).label("Muted").color(dim()))
        } else if let Some(badge) = &choice.badge {
            item = item.child(chrome::badge(badge, rem))
        }
        item.on_press(move |s: &mut Window, tx: &mut Tx| s.pick(&choice, tx))
    }
}
