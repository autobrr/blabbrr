use super::*;
use crate::appearance::Picker;

impl Window {
    pub(super) fn shown_look(&self) -> Value {
        json!({"theme": selected(&self.look)["id"], "font": self.chat_font_id()})
    }

    fn chat_font_id(&self) -> &str {
        string(&self.look["chatFont"])
    }

    pub(super) fn previous_appearance(&self) -> Option<El> {
        let rem = self.rem();
        let offer = self.chat.appearance.offer.as_ref()?;
        let mut actions = row().w_full().gap(0.5 * rem);
        for action in &offer.actions {
            let answer = action.answer;
            let primary = answer == blabbrr_core::AppearanceAnswer::Keep;
            let button = settings_button(gate::offer_key(answer), &action.label, primary, rem)
                .on_press(move |s: &mut Window, tx: &mut Tx| {
                    s.answer_appearance(answer, tx);
                    tx.focus("choose-theme", false);
                });
            actions = actions.child(button.w(0.).grow(1.));
        }
        let group = titled(
            "setting-offer",
            "setting-title-offer",
            false,
            &offer.title,
            rem,
        );
        Some(described(group, "setting-hint-offer", &offer.hint, rem).child(actions))
    }

    pub(super) fn share_setting(&self) -> Option<El> {
        let rem = self.rem();
        let share = self.chat.appearance.share.as_ref()?;
        let mut group = setting(3, &share.title, &share.hint, rem);
        if let Some(status) = &share.status {
            group = group.child(
                body_text(status, 0.875 * rem, 400., dim())
                    .key("share-status")
                    .role("status")
                    .w_full()
                    .wrap(),
            );
        }
        if let Some(problem) = &share.problem {
            group = group.child(super::feedback("share-problem", problem, rem));
        }
        Some(group.children(share.action.as_ref().map(|action| {
            settings_button("share-appearance", action, false, rem)
                .w_full()
                .aria_disabled(share.busy)
                .on_press(|s: &mut Window, tx: &mut Tx| {
                    s.receive(Event::Input(json!({"op":"shareAppearance"}).into()), tx);
                })
        })))
    }

    pub(super) fn theme_setting(&self, small: bool) -> El {
        let rem = self.rem();
        let theme = selected(&self.look);
        let name = string(&theme["name"]);
        let picker = Picker::default();
        let mut group = titled(
            "setting-0",
            "setting-title-0",
            self.chat.appearance.offer.is_some(),
            layout::THEME_THEME,
            rem,
        );
        let Some(panel) = self.chat.appearance(&self.look, None, theme::system_dark()) else {
            return group;
        };
        let words = col()
            .min_w(0.)
            .grow(1.)
            .child(
                text(name)
                    .color(foreground())
                    .font(TextStyle::new(0.875 * rem, 500.).lh(1.25 * rem))
                    .truncate(),
            )
            .child(
                text(layout::TOOL_THEMES)
                    .color(dim())
                    .font(TextStyle::new(0.75 * rem, 400.).lh(rem))
                    .truncate(),
            );
        group = group.child(
            super::group()
                .key("choose-theme")
                .role("button")
                .label(format!("{name} {}", layout::TOOL_THEMES))
                .focusable(true)
                .cursor(Cursor::Pointer)
                .gap(0.75 * rem)
                .px(0.75 * rem + 1.)
                .py(0.5 * rem + 1.)
                .radius(radius_md(rem))
                .border(1., edge())
                .hover(hover())
                .child(picker.swatch(theme, &panel.scheme, rem))
                .child(words)
                .child(rune::icon(&chrome::RIGHT, rem).color(dim()))
                .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Themes, tx)),
        );
        group = group.child(picker.modes(&panel, rem, small));
        if panel.variation.is_some() || panel.modes.locked {
            group = group.child(picker.details(&panel, rem));
        }
        group
    }

    pub(super) fn font_setting(&self, small: bool) -> Option<El> {
        let rem = self.rem();
        let panel = self.chat.chat_font(
            self.chat_font_id(),
            self.form.font_trial.as_deref(),
            self.form.example_time,
        )?;
        let gap = 1.5 * layout::SPACING * rem;
        let mut choices = chrome::radios("setting-options-2", layout::FONT_TITLE)
            .flex_wrap()
            .w_full()
            .gaps(gap, gap);
        for pair in panel.choices.chunks(2) {
            let mut line = row().w_full().h(9. * layout::SPACING * rem).gap(gap);
            for choice in pair {
                let id = choice.id.clone();
                line = line.child(
                    chrome::Segment::Preference
                        .render(
                            &format!("font-{id}"),
                            &choice.label,
                            id == panel.selected,
                            rem,
                            0,
                            1,
                        )
                        .px(0.125 * rem)
                        .on_press(move |s: &mut Window, tx: &mut Tx| {
                            tx.scroll_into_view("font-keep");
                            s.form.font_trial = Some(id.clone());
                            s.version += 1;
                        }),
                );
            }
            choices = choices.child(line);
        }
        let font = Typeface::chat(&panel.shown);
        let mut preview = col()
            .key("font-preview")
            .w_full()
            .max_h(18. * rem)
            .clip_rounded(radius_md(rem))
            .inert()
            .fill(mix(bg(), foreground(), 0.03))
            .border(1., edge())
            .radius(radius_md(rem))
            .pt(0.375 * rem + 1.)
            .pb(0.625 * rem + 1.)
            .px(1.);
        let still = media::Device {
            reduced_motion: true,
            touch: false,
        };
        for row in &panel.rows {
            let m = &panel.lines[row.first];
            preview = preview.child(plain_line(self, m, row, true, still, font));
        }
        let saved = panel.saved.clone();
        let chosen = panel.selected.clone();
        let cancel = settings_button("font-cancel", layout::FONT_CANCEL, false, rem)
            .disabled(!panel.trying)
            .on_press(move |s: &mut Window, tx: &mut Tx| {
                s.form.font_trial = None;
                s.version += 1;
                tx.focus(format!("font-{saved}"), false);
            });
        let keep = settings_button("font-keep", &panel.keep, true, rem)
            .disabled(!panel.ready)
            .on_press(move |s: &mut Window, tx: &mut Tx| {
                s.form.font_trial = None;
                s.wear(json!({"font": chosen}));
                tx.focus(format!("font-{chosen}"), false);
            });
        let action = |item: El| {
            if small { item.w(0.).grow(1.) } else { item }
        };
        let actions = row()
            .w_full()
            .justify_end()
            .gap(0.5 * rem)
            .child(action(cancel))
            .child(action(keep));
        Some(
            setting(2, layout::FONT_TITLE, layout::FONT_HINT, rem)
                .child(choices)
                .child(preview)
                .child(actions),
        )
    }
}
