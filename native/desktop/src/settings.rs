use super::*;

fn pref(key: &'static str, title: &str, value: Value) -> El {
    action(key, title).on_press(move |s: &mut Window| {
        s.fetch(Call::Preferences(json!({key:value})), Window::preferences)
    })
}

impl Window {
    fn local_setting(&self, key: &'static str, title: &str) -> El {
        let on = self.settings[key] == true;
        action(key, &format!("{}  {title}", if on { "✓" } else { "○" })).on_press(
            move |s: &mut Window| {
                s.settings[key] = json!(!on);
                s.version += 1;
                s.persist()
            },
        )
    }
    pub fn settings_view(&self) -> El {
        let f = &self.form;
        let mut body = stack();
        match self.screen {
            Screen::Themes => return self.themes(),
            Screen::Words => return self.mention_words(),
            Screen::Password => return self.password(),
            _ => {}
        }
        let section = match self.form.get("section") {
            "" => "Chat",
            value => value,
        };
        let mut menu = col().w(172.).gap(4.);
        for (name, glyph) in [
            ("Chat", &chrome::REPLY),
            ("Interface", &chrome::PANEL),
            ("Notifications", &chrome::AT),
            ("Networks", &chrome::PEOPLE),
            ("Account", &chrome::GEAR),
        ] {
            let selected = section == name;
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
        let prefs = &self.chat.preferences;
        body = body.child(label(section, 18., 650., foreground()).pb(8.));
        match section {
            "Chat" => {
                let mode = prefs["statusMessages"].as_str().unwrap_or("grouped");
                let mut modes = group();
                for (id, title, key) in [
                    ("grouped", "Group them", "group"),
                    ("each", "Show each", "statusMessages"),
                    ("hidden", "Hide", "hide"),
                ] {
                    modes = modes.child(
                        action(key, title)
                            .fill(if id == mode { tint() } else { panel() })
                            .on_press(move |s: &mut Window| {
                                s.fetch(
                                    Call::Preferences(json!({"statusMessages":id})),
                                    Self::preferences,
                                )
                            }),
                    )
                }
                body = body
                    .child(heading("Joins and leaves"))
                    .child(modes)
                    .child(self.preference("linkPreviews", "Link previews", false))
                    .child(f.field("never", "Never preview these sites", false))
                    .child(
                        action("save-sites", "Save exclusions").on_press(|s: &mut Window| {
                            let sites: Vec<_> = s
                                .form
                                .get("never")
                                .split(',')
                                .map(str::trim)
                                .filter(|v| !v.is_empty())
                                .collect();
                            s.fetch(
                                Call::Preferences(json!({"neverPreview":sites})),
                                Self::preferences,
                            )
                        }),
                    );
            }
            "Interface" => {
                let size = self.settings["size"].as_u64().unwrap_or(1) as usize % 4;
                let mut sizes = group();
                for (i, title) in ["Small", "Default", "Large", "Larger"]
                    .into_iter()
                    .enumerate()
                {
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
                let fold = prefs["networkClick"] == "fold";
                body = body
                    .child(nav("themes", "Theme", Screen::Themes))
                    .child(heading("Text size"))
                    .child(sizes)
                    .child(self.preference("networkIcons", "Network icons", true))
                    .child(self.preference("gatherMuted", "Group muted networks", true))
                    .child(pref(
                        "networkClick",
                        if fold {
                            "Network click · Fold"
                        } else {
                            "Network click · Server messages"
                        },
                        json!(if fold { "messages" } else { "fold" }),
                    ))
                    .child(self.local_setting("hideChannels", "Hide the channel list"))
                    .child(self.local_setting("hidePeople", "Hide the people list"));
            }
            "Notifications" => {
                body = body
                    .child(nav("words", "Mention words", Screen::Words))
                    .child(self.local_setting("notifications", "Desktop notifications"))
                    .child(self.local_setting("silent", "Silent"))
                    .child(self.local_setting("background", "Minimize on close"));
            }
            "Networks" => {
                for n in &self.chat.networks {
                    body = body.child(nav(
                        &format!("edit-{}", n.id),
                        &n.name,
                        Screen::Network(n.id),
                    ))
                }
                body = body.child(nav("add", "Add a network", Screen::Add))
            }
            _ => {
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
        row()
            .w_full()
            .gap(20.)
            .child(menu)
            .child(el().w(1.).h(505.).fill(edge()))
            .child(body.min_w(0.).grow(1.))
    }
    fn preferences(&mut self, _: Value, _: &mut Tx) {
        self.invalidate_cards();
        self.rebuild();
        self.load_media();
    }
    fn preference(&self, key: &'static str, title: &str, default: bool) -> El {
        let on = self.chat.preferences[key].as_bool().unwrap_or(default);
        pref(
            key,
            &format!("{}  {title}", if on { "✓" } else { "○" }),
            json!(!on),
        )
    }
    fn themes(&self) -> El {
        let mut body = stack()
            .child(nav("back", "Settings", Screen::Settings))
            .child(self.local_setting("light", "Light mode"));
        for theme in theme::catalog() {
            let id = string(&theme["id"]);
            let name = string(&theme["name"]);
            let selected = self.settings["theme"].as_str().unwrap_or("meridian") == id;
            let colors = &theme["swatch"][if self.settings["light"] == true {
                "light"
            } else {
                "dark"
            }];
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
    pub fn text_size(&self) -> f32 {
        [13., 15., 17., 19.][self.settings["size"].as_u64().unwrap_or(1) as usize % 4]
    }
}
