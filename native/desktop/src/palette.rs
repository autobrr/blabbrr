use super::*;
use blabbrr_core::{Choice, Collapsed, Destination, Palette};

impl Window {
    pub(super) fn move_unread(&mut self, backwards: bool, tx: &mut Tx) {
        if let Some((room, after)) = self.chat.unread_target(backwards) {
            let previous = self.chat.active;
            self.chat.jump_unread(room, after);
            self.switch(previous, tx);
            self.land(tx);
        } else {
            self.notices.note("No other unread conversations.", tx);
        }
        self.show(Screen::None, tx);
    }

    pub(super) fn step_conversation(&mut self, backwards: bool, tx: &mut Tx) {
        if tx.key_repeat() {
            return;
        }
        if let Some(room) = self.chat.conversation_target(&self.collapsed(), backwards) {
            self.open(room, tx);
        }
    }

    pub(super) fn collapsed(&self) -> Collapsed {
        let closed = |key: &str| self.settings[key] == true;
        Collapsed {
            pinned: closed("pinnedClosed"),
            direct: closed("directClosed"),
            following: closed("networksClosed"),
            muted: !closed("showMuted"),
            networks: self.folded.iter().copied().collect(),
        }
    }

    pub(super) fn conversation_key(&mut self, ev: &KeyEvent, tx: &mut Tx) -> bool {
        if !self.travels() || ev.mods != rune::Mods::ALT || !matches!(ev.key, Key::Up | Key::Down) {
            return false;
        }
        self.step_conversation(ev.key == Key::Up, tx);
        true
    }

    pub(super) fn shortcuts(&self) -> El {
        let rem = self.rem();
        let mut list = col().w_full();
        for &(meaning, key, modifier) in layout::SHORTCUT_ROWS {
            let name = if modifier {
                chrome::shortcut(key)
            } else {
                key.to_owned()
            };
            list = list.child(
                group()
                    .w_full()
                    .min_h(2. * rem)
                    .gap(0.75 * rem)
                    .child(
                        label(meaning, 0.875 * rem, 400., foreground())
                            .min_w(0.)
                            .grow(1.),
                    )
                    .child(drawer::keycap(Typeface::default(), &name, rem)),
            );
        }
        list
    }
    fn jump_list(&self, width: f32) -> Palette {
        self.chat
            .palette(self.form.get("filter"), self.side_panels(width).docking)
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
            Shortcuts => self.show(Screen::Shortcuts, tx),
            Quiet => self.show(Screen::Quiet(None), tx),
            Chats => self.show(Screen::Chats, tx),
            Unread => self.move_unread(false, tx),
            MarkAll => {
                self.chat.mark_all_read();
                self.show(Screen::None, tx);
            }
            Bookmarks => {
                self.show(Screen::Search, tx);
                self.form.set("place", "everywhere");
                self.form.set("filter", "is:bookmark");
                self.search(false);
            }
            Modes => {
                if let Some(id) = self.chat.active {
                    self.show(Screen::Modes(id), tx)
                }
            }
            Themes => self.show(Screen::Themes, tx),
            Add => self.show(Screen::Add, tx),
            Settings => {
                self.show(Screen::Settings, tx);
                self.choose_section(choice.section);
            }
            Channels | People => {
                let dock = if choice.target == Channels {
                    Dock::Channels
                } else {
                    Dock::People
                };
                self.toggle_dock(dock, tx);
                self.show(Screen::None, tx)
            }
        }
    }
    fn palette_key(&mut self, key: PickerKey, tx: &mut Tx, width: f32) {
        let palette = self.jump_list(width);
        let current = palette.selected(&self.form.jump_choice);
        let mut choices = palette.choices();
        match key {
            PickerKey::Enter => {
                if let Some(choice) = choices.nth(current) {
                    self.pick(choice, tx);
                }
            }
            PickerKey::Move(step) => {
                if let Some(index) = step.grouped(current, &palette)
                    && let Some(choice) = choices.nth(index)
                {
                    self.select_choice(&choice.key, choice.room);
                    tx.instant();
                    if index == 0 {
                        tx.scroll_to_instant("drawer", 0., 0.);
                    } else {
                        tx.scroll_into_view_in("drawer", choice.key.clone());
                    }
                }
            }
        }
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
                self.form
                    .picker_filter(layout::JUMP_TITLE, move |s, ev, tx| {
                        s.palette_key(ev, tx, width)
                    })
                    .on_input_change(move |s: &mut Window, tx: &mut Tx| {
                        s.first_choice(s.jump_list(width));
                        tx.scroll_to_instant("drawer", 0., 0.);
                    })
                    .placeholder(layout::JUMP_PLACEHOLDER, dim())
                    .description(layout::JUMP_PLACEHOLDER)
                    .font(TextStyle::new(input, 400.).lh(1.25 * rem))
                    .h(2.25 * rem - 1.)
                    .py((rem - 1.) * 0.5),
            )
            .border_sides(BOTTOM_DIVIDER, edge());
        let palette = self.jump_list(width);
        let selected = palette.selected(&self.form.jump_choice);
        let mut list = col().key("drawer-top").w_full().px(0.25 * rem);
        if selected == 0
            && let Some(first) = palette.choices().next()
            && first.key != self.form.jump_choice
        {
            let key = first.key.clone();
            let room = first.room;
            list = list.child(el().key("jump-reset").on_mount(move |s: &mut Window, tx| {
                s.select_choice(&key, room);
                tx.scroll_to_instant("drawer", 0., 0.);
            }));
        }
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
        let weight = if choice.waiting { 600. } else { 400. };
        let mut item = group()
            .key(choice.key.clone())
            .role("option")
            .label(&choice.title)
            .focus_selected(active)
            .h(row_height)
            .px(0.5 * rem)
            .gap(0.5 * rem)
            .radius(radius_sm(rem))
            .fill(if active { selection() } else { bg() })
            .on_pointer_move_local(move |s: &mut Window, _, tx| {
                if s.form.jump_choice == key {
                    tx.live_only();
                } else {
                    s.select_choice(&key, room);
                    tx.instant();
                }
            })
            .child(
                rune::icon(chrome::palette_icon(choice.glyph), rem)
                    .key(format!("jump-icon-{i}"))
                    .color(dim()),
            )
            .child(
                label(
                    &choice.title,
                    0.875 * rem,
                    weight,
                    if active {
                        selection_ink()
                    } else {
                        foreground()
                    },
                )
                .key(format!("jump-name-{i}"))
                .font(TextStyle::new(0.875 * rem, weight).lh(1.25 * rem))
                .min_w(0.)
                .truncate(),
            );
        if let Some(mark) = choice.network.and_then(|n| self.network_mark(n, bg())) {
            item = item.child(mark.key(format!("jump-mark-{i}")));
        }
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
            item = item.child(chrome::badge(badge, rem, edge()))
        } else if choice.waiting {
            item = item.description(layout::TOOL_UNREAD)
        }
        item.on_press(move |s: &mut Window, tx: &mut Tx| s.pick(&choice, tx))
    }
}
