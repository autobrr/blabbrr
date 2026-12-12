use super::*;
use blabbrr_core::MessageActions;
use rune::{Anim, Curve, Easing, Icon};

impl Window {
    pub(super) fn copy_message(&self, id: u64, tx: &mut Tx) {
        let Some(m) = self.chat.lines.iter().find(|m| m.id == id) else {
            return;
        };
        let session = self.session;
        let room = m.buffer;
        tx.copy_then(m.text.clone(), move |s: &mut Window, result, tx| {
            if s.session != session || s.chat.active != Some(room) {
                return;
            }
            if result.is_ok() {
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
            .radius(6.)
            .hover(hover())
            .press_scale(0.92)
            .child(rune::icon(glyph, 15.).color(dim()))
    };
    let fade = Curve::tween(layout::ACTIONFADEMS / 1000., Easing::EASE_OUT);
    row()
        .key(format!("message-actions-{id}"))
        .pin(
            None,
            Some(-layout::ACTIONOFFSET * rem),
            Some(layout::GUTTER * rem),
            None,
        )
        .group_opacity(0., 1.)
        .group_motion(
            fade,
            Anim {
                delay: layout::ACTIONHOLDMS / 1000.,
                ..fade.into()
            },
        )
        .padding(3.)
        .gap(1.)
        .border(1., edge())
        .radius(8.)
        .fill(panel())
        .shadow(4., 6., Color::BLACK.alpha(0.1))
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
}

pub(super) fn context(nick: &str, snippet: &str, rem: f32, addressed: bool) -> El {
    let size = 0.8125 * rem;
    let height = (size * layout::LINEHEIGHT).round() + 2.;
    let spacing = if cfg!(target_os = "macos") {
        0.
    } else {
        -0.023 * rem
    };
    let caption = |value: &str, weight| {
        label(value, size, weight, dim()).font(TextStyle::new(size, weight).tracking(spacing))
    };
    let mut rule = el().w(2.).h_full().shrink_by(0.);
    if addressed {
        rule = rule.border(1., blue()).border_dash(5., 3.);
    } else {
        rule = rule.fill(blue());
    }
    row()
        .shrink()
        .h(height)
        .fill(mix(bg(), foreground(), 0.04))
        .radius(4.)
        .center_y()
        .pr(0.5 * rem)
        .gap(0.35 * rem)
        .child(rule)
        .child(rune::icon(&chrome::ARROW, 13.).color(blue()).shrink_by(0.))
        .child(caption(nick, 700.).shrink_by(0.))
        .child(caption(snippet, 400.).shrink().truncate())
}
