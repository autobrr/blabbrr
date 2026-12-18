use super::*;
use blabbrr_core::EmojiAction;

impl Window {
    pub(super) fn edit_emoji(&mut self, action: EmojiAction<'_>) -> bool {
        if self.chat.channel().is_none_or(|room| room.kind == "server") {
            return false;
        }
        let end = if matches!(action, EmojiAction::Insert { .. }) {
            self.draft.range().1
        } else {
            self.draft.focus
        };
        let Some(next) = self
            .chat
            .emoji_edit(&self.draft.text, end, action, &self.mentions.recent)
        else {
            return false;
        };
        self.reset_completion();
        self.chat.edited();
        if let Some(clean) = self.chat.guard_draft(&next.text) {
            self.draft = TextEdit::new(clean);
            return true;
        }
        self.draft.replace_text_recorded(next.text);
        self.draft.set_caret(next.before.len());
        if let Some(recent) = next.recent
            && self.mentions.recent != recent
        {
            self.mentions.recent = recent;
            self.settings["recentEmoji"] = json!(self.mentions.recent);
            self.persist();
        }
        true
    }

    pub(super) fn pick_suggestion(&mut self, base: &str, tx: &mut Tx) {
        self.edit_emoji(EmojiAction::Pick { base });
        tx.focus("composer", false);
    }

    fn insert_emoji(&mut self, base: &str, tx: &mut Tx) {
        let start = self.draft.text[..self.draft.range().0]
            .encode_utf16()
            .count();
        self.edit_emoji(EmojiAction::Insert { base, start });
        if tx.mods().shift {
            tx.focus("filter", false);
        } else {
            self.show(Screen::None, tx);
        }
    }

    pub(super) fn emoji_dialog(&self, width: f32, height: f32, sides: layout::SidePanels) -> El {
        let rem = self.rem();
        let Some(panel) = self.chat.emoji_picker(
            self.form.get("filter"),
            self.form.selected,
            &self.mentions.recent,
        ) else {
            return el();
        };
        let right = if sides.people == Placement::Dock {
            layout::PEOPLE * rem
        } else {
            0.
        };
        let small = width < layout::SPLIT * 16.;
        let right = if small {
            0.
        } else {
            right + (layout::GUTTER + 3.25) * rem
        };
        let w = if small {
            width
        } else {
            (25. * rem + 2.).min(width - right)
        };
        let bottom = if small { 0. } else { 4.25 * rem };
        let h = (if small {
            30.8125 * rem + 1.
        } else {
            26. * rem + 2.
        })
        .min(height - bottom);
        let tones = self.form.on("tones");
        let first = panel.items.first().map(|item| item.base.clone());
        let search = self
            .form
            .input("filter", "Search emoji", false)
            .min_w(0.)
            .flex_basis(0.)
            .grow(1.)
            .on_input_change(|s: &mut Window, tx| {
                s.form.set("tones", "");
                tx.scroll_to_instant("emoji-grid", 0., 0.);
            })
            .on_submit(move |s: &mut Window, tx: &mut Tx| {
                if let Some(base) = &first {
                    s.insert_emoji(base, tx);
                }
            });
        let tone = panel.tones.iter().find(|tone| tone.selected).unwrap();
        let header = row()
            .w_full()
            .center_y()
            .gap(0.25 * rem)
            .child(search)
            .child(
                button("emoji-tone", "Skin tone", &tone.glyph, tones, rem)
                    .w(2.5 * rem)
                    .on_press(|s: &mut Window| s.form.flip("tones")),
            )
            .child(chrome::close());
        let mut tabs = row().w_full().shrink_by(0.);
        if tones {
            for tone in &panel.tones {
                let id = tone.id;
                tabs = tabs.child(
                    button(
                        &format!("tone-{id}"),
                        &tone.label,
                        &tone.glyph,
                        tone.selected,
                        rem,
                    )
                    .grow(1.)
                    .on_press(move |s: &mut Window, tx: &mut Tx| {
                        s.fetch(Call::Preferences(json!({"emojiTone": id})), |_, _, _| {});
                        s.form.set("tones", "");
                        tx.focus("filter", false);
                    }),
                );
            }
        } else {
            for category in &panel.categories {
                let id = category.id;
                tabs = tabs.child(
                    button(
                        &format!("emoji-category-{id}"),
                        &category.label,
                        &category.icon,
                        category.selected,
                        rem,
                    )
                    .grow(1.)
                    .on_press(move |s: &mut Window, tx: &mut Tx| {
                        s.form.selected = id;
                        s.form.set("filter", "");
                        tx.scroll_to_instant("emoji-grid", 0., 0.);
                        tx.focus("filter", false);
                    }),
                );
            }
        }
        let grid = rune::memo(
            "emoji-grid",
            (
                self.form.get("filter"),
                self.form.selected,
                &self.mentions.recent,
                tone.id,
                style_key(rem),
                w.to_bits(),
            ),
            || {
                let mut grid = col()
                    .key("emoji-grid")
                    .w_full()
                    .grow(1.)
                    .min_h(0.)
                    .scroll(ScrollSpec::default());
                let inner = w - 1.5 * rem - 2.;
                let columns = ((inner / (2.75 * rem)) as usize).max(1);
                for (i, chunk) in panel.items.chunks(columns).enumerate() {
                    let mut line = row().w_full().shrink_by(0.);
                    for (j, item) in chunk.iter().enumerate() {
                        let base = item.base.clone();
                        let title = item.title.clone();
                        let describe = move |s: &mut Window, active: bool, _: &mut Tx| {
                            if active || s.form.get("emoji-hint") == title {
                                s.form.set("emoji-hint", if active { &title } else { "" });
                            }
                        };
                        line = line.child(
                            button(
                                &format!("emoji-{}", i * columns + j),
                                &item.title,
                                &item.glyph,
                                false,
                                1.25 * rem,
                            )
                            .size(inner / columns as f32, 2.75 * rem)
                            .on_hover_change(describe.clone())
                            .on_focus_change(describe)
                            .on_press(move |s: &mut Window, tx: &mut Tx| s.insert_emoji(&base, tx)),
                        );
                    }
                    grid = grid.child(line);
                }
                if panel.items.is_empty() {
                    grid = grid.child(hint(&panel.empty));
                }
                grid
            },
        );
        let mut popup = shadow_lg(col(), rem)
            .key("emoji-picker")
            .role("dialog")
            .label("Choose emoji")
            .modal_tx(true, |s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx))
            .on_escape(|s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx))
            .pin(None, None, Some(right), Some(bottom))
            .size(w, h)
            .padding(0.75 * rem + 1.)
            .gap(0.5 * rem)
            .fill(popover())
            .border(1., edge())
            .radius(radius_md(rem))
            .child(header)
            .child(tabs)
            .child(el().w_full().h(1.).fill(edge()))
            .child(label(&panel.heading, 0.875 * rem, 600., foreground()))
            .child(grid);
        if !small {
            let hint = self.form.get("emoji-hint");
            popup = popup.child(el().w_full().h(1.).fill(edge())).child(
                label(
                    if hint.is_empty() {
                        "Shift-click to add more than one emoji"
                    } else {
                        hint
                    },
                    0.875 * rem,
                    400.,
                    dim(),
                )
                .key("emoji-hint")
                .truncate(),
            );
        }
        popup
    }
}

fn button(key: &str, title: &str, glyph: &str, selected: bool, rem: f32) -> El {
    row()
        .key(key.to_owned())
        .label(title.to_owned())
        .role("button")
        .help(title.to_owned())
        .focusable(true)
        .cursor(Cursor::Pointer)
        .center()
        .radius(radius_md(rem))
        .h(2.75 * rem)
        .fill(if selected {
            selection()
        } else {
            Color::TRANSPARENT
        })
        .hover_fill(hover())
        .child(label(glyph, 1.125 * rem, 400., foreground()))
}
