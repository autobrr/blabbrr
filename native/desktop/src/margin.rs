use super::*;
use blabbrr_core::{MarginLine, MarginMark};
use rune::{Anim, Curve, Easing, Transition};

const MOST_MARKS: usize = 4;
const FRESH_MS: i64 = 3000;

const BOTTOM: f32 = 3.;

fn ink(mark: MarginMark) -> Color {
    match mark {
        MarginMark::Came => success(),
        MarginMark::Left => danger(),
        MarginMark::Other => dim(),
    }
}

fn bar(mark: MarginMark) -> El {
    let width = match mark {
        MarginMark::Came => layout::MSGMARGINLONG,
        MarginMark::Left | MarginMark::Other => layout::MSGMARGINSHORT,
    };
    el().w(width)
        .h(layout::MSGMARGINHEIGHT)
        .radius(1.5)
        .fill(ink(mark))
}

fn stack(right: f32) -> El {
    col()
        .pin(None, None, Some(right), Some(BOTTOM))
        .w(layout::MSGMARGINWIDTH)
        .items_end()
        .gap(layout::MSGMARGINPITCH - layout::MSGMARGINHEIGHT)
        .pr(layout::MSGMARGINEDGE)
}

pub(super) fn marks(id: u64, text: &str, lines: &[MarginLine]) -> El {
    let now = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map_or(0, |time| time.as_millis() as i64);
    let mut marks = stack(-layout::MSGMARGINWIDTH)
        .key(format!("margin-{id}"))
        .label(text.to_owned());
    for line in &lines[lines.len().saturating_sub(MOST_MARKS)..] {
        let mut mark = bar(line.mark).key(format!("mark-{}", line.id));
        if now - line.ts < FRESH_MS {
            mark = mark
                .transition(
                    Transition::offset(layout::MSGMARGINLONG, 0.).combined(Transition::opacity()),
                )
                .transition_motion(Curve::tween(0.56, Easing::EASE_OUT), Anim::INSTANT);
        }
        marks = marks.child(mark);
    }
    row().w_full().h(0.).child(marks)
}

pub(super) fn sample(marks: &[MarginMark]) -> El {
    row()
        .w_full()
        .h(0.)
        .child(stack(0.).children(marks.iter().map(|mark| bar(*mark))))
}

impl Window {
    pub(super) fn in_margin(&self) -> bool {
        self.chat.preferences["statusMessages"] == "margin"
    }
}
