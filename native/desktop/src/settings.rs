use super::*;
use blabbrr_core::{Network, NetworkCommand, SettingsPanel, SettingsView};
use layout::{SIZES, Section, TEXT_LABELS};

impl Window {
    fn local_setting(&self, key: &'static str, title: &str) -> El {
        let on = self.settings[key] == true;
        action(key, &format!("{}  {title}", if on { "✓" } else { "○" })).on_press(
            move |s: &mut Window| {
                #[cfg(target_os = "macos")]
                if key == "notifications" && !on && !s.demo && !cfg!(test) {
                    let Some(handle) = s.handle.clone() else {
                        return;
                    };
                    rune_notify::request_permission(move |status| {
                        handle.update(move |s, _| {
                            if status.is_allowed() {
                                s.settings["notifications"] = json!(true);
                                s.version += 1;
                                s.persist();
                            } else {
                                s.form.error =
                                    "Allow notifications for blabbrr in System Settings.".into();
                            }
                        });
                    });
                    return;
                }
                s.settings[key] = json!(!on);
                s.version += 1;
                s.persist()
            },
        )
    }
    pub fn settings_drawer(&self, drawer: El, small: bool) -> El {
        let rem = self.rem();
        let Some(panel) = self.chat.settings_panel(
            self.form.section,
            !small,
            self.size_index(),
            self.settings["notifications"] == true,
            self.form.word_count,
            self.form.example_time,
        ) else {
            return drawer.child(chrome::close());
        };
        let border = if small { 0. } else { 1. };
        let mut header = group()
            .key("settings-header")
            .h(3.25 * rem + 1.)
            .gap(0.5 * rem)
            .pl(rem)
            .pr(0.5 * rem)
            .pb(1.);
        if panel.view == SettingsView::Section {
            let key = format!("section-{}", panel.heading);
            header = header.child(
                chrome::button("sections", "Back to Settings", &chrome::LEFT)
                    .size(2.25 * rem, 2.25 * rem)
                    .on_press(move |s: &mut Window, tx: &mut Tx| {
                        s.form.section = None;
                        tx.focus(key.clone(), false);
                        tx.scroll_into_view(key.clone());
                    }),
            );
        }
        header = header
            .child(
                title(&panel.title, rem)
                    .key("panel-title")
                    .grow(1.)
                    .min_w(0.)
                    .truncate(),
            )
            .child(chrome::close().size(2.25 * rem, 2.25 * rem))
            .child(
                el().h(1.)
                    .fill(edge())
                    .pin(None, Some(0.), Some(0.), Some(0.)),
            );
        let mut page = row().w_full().grow(1.).min_h(0.);
        if panel.view != SettingsView::Section {
            page = page.child(self.settings_menu(&panel));
        }
        if let Some(section) = panel.shown {
            let mut content = col().w_full().key("drawer-top");
            if panel.view == SettingsView::Split {
                content = content.child(title(&panel.heading, rem).pt(rem).px(rem));
            }
            if !self.form.error.is_empty() {
                content = content.child(hint(&self.form.error).padding(rem));
            }
            if let Some(problem) = &panel.problem {
                content = content.child(hint(problem).padding(rem));
            }
            content = content.child(self.section_body(section, &panel));
            page = page.child(
                col()
                    .key("drawer")
                    .min_w(0.)
                    .grow(1.)
                    .h_full()
                    .scroll(ScrollSpec::default())
                    .child(content),
            );
        }
        drawer.padding(border).child(header).child(page)
    }

    fn settings_menu(&self, panel: &SettingsPanel) -> El {
        let rem = self.rem();
        let split = panel.view == SettingsView::Split;
        let mut menu = col().w_full().padding(0.5 * rem).gap(0.125 * rem);
        for item in &panel.menu {
            let id = item.id;
            let glyph = match id {
                Section::Chat => &chrome::MESSAGES,
                Section::Interface => &chrome::PANELS,
                Section::Notifications => &chrome::BELL,
                Section::Networks => &chrome::SERVER,
                Section::Account => &chrome::USER,
            };
            let active = panel.shown == Some(id);
            let summary = body_text(&item.summary, 0.8125 * rem, 400., dim())
                .key(format!("summary-{}", item.title))
                .w_full();
            let mut option = group()
                .key(format!("section-{}", item.title))
                .label(&item.title)
                .description(&item.summary)
                .role("button")
                .focusable(true)
                .focus_selected(active)
                .cursor(Cursor::Pointer)
                .px(0.625 * rem)
                .py(0.5 * rem)
                .gap(0.75 * rem)
                .radius(0.375 * rem)
                .fill(if active {
                    mix(bg(), blue(), 0.12)
                } else {
                    bg()
                })
                .hover(hover())
                .child(rune::icon(glyph, 1.5 * rem).color(if active { blue() } else { dim() }))
                .child(
                    col()
                        .min_w(0.)
                        .grow(1.)
                        .child(body_text(&item.title, rem, 650., foreground()))
                        .child(if split {
                            summary.wrap()
                        } else {
                            summary.truncate()
                        }),
                );
            if split {
                option = option.pr(1.375 * rem);
            } else {
                option = option.child(rune::icon(&chrome::RIGHT, 1.5 * rem).color(dim()));
            }
            menu = menu.child(option.on_press(move |s: &mut Window, tx: &mut Tx| {
                s.form.section = Some(id);
                if split {
                    tx.instant();
                }
                tx.scroll_to_instant("drawer", 0., 0.);
                if !split {
                    tx.focus("sections", false);
                }
            }));
        }
        let nav = col()
            .key("settings-nav")
            .role("navigation")
            .label("Settings sections")
            .h_full()
            .scroll(ScrollSpec::default())
            .child(menu);
        if !split {
            return nav.w_full();
        }
        row()
            .w(layout::SETTINGSNAV * rem)
            .h_full()
            .child(nav.min_w(0.).grow(1.))
            .child(el().w(1.).h_full().fill(edge()))
    }

    fn section_body(&self, section: Section, panel: &SettingsPanel) -> El {
        let rem = self.rem();
        let mut body = stack().gap(0.);
        if !matches!(section, Section::Chat | Section::Interface) {
            body = body.padding(rem).gap(0.75 * rem);
        }
        match section {
            Section::Chat => {
                body = self.preference_controls(body, section, panel);
                for c in self.chat.channels.iter().filter(|c| c.preview_exception) {
                    let id = c.id;
                    body = body.child(group().child(hint(&c.name)).child(spacer()).child(
                        action(&format!("default-preview-{id}"), "Follow this setting").on_press(
                            move |s: &mut Window| {
                                s.fetch(Call::Previews(id, String::new()), Self::preferences)
                            },
                        ),
                    ));
                }
                let sites = items(&self.chat.preferences["neverPreview"]);
                if !sites.is_empty() {
                    body = body.child(heading("Sites that stay plain"));
                }
                for site in sites.iter().filter_map(Value::as_str) {
                    let host = site.to_owned();
                    body = body.child(group().child(hint(site)).child(spacer()).child(
                        action(&format!("restore-{site}"), "Preview again").on_press(
                            move |s: &mut Window| {
                                s.fetch(s.chat.preview_site(&host, false), Self::preferences)
                            },
                        ),
                    ));
                }
            }
            Section::Interface => {
                let mut sizes = options(0, &panel.text_setting.title, rem);
                for (i, name) in TEXT_LABELS.iter().enumerate() {
                    sizes = sizes.child(
                        choice(
                            &format!("size-{i}"),
                            name,
                            i == self.size_index(),
                            rem,
                            i,
                            TEXT_LABELS.len(),
                        )
                        .on_press(move |s: &mut Window| {
                            s.settings["size"] = json!(i);
                            s.version += 1;
                            s.persist()
                        }),
                    );
                }
                let text = &panel.text_setting;
                body = body.child(setting(0, &text.title, &text.hint, rem).child(sizes));
                body = self.preference_controls(body, section, panel);
            }
            Section::Notifications => {
                body = body
                    .child(nav("words", "Mention words", Screen::Words))
                    .child(self.local_setting("notifications", "Desktop notifications"))
                    .child(self.local_setting("silent", "Silent"))
                    .child(self.local_setting("background", "Minimize on close"));
            }
            Section::Networks => {
                if self.chat.networks.is_empty() {
                    body = body.child(body_text("No networks yet. Add one and blabbrr connects, signs in and joins its channels.", 0.875 * rem, 400., dim()).w_full().wrap());
                } else {
                    let mut cards = stack().gap(0.5 * rem);
                    for network in &self.chat.networks {
                        cards = cards.child(self.network_card(network));
                    }
                    body = body.child(cards);
                }
                let add = network_button(
                    "network-button-add",
                    "Add a network",
                    &chrome::PLUS,
                    foreground(),
                    rem,
                )
                .h(2.25 * rem)
                .gap(0.5 * rem)
                .px(0.75 * rem + 1.)
                .border(1., edge())
                .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Add, tx));
                body = body.child(if panel.view == SettingsView::Split {
                    row().w_full().child(add)
                } else {
                    add.w_full()
                });
            }
            Section::Account => {
                body = body
                    .child(heading(string(&self.settings["username"])))
                    .child(hint(string(&self.settings["server"])))
                    .child(nav(
                        "password-settings",
                        "Change password",
                        Screen::Password,
                    ))
                    .child(action("logout", "Sign out").on_press(|s: &mut Window| {
                        if s.form.busy.is_none() {
                            s.fetch(Call::Logout, |s, _, _| s.sign_out());
                            s.signing_out = Some(s.ticket)
                        }
                    }));
                if self.settings["background"] == true {
                    body = body.child(
                        action("quit", "Quit blabbrr")
                            .on_press(|_: &mut Window, tx: &mut Tx| tx.quit()),
                    )
                }
            }
        }
        body
    }
    fn network_card(&self, network: &Network) -> El {
        let id = network.id;
        let rem = self.rem();
        let phase = match network.phase.as_str() {
            "ready" => sidebar_colors().connected,
            "stopped" => dim(),
            _ => blue(),
        };
        let status = group()
            .key(format!("network-status-{id}"))
            .gap(0.375 * rem)
            .child(
                el().key(format!("network-phase-{id}"))
                    .size(0.55 * rem, 0.55 * rem)
                    .radius(rem)
                    .fill(phase),
            )
            .child(
                body_text(&network.controls.status, 0.8125 * rem, 400., dim())
                    .key(format!("connection-{id}"))
                    .min_w(0.)
                    .grow(1.)
                    .wrap(),
            );
        let info = col()
            .w_full()
            .px(0.5 * rem)
            .child(
                body_text(&network.name, rem, 700., foreground())
                    .key(format!("network-name-{id}"))
                    .w_full()
                    .wrap(),
            )
            .child(status);
        let mut actions = row().w_full().flex_wrap().gap(0.25 * rem);
        for (index, item) in network.controls.actions.iter().enumerate() {
            let command = item.command;
            let power = matches!(
                command,
                NetworkCommand::Connect | NetworkCommand::Disconnect
            );
            let color = if item.destructive {
                danger()
            } else {
                foreground()
            };
            actions = actions.child(
                network_button(
                    &format!("network-button-{id}-{index}"),
                    &item.label,
                    chrome::network_icon(command),
                    color,
                    rem,
                )
                .disabled(power && self.form.switching.contains_key(&id))
                .on_press(move |s: &mut Window, tx: &mut Tx| s.network_command(id, command, tx)),
            );
        }
        stack()
            .key(format!("network-card-{id}"))
            .border(1., edge())
            .radius(0.375 * rem)
            .py(0.75 * rem + 1.)
            .px(0.25 * rem + 1.)
            .gap(0.375 * rem)
            .child(info)
            .child(actions)
    }
    fn preferences(&mut self, _: Value, _: &mut Tx) {
        self.invalidate_cards();
        self.load_media();
    }
    fn preference_controls(&self, mut body: El, section: Section, panel: &SettingsPanel) -> El {
        let rem = self.rem();
        for (index, control) in self
            .chat
            .controls
            .iter()
            .filter(|control| control.section == section)
            .enumerate()
        {
            let index = index + usize::from(section == Section::Interface);
            let mut buttons = options(index, &control.title, rem);
            for (i, item) in control.choices.iter().enumerate() {
                let change = item.change.clone();
                let key = format!("{}-{}", control.key, item.id);
                buttons = buttons.child(
                    choice(
                        &key,
                        &item.label,
                        item.id == control.selected,
                        rem,
                        i,
                        control.choices.len(),
                    )
                    .on_press(move |s: &mut Window| {
                        s.fetch(Call::Preferences(change.clone()), Self::preferences)
                    }),
                );
            }
            let mut group = setting(index, &control.title, &control.hint, rem).child(buttons);
            if control.key == "statusMessages" {
                group = group.child(example(panel, rem));
            }
            body = body.child(group);
        }
        body
    }
    fn size_index(&self) -> usize {
        self.settings["size"].as_u64().unwrap_or(1) as usize % SIZES.len()
    }
    pub fn mention_words(&self) -> El {
        let f = &self.form;
        let mut body = stack().child(nav("back", "Settings", Screen::Settings));
        for n in &self.chat.networks {
            body = body.child(hint(format!("{} · {}", n.name, n.nick)))
        }
        body = body
            .child(f.field("words", "Words or phrases, separated by commas", false))
            .child(
                group()
                    .child(
                        action("preview-words", "Preview").on_press(|s: &mut Window| {
                            s.fetch(Call::Matches(s.words()), Self::store)
                        }),
                    )
                    .child(action("save-words", "Save").on_press(|s: &mut Window| {
                        s.fetch(Call::SaveWords(s.words()), Self::finish)
                    })),
            );
        if f.data.is_object() {
            body = body.child(hint(format!(
                "{} matches in {} messages",
                f.data["count"], f.data["scanned"]
            )));
            for hit in items(&f.data["hits"]) {
                body = body.child(self.hit(&hit["message"]))
            }
        }
        body
    }
    pub fn password(&self) -> El {
        let f = &self.form;
        stack()
            .child(nav("back", "Settings", Screen::Settings))
            .child(f.field("current", "Current password", true))
            .child(f.field("new", "New password", true))
            .child(
                action("save-password", "Change password").on_press(|s: &mut Window| {
                    s.fetch(
                        Call::Password(s.form.get("current").into(), s.form.get("new").into()),
                        Self::finish,
                    )
                }),
            )
    }
    fn words(&self) -> Vec<String> {
        self.form
            .get("words")
            .split(',')
            .map(str::trim)
            .filter(|w| !w.is_empty())
            .map(str::to_owned)
            .collect()
    }
    pub fn rem(&self) -> f32 {
        SIZES[self.size_index()]
    }
    pub fn text_size(&self) -> f32 {
        layout::MESSAGE * self.rem()
    }
    pub fn indent(&self) -> f32 {
        (layout::GUTTER + layout::TIME + layout::NICK + 2. * layout::GAP) * self.rem()
    }
}

fn network_button(key: &str, title: &str, glyph: &'static rune::Icon, ink: Color, rem: f32) -> El {
    row()
        .key(key.to_owned())
        .label(title.to_owned())
        .role("button")
        .focusable(true)
        .cursor(Cursor::Pointer)
        .center()
        .h(2. * rem)
        .gap(0.375 * rem)
        .px(0.625 * rem)
        .radius(0.375 * rem)
        .hover(hover())
        .child(rune::icon(glyph, rem).color(ink))
        .child(
            text(title.to_owned())
                .color(ink)
                .font(
                    TextStyle::new(0.875 * rem, 500.).tracking(if cfg!(target_os = "macos") {
                        -0.008 * rem
                    } else {
                        -0.03 * rem
                    }),
                ),
        )
}

fn body_text(value: &str, size: f32, weight: f32, color: Color) -> El {
    label(value, size, weight, color)
        .font(TextStyle::new(size, weight).lh(size * layout::LINEHEIGHT))
}

fn title(value: &str, rem: f32) -> El {
    body_text(value, 1.125 * rem, 750., foreground())
}

fn setting(i: usize, name: &str, hint: &str, rem: f32) -> El {
    let mut group = col()
        .key(format!("setting-{i}"))
        .role("group")
        .label(name)
        .description(hint)
        .w_full()
        .padding(rem)
        .gap(0.75 * rem);
    if i > 0 {
        group = group.pt(rem + 1.).child(el().h(1.).fill(edge()).pin(
            Some(0.),
            Some(0.),
            None,
            Some(0.),
        ));
    }
    group
        .child(body_text(name, rem, 700., foreground()).w_full().wrap())
        .child(
            text(hint.to_owned())
                .color(dim())
                .font(
                    TextStyle::new(0.875 * rem, 400.)
                        .lh(0.875 * rem * layout::LINEHEIGHT)
                        .tracking(if cfg!(target_os = "macos") {
                            -0.01 * rem
                        } else {
                            -0.024 * rem
                        }),
                )
                .key(format!("setting-hint-{i}"))
                .w_full()
                .wrap(),
        )
}

fn options(i: usize, name: &str, rem: f32) -> El {
    row()
        .key(format!("setting-options-{i}"))
        .role("radiogroup")
        .label(name)
        .focus_group()
        .no_focus_follows()
        .w_full()
        .h(2.25 * rem)
}

fn choice(key: &str, name: &str, active: bool, rem: f32, i: usize, count: usize) -> El {
    let left = if i == 0 { 0.375 * rem } else { 0. };
    let right = if i + 1 == count { 0.375 * rem } else { 0. };
    let ink = if active {
        selection_ink()
    } else {
        foreground()
    };
    row()
        .key(key.to_owned())
        .role("radio")
        .corners([left, right, right, left])
        .checked(active)
        .label(name)
        .focusable(true)
        .focus_selected(active)
        .w(0.)
        .min_w(0.)
        .grow(1.)
        .h_full()
        .center()
        .border(1., edge())
        .cursor(Cursor::Pointer)
        .fill(if active { selection() } else { bg() })
        .hover(hover())
        .child(label(name, 0.875 * rem, 500., ink).min_w(0.).truncate())
}

fn example(panel: &SettingsPanel, rem: f32) -> El {
    let size = layout::MESSAGE * rem;
    let mut sample = col()
        .key("status-example")
        .w_full()
        .fill(mix(bg(), foreground(), 0.03))
        .border(1., edge())
        .radius(0.375 * rem)
        .pt(0.375 * rem + 1.)
        .pb(0.625 * rem + 1.)
        .px(0.75 * rem + 1.);
    for (i, line) in panel.example.iter().enumerate() {
        let key = format!("example-{i}");
        if line.nick.is_empty() {
            let mut event = row().w_full().py(1.);
            if line.folded {
                event = event.child(rune::icon(&chrome::RIGHT, 0.875 * rem).color(dim()));
            }
            sample = sample.child(
                event.child(
                    body_text(&line.text, 0.8125 * rem, 400., dim())
                        .key(key)
                        .min_w(0.)
                        .grow(1.)
                        .wrap(),
                ),
            );
        } else {
            sample = sample.child(
                col()
                    .w_full()
                    .pt(10.)
                    .pb(1.)
                    .child(
                        row()
                            .center_y()
                            .gap(0.5 * rem)
                            .child(body_text(&line.nick, size, 700., nick_color(&line.nick)))
                            .child(body_text(&line.time, 0.75 * rem, 400., dim())),
                    )
                    .child(
                        body_text(&line.text, size, 400., foreground())
                            .key(key)
                            .w_full()
                            .wrap(),
                    ),
            );
        }
    }
    sample
}
