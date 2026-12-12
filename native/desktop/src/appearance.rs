use super::*;
use blabbrr_core::{Appearance, ThemeMode};

#[derive(Default)]
pub struct Picker {
    matches: Vec<&'static Value>,
    highlighted: Option<&'static str>,
    pub preview: Option<&'static str>,
    due: Option<f64>,
}

impl Picker {
    fn highlight(&mut self, id: Option<&'static str>, tx: &mut Tx) {
        if self.highlighted == id {
            return;
        }
        self.highlighted = id;
        let due = tx.clock() + f64::from(layout::THEMEPREVIEWMS) / 1000.;
        self.due = Some(due);
        tx.wake_at(due);
    }
}

impl Window {
    pub fn open_picker(&mut self, tx: &mut Tx) {
        let id = string(&selected(&self.settings)["id"]);
        self.form.picker.matches = catalog().iter().collect();
        self.form.picker.highlighted = Some(id);
        tx.focus("filter", false);
        tx.scroll_into_view(format!("theme-{id}"));
    }

    fn filter_themes(&mut self, tx: &mut Tx) {
        let ids = self.chat.themes(self.form.get("filter"));
        let picker = &mut self.form.picker;
        picker.matches = ids.iter().map(|id| entry(id)).collect();
        let first = picker.matches.first().map(|t| string(&t["id"]));
        picker.highlight(first, tx);
        tx.scroll_to_instant("drawer", 0., 0.);
    }

    pub fn poll_preview(&mut self, now: f64, tx: &mut Tx) -> bool {
        let picker = &mut self.form.picker;
        let Some(due) = picker.due else { return false };
        if now < due {
            tx.wake_at(due);
            return false;
        }
        picker.due = None;
        picker.preview = picker.highlighted;
        self.version += 1;
        true
    }

    fn choose_theme(&mut self, id: &str, tx: &mut Tx) {
        self.settings["theme"] = json!(id);
        self.version += 1;
        self.persist();
        self.show(Screen::None, tx);
    }

    pub fn appearance_key(&mut self, ev: &KeyEvent, tx: &mut Tx) -> bool {
        let picker = &mut self.form.picker;
        let Some(id) = picker.highlighted else {
            return false;
        };
        match ev.key {
            Key::Enter => self.choose_theme(id, tx),
            Key::Down | Key::Up => {
                let n = picker.matches.len();
                let Some(i) = picker.matches.iter().position(|t| t["id"] == id) else {
                    return false;
                };
                let next = (i + if ev.key == Key::Up { n - 1 } else { 1 }) % n;
                let id = string(&picker.matches[next]["id"]);
                picker.highlight(Some(id), tx);
                tx.scroll_into_view(format!("theme-{id}"));
            }
            _ => return false,
        }
        true
    }

    pub fn appearance_panel(&self, panel: &Appearance, width: f32, height: f32) -> El {
        let rem = self.rem();
        let wide = width >= layout::WIDE * 16.;
        let drawer = col()
            .key("panel-frame")
            .fill(bg())
            .role("dialog")
            .label(layout::THEME_TITLE)
            .on_key_preview(move |s: &mut Window, ev: &KeyEvent, tx: &mut Tx| s.key(ev, tx, width))
            .modal_tx(true, |s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx))
            .on_escape(|s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx));
        let (backdrop, drawer) = if wide {
            (
                row(),
                drawer
                    .w((layout::THEMEWIDTH * rem).min(width))
                    .h(height)
                    .pl(1.)
                    .child(
                        el().w(1.)
                            .fill(edge())
                            .pin(Some(0.), None, Some(0.), Some(0.)),
                    ),
            )
        } else {
            (
                col(),
                drawer
                    .w(width)
                    .h(layout::THEMEHEIGHT * height / 100.)
                    .pt(1.)
                    .child(
                        el().h(1.)
                            .fill(edge())
                            .pin(Some(0.), Some(0.), None, Some(0.)),
                    ),
            )
        };
        let header = col()
            .key("appearance-header")
            .w_full()
            .padding(rem)
            .pb(rem + 1.)
            .child(
                label(layout::THEME_TITLE, rem, 600., foreground())
                    .key("appearance-title")
                    .w_full()
                    .font(TextStyle::new(rem, 600.).lh(1.45 * rem)),
            )
            .child(el().h(0.25 * rem))
            .child(
                label(layout::THEME_HINT, 0.875 * rem, 400., dim())
                    .key("appearance-intro")
                    .w_full()
                    .font(TextStyle::new(0.875 * rem, 400.).lh(1.25 * rem))
                    .wrap(),
            )
            .child(el().h(rem))
            .child(modes(panel, rem))
            .child(el().h(0.75 * rem))
            .child(details(panel, rem))
            .child(rule());
        let search = group()
            .key("appearance-search")
            .h(2.25 * rem)
            .px(0.75 * rem)
            .gap(0.5 * rem)
            .pb(1.)
            .child(rune::icon(&chrome::FIND, rem).color(dim()))
            .child(
                self.filter(layout::THEME_SEARCH)
                    .on_input_change(Self::filter_themes)
                    .role("combobox")
                    .font(
                        TextStyle::new(if width < 768. { rem } else { 0.875 * rem }, 400.)
                            .lh(1.25 * rem),
                    )
                    .h(2.25 * rem - 1.)
                    .py(0.),
            )
            .child(rule());
        let mut list = col().w_full().padding(0.25 * rem);
        if self.form.picker.matches.is_empty() {
            list = list.child(row().center().w_full().py(1.5 * rem).child(
                label(layout::THEME_EMPTY, 0.875 * rem, 400., foreground()).key("appearance-empty"),
            ));
        }
        for &theme in &self.form.picker.matches {
            let active = self.form.picker.highlighted == Some(string(&theme["id"]));
            list = list.child(option(theme, panel, active, rem));
        }
        let results = col()
            .key("drawer")
            .role("listbox")
            .w_full()
            .min_h(0.)
            .grow(1.)
            .scroll(ScrollSpec::default())
            .child(list);
        backdrop
            .key("backdrop")
            .pin(Some(0.), Some(0.), Some(0.), Some(0.))
            .justify_end()
            .child(
                drawer
                    .child(header)
                    .child(search)
                    .child(results)
                    .child(key_hints(
                        "appearance-footer",
                        layout::APPEARANCE_KEYS,
                        rem,
                        2.5 * rem,
                    )),
            )
    }
}

fn entry(id: &str) -> &'static Value {
    catalog()
        .iter()
        .find(|t| t["id"] == id)
        .expect("shared theme")
}

fn rule() -> El {
    el().h(1.)
        .fill(edge())
        .pin(None, Some(0.), Some(0.), Some(0.))
}

fn modes(panel: &Appearance, rem: f32) -> El {
    let modes = &panel.modes;
    let mut row = chrome::radios("appearance-modes", layout::GROUP_SCHEME)
        .w_full()
        .h(2. * rem);
    for button in &modes.buttons {
        let (key, icon, value, grow) = match button.id {
            ThemeMode::System => ("system", &chrome::SYSTEM, Value::Null, 1.5),
            ThemeMode::Light => ("light", &chrome::LIGHT, json!(true), 1.),
            ThemeMode::Dark => ("dark", &chrome::DARK, json!(false), 1.),
        };
        let active = modes.selected == button.id;
        let ink = if modes.locked {
            dim()
        } else if active {
            selection_ink()
        } else {
            foreground()
        };
        let mut item = chrome::radio(key, &button.label, active)
            .disabled(modes.locked)
            .w(0.)
            .grow(grow)
            .h_full()
            .center()
            .gap(0.375 * rem)
            .border(1., edge())
            .fill(if active { selection() } else { bg() })
            .child(rune::icon(icon, rem).color(ink))
            .child(
                label(&button.label, 0.875 * rem, 500., ink)
                    .min_w(0.)
                    .truncate(),
            );
        if !modes.locked {
            item = item
                .cursor(Cursor::Pointer)
                .hover(hover())
                .on_press(move |s: &mut Window| {
                    s.settings["light"] = value.clone();
                    s.version += 1;
                    s.persist();
                });
        }
        row = row.child(item);
    }
    row
}

fn details(panel: &Appearance, rem: f32) -> El {
    let mut details = group()
        .key("appearance-details")
        .h(2.25 * rem)
        .gap(0.5 * rem)
        .px(0.125 * rem);
    let theme = entry(&panel.shown);
    let id = string(&theme["id"]);
    let variations = items(&theme["variations"]);
    if variations.is_empty() {
        details = details.child(label(layout::THEME_SINGLEACCENT, 0.75 * rem, 400., dim()));
    }
    let mut accents = chrome::radios("appearance-accents", &panel.modes.accents).gap(0.5 * rem);
    for v in variations {
        let variation = string(&v["id"]);
        let active = panel.variation.as_deref() == Some(variation);
        let color = parse(string(&v[&panel.scheme])).expect("accent colour");
        accents = accents.child(
            chrome::radio(&format!("variation-{variation}"), variation, active)
                .help(variation)
                .cursor(Cursor::Pointer)
                .size(1.75 * rem, 1.75 * rem)
                .radius(rem)
                .fill(color)
                .border(2., if active { blue() } else { color })
                .on_press(move |s: &mut Window| {
                    s.settings["theme"] = json!(id);
                    s.settings["variations"][id] = json!(variation);
                    s.version += 1;
                    s.persist();
                }),
        );
    }
    if !variations.is_empty() {
        details = details.child(accents);
    }
    if let Some(text) = &panel.modes.restriction {
        details = details
            .child(spacer())
            .child(label(text, 0.75 * rem, 400., dim()));
    }
    details
}

fn option(theme: &'static Value, panel: &Appearance, active: bool, rem: f32) -> El {
    let id = string(&theme["id"]);
    let name = string(&theme["name"]);
    let mut item = group()
        .key(format!("theme-{id}"))
        .label(name)
        .role("option")
        .focus_selected(active)
        .h(3.25 * rem)
        .px(0.5 * rem)
        .gap(0.75 * rem)
        .radius(0.25 * rem)
        .fill(if active { selection() } else { bg() })
        .on_pointer_move_local(move |s: &mut Window, _, tx| s.form.picker.highlight(Some(id), tx))
        .on_press(move |s: &mut Window, tx: &mut Tx| s.choose_theme(id, tx))
        .child(swatch(theme, &panel.swatch, rem))
        .child(
            col()
                .grow(1.)
                .min_w(0.)
                .child(
                    label(
                        name,
                        0.875 * rem,
                        500.,
                        if active {
                            selection_ink()
                        } else {
                            foreground()
                        },
                    )
                    .font(TextStyle::new(0.875 * rem, 500.).lh(1.25 * rem))
                    .truncate(),
                )
                .child(
                    label(string(&theme["description"]), 0.75 * rem, 400., dim())
                        .font(TextStyle::new(0.75 * rem, 400.).lh(rem))
                        .truncate(),
                ),
        );
    if theme["scheme"] != "both" {
        item = item.child(label(
            format!("{} only", string(&theme["scheme"])),
            0.75 * rem,
            400.,
            dim(),
        ));
    }
    if panel.chosen == id {
        item = item.child(
            rune::icon(&chrome::CHECK, rem)
                .color(foreground())
                .label(layout::THEME_INUSE),
        );
    }
    item
}

fn swatch(theme: &Value, scheme: &str, rem: f32) -> El {
    let swatches = &theme["swatch"];
    let colors = swatches
        .get(scheme)
        .or_else(|| swatches.get("light"))
        .unwrap_or(&swatches["dark"]);
    let color = |key: &str| parse(string(&colors[key])).expect("swatch colour");
    row()
        .key(format!("swatch-{}", string(&theme["id"])))
        .size(3. * rem, 2. * rem)
        .radius(0.375 * rem)
        .border(1., edge())
        .fill(color("background"))
        .child(el().w(0.75 * rem).h_full().fill(color("sidebar")))
        .child(
            row()
                .grow(1.)
                .center()
                .gap(0.25 * rem)
                .child(label("Aa", 0.7 * rem, 600., color("foreground")))
                .child(
                    el().size(0.375 * rem, 0.375 * rem)
                        .radius(rem)
                        .fill(color("primary")),
                ),
        )
}
