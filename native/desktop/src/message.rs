use super::*;
use blabbrr_core::MessageActions;
use rune::{Anim, Curve, Easing, Icon};

pub(super) struct Flash {
    id: u64,
    started: f64,
    mention: bool,
    hovered: bool,
    color: rune::Live<Color>,
}

fn hover_ink() -> Color {
    foreground().alpha(layout::HOVERALPHA)
}

pub(super) fn hover_row(row: El) -> El {
    row.hover_fill(hover_ink())
}

impl Flash {
    fn sample(&self, now: f64, tx: &mut Tx) {
        let duration = f64::from(layout::FLASHMS) / 1000.;
        let fade = duration * (1. - f64::from(layout::FLASHHOLD));
        let end = self.started + duration;
        let time = (1. - (end - now) / fade).clamp(0., 1.) as f32;
        let progress = Easing::EASE_OUT.eval(time);
        let start = layout::MSGFLASHALPHA * (1. - progress);
        let base = if self.mention {
            primary().alpha(layout::WASHALPHA)
        } else if self.hovered {
            hover_ink()
        } else {
            Color::TRANSPARENT
        };
        let tail = base.a * progress;
        let alpha = start + tail;
        let color = if alpha > 0. {
            mix(primary(), base, tail / alpha).alpha(alpha)
        } else {
            Color::TRANSPARENT
        };
        self.color.set(color);
        if now < end {
            tx.wake_at((end - fade).max(now));
        }
    }
}

impl Window {
    pub(super) fn start_flash(&mut self, tx: &mut Tx) {
        let Some(id) = self.chat.flash else {
            self.flash = None;
            return;
        };
        let Some(row) = self
            .chat
            .rows
            .iter()
            .find(|row| row.activity.is_none() && self.chat.lines[row.first].id == id)
        else {
            self.flash = None;
            return;
        };
        let mention = self.chat.lines[row.first].highlight;
        let started = tx.clock();
        if let Some(flash) = &mut self.flash
            && flash.id == id
        {
            flash.started = started;
            flash.mention = mention;
        } else {
            self.flash = Some(Flash {
                id,
                started,
                mention,
                hovered: tx.is_hovered(&format!("line-{id}")),
                color: rune::Live::new(primary().alpha(layout::MSGFLASHALPHA)),
            });
        }
        self.poll_flash(tx.clock(), tx);
    }

    pub(super) fn poll_flash(&mut self, now: f64, tx: &mut Tx) {
        if let Some(flash) = &self.flash {
            if self.chat.flash == Some(flash.id) {
                flash.sample(now, tx);
            } else {
                self.flash = None;
            }
        }
    }

    pub(super) fn paint_line(&self, row: El, m: &Message) -> El {
        let id = m.id;
        let row = if self.in_margin() {
            row.corners([0., layout::MSGSCROLLROUND, layout::MSGSCROLLROUND, 0.])
        } else {
            row
        };
        let row = if let Some(flash) = self
            .flash
            .as_ref()
            .filter(|f| f.id == id && self.chat.flash == Some(id))
        {
            row.live_fill(&flash.color)
                .on_hover_change(move |s: &mut Window, over, tx| {
                    if let Some(flash) = &mut s.flash
                        && flash.id == id
                    {
                        flash.hovered = over;
                        flash.sample(tx.clock(), tx);
                    }
                    tx.live_only();
                })
        } else if m.highlight {
            row.fill(primary().alpha(layout::WASHALPHA))
        } else {
            return hover_row(row);
        };
        row.child(
            el().key(format!("mark-{id}"))
                .pin(Some(0.), Some(0.), None, Some(0.))
                .w(layout::MSGMARKWIDTH)
                .fill(blue()),
        )
    }

    pub(super) fn copy_message(&self, id: u64, tx: &mut Tx) {
        let Some(m) = self.chat.lines.iter().find(|m| m.id == id) else {
            return;
        };
        let session = self.session;
        let room = m.buffer;
        let attempt = self.chat.begin_copy(id);
        tx.copy_then(m.text.clone(), move |s: &mut Window, result, tx| {
            if s.session != session || s.chat.active != Some(room) {
                return;
            }
            let Some(accepted) = s.chat.finish_copy(id, attempt, result.is_ok()) else {
                return;
            };
            if accepted {
                let until = tx.clock() + f64::from(layout::COPIEDMS) / 1000.;
                s.copied.insert(id, until);
                tx.wake_at(until);
            } else {
                s.copied.remove(&id);
            }
            s.version += 1;
        });
    }

    pub(super) fn poll_copies(&mut self, now: f64, tx: &mut Tx) -> bool {
        let count = self.copied.len();
        self.copied.retain(|_, until| *until > now);
        if let Some(next) = self.copied.values().copied().min_by(f64::total_cmp) {
            tx.wake_at(next);
        }
        let changed = self.copied.len() != count;
        if changed {
            self.version += 1;
        }
        changed
    }
}

pub(super) fn buttons(s: &Window, m: &Message, actions: &MessageActions, rem: f32) -> El {
    let id = m.id;
    let (copy_icon, hint) = if s.copied.contains_key(&id) {
        (&chrome::CHECK, layout::MESSAGE_COPIED)
    } else {
        (&chrome::COPY, layout::MESSAGE_IDLE)
    };
    let fade = Curve::tween(layout::ACTIONFADEMS / 1000., Easing::EASE_OUT);
    let button = |key: &str, name: &str, hint: &str, glyph: &'static Icon| {
        let size = layout::ACTIONSIZE * rem;
        row()
            .key(format!("{key}-{id}"))
            .role("button")
            .label(name)
            .help(hint)
            .tab_index(-1)
            .cursor(Cursor::Pointer)
            .size(size, size)
            .center()
            .radius(radius_md(rem))
            .hover_group_pointer()
            .hover_fill(hover_ink())
            .hover_motion(fade, fade)
            .press_motion(Anim::INSTANT, fade)
            .press_fill(foreground().alpha(layout::PRESSALPHA))
            .press_scale(layout::ACTIONPRESS)
            .child(
                rune::icon(glyph, 15.)
                    .key(format!("{key}-{id}-icon"))
                    .color(message_ink())
                    .group_color(foreground())
                    .group_motion(fade, fade),
            )
    };
    shadow_md(row(), rem)
        .key(format!("message-actions-{id}"))
        .pin(
            None,
            Some(-layout::ACTIONOFFSET * rem),
            Some(layout::GUTTER * rem),
            None,
        )
        .group_opacity(0., 1.)
        .group_motion(fade, Anim::INSTANT)
        .padding(3.)
        .gap(1.)
        .border(1., edge())
        .radius(radius_lg(rem))
        .fill(panel())
        .child(
            button(
                "fast-reply",
                &actions.reply_label,
                layout::MESSAGE_REPLY,
                &chrome::REPLY,
            )
            .on_press(move |s: &mut Window, tx: &mut Tx| s.start_reply(id, tx)),
        )
        .child(
            button("copy", layout::MESSAGE_COPY, hint, copy_icon)
                .on_press(move |s: &mut Window, tx: &mut Tx| s.copy_message(id, tx)),
        )
        .child(
            button(
                "more",
                layout::MESSAGE_MORE,
                layout::MESSAGE_MORE,
                &chrome::OPTIONS,
            )
            .on_press(move |s: &mut Window, tx: &mut Tx| s.show(Screen::Message(id), tx)),
        )
}

pub(super) fn context(nick: &str, snippet: &str, rem: f32, certainty: Option<&str>) -> El {
    let size = 0.8125 * rem;
    let height = (size * layout::LINEHEIGHT).round() + 2.;
    let ink = |node: El| {
        if certainty.is_some() {
            node.group_color(foreground())
        } else {
            node
        }
    };
    let caption = |value: &str, weight| {
        ink(label(value, size, weight, message_ink()).font(TextStyle::new(size, weight)))
            .selectable_text(true)
            .min_w(0.)
            .truncate()
    };
    let radius = radius_sm(rem);
    let mut rule = el().w(2.).h_full().shrink_by(0.);
    if certainty == Some("addressed") {
        rule = rule.border(1., blue()).border_dash(5., 3.);
    } else {
        rule = rule.fill(blue());
    }
    row()
        .shrink()
        .h(height)
        .fill(foreground().alpha(layout::REPLYWASH))
        .corners([0., radius, radius, 0.])
        .center_y()
        .pr(0.5 * rem)
        .gap(0.35 * rem)
        .child(rule)
        .child(ink(rune::icon(&chrome::ARROW, 13.)
            .key("reply-arrow")
            .color(message_ink())
            .shrink_by(0.)))
        .child(caption(nick, 700.).key("reply-nick"))
        .child(
            caption(snippet, 400.)
                .key("reply-snippet")
                .flex_basis(0.)
                .grow(1.),
        )
}
