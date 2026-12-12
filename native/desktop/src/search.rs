use super::*;
use blabbrr_core::{SearchAction, SearchBody, SearchIcon, SearchPanel};

impl Form {
    fn stale_hits(&self) -> bool {
        self.deferred.is_some()
            || (self.busy.is_some() && !self.loading_more)
            || !self.error.is_empty()
    }
}

impl Window {
    pub fn search(&mut self, more: bool) {
        self.form.deferred = None;
        if more && (self.form.busy.is_some() || !self.form.data["next"].is_number()) {
            return;
        }
        if !more {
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
        let before = if more {
            self.form.data["next"].as_u64()
        } else {
            None
        };
        self.form.loading_more = more;
        self.fetch(
            Call::Search(plan.asked, plan.inside, before),
            |s, mut page, _| {
                if s.form.loading_more {
                    let mut hits = s.form.data["hits"].take();
                    if let Some(hits) = hits.as_array_mut() {
                        hits.extend_from_slice(items(&page["hits"]));
                    }
                    page["hits"] = hits;
                }
                if !s.form.loading_more {
                    s.form.selected = 0;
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
        self.form.selected = 0;
        tx.scroll_to_instant("drawer", 0., 0.);
        if self.screen != Screen::Search {
            return;
        }
        self.ticket += 1;
        self.form.error.clear();
        self.form.loading_more = false;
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
    pub fn search_key(&mut self, ev: &KeyEvent, tx: &mut Tx) -> bool {
        if self.form.stale_hits() && matches!(ev.key, Key::Enter | Key::Up | Key::Down) {
            return true;
        }
        let results = items(&self.form.data["hits"])
            .iter()
            .filter_map(|v| Some((v["buffer"].as_u64()?, v["id"].as_u64()?)))
            .collect::<Vec<_>>();
        match ev.key {
            Key::Tab if self.screen == Screen::Search => {
                let plan = self.chat.search_plan(
                    "",
                    self.form.get("place"),
                    if ev.mods.shift { -1 } else { 1 },
                );
                self.set_scope(&plan.place, tx);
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
                tx.scroll_into_view(format!("hit-{}", results[self.form.selected].1));
            }
            Key::Enter => {
                if let Some(&(room, id)) = results.get(self.form.selected) {
                    self.jump(room, id, tx)
                } else {
                    self.search(false)
                }
            }
            _ => return false,
        }
        true
    }
    pub fn search_bar(&self) -> El {
        let field = self.filter("Jump to a channel, or type what to do");
        col()
            .w_full()
            .child(
                group()
                    .h(2.25 * self.rem())
                    .px(10.)
                    .child(rune::icon(&chrome::FIND, 16.).color(dim()))
                    .child(field)
                    .child(chrome::close()),
            )
            .child(el().w_full().h(2.).fill(blue()))
    }

    fn filter(&self, title: &str) -> El {
        self.form
            .input("filter", title, false)
            .fill(bg())
            .border(0., bg())
            .focus_border(bg())
            .min_w(0.)
            .grow(1.)
            .px(0.)
            .on_input_change(Window::changed)
    }

    pub fn search_drawer(&self, drawer: El, width: f32, small: bool) -> El {
        let rem = self.rem();
        let f = &self.form;
        let Some(panel) = self.chat.search_panel(
            f.get("filter"),
            f.get("place"),
            &f.data,
            !f.error.is_empty(),
            f.busy.is_some() && f.loading_more,
        ) else {
            return drawer.child(chrome::close());
        };
        let border = if small { 0. } else { 1. };
        let inside = width - 2. * border;
        let input_size = 1.0625 * rem;
        let input_height = input_size * layout::LINEHEIGHT + rem;
        let header = group()
            .key("search-head")
            .gap(0.5 * rem)
            .pl(rem)
            .pr(0.5 * rem)
            .pb(1.)
            .h(input_height + rem + 1.)
            .child(rune::icon(&chrome::FIND, 18.).color(dim()))
            .child(
                self.filter("Search history")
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
            .child(rule(blue(), 2.));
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
                    let (retry, button) = match action {
                        SearchAction::Retry { label } => (true, label),
                        SearchAction::Expand { label } => (false, label),
                    };
                    let mut item = row()
                        .key("search-action")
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
                            if retry {
                                s.search(false);
                                tx.focus("filter", false);
                            } else {
                                s.set_scope("everywhere", tx)
                            }
                        });
                    if !retry {
                        item = item.child(keycap("Tab", rem));
                    }
                    message = message.child(item);
                }
                message
            }
            SearchBody::Hits { button } => self.search_hits(panel.show_place, button.as_deref()),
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
        let mut footer = group()
            .key("search-keys")
            .gap(0.375 * rem)
            .h(2.35 * rem + 1.)
            .px(rem)
            .pt(1.)
            .child(
                el().h(1.)
                    .fill(edge())
                    .pin(Some(0.), Some(0.), None, Some(0.)),
            );
        for &(keys, meaning) in layout::SEARCH_KEYS {
            for key in keys {
                footer = footer.child(keycap(key, rem));
            }
            footer = footer.child(label(meaning, 0.75 * rem, 400., dim()).pr(0.5 * rem));
        }
        drawer
            .padding(border)
            .child(header)
            .child(controls)
            .child(results)
            .child(footer)
    }

    fn search_scope(&self, panel: &SearchPanel, width: f32) -> El {
        let rem = self.rem();
        let mut tabs = row().center_y().gap(0.25 * rem).min_w(0.);
        for tab in &panel.tabs {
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
            let color = if current { blue() } else { dim() };
            let mut button = row()
                .key(key)
                .role("button")
                .label(&tab.label)
                .focusable(true)
                .checked(current)
                .cursor(Cursor::Pointer)
                .h(2.25 * rem)
                .max_w(12. * rem)
                .center()
                .px(0.7 * rem)
                .gap(0.4 * rem)
                .radius(1.25 * rem)
                .fill(if current { tint() } else { bg() })
                .hover(hover())
                .child(rune::icon(icon, 0.875 * rem).color(color))
                .child(
                    label(&tab.label, 0.8125 * rem, 600., color)
                        .min_w(0.)
                        .truncate(),
                )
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
        if width >= 32. * rem {
            line = line.child(spacer()).child(
                row()
                    .center_y()
                    .gap(0.35 * rem)
                    .child(keycap("Tab", rem))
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
            let mut chips = row().w_full().flex_wrap().gap(0.35 * rem);
            for text in &panel.chips {
                chips = chips.child(
                    label(text, 0.8125 * rem, 400., blue())
                        .px(0.55 * rem)
                        .py(0.1 * rem)
                        .radius(10.)
                        .fill(tint()),
                );
            }
            scope = scope.child(chips);
        }
        scope.child(
            if self.form.busy.is_some() || self.form.deferred.is_some() {
                rule(blue(), 2.)
            } else {
                rule(edge(), 1.)
            },
        )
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
                        .radius(7.)
                        .fill(hover())
                        .hover(tint())
                        .child(
                            label(example, 0.8125 * rem, 400., foreground())
                                .font(TextStyle::new(0.8125 * rem, 400.).mono()),
                        )
                        .child(label(meaning, 0.8125 * rem, 400., dim()).min_w(0.).wrap())
                        .on_press(move |s: &mut Window, tx: &mut Tx| {
                            let text = s.form.get("filter").trim_end();
                            let gap = if text.is_empty() { "" } else { " " };
                            s.form.set("filter", format!("{text}{gap}{example} "));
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

    fn search_hits(&self, show_place: bool, more: Option<&str>) -> El {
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
                    self.result_row(hit, show_place)
                        .role("option")
                        .disabled(self.form.stale_hits())
                        .focus_selected(active)
                        .fill(if active { tint() } else { bg() })
                        .on_pointer_move(move |s: &mut Window, _| s.form.selected = i),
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

    pub fn hit(&self, hit: &Value) -> El {
        self.result_row(hit, true).role("button").hover(hover())
    }

    fn result_row(&self, hit: &Value, show_place: bool) -> El {
        let rem = self.rem();
        let id = hit["id"].as_u64().unwrap_or_default();
        let room = hit["buffer"].as_u64().unwrap_or_default();
        let time = hit["time"].as_str().map(str::to_owned).unwrap_or_else(|| {
            DateTime::from_timestamp_millis(hit["ts"].as_i64().unwrap_or_default())
                .map(|d| d.with_timezone(&Local).format("%H:%M").to_string())
                .unwrap_or_default()
        });
        let nick = string(&hit["nick"]);
        let mut meta = group()
            .key(format!("hit-meta-{id}"))
            .gap(0.5 * rem)
            .h(0.8125 * rem * layout::LINEHEIGHT)
            .child(label(nick, 0.8125 * rem, 700., nick_color(nick)));
        if show_place {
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
            .child(label(time, 0.75 * rem, 400., dim()));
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
        col()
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
            .on_press(move |s: &mut Window, tx: &mut Tx| s.jump(room, id, tx))
    }
}

fn keycap(name: &str, rem: f32) -> El {
    row()
        .center()
        .min_w(1.25 * rem)
        .h(1.25 * rem)
        .px(0.25 * rem)
        .radius(4.)
        .border(1., edge())
        .child(label(name, 0.75 * rem, 500., dim()))
}

fn rule(color: Color, height: f32) -> El {
    el().h(height)
        .fill(color)
        .pin(None, Some(0.), Some(0.), Some(0.))
}
