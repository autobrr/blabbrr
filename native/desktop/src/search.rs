use super::*;
use blabbrr_core::{SearchAction, SearchBody, SearchIcon, SearchPanel};

#[derive(Default, PartialEq)]
pub(super) enum Load {
    #[default]
    Query,
    More,
    Refresh,
}

impl Form {
    fn stale_hits(&self) -> bool {
        self.deferred.is_some()
            || (self.busy.is_some() && self.search_load == Load::Query)
            || !self.error.is_empty()
    }
}

impl Window {
    pub(super) fn search_revision(&self) -> Vec<(u64, u64)> {
        let local = self.form.get("place") == "here";
        let mut versions: Vec<_> = self
            .chat
            .channels
            .iter()
            .filter(|room| !local || Some(room.id) == self.chat.active)
            .map(|room| (room.id, room.history_version))
            .collect();
        versions.sort_unstable();
        versions
    }

    pub(super) fn history_changed(&mut self, tx: &mut Tx) {
        let rooms = &self.chat.channels;
        if let Some(hits) = self.form.data.get_mut("hits").and_then(Value::as_array_mut) {
            hits.retain(|hit| {
                rooms
                    .iter()
                    .any(|room| Some(room.id) == hit["buffer"].as_u64())
            });
            self.form.selected = self.form.selected.min(hits.len().saturating_sub(1));
        }
        if self.form.deferred.is_some() || (self.form.data.is_null() && self.form.busy.is_none()) {
            return;
        }
        let due = tx.clock() + f64::from(layout::SEARCHREFRESHMS) / 1000.;
        self.form.refresh_at = Some(due);
        tx.wake_at(due);
    }

    pub(super) fn poll_search(&mut self, now: f64, tx: &mut Tx) -> bool {
        let Some(due) = self.form.refresh_at else {
            return false;
        };
        if now < due {
            tx.wake_at(due);
            return false;
        }
        if self.form.busy.is_some() {
            return false;
        }
        self.form.refresh_at = None;
        if !self.form.error.is_empty() {
            return false;
        }
        self.load_search(Load::Refresh);
        true
    }

    pub fn search(&mut self, more: bool) {
        self.load_search(if more { Load::More } else { Load::Query });
    }

    fn load_search(&mut self, load: Load) {
        self.form.deferred = None;
        if load == Load::More && (self.form.busy.is_some() || !self.form.data["next"].is_number()) {
            return;
        }
        if load == Load::Query {
            self.form.refresh_at = None;
            self.form.busy = None;
            self.form.selected = 0;
        }
        self.form.error.clear();
        let plan = self
            .chat
            .search_plan(self.form.get("filter"), self.form.get("place"), 0);
        if plan.asked.is_empty() {
            self.form.data = Value::Null;
            return;
        }
        let before = if load == Load::More {
            self.form.data["next"].as_u64()
        } else {
            None
        };
        let refresh_reads = if load == Load::Refresh {
            self.form.data["reads"].as_u64().unwrap_or(1)
        } else {
            0
        };
        self.form.search_load = load;
        self.fetch(
            Call::Search(plan.asked, plan.inside, before, refresh_reads),
            |s, mut page, tx| {
                match s.form.search_load {
                    Load::Query => s.form.selected = 0,
                    Load::More => {
                        page["reads"] = Value::from(
                            page["reads"].as_u64().unwrap_or(1)
                                + s.form.data["reads"].as_u64().unwrap_or(1),
                        );
                        let mut hits = s.form.data["hits"].take();
                        if let Some(hits) = hits.as_array_mut() {
                            hits.extend_from_slice(items(&page["hits"]));
                        }
                        page["hits"] = hits;
                    }
                    Load::Refresh => {
                        if page.is_null() {
                            s.history_changed(tx);
                            return;
                        }
                        let id = &s.form.data["hits"][s.form.selected]["id"];
                        s.form.selected = items(&page["hits"])
                            .iter()
                            .position(|hit| hit["id"] == *id)
                            .unwrap_or(0);
                    }
                }
                s.form.data = page;
            },
        );
    }
    pub fn mentions(&mut self, tx: &mut Tx) {
        self.show(Screen::Search, tx);
        self.set_scope("mentions", tx)
    }
    fn set_scope(&mut self, place: &str, tx: &mut Tx) {
        if place != "mentions" {
            self.settings["searchPlace"] = json!(place);
            self.persist();
        }
        self.form.set("place", place);
        tx.scroll_to_instant("drawer", 0., 0.);
        self.search(false);
        tx.focus("filter", false);
    }
    fn changed(&mut self, tx: &mut Tx) {
        if self.form.busy.is_some() {
            self.chat.stop_search();
        }
        self.form.selected = 0;
        tx.scroll_to_instant("drawer", 0., 0.);
        self.ticket += 1;
        self.form.error.clear();
        self.form.refresh_at = None;
        self.form.busy = None;
        let id = self.ticket;
        self.form.deferred = Some(id);
        let session = self.session;
        if let Some(handle) = self.handle.clone() {
            std::thread::spawn(move || {
                std::thread::sleep(std::time::Duration::from_millis(
                    layout::SEARCHDELAYMS as u64,
                ));
                handle.update(move |s, _| {
                    if session == s.session && s.form.deferred == Some(id) {
                        s.search(false)
                    }
                });
            });
        }
    }
    fn search_key(&mut self, ev: &KeyEvent, tx: &mut Tx) -> bool {
        if self.form.stale_hits() && matches!(ev.key, Key::Enter | Key::Up | Key::Down) {
            return true;
        }
        let results = items(&self.form.data["hits"])
            .iter()
            .filter_map(|v| Some((v["buffer"].as_u64()?, v["id"].as_u64()?)))
            .collect::<Vec<_>>();
        match ev.key {
            Key::Tab => {
                let plan = self.chat.search_plan(
                    "",
                    self.form.get("place"),
                    if ev.mods.shift { -1 } else { 1 },
                );
                self.set_scope(&plan.place, tx);
            }
            Key::Enter | Key::Down if results.is_empty() && self.form.data["next"].is_number() => {
                self.search(true);
            }
            Key::Up | Key::Down if !results.is_empty() => {
                if ev.key == Key::Down
                    && self.form.selected + 1 == results.len()
                    && self.form.data["next"].is_number()
                    && self.form.busy.is_none()
                    && self.form.deferred.is_none()
                {
                    self.search(true);
                }
                self.form.selected = if ev.key == Key::Up {
                    self.form.selected.saturating_sub(1)
                } else {
                    (self.form.selected + 1).min(results.len() - 1)
                };
                tx.instant();
                tx.scroll_into_view(format!("hit-{}", results[self.form.selected].1));
            }
            Key::Enter => {
                if let Some(&(room, id)) = results.get(self.form.selected) {
                    self.open_hit(room, id, tx)
                } else {
                    self.search(false)
                }
            }
            _ => return false,
        }
        true
    }

    pub fn search_drawer(&self, drawer: El, width: f32, small: bool) -> El {
        let rem = self.rem();
        let f = &self.form;
        let Some(panel) = self.chat.search_panel(
            f.get("filter"),
            f.get("place"),
            &f.data,
            !f.error.is_empty(),
            f.busy.is_some() && f.search_load == Load::More,
        ) else {
            return drawer.child(chrome::close());
        };
        let border = if small { 0. } else { 1. };
        let inside = width - 2. * border;
        let input_size = 1.0625 * rem;
        let input_height = input_size * layout::LINEHEIGHT + rem;
        let mut header = group()
            .key("search-head")
            .gap(0.5 * rem)
            .pl(rem)
            .pr(0.5 * rem)
            .pb(1.)
            .h(input_height + rem + 1.)
            .child(rune::icon(&chrome::FIND, 18.).color(dim()))
            .child(
                self.form
                    .filter(layout::TOOL_SEARCH, Self::search_key)
                    .on_input_change(Window::changed)
                    .role("searchbox")
                    .placeholder(&panel.placeholder, dim())
                    .description(&panel.placeholder)
                    .font(TextStyle::new(input_size, 400.).lh(input_size * layout::LINEHEIGHT))
                    .h(input_height)
                    .px(0.25 * rem)
                    .py(0.5 * rem),
            )
            .child(
                chrome::close()
                    .label("Close search")
                    .size(layout::ICONBUTTON * rem, layout::ICONBUTTON * rem),
            )
            .border_sides(BOTTOM_DIVIDER, edge());
        if f.fields.get("filter").is_some_and(|input| input.focused) {
            header = header.child(
                el().key("search-focus")
                    .pin(Some(0.), None, Some(0.), Some(1.))
                    .h(2.)
                    .fill(blue()),
            );
        }
        let controls = self.search_scope(&panel, inside);
        let content = match &panel.body {
            SearchBody::Tips { text } => self.search_tips(text, inside),
            SearchBody::Message { text, action } => {
                let mut message = col()
                    .items_center()
                    .w_full()
                    .px(rem)
                    .py(2.5 * rem)
                    .gap(0.75 * rem)
                    .child(label(text, rem, 400., dim()).key("search-message").wrap());
                if let Some(action) = action {
                    let button = match action {
                        SearchAction::Retry { label }
                        | SearchAction::Continue { label }
                        | SearchAction::Expand { label } => label,
                    };
                    let expand = matches!(action, SearchAction::Expand { .. });
                    let action = action.clone();
                    let mut item = row()
                        .key("search-action")
                        .disabled(
                            self.form.stale_hits() && !matches!(action, SearchAction::Retry { .. }),
                        )
                        .role("button")
                        .label(button)
                        .focusable(true)
                        .center()
                        .gap(0.5 * rem)
                        .h(2.25 * rem)
                        .px(0.75 * rem)
                        .radius(8.)
                        .border(1., edge())
                        .cursor(Cursor::Pointer)
                        .hover(hover())
                        .child(label(button, 0.875 * rem, 500., foreground()))
                        .on_press(move |s: &mut Window, tx: &mut Tx| {
                            if expand {
                                s.set_scope("everywhere", tx)
                            } else {
                                s.search(matches!(action, SearchAction::Continue { .. }));
                                tx.focus("filter", false);
                            }
                        });
                    if expand {
                        item = item.child(keycap(Typeface::default(), "Tab", rem));
                    }
                    message = message.child(item);
                }
                message
            }
            SearchBody::Hits { button } => self.search_hits(&panel, button.as_deref()),
        };
        let results = col()
            .key("drawer")
            .w_full()
            .grow(1.)
            .min_h(0.)
            .scroll(ScrollSpec::default())
            .child(
                col()
                    .key("drawer-top")
                    .w_full()
                    .px(0.5 * rem)
                    .pb(0.5 * rem)
                    .child(content),
            );
        let footer = key_hints(
            Typeface::default(),
            "search-keys",
            layout::SEARCH_KEYS,
            rem,
            2.35 * rem,
        );
        drawer
            .padding(border)
            .child(header)
            .child(controls)
            .child(results)
            .child(footer)
    }

    fn search_scope(&self, panel: &SearchPanel, width: f32) -> El {
        let rem = self.rem();
        let compact = width < 26.5 * rem;
        let mut tabs = chrome::radios("search-places", layout::GROUP_SCOPE)
            .shrink()
            .center_y()
            .h(9. * layout::SPACING * rem)
            .min_w(0.);
        for (i, tab) in panel.tabs.iter().enumerate() {
            let place = tab.place.clone();
            let current = panel.place == place;
            let key = match place.as_str() {
                "here" => "scope",
                "mentions" => "mention-scope",
                _ => "everywhere",
            };
            let icon = match tab.icon {
                SearchIcon::Hash => &chrome::HASH,
                SearchIcon::Search => &chrome::FIND,
                SearchIcon::At => &chrome::AT,
                SearchIcon::Globe => &chrome::GLOBE,
            };
            let mut button = chrome::Segment::Search((!compact).then_some(icon))
                .render(key, &tab.label, current, rem, i, panel.tabs.len())
                .shrink()
                .max_w(12. * rem)
                .on_press(move |s: &mut Window, tx: &mut Tx| s.set_scope(&place, tx));
            if tab.count > 0 {
                button = button.child(
                    row()
                        .center()
                        .min_w(1.125 * rem)
                        .h(1.125 * rem)
                        .px(0.3 * rem)
                        .fill(blue())
                        .radius(rem)
                        .child(
                            label(tab.count.to_string(), 0.6875 * rem, 750., bg())
                                .key("search-count"),
                        ),
                );
            }
            tabs = tabs.child(button);
        }
        let mut line = group().gap(0.).child(tabs);
        if let Some(mark) = &panel.mark_mentions {
            let button = if width >= 40. * rem {
                action("mark-mentions", &mark.label)
            } else {
                chrome::button("mark-mentions", &mark.label, &chrome::ROOM_READ)
            };
            line =
                line.child(spacer())
                    .child(button.disabled(mark.disabled).on_press(
                        |s: &mut Window, tx: &mut Tx| {
                            s.chat.mark_mentions_read();
                            tx.focus("filter", false);
                        },
                    ));
        } else if width >= 32. * rem {
            line = line.child(spacer()).child(
                row()
                    .center_y()
                    .gap(0.35 * rem)
                    .child(keycap(Typeface::default(), "Tab", rem).key("tab-hint"))
                    .child(label("switches", 0.75 * rem, 400., dim())),
            );
        }
        let mut scope = col()
            .key("search-scope")
            .w_full()
            .gap(0.5 * rem)
            .pt(0.55 * rem)
            .pb(0.55 * rem + 1.)
            .px(0.75 * rem)
            .child(line);
        if !panel.chips.is_empty() {
            let size = 0.8125 * rem;
            let mut chips = row()
                .key("search-chips")
                .w_full()
                .flex_wrap()
                .gap(0.35 * rem);
            for text in &panel.chips {
                chips = chips.child(
                    label(text, size, 400., blue())
                        .font(TextStyle::new(size, 400.).lh(size * layout::LINEHEIGHT))
                        .px(0.55 * rem)
                        .py(0.1 * rem)
                        .radius(10.)
                        .fill(tint()),
                );
            }
            scope = scope.child(chips);
        }
        if self.form.busy.is_some() || self.form.deferred.is_some() {
            scope.border_sides([0., 0., 2., 0.], blue())
        } else {
            scope.border_sides(BOTTOM_DIVIDER, edge())
        }
    }

    fn search_tips(&self, text: &str, width: f32) -> El {
        let rem = self.rem();
        let gap = 0.4 * rem;
        let space = width - 1.7 * rem;
        let columns = if space >= 2. * layout::SEARCHTIPMIN * rem + gap {
            2
        } else {
            1
        };
        let item_width = if columns == 2 {
            (space - gap) / 2.
        } else {
            space
        };
        let mut list = col().w_full().gap(gap);
        for tips in layout::TIPS.chunks(columns) {
            let mut line = row().w_full().gap(gap);
            for &(example, meaning) in tips {
                line = line.child(
                    row()
                        .center_y()
                        .w(item_width)
                        .gap(0.65 * rem)
                        .px(0.7 * rem)
                        .py(0.5 * rem)
                        .min_h(2.24 * rem)
                        .key(format!("tip-{example}"))
                        .role("button")
                        .label(example)
                        .focusable(true)
                        .cursor(Cursor::Pointer)
                        .radius(radius_lg(rem))
                        .fill(foreground().alpha(layout::HOVERALPHA))
                        .hover_fill(primary().alpha(layout::WASHALPHA))
                        .child(
                            label(example, 0.8125 * rem, 400., foreground())
                                .font(TextStyle::new(0.8125 * rem, 400.).mono()),
                        )
                        .child(label(meaning, 0.8125 * rem, 400., dim()).min_w(0.).wrap())
                        .on_press(move |s: &mut Window, tx: &mut Tx| {
                            let Some(text) =
                                s.chat.append_search_filter(s.form.get("filter"), example)
                            else {
                                return;
                            };
                            s.form.set("filter", text);
                            s.changed(tx);
                            tx.focus("filter", false);
                        }),
                );
            }
            list = list.child(line);
        }
        col()
            .w_full()
            .gap(0.85 * rem)
            .px(0.35 * rem)
            .py(rem)
            .child(
                label(text, layout::MESSAGE * rem, 400., dim())
                    .key("search-message")
                    .font(
                        TextStyle::new(layout::MESSAGE * rem, 400.)
                            .lh(layout::MESSAGE * rem * layout::LINEHEIGHT),
                    )
                    .wrap(),
            )
            .child(list)
    }

    fn search_hits(&self, panel: &SearchPanel, more: Option<&str>) -> El {
        let rem = self.rem();
        let mut list = col()
            .key("search-hits")
            .role("listbox")
            .label("Results")
            .w_full()
            .gap(0.35 * rem);
        let mut index = 0;
        for hits in items(&self.form.data["hits"]).chunk_by(|a, b| a["dayLabel"] == b["dayLabel"]) {
            let day = string(&hits[0]["dayLabel"]);
            let mut group = col()
                .key(format!("search-day-{day}"))
                .role("group")
                .label(day)
                .w_full()
                .child(
                    label(day.to_uppercase(), 0.6875 * rem, 700., dim())
                        .key(format!("hit-day-{index}"))
                        .font(TextStyle::new(0.6875 * rem, 700.).tracking(0.05 * 0.6875 * rem))
                        .w_full()
                        .h((0.95 + 0.6875 * layout::LINEHEIGHT) * rem)
                        .px(0.6 * rem)
                        .pt(0.65 * rem)
                        .fill(bg())
                        .sticky_top(0.),
                );
            for hit in hits {
                let i = index;
                let active = self.form.selected == i && !self.form.stale_hits();
                group = group.child(
                    self.result_row(hit, panel, active)
                        .role("option")
                        .disabled(self.form.stale_hits())
                        .focus_selected(active)
                        .on_pointer_move_local(move |s: &mut Window, _, tx| {
                            if s.form.stale_hits() || s.form.selected == i {
                                tx.live_only();
                            } else {
                                s.form.selected = i;
                                tx.instant();
                            }
                        }),
                );
                index += 1;
            }
            list = list.child(group);
        }
        if let Some(title) = more {
            list = list.child(
                action("more", title)
                    .disabled(self.form.busy.is_some() || self.form.deferred.is_some())
                    .on_press(|s: &mut Window| s.search(true)),
            );
        }
        list
    }

    fn result_row(&self, hit: &Value, panel: &SearchPanel, active: bool) -> El {
        let rem = self.rem();
        let id = hit["id"].as_u64().unwrap_or_default();
        let room = hit["buffer"].as_u64().unwrap_or_default();
        let time = hit["time"]
            .as_str()
            .map(str::to_owned)
            .unwrap_or_else(|| blabbrr_core::clock_time(hit["ts"].as_i64().unwrap_or_default()));
        let nick = string(&hit["nick"]);
        let unread = panel.unread.contains(&id);
        let mut meta = group()
            .key(format!("hit-meta-{id}"))
            .gap(0.5 * rem)
            .h(0.8125 * rem * layout::LINEHEIGHT)
            .child(
                label(nick, 0.8125 * rem, 700., nick_color(nick))
                    .min_w(0.)
                    .truncate(),
            );
        if panel.show_place {
            let network = self
                .chat
                .channels
                .iter()
                .find(|c| c.id == room)
                .map(|c| c.network);
            if let Some(mark) = network.and_then(|n| self.network_mark(n, bg())) {
                meta = meta.child(mark.key(format!("hit-mark-{id}")));
            }
            let place = hit["place"].as_str().unwrap_or_else(|| {
                self.chat
                    .channels
                    .iter()
                    .find(|c| c.id == room)
                    .map_or("", |c| &c.name)
            });
            meta = meta.child(
                label(place, 0.75 * rem, 400., dim())
                    .key(format!("hit-place-{id}"))
                    .min_w(0.)
                    .truncate(),
            );
        }
        meta = meta
            .child(spacer())
            .child(label(time, 0.75 * rem, 400., dim()).key(format!("hit-time-{id}")));
        if unread {
            meta = meta.child(
                text(panel.unread_label.clone())
                    .font(TextStyle::new(0.75 * rem, 650.).lh(1.125 * rem))
                    .color(contrast_text(primary()))
                    .key(format!("hit-unread-{id}"))
                    .shrink_by(0.)
                    .px(0.4 * rem)
                    .h(1.125 * rem)
                    .radius(radius_xl(rem))
                    .fill(primary()),
            );
        }
        let mut pos = 0;
        let mut spans = Vec::new();
        for segment in items(&hit["segments"]) {
            let end = pos + string(&segment["text"]).len();
            if segment["hit"] == true {
                let mut part = rune::Span::new(pos, end);
                part.bg = Some(blue().alpha(0.24));
                part.weight = Some(650.);
                spans.push(part);
            }
            pos = end;
        }
        let size = layout::MESSAGE * rem;
        let row = col()
            .w_full()
            .gap(0.15 * rem)
            .key(format!("hit-{id}"))
            .cursor(Cursor::Pointer)
            .px(0.6 * rem)
            .py(0.45 * rem)
            .radius(7.)
            .child(meta)
            .child(
                label(string(&hit["text"]), size, 400., foreground())
                    .key(format!("hit-text-{id}"))
                    .font(TextStyle::new(size, 400.).lh(size * layout::LINEHEIGHT))
                    .w_full()
                    .spans(spans)
                    .wrap()
                    .wrap_anywhere()
                    .max_lines(3),
            )
            .on_press(move |s: &mut Window, tx: &mut Tx| s.open_hit(room, id, tx));
        if !unread {
            return row.fill(if active { tint() } else { bg() });
        }
        let alpha = if active { 0.24 } else { layout::WASHALPHA };
        row.fill(primary().alpha(alpha)).child(
            el().key(format!("hit-stripe-{id}"))
                .pin(Some(0.), Some(0.), None, Some(0.))
                .w(layout::MSGMARKWIDTH)
                .fill(blue()),
        )
    }

    fn open_hit(&mut self, room: u64, id: u64, tx: &mut Tx) {
        let Some(hit) = items(&self.form.data["hits"])
            .iter()
            .find(|hit| hit["id"] == id)
        else {
            return;
        };
        let version = self
            .chat
            .channels
            .iter()
            .find(|channel| channel.id == room)
            .map(|channel| channel.history_version);
        if !self.form.stale_hits() && hit["historyVersion"].as_u64() == version {
            self.jump(room, id, tx)
        }
    }
}
