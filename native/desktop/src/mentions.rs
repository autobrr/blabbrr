use super::*;
use blabbrr_core::{MentionAction, MentionOption, MentionPanel, MentionPoint};
use rune::{Anim, Curve, Easing, Transition};

impl Window {
    pub(super) fn suggestions(&self) -> Option<MentionPanel> {
        if !self.draft.focused || self.draft.preedit().is_some() || self.screen != Screen::None {
            return None;
        }
        self.chat
            .mentions(&self.draft.text, self.draft.focus, &self.mentions)
    }

    pub(super) fn steer_mention(&mut self, event: &KeyEvent, tx: &mut Tx) -> bool {
        let key = match event.key {
            Key::Up => "ArrowUp",
            Key::Down => "ArrowDown",
            Key::Escape => "Escape",
            Key::Enter => "Enter",
            Key::Tab => "Tab",
            _ => return false,
        };
        let Some(action) = self.chat.mention_key(
            &self.draft.text,
            self.draft.focus,
            &self.mentions,
            key,
            event.mods == rune::Mods::default(),
        ) else {
            return false;
        };
        match action {
            MentionAction::Dismiss => {
                self.mentions.dismissed = self
                    .chat
                    .mention_trigger(&self.draft.text, self.draft.focus)
            }
            MentionAction::Point(point) => {
                tx.scroll_into_view(format!("complete-{}", point.index));
                self.mentions.point = Some(point);
                tx.instant();
            }
            MentionAction::Emoji { base } => self.pick_suggestion(&base, tx),
            MentionAction::Pick { nick } => return self.complete(Some(&nick), tx),
        }
        true
    }
}

fn option(hit: MentionOption, key: String, i: usize, active: bool, command: bool, rem: f32) -> El {
    let nick = hit.nick;
    let ink = if command || hit.glyph.is_some() {
        foreground()
    } else {
        nick_color(&nick)
    };
    let mut name = label(&nick, rem, 600., ink)
        .key(format!("mention-nick-{i}"))
        .min_w(0.)
        .truncate();
    if let Some(range) = hit.highlight {
        let start = range.before.len();
        let bytes = start..start + range.text.len();
        let style = Typeface::default().style(rem, 600.);
        name = name.text_decoration(underline(
            bytes,
            style,
            layout::MSGMATCHOFFSET,
            layout::MSGMATCHTHICKNESS,
            ink,
        ));
    }
    let mut item = row()
        .key(format!("complete-{i}"))
        .role("option")
        .label(&nick)
        .focus_selected(active)
        .w_full()
        .h(layout::MENTIONROW * rem)
        .center_y()
        .gap(0.4 * rem)
        .pl(0.5 * rem)
        .pr(0.65 * rem)
        .radius(radius_md(rem))
        .fill(if active {
            selection()
        } else {
            Color::TRANSPARENT
        })
        .cursor(Cursor::Pointer);
    if let Some(glyph) = hit.glyph {
        item = item.child(label(glyph, 1.25 * rem, 400., foreground()));
    } else if !command {
        let mut role = row().key(format!("mention-role-{i}")).w(0.8 * rem).center();
        if let Some(mark) = hit.mark {
            role = role.help(mark.title).child(
                settings::body_text(&mark.symbol, rem, 650., dim())
                    .key(format!("mention-mark-{i}")),
            );
        }
        item = item.child(role);
    }
    item = item
        .child(name)
        .on_pointer_move_local(move |s: &mut Window, _, tx| {
            if s.mentions
                .point
                .as_ref()
                .is_some_and(|point| point.index == i && point.key == key)
            {
                tx.live_only();
                return;
            }
            s.mentions.point = Some(MentionPoint {
                key: key.clone(),
                keyboard: false,
                index: i,
            });
            tx.instant();
        })
        .on_press(move |s: &mut Window, tx: &mut Tx| {
            if let Some(base) = &hit.base {
                s.pick_suggestion(base, tx);
            } else {
                s.complete(Some(&nick), tx);
            }
        })
        .tab_index(-1);
    if let Some(activity) = hit.activity {
        item = item.child(spacer()).child(
            label(activity, 0.75 * rem, 400., dim())
                .min_w(0.)
                .truncate()
                .key(format!("mention-active-{i}")),
        );
    }
    item
}

pub(super) fn popup(panel: MentionPanel, width: f32, height: f32, rem: f32) -> El {
    let mut menu = shadow_lg(col(), rem)
        .key("suggestions")
        .pin(
            Some(layout::GUTTER * rem),
            None,
            None,
            Some(layout::MENTIONGAP * rem - 1.),
        )
        .w((width - 2. * layout::GUTTER).clamp(0., layout::MENTIONWIDTH) * rem)
        .padding(1.)
        .radius(radius_lg(rem))
        .border(1., edge())
        .fill(popover())
        .transition(
            Transition::offset(0., layout::MENTIONGAP * rem).combined(Transition::opacity()),
        )
        .transition_motion(Curve::tween(0.12, Easing::EASE_OUT), Anim::INSTANT);
    let has_results = !panel.options.is_empty();
    if has_results {
        let limit = if panel.key.starts_with("emoji:") {
            8. * layout::MENTIONROW + 2. * layout::MENTIONGAP
        } else {
            layout::MENTIONHEIGHT
        };
        let mut list = col()
            .key("suggestions-list")
            .w_full()
            .role("listbox")
            .label(panel.label)
            .max_h((limit * rem).min(layout::MENTIONLIMIT * height))
            .padding(layout::MENTIONGAP * rem)
            .scroll(ScrollSpec::default());
        for (i, hit) in panel.options.into_iter().enumerate() {
            list = list.child(option(
                hit,
                panel.key.clone(),
                i,
                panel.active == Some(i),
                panel.command,
                rem,
            ));
        }
        menu = menu.child(list);
    }
    if let Some(note) = panel.note {
        if has_results {
            menu = menu.child(el().h(1.).w_full().fill(edge()));
        }
        menu = menu.child(
            col()
                .key("suggestions-note")
                .w_full()
                .py(0.55 * rem)
                .px(0.75 * rem)
                .child(
                    settings::body_text(&note, 0.8125 * rem, 400., dim())
                        .key("suggestions-message")
                        .role("status")
                        .w_full()
                        .wrap()
                        .wrap_anywhere(),
                ),
        );
    }
    menu
}
