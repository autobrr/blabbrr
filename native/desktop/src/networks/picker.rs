use super::*;
use blabbrr_core::TrackerPicker;
use rune::{Align, Side};
use settings::{feedback, settings_button};

impl Window {
    pub fn load_trackers(&mut self, data: Value, tx: &mut Tx) {
        self.form.trackers = blabbrr_core::Trackers::new(items(&data["presets"]));
        self.form.data = data;
        self.form.set("filter", "");
        tx.focus("filter", false);
    }

    pub(crate) fn tracker_picker(&self) -> TrackerPicker {
        let f = &self.form;
        f.trackers
            .picker(&self.chat, f.tracker.is_some(), f.get("filter"))
    }

    fn select_tracker(&mut self, index: usize, tx: &mut Tx) {
        if let Some(preset) = items(&self.form.data["presets"]).get(index) {
            self.choose(preset.clone(), tx);
        }
    }

    fn tracker_key(&mut self, key: PickerKey, tx: &mut Tx) {
        let Some(current) = self.form.tracker else {
            if key.opens_list() {
                self.form.tracker = Some(0);
            }
            return;
        };
        let choices = self.tracker_picker().choices;
        match key {
            PickerKey::Enter => {
                if let Some(&index) = choices.get(current) {
                    self.select_tracker(index, tx);
                }
            }
            PickerKey::Move(step) => {
                if let Some(next) = step.target(current, choices.len()) {
                    self.form.tracker = Some(next);
                    tx.instant();
                    tx.scroll_into_view_in("presets", format!("preset-{}", next + 1));
                }
            }
        }
    }

    pub fn tracker_drawer(&self, drawer: El, width: f32, w: f32, small: bool) -> El {
        let rem = self.rem();
        let picker = self.tracker_picker();
        let drawer = self.network_header(
            drawer.label(&picker.title),
            "setup-header",
            &picker.title,
            small,
            None,
        );
        if self.form.busy.is_some() {
            return drawer.child(
                hint(picker.loading)
                    .key("tracker-loading")
                    .role("status")
                    .padding(rem),
            );
        }
        if !self.form.data.is_object() {
            return drawer.child(
                stack()
                    .key("tracker-failed")
                    .padding(rem)
                    .child(feedback("tracker-error", &picker.error, rem))
                    .child(
                        settings_button("tracker-retry", &picker.retry, false, rem)
                            .on_press(|s: &mut Window| s.fetch(Call::Presets, Self::load_trackers)),
                    ),
            );
        }
        let custom = &self.form.data["custom"];
        let bar = col()
            .w_full()
            .padding(0.5 * rem)
            .pt(0.5 * rem + 1.)
            .border_sides(TOP_DIVIDER, edge())
            .child(
                shortcut(
                    "custom",
                    string(&custom["name"]),
                    string(&custom["network"]),
                    rem,
                )
                .on_press(|s: &mut Window, tx: &mut Tx| {
                    s.choose(s.form.data["custom"].clone(), tx)
                }),
            )
            .child(
                shortcut("soju", &picker.soju, &picker.detail, rem)
                    .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Soju, tx)),
            );
        let body = col()
            .w_full()
            .gap(0.375 * rem)
            .padding(rem)
            .child(
                label(&picker.label, 0.875 * rem, 500., foreground())
                    .key("tracker-label")
                    .w_full()
                    .h(0.875 * rem)
                    .on_press(|_: &mut Window, tx: &mut Tx| tx.focus("filter", false))
                    .tab_index(-1),
            )
            .child(self.tracker_field(&picker, width))
            .child(
                label(&picker.hint, 0.75 * rem, 400., dim())
                    .key("tracker-hint")
                    .w_full()
                    .font(TextStyle::new(0.75 * rem, 400.).lh(rem))
                    .wrap(),
            );
        let mut drawer = drawer.child(
            col()
                .key("drawer")
                .w_full()
                .scroll(ScrollSpec::default())
                .child(body)
                .child(bar),
        );
        if let Some(selected) = self.form.tracker {
            let field_width = w - 2. * rem - if small { 0. } else { 2. };
            drawer = drawer.child(self.tracker_list(picker, selected, field_width));
        }
        drawer
    }

    fn tracker_field(&self, picker: &TrackerPicker, width: f32) -> El {
        let rem = self.rem();
        let height = 2.5 * rem;
        let line_height = 1.25 * rem;
        let open = self.form.tracker.is_some();
        group()
            .key("tracker-field")
            .h(height)
            .pl(0.75 * rem + 1.)
            .pr(0.25 * rem + 1.)
            .gap(0.5 * rem)
            .radius(0.375 * rem)
            .border(1., edge())
            .focus_within_ring(3., 0., blue().alpha(0.5))
            .child(
                rune::icon(&chrome::FIND, rem)
                    .color(dim())
                    .tab_index(-1)
                    .on_press(|s: &mut Window, tx: &mut Tx| {
                        s.form.tracker.get_or_insert(0);
                        tx.focus("filter", false);
                    }),
            )
            .child(
                self.form
                    .picker_filter(&picker.label, Self::tracker_key)
                    .expanded(open)
                    .description(&picker.hint)
                    .placeholder(&picker.placeholder, dim())
                    .fill(Color::TRANSPARENT)
                    .font(
                        TextStyle::new(if width < 768. { rem } else { 0.875 * rem }, 400.)
                            .lh(line_height),
                    )
                    .h(height)
                    .py((height - line_height) / 2.)
                    .mr(0.25 * rem)
                    .on_input_change(|s: &mut Window, tx: &mut Tx| {
                        s.form.tracker = Some(0);
                        tx.scroll_to_instant("presets", 0., 0.);
                    })
                    .on_any_press(|s: &mut Window, button, p, _| {
                        if button == rune::PointerButton::Primary
                            && (0.0..p.w).contains(&p.x)
                            && (0.0..p.h).contains(&p.y)
                        {
                            s.form.tracker.get_or_insert(0);
                        }
                    }),
            )
            .child(
                chrome::button(
                    "reveal",
                    &picker.toggle,
                    if open { &chrome::UP } else { &chrome::DOWN },
                )
                .size(2. * rem, 2. * rem)
                .tab_index(-1)
                .on_press(move |s: &mut Window, tx: &mut Tx| {
                    s.form.tracker = (!open).then_some(0);
                    tx.focus("filter", false);
                }),
            )
            .on_focus_within_change(|s: &mut Window, focused, _| {
                if !focused {
                    s.form.tracker = None
                }
            })
    }

    fn tracker_list(&self, picker: TrackerPicker, selected: usize, width: f32) -> El {
        let rem = self.rem();
        let mut list = col()
            .key("presets")
            .role("listbox")
            .label(&picker.label)
            .w_full()
            .max_h(20. * rem)
            .padding(0.25 * rem)
            .scroll(ScrollSpec::default());
        if picker.choices.is_empty() {
            list =
                list.child(row().w_full().h(4.25 * rem).center().child(
                    label(picker.empty, 0.875 * rem, 400., foreground()).key("tracker-empty"),
                ));
        }
        for (i, index) in picker.choices.into_iter().enumerate() {
            let preset = &self.form.data["presets"][index];
            let active = selected == i;
            let name = string(&preset["name"]);
            list = list.child(
                group()
                    .key(format!("preset-{}", i + 1))
                    .role("option")
                    .label(name)
                    .focus_selected(active)
                    .h(2. * rem)
                    .px(0.5 * rem)
                    .radius(0.25 * rem)
                    .fill(if active { selection() } else { bg() })
                    .child(
                        label(
                            name,
                            0.875 * rem,
                            400.,
                            if active {
                                selection_ink()
                            } else {
                                foreground()
                            },
                        )
                        .min_w(0.)
                        .grow(1.)
                        .truncate(),
                    )
                    .child(label(string(&preset["network"]), 0.75 * rem, 400., dim()))
                    .on_pointer_move_local(move |s: &mut Window, _, tx| {
                        if s.form.tracker == Some(i) {
                            tx.live_only();
                        } else {
                            s.form.tracker = Some(i);
                            tx.instant();
                        }
                    })
                    .on_press(move |s: &mut Window, tx: &mut Tx| s.select_tracker(index, tx))
                    .tab_index(-1),
            );
        }
        col()
            .key("tracker-popup")
            .w(width)
            .padding(1.)
            .fill(bg())
            .border(1., edge())
            .radius(0.375 * rem)
            .anchored_fit("tracker-field", Side::Bottom, Align::Start, 4.)
            .anchored_margin(16.)
            .child(list)
    }
}

fn shortcut(key: &str, name: &str, detail: &str, rem: f32) -> El {
    group()
        .key(key.to_owned())
        .role("button")
        .label(name)
        .description(detail)
        .focusable(true)
        .h(2.25 * rem)
        .px(rem)
        .radius(0.375 * rem)
        .hover(hover())
        .cursor(Cursor::Pointer)
        .child(
            label(name, 0.875 * rem, 500., foreground())
                .min_w(0.)
                .grow(1.)
                .truncate(),
        )
        .child(label(detail, 0.75 * rem, 400., dim()))
}
