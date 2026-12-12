use super::*;
use layout::{SECTIONS, SIZES, Section, TEXT_LABELS};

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
                if key == "hidePeople" {
                    s.toggle_people();
                    return;
                }
                s.settings[key] = json!(!on);
                s.version += 1;
                s.persist()
            },
        )
    }
    pub fn settings_view(&self, width: f32) -> El {
        let mut body = stack();
        match self.screen {
            Screen::Themes => return self.themes(),
            Screen::Words => return self.mention_words(),
            Screen::Password => return self.password(),
            _ => {}
        }
        let &(section, title) = SECTIONS
            .iter()
            .find(|(_, name)| *name == self.form.get("section"))
            .unwrap_or(&SECTIONS[0]);
        let split = width >= layout::SPLIT * 16.;
        let mut menu = col().gap(4.);
        for &(id, name) in SECTIONS {
            let glyph = match id {
                Section::Chat => &chrome::MESSAGES,
                Section::Interface => &chrome::PANELS,
                Section::Notifications => &chrome::BELL,
                Section::Networks => &chrome::SERVER,
                Section::Account => &chrome::USER,
            };
            let selected = section == id;
            menu = menu.child(
                group()
                    .h(36.)
                    .px(9.)
                    .radius(7.)
                    .key(format!("section-{name}"))
                    .role("button")
                    .label(name)
                    .cursor(Cursor::Pointer)
                    .fill(if selected { tint() } else { bg() })
                    .hover(hover())
                    .child(rune::icon(glyph, 16.).color(if selected { blue() } else { dim() }))
                    .child(label(name, 14., 500., foreground()))
                    .on_press(move |s: &mut Window, tx: &mut Tx| {
                        s.form.set("section", name);
                        tx.scroll_to_instant("drawer", 0., 0.);
                    }),
            );
        }
        if !split {
            if self.form.get("section").is_empty() {
                return menu.w_full();
            }
            body = body.child(action("sections", "Back to Settings").on_press(
                |s: &mut Window, tx: &mut Tx| {
                    s.form.set("section", "");
                    tx.scroll_to_instant("drawer", 0., 0.);
                },
            ));
        }
        body = body.child(label(title, 18., 650., foreground()).pb(8.));
        match section {
            Section::Chat => {
                body = self.preference_controls(body, section);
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
                let size = self.settings["size"].as_u64().unwrap_or(1) as usize % SIZES.len();
                let mut sizes = group();
                for (i, title) in TEXT_LABELS.iter().copied().enumerate() {
                    sizes = sizes.child(
                        action(&format!("size-{i}"), title)
                            .fill(if i == size { tint() } else { panel() })
                            .on_press(move |s: &mut Window| {
                                s.settings["size"] = json!(i);
                                s.version += 1;
                                s.persist()
                            }),
                    )
                }
                body = body
                    .child(nav("themes", "Theme", Screen::Themes))
                    .child(heading("Text size"))
                    .child(sizes);
                body = self
                    .preference_controls(body, section)
                    .child(self.local_setting("hideChannels", "Hide the channel list"))
                    .child(self.local_setting("hidePeople", "Hide the people list"));
            }
            Section::Notifications => {
                body = body
                    .child(nav("words", "Mention words", Screen::Words))
                    .child(self.local_setting("notifications", "Desktop notifications"))
                    .child(self.local_setting("silent", "Silent"))
                    .child(self.local_setting("background", "Minimize on close"));
            }
            Section::Networks => {
                for n in &self.chat.networks {
                    let id = n.id;
                    let stopped = n.controls.stopped;
                    body = body.child(
                        stack()
                            .key(format!("settings-network-{id}"))
                            .border(1., edge())
                            .radius(8.)
                            .padding(12.)
                            .child(heading(&n.name))
                            .child(hint(&n.controls.status))
                            .child(
                                group()
                                    .flex_wrap()
                                    .child(nav(&format!("edit-{id}"), "Edit", Screen::Network(id)))
                                    .child(
                                        action(&format!("power-{id}"), &n.controls.power)
                                            .disabled(self.form.busy.is_some())
                                            .on_press(move |s: &mut Window| {
                                                s.fetch(Call::Connect(id, stopped), Self::store)
                                            }),
                                    )
                                    .child(nav(
                                        &format!("remove-{id}"),
                                        "Remove",
                                        Screen::Remove(id),
                                    )),
                            ),
                    )
                }
                body = body.child(nav("add", "Add a network", Screen::Add))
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
        if !split {
            return body.w_full();
        }
        row()
            .w_full()
            .gap(20.)
            .child(menu.w(172.))
            .child(el().w(1.).h(505.).fill(edge()))
            .child(body.min_w(0.).grow(1.))
    }
    fn preferences(&mut self, _: Value, _: &mut Tx) {
        self.invalidate_cards();
        self.load_media();
    }
    fn preference_controls(&self, mut body: El, section: Section) -> El {
        for control in self
            .chat
            .controls
            .iter()
            .filter(|control| control.section == section)
        {
            let mut options = group().gap(3.);
            for choice in &control.choices {
                let change = choice.change.clone();
                let key = format!("{}-{}", control.key, choice.id);
                options = options.child(
                    action(&key, &choice.label)
                        .fill(if choice.id == control.selected {
                            tint()
                        } else {
                            panel()
                        })
                        .on_press(move |s: &mut Window| {
                            s.fetch(Call::Preferences(change.clone()), Self::preferences)
                        }),
                );
            }
            body = body
                .child(heading(&control.title))
                .child(hint(&control.hint))
                .child(options);
        }
        body
    }
    fn themes(&self) -> El {
        let mut modes = group();
        for (key, title, value) in [
            ("system", "System", Value::Null),
            ("light", "Light", json!(true)),
            ("dark", "Dark", json!(false)),
        ] {
            modes = modes.child(
                action(key, title)
                    .fill(if self.settings["light"] == value {
                        tint()
                    } else {
                        panel()
                    })
                    .on_press(move |s: &mut Window| {
                        s.settings["light"] = value.clone();
                        s.version += 1;
                        s.persist();
                    }),
            );
        }
        let mut body = stack()
            .child(nav("back", "Settings", Screen::Settings))
            .child(modes);
        for theme in theme::catalog() {
            let id = string(&theme["id"]);
            let name = string(&theme["name"]);
            let selected = theme::selected(&self.settings)["id"] == id;
            let colors = &theme["swatch"][theme::scheme(theme)];
            let mut choice = group()
                .key(format!("theme-{id}"))
                .h(36.)
                .px(10.)
                .radius(8.)
                .hover(hover())
                .cursor(Cursor::Pointer)
                .child(label(
                    name,
                    14.,
                    550.,
                    if selected { blue() } else { foreground() },
                ))
                .child(spacer());
            for key in ["background", "foreground", "primary"] {
                if let Some(color) = theme::parse(string(&colors[key])) {
                    choice = choice.child(el().size(16., 16.).radius(8.).fill(color))
                }
            }
            body = body.child(choice.on_press(move |s: &mut Window| {
                s.settings["theme"] = json!(id);
                s.version += 1;
                s.persist()
            }));
            if selected {
                let mut swatches = group();
                for v in items(&theme["variations"]) {
                    let variation = string(&v["id"]);
                    if let Some(color) = theme::parse(string(&v[theme::scheme(theme)])) {
                        swatches = swatches.child(
                            el().key(format!("variation-{variation}"))
                                .label(variation.to_owned())
                                .role("button")
                                .cursor(Cursor::Pointer)
                                .size(21., 21.)
                                .radius(11.)
                                .fill(color)
                                .on_press(move |s: &mut Window| {
                                    s.settings["variations"][id] = json!(variation);
                                    s.version += 1;
                                    s.persist();
                                }),
                        );
                    }
                }
                if !items(&theme["variations"]).is_empty() {
                    body = body.child(swatches)
                }
            }
        }
        body
    }
    fn mention_words(&self) -> El {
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
    fn password(&self) -> El {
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
        SIZES[self.settings["size"].as_u64().unwrap_or(1) as usize % SIZES.len()]
    }
    pub fn text_size(&self) -> f32 {
        layout::MESSAGE * self.rem()
    }
    pub fn indent(&self) -> f32 {
        (layout::GUTTER + layout::TIME + layout::NICK + 2. * layout::GAP) * self.rem()
    }
}
