use super::*;
use blabbrr_core::{Appearance, ThemeMode};

#[derive(Default)]
pub struct Picker {
    font: Typeface,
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
        tx.instant();
        let due = tx.clock() + f64::from(layout::THEMEPREVIEWMS) / 1000.;
        self.due = Some(due);
        tx.wake_at(due);
    }
}

impl Window {
    pub fn open_picker(&mut self, tx: &mut Tx) {
        let id = string(&selected(&self.look)["id"]);
        self.form.picker.font = Typeface::selected(&self.look);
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
        self.wear(json!({"theme": id}));
        self.show(Screen::None, tx);
    }

    fn appearance_key(&mut self, key: PickerKey, tx: &mut Tx) {
        let picker = &mut self.form.picker;
        let Some(id) = picker.highlighted else {
            return;
        };
        match key {
            PickerKey::Enter => self.choose_theme(id, tx),
            PickerKey::Move(step) => {
                let Some(next) = picker
                    .matches
                    .iter()
                    .position(|t| t["id"] == id)
                    .and_then(|i| step.target(i, picker.matches.len()))
                else {
                    return;
                };
                let id = string(&picker.matches[next]["id"]);
                picker.highlight(Some(id), tx);
                tx.scroll_into_view_in("drawer", format!("theme-{id}"));
            }
        }
    }

    pub fn appearance_panel(&self, panel: &Appearance, width: f32, height: f32) -> El {
        let rem = self.rem();
        let picker = &self.form.picker;
        let font = picker.font;
        let wide = width >= layout::WIDE * 16.;
        let drawer = col()
            .key("panel-frame")
            .fill(bg())
            .role("dialog")
            .label(layout::THEME_TITLE)
            .on_key_preview(Window::key)
            .modal_tx(true, |s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx))
            .on_escape(|s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx));
        let (backdrop, drawer) = if wide {
            (
                row(),
                drawer
                    .w((layout::THEMEWIDTH * rem).min(width))
                    .h(height)
                    .pl(1.)
                    .border_sides([0., 0., 0., 1.], edge()),
            )
        } else {
            (
                col(),
                drawer
                    .w(width)
                    .h(layout::THEMEHEIGHT * height / 100.)
                    .corners([radius_xl(rem), radius_xl(rem), 0., 0.])
                    .pt(1.)
                    .border_sides(TOP_DIVIDER, edge()),
            )
        };
        let header = col()
            .key("appearance-header")
            .w_full()
            .padding(rem)
            .pb(rem + 1.)
            .child(
                text(layout::THEME_TITLE)
                    .color(foreground())
                    .key("appearance-title")
                    .w_full()
                    .font(font.style(rem, 600.).lh(1.45 * rem)),
            )
            .child(el().h(0.25 * rem))
            .child(
                text(layout::THEME_HINT)
                    .color(dim())
                    .key("appearance-intro")
                    .w_full()
                    .font(font.style(0.875 * rem, 400.).lh(1.25 * rem))
                    .wrap(),
            )
            .child(el().h(rem))
            .child(picker.modes(panel, rem, false))
            .child(el().h(0.75 * rem))
            .child(picker.details(panel, rem))
            .children(panel.scope.as_ref().map(|scope| {
                text(scope.clone())
                    .color(dim())
                    .key("quick-scope")
                    .w_full()
                    .pt(0.5 * rem)
                    .font(font.style(0.75 * rem, 400.).lh(rem))
                    .wrap()
            }))
            .border_sides(BOTTOM_DIVIDER, edge());
        let search = group()
            .key("appearance-search")
            .h(2.25 * rem)
            .px(0.75 * rem)
            .gap(0.5 * rem)
            .pb(1.)
            .child(rune::icon(&chrome::FIND, rem).color(dim()))
            .child(
                self.form
                    .picker_filter(layout::THEME_SEARCH, Self::appearance_key)
                    .on_input_change(Self::filter_themes)
                    .font(
                        font.style(if width < 768. { rem } else { 0.875 * rem }, 400.)
                            .lh(1.25 * rem),
                    )
                    .h(2.25 * rem - 1.)
                    .py((rem - 1.) * 0.5),
            )
            .border_sides(BOTTOM_DIVIDER, edge());
        let mut list = col().w_full().padding(0.25 * rem);
        if picker.matches.is_empty() {
            list = list.child(
                row().center().w_full().py(1.5 * rem).child(
                    font.label(layout::THEME_EMPTY, 0.875 * rem, 400., foreground())
                        .key("appearance-empty"),
                ),
            );
        }
        for &theme in &picker.matches {
            let active = picker.highlighted == Some(string(&theme["id"]));
            list = list.child(picker.option(theme, panel, active, rem));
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
                        font,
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

impl Picker {
    pub(super) fn modes(&self, panel: &Appearance, rem: f32, small: bool) -> El {
        let modes = &panel.modes;
        let mut row = chrome::radios("appearance-modes", layout::GROUP_SCHEME)
            .w_full()
            .h(8. * layout::SPACING * rem);
        for (i, button) in modes.buttons.iter().enumerate() {
            let (mode, icon, grow) = match button.id {
                ThemeMode::System => ("system", &chrome::SYSTEM, if small { 2.25 } else { 1.5 }),
                ThemeMode::Light => ("light", &chrome::LIGHT, 1.),
                ThemeMode::Dark => ("dark", &chrome::DARK, 1.),
            };
            let active = modes.selected == button.id;
            let mut item = chrome::Segment::Scheme(icon, self.font)
                .render(mode, &button.label, active, rem, i, modes.buttons.len())
                .disabled(modes.locked)
                .grow(grow);
            if small {
                item = item.px(0.).gap(0.25 * rem);
            }
            if !modes.locked {
                item = item.on_press(move |s: &mut Window| {
                    s.wear(json!({"mode": mode}));
                });
            }
            row = row.child(item);
        }
        row
    }

    pub(super) fn restriction(&self, panel: &Appearance, rem: f32) -> Option<El> {
        let text = panel.modes.restriction.as_ref()?;
        Some(
            self.font
                .label(text, 0.75 * rem, 400., dim())
                .key("scheme-restriction"),
        )
    }

    pub(super) fn details(&self, panel: &Appearance, rem: f32) -> El {
        let mut details = self.accents(panel, rem);
        if let Some(restriction) = self.restriction(panel, rem) {
            details = details.child(spacer()).child(restriction);
        }
        details
    }

    pub(super) fn accents(&self, panel: &Appearance, rem: f32) -> El {
        let mut details = group()
            .key("appearance-details")
            .clip_rounded(0.)
            .h(2.25 * rem)
            .gap(0.5 * rem)
            .px(0.125 * rem);
        let theme = entry(&panel.shown);
        let id = string(&theme["id"]);
        let variations = items(&theme["variations"]);
        if variations.is_empty() {
            details =
                details.child(
                    self.font
                        .label(layout::THEME_SINGLEACCENT, 0.75 * rem, 400., dim()),
                );
        }
        let mut accents = chrome::radios("appearance-accents", &panel.modes.accents).gap(0.5 * rem);
        for (index, v) in variations.iter().enumerate() {
            let variation = string(&v["id"]);
            let active = panel.variation.as_deref() == Some(variation);
            let color = parse(string(&v[&panel.scheme])).expect("accent colour");
            let corners = chrome::segment_corners(rem, index, variations.len());
            let mut button = chrome::radio(&format!("variation-{variation}"), variation, active)
                .help(variation)
                .cursor(Cursor::Pointer)
                .size(1.75 * rem, 1.75 * rem)
                .corners(corners)
                .fill(color)
                .on_press(move |s: &mut Window| {
                    if active {
                        return;
                    }
                    let accent = json!({ (id): variation });
                    if selected(&s.look)["id"] == id {
                        s.wear(json!({"variations": accent}));
                    } else {
                        s.wear(json!({"theme": id, "variations": accent}));
                    }
                });
            if active {
                for (spread, ink) in [(2., bg()), (4., ring())] {
                    let edge = Some(-spread);
                    button = button.child(
                        el().pin(edge, edge, edge, edge)
                            .corners(
                                corners
                                    .map(|radius| if radius > 0. { radius + spread } else { 0. }),
                            )
                            .border(2., ink),
                    );
                }
            }
            accents = accents.child(button);
        }
        if !variations.is_empty() {
            details = details.child(accents);
        }
        details
    }

    fn option(&self, theme: &'static Value, panel: &Appearance, active: bool, rem: f32) -> El {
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
            .radius(radius_sm(rem))
            .fill(if active { selection() } else { bg() })
            .on_pointer_move_local(move |s: &mut Window, _, tx| {
                s.form.picker.highlight(Some(id), tx)
            })
            .on_press(move |s: &mut Window, tx: &mut Tx| s.choose_theme(id, tx))
            .child(self.swatch(theme, &panel.swatch, rem))
            .child(
                col()
                    .grow(1.)
                    .min_w(0.)
                    .child(
                        text(name)
                            .color(if active {
                                selection_ink()
                            } else {
                                foreground()
                            })
                            .font(self.font.style(0.875 * rem, 500.).lh(1.25 * rem))
                            .truncate(),
                    )
                    .child(
                        text(string(&theme["description"]))
                            .color(dim())
                            .font(self.font.style(0.75 * rem, 400.).lh(rem))
                            .truncate(),
                    ),
            );
        if theme["scheme"] != "both" {
            item = item.child(self.font.label(
                format!("{} only", string(&theme["scheme"])),
                0.75 * rem,
                400.,
                dim(),
            ));
        }
        if panel.chosen == id {
            item = item.child(
                rune::icon(&chrome::CHECK, rem)
                    .color(dim())
                    .label(layout::THEME_INUSE),
            );
        }
        item
    }

    pub(super) fn swatch(&self, theme: &Value, scheme: &str, rem: f32) -> El {
        let swatches = &theme["swatch"];
        let colors = swatches
            .get(scheme)
            .or_else(|| swatches.get("light"))
            .unwrap_or(&swatches["dark"]);
        let color = |key: &str| parse(string(&colors[key])).expect("swatch colour");
        row()
            .key(format!("swatch-{}", string(&theme["id"])))
            .size(3. * rem, 2. * rem)
            .radius(radius_md(rem))
            .clip_rounded(radius_md(rem))
            .padding(1.)
            .border(1., edge())
            .fill(color("background"))
            .child(
                el().key("swatch-sidebar")
                    .w(0.75 * rem)
                    .h_full()
                    .fill(color("sidebar")),
            )
            .child(
                row()
                    .grow(1.)
                    .center()
                    .gap(0.25 * rem)
                    .child(
                        self.font
                            .label("Aa", 0.7 * rem, 600., color("foreground"))
                            .key("swatch-label"),
                    )
                    .child(
                        el().key("swatch-dot")
                            .size(0.375 * rem, 0.375 * rem)
                            .radius(rem)
                            .fill(color("primary")),
                    ),
            )
    }
}
