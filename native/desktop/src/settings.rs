use super::*;
mod appearance;
mod chips;
mod destinations;
pub use destinations::Editor as DestinationEditor;
mod notifications;
mod profile;
mod storage;
use blabbrr_core::{Network, NetworkCommand, SettingsPanel, SettingsView, TextSetting};
use chips::*;
use layout::{SIZES, Section, TEXT_LABELS};
pub(crate) use notifications::MUTE_SOUNDS;
pub use profile::AccountForm;

impl Window {
    pub fn settings_drawer(&self, drawer: El, width: f32, small: bool) -> El {
        let rem = self.rem();
        let Some(panel) = self.chat.settings_panel(
            self.form.section(),
            !small,
            self.size_index(),
            self.device_state(),
            self.form.example_time,
            &self.shown_look(),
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
                        s.choose_section(None);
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
            .border_sides(BOTTOM_DIVIDER, edge());
        let mut page = row().w_full().grow(1.).min_h(0.);
        let mut section_width = width - 2. * border;
        if panel.view != SettingsView::Section {
            let menu_width = (section_width * layout::SETTINGSNAVSHARE / 100.)
                .clamp(layout::SETTINGSNAVMIN * rem, layout::SETTINGSNAV * rem);
            page = page.child(self.settings_menu(&panel, menu_width));
            section_width -= menu_width;
        }
        if let Some(section) = panel.shown {
            let mut content = col().w_full().key("drawer-top");
            if panel.view == SettingsView::Split {
                content = content.child(title(&panel.heading, rem).pt(rem).px(rem));
            }
            if !self.form.error.is_empty()
                && self.overlay.is_none()
                && matches!(self.form.destination, DestinationEditor::Closed)
            {
                content = content.child(hint(&self.form.error).padding(rem));
            }
            content = content.child(self.section_body(section, &panel, section_width));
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

    fn settings_menu(&self, panel: &SettingsPanel, width: f32) -> El {
        let rem = self.rem();
        let split = panel.view == SettingsView::Split;
        let mut menu = col().w_full().padding(0.5 * rem).gap(0.125 * rem);
        for item in &panel.menu {
            let id = item.id;
            let glyph = match id {
                Section::Chat => &chrome::MESSAGES,
                Section::Appearance => &chrome::PALETTE,
                Section::Interface => &chrome::PANELS,
                Section::Notifications => &chrome::BELL,
                Section::Networks => &chrome::SERVER,
                Section::Uploads => &chrome::JUMP_UPLOADS,
                Section::Storage => &chrome::JUMP_STORAGE,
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
                .radius(radius_md(rem))
                .fill(if active {
                    blue().alpha(layout::SETTINGSCURRENT)
                } else {
                    Color::TRANSPARENT
                })
                .hover_fill(if active {
                    blue().alpha(layout::SETTINGSCURRENTHOVER)
                } else {
                    foreground().alpha(layout::HOVERALPHA)
                })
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
                s.choose_section(Some(id));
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
            .w(width)
            .h_full()
            .child(nav.min_w(0.).grow(1.))
            .child(el().w(1.).h_full().fill(edge()))
    }

    fn section_body(&self, section: Section, panel: &SettingsPanel, width: f32) -> El {
        let rem = self.rem();
        let mut body = stack().gap(0.);
        if section == Section::Networks {
            body = body.padding(rem).gap(0.75 * rem);
        }
        match section {
            Section::Uploads => {
                if let Some(destinations) = &panel.destinations {
                    body =
                        body.child(self.destination_settings(
                            destinations,
                            panel.view == SettingsView::Section,
                        ));
                }
                body = self.preference_controls(body, section, panel);
            }
            Section::Chat => {
                body = self.preference_controls(body, section, panel);
            }
            Section::Appearance => {
                let small = panel.view == SettingsView::Section;
                let inset = (0.5 * width - 8.5 * rem).clamp(0.375 * rem, rem);
                let room = width - 2. * inset;
                body = body
                    .children(self.previous_appearance().map(|group| group.px(inset)))
                    .children(
                        self.theme_settings(room)
                            .into_iter()
                            .map(|group| group.px(inset)),
                    )
                    .child(self.size_setting(&panel.text_setting, room).px(inset))
                    .children(self.font_setting(small, room).map(|group| group.px(inset)))
                    .children(self.share_setting().map(|group| group.px(inset)));
            }
            Section::Interface => {
                body = self.preference_controls(body, section, panel);
                body = body.child(self.close_setting());
                if titlebar::offered() {
                    body = body.child(self.titlebar_setting());
                }
            }
            Section::Notifications => {
                if let Some(alerts) = &panel.alerts {
                    body = self.notification_settings(alerts, panel);
                }
            }
            Section::Networks => {
                if self.chat.networks.is_empty() {
                    body = body.child(
                        body_text(layout::NETWORK_NONE, 0.875 * rem, 400., dim())
                            .w_full()
                            .wrap(),
                    );
                } else {
                    let mut cards = stack()
                        .key("network-list")
                        .role("list")
                        .label(layout::GROUP_NETWORKS)
                        .gap(0.5 * rem);
                    for network in &self.chat.networks {
                        cards = cards.child(
                            col()
                                .role("listitem")
                                .w_full()
                                .child(self.network_card(network)),
                        );
                    }
                    body = body.child(cards);
                }
                let add = network_button(
                    "network-button-add",
                    layout::TOOL_ADD,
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
            Section::Storage => {
                if let Some(storage) = &panel.storage {
                    body = self.storage_settings(storage);
                }
            }
            Section::Account => {
                if let Some(account) = &panel.account {
                    body = self.account_settings(account);
                }
            }
        }
        if let (
            Section::Chat | Section::Interface | Section::Notifications | Section::Uploads,
            Some(problem),
        ) = (section, &panel.problem)
        {
            body = body.child(feedback("preferences-error", problem, rem));
        }
        body
    }
    fn network_card(&self, network: &Network) -> El {
        let id = network.id;
        let rem = self.rem();
        let mut status = group()
            .key(format!("network-status-{id}"))
            .gap(0.375 * rem)
            .child(
                el().key(format!("network-phase-{id}"))
                    .size(0.55 * rem, 0.55 * rem)
                    .radius(rem)
                    .fill(networks::phase_dot_color(network.controls.dot, false)),
            )
            .child(
                body_text(&network.controls.status, 0.8125 * rem, 400., dim())
                    .key(format!("connection-{id}"))
                    .min_w(0.)
                    .grow(1.)
                    .wrap(),
            );
        if let Some(tooltip) = &network.controls.tooltip {
            status = status.help(tooltip.clone());
        }
        let info = col()
            .w_full()
            .px(0.5 * rem)
            .child(
                body_text(&network.name, rem, 700., foreground())
                    .key(format!("network-name-{id}"))
                    .role("heading")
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
            .role("article")
            .label(&network.name)
            .border(1., edge())
            .radius(radius_md(rem))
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
            let index = index + usize::from(section == Section::Notifications);
            let mut buttons = options(index, &control.title, rem);
            for (i, item) in control.choices.iter().enumerate() {
                let change = item.change.clone();
                let key = format!("{}-{}", control.key, item.id);
                buttons = buttons.child(
                    chrome::Segment::Preference
                        .render(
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
            if index == 0 && section == Section::Uploads && panel.destinations.is_some() {
                group = group.pt(rem + 1.).border_sides(TOP_DIVIDER, edge());
            }
            if control.key == "statusMessages" {
                group = group.child(example(panel, rem));
            } else if control.key == "linkPreviews" {
                for exceptions in &panel.exceptions {
                    group = group.child(preview_exceptions(exceptions, rem));
                }
            }
            body = body.child(group);
        }
        body
    }

    /// Lives on this device, so it sits apart from the preferences shared with the web client.
    fn close_setting(&self) -> El {
        device_choice(
            "tray",
            tray::TITLE,
            &tray::hint(self.tray_enabled(), self.tray.host),
            [tray::QUIT, &tray::keep()],
            self.tray_enabled(),
            self.rem(),
            Window::set_tray,
        )
    }
    fn titlebar_setting(&self) -> El {
        let chosen = titlebar::chosen(&self.settings);
        device_choice(
            "title-bar",
            titlebar::TITLE,
            titlebar::hint(chosen, self.own_titlebar),
            [titlebar::SYSTEM, titlebar::OWN],
            chosen,
            self.rem(),
            Window::set_titlebar,
        )
    }
    fn size_setting(&self, text: &TextSetting, room: f32) -> El {
        let rem = self.rem();
        let mut sizes = options(1, &text.title, rem);
        for (i, name) in TEXT_LABELS.iter().enumerate() {
            sizes = sizes.child(
                chrome::Segment::Preference
                    .render(
                        &format!("size-{i}"),
                        name,
                        i == self.size_index(),
                        rem,
                        i,
                        TEXT_LABELS.len(),
                    )
                    .px(0.125 * rem)
                    .on_press(move |s: &mut Window| {
                        s.wear(json!({"size": layout::SIZE_IDS[i]}));
                    }),
            );
        }
        let scopes = self.chat.appearance.scopes.as_ref();
        self.scoped(
            "1",
            &text.title,
            Some(&text.hint),
            scopes.map(|s| ("size", &s.size)),
            room,
        )
        .child(sizes)
    }
    fn size_index(&self) -> usize {
        size_index(&self.look)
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

fn size_index(look: &Value) -> usize {
    look["size"].as_u64().unwrap_or(layout::DEFAULT_SIZE) as usize % SIZES.len()
}

/// The text size a window opens with, before it has state to ask.
pub(super) fn rem_of(look: &Value) -> f32 {
    SIZES[size_index(look)]
}

/// A choice between two that this device keeps, keyed `key`, with `off` first.
fn device_choice(
    key: &str,
    title: &str,
    hint: &str,
    [off, on]: [&str; 2],
    chosen: bool,
    rem: f32,
    set: fn(&mut Window, bool),
) -> El {
    let mut choices = chrome::radios(&format!("{key}-options"), title)
        .w_full()
        .h(9. * layout::SPACING * rem);
    for (i, (value, name)) in [(false, off), (true, on)].into_iter().enumerate() {
        choices = choices.child(
            chrome::Segment::Preference
                .render(&format!("{key}-{value}"), name, value == chosen, rem, i, 2)
                .on_press(move |s: &mut Window| set(s, value)),
        );
    }
    described(
        titled(key, &format!("{key}-title"), true, title, rem),
        &format!("{key}-hint"),
        hint,
        rem,
    )
    .child(choices)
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
        .radius(radius_md(rem))
        .hover(hover())
        .child(rune::icon(glyph, rem).color(ink))
        .child(
            text(title.to_owned())
                .color(ink)
                .font(TextStyle::new(0.875 * rem, 500.)),
        )
}

pub(super) fn body_text(value: &str, size: f32, weight: f32, color: Color) -> El {
    label(value, size, weight, color)
        .font(TextStyle::new(size, weight).lh(size * layout::LINEHEIGHT))
}

pub(super) fn title(value: &str, rem: f32) -> El {
    body_text(value, 1.125 * rem, 750., foreground())
}

fn setting(i: usize, name: &str, hint: &str, rem: f32) -> El {
    described(
        setting_group(i, name, rem),
        &format!("setting-hint-{i}"),
        hint,
        rem,
    )
}

fn described(group: El, key: &str, hint: &str, rem: f32) -> El {
    group.description(hint).child(
        text(hint.to_owned())
            .color(dim())
            .font(TextStyle::new(0.875 * rem, 400.).lh(0.875 * rem * layout::LINEHEIGHT))
            .key(key.to_owned())
            .w_full()
            .wrap(),
    )
}

fn setting_group(i: usize, name: &str, rem: f32) -> El {
    titled(
        &format!("setting-{i}"),
        &format!("setting-title-{i}"),
        i > 0,
        name,
        rem,
    )
}

fn titled(key: &str, title: &str, divided: bool, name: &str, rem: f32) -> El {
    framed(key, divided, name, rem).child(heading(title, name, rem))
}

fn heading(key: &str, name: &str, rem: f32) -> El {
    body_text(name, rem, 700., foreground())
        .key(key.to_owned())
        .w_full()
        .wrap()
}

fn framed(key: &str, divided: bool, name: &str, rem: f32) -> El {
    let mut group = col()
        .key(key.to_owned())
        .role("group")
        .label(name)
        .w_full()
        .padding(rem)
        .gap(0.75 * rem);
    if divided {
        group = group.pt(rem + 1.).border_sides(TOP_DIVIDER, edge());
    }
    group
}

fn options(i: usize, name: &str, rem: f32) -> El {
    chrome::radios(&format!("setting-options-{i}"), name)
        .w_full()
        .h(9. * layout::SPACING * rem)
}

fn example(panel: &SettingsPanel, rem: f32) -> El {
    let size = layout::MESSAGE * rem;
    let mut sample = col()
        .key("status-example")
        .w_full()
        .fill(mix(bg(), foreground(), 0.03))
        .border(1., edge())
        .radius(radius_md(rem))
        .pt(0.375 * rem + 1.)
        .pb(0.625 * rem + 1.)
        .px(0.75 * rem + 1.);
    for (i, line) in panel.example.iter().enumerate() {
        let key = format!("example-{i}");
        if !line.marks.is_empty() {
            sample = sample.child(margin::sample(&line.marks));
            continue;
        }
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
                            .child(
                                timestamp(line.ts, rem, false).font(
                                    TextStyle::new(0.75 * rem, 400.)
                                        .lh(0.75 * rem * layout::LINEHEIGHT),
                                ),
                            ),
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

pub(super) fn feedback(key: &str, value: &str, rem: f32) -> El {
    body_text(value, 0.875 * rem, 400., danger_ink())
        .key(key.to_owned())
        .role("alert")
        .w_full()
        .wrap()
}

pub(super) fn destructive_button(key: &str, value: &str, rem: f32, dark: bool) -> El {
    button_base(key, value, Color::srgb(0xffffff), rem)
        .fill(if dark { danger().alpha(0.6) } else { danger() })
        .hover(danger())
}

pub(super) fn settings_button(key: &str, value: &str, primary: bool, rem: f32) -> El {
    let ink = if primary { bg() } else { foreground() };
    let mut button = button_base(key, value, ink, rem)
        .fill(if primary { blue() } else { panel() })
        .hover(if primary {
            mix(blue(), foreground(), 0.14)
        } else {
            hover()
        });
    if !primary {
        button = button.px(rem + 1.).border(1., edge());
    }
    button
}

pub(super) fn dimmed(control: El, disabled: bool) -> El {
    if disabled {
        control.disabled(true).opacity(0.5)
    } else {
        control
    }
}

pub(super) fn button_base(key: &str, value: &str, ink: Color, rem: f32) -> El {
    row()
        .key(key.to_owned())
        .role("button")
        .label(value.to_owned())
        .focusable(true)
        .cursor(Cursor::Pointer)
        .h(2.25 * rem)
        .px(rem)
        .center()
        .radius(radius_md(rem))
        .child(
            text(value.to_owned())
                .color(ink)
                .font(TextStyle::new(0.875 * rem, 500.)),
        )
}
