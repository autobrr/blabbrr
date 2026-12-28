use super::*;
use blabbrr_core::{HistoryEdge, Pending};
use rune::{Anim, Beat, Curve, Easing, Sequence, Transition};

#[derive(Default)]
pub(super) struct Paging {
    pub visible: std::ops::Range<usize>,
    first: Option<u64>,
    version: u64,
    older: bool,
    remaining: u8,
}

impl Paging {
    pub(super) fn matches_rows(&self, chat: &Chat) -> bool {
        self.first == chat.lines.first().map(|line| line.id) && self.version == chat.row_version()
    }

    pub fn scroll(&mut self, chat: &mut Chat, older: bool) -> bool {
        self.older = older;
        self.remaining = 8;
        self.fetch(chat)
    }

    pub fn fetch(&mut self, chat: &mut Chat) -> bool {
        if !chat.full_window || chat.loading || self.remaining == 0 {
            return false;
        }
        let rows = chat.rows.len();
        let margin = rows.saturating_sub(self.visible.len()) / 3;
        let approach = if self.older {
            self.visible.start <= margin.min(14)
        } else {
            rows.saturating_sub(self.visible.end) <= margin.min(8)
        };
        if rows > 0 && !approach {
            return false;
        }
        self.remaining -= 1;
        chat.page_history(self.older);
        chat.loading
    }

    fn observe(&mut self, chat: &mut Chat, visible: std::ops::Range<usize>) -> bool {
        let moved = self.matches_rows(chat) && visible.start != self.visible.start;
        let older = visible.start < self.visible.start;
        self.first = chat.lines.first().map(|line| line.id);
        self.version = chat.row_version();
        self.visible = visible;
        if chat.lines.is_empty() {
            return false;
        }
        if !chat.full_window {
            return chat.near(
                self.visible.start < 15,
                self.visible.end + 8 >= chat.rows.len(),
            );
        }
        chat.near(false, false);
        if moved {
            self.scroll(chat, older)
        } else {
            self.fetch(chat)
        }
    }
}

const BREATHE: &[Beat] = &[
    Beat::new(0.).opacity(0.35),
    Beat::new(0.9).opacity(1.).easing(Easing::EASE_IN_OUT),
    Beat::new(1.8).opacity(0.35).easing(Easing::EASE_IN_OUT),
];

/// The mentions near the reader and where Rune last laid each one out.
#[derive(Default)]
pub struct MentionsShown {
    pub overlapping: Vec<(u64, u64)>,
    pub rows: HashMap<u64, (f32, f32)>,
}

impl Window {
    /// Reports the mentions that fit in the chat or cover its middle, like TimelineView on the web.
    pub fn show_mentions(&mut self) {
        let top = self.timeline_top;
        let bottom = top + self.timeline_height;
        let middle = f32::midpoint(top, bottom);
        let shown = self
            .mentions_shown
            .overlapping
            .iter()
            .filter(|(room, id)| {
                self.chat.active == Some(*room)
                    && self.mentions_shown.rows.get(id).is_some_and(|(y, height)| {
                        let end = y + height;
                        (*y >= top - 1. && end <= bottom + 1.) || (*y <= middle && end >= middle)
                    })
            })
            .map(|(_, id)| *id)
            .collect();
        self.chat.show_mentions(shown);
    }
}

fn message_rows(chat: &Chat, range: std::ops::Range<usize>) -> std::ops::Range<usize> {
    let offset = usize::from(chat.history.before.is_some());
    let index = |i: usize| i.saturating_sub(offset).min(chat.rows.len());
    index(range.start)..index(range.end)
}

fn skeleton(widths: &[u8], rem: f32) -> El {
    col()
        .w_full()
        .px(layout::GUTTER * rem)
        .py(layout::MSGSKELETONPAD * rem)
        .gap(layout::MSGSKELETONGAP * rem)
        .transition(Transition::opacity())
        .transition_motion(Curve::tween(0.2, Easing::EASE_OUT), Anim::INSTANT)
        .enter_delay(0.22)
        .children(widths.iter().enumerate().map(|(i, width)| {
            el().key(format!("placeholder-{i}"))
                .w_frac(f32::from(*width) / 100.)
                .h(layout::MSGSKELETONHEIGHT * rem)
                .radius(4.)
                .fill(foreground().alpha(0.06))
        }))
}

fn edge_view(edge: &HistoryEdge, side: &str, rem: f32) -> El {
    let bar = row().w_full().justify_center().px(layout::GUTTER * rem);
    let (value, color) = match edge {
        HistoryEdge::Skeleton { widths } => return skeleton(widths, rem),
        HistoryEdge::Empty { text } => {
            return bar.py(layout::MSGEMPTYPAD * rem).child(
                label(text, rem, 400., dim())
                    .key("history-empty")
                    .font(TextStyle::new(rem, 400.).lh((rem * layout::LINEHEIGHT).round()))
                    .min_w(0.)
                    .wrap(),
            );
        }
        HistoryEdge::Quiet { text } | HistoryEdge::Busy { text } => (text, dim()),
        HistoryEdge::Error { text, .. } => (text, danger_ink()),
    };
    let mut notice = text(value.clone())
        .key(format!("history-{side}-text"))
        .color(color)
        .font(note_style(rem, 400.))
        .min_w(0.)
        .wrap()
        .wrap_anywhere();
    if matches!(edge, HistoryEdge::Busy { .. }) {
        notice = notice.sequence(Sequence::new(BREATHE).repeating());
    }
    let bar = bar
        .gap(layout::MSGEDGEGAP * rem)
        .py(layout::MSGEDGEPAD)
        .child(notice);
    let HistoryEdge::Error { action, .. } = edge else {
        return bar;
    };
    let older = side == "before";
    bar.role("alert").child(
        text(action.clone())
            .font(note_style(rem, 650.))
            .color(blue())
            .spans(vec![rune::Span::new(0, action.len()).underline(blue())])
            .key(format!("retry-{side}"))
            .role("button")
            .label(action.clone())
            .focusable(true)
            .cursor(Cursor::Pointer)
            .on_press(move |s: &mut Window| s.chat.retry_history(older)),
    )
}

pub(super) fn note_style(rem: f32, weight: f32) -> TextStyle {
    let size = layout::MSGEDGESIZE * rem;
    TextStyle::new(size, weight).lh((size * layout::LINEHEIGHT).round())
}

enum Item<'a> {
    Edge(&'static str, &'a HistoryEdge),
    Message(usize),
    Pending(&'a Pending),
}

fn item(chat: &Chat, index: usize) -> Item<'_> {
    let mut i = index;
    if let Some(before) = &chat.history.before {
        if i == 0 {
            return Item::Edge("before", before);
        }
        i -= 1;
    }
    if i < chat.rows.len() {
        return Item::Message(i);
    }
    i -= chat.rows.len();
    if let Some(after) = &chat.history.after {
        if i == 0 {
            return Item::Edge("after", after);
        }
        i -= 1;
    }
    Item::Pending(&chat.pending[i])
}

pub(super) fn content(s: &Window, compact: bool, device: media::Device) -> El {
    let history = &s.chat.history;
    let count = s.chat.rows.len()
        + s.chat.pending.len()
        + usize::from(history.before.is_some())
        + usize::from(history.after.is_some());
    let copy = s.chat.transcript_copy();
    let rows = col()
        .key("messages")
        .w_full()
        .pt(12.)
        .pb(10.)
        .pr(if s.in_margin() { margin::ROOM } else { 0. })
        .selection_group(true)
        .on_selection_change(|_: &mut Window, change, tx| {
            if change.started() {
                tx.blur();
            }
        })
        .selection_copy(move |selection| {
            let parts: Vec<_> = selection
                .texts()
                .iter()
                .filter(|part| part.is_selected())
                .map(|part| (part.key().unwrap_or_default(), part.text()))
                .collect();
            if parts.len() < 2 {
                return None;
            }
            copy(&parts)
        })
        .growth(rune::GrowthSpec::default())
        .virtual_rows(
            count,
            30.,
            |s: &Window, i| match item(&s.chat, i) {
                Item::Edge(_, HistoryEdge::Skeleton { .. }) => "history-skeleton".into(),
                Item::Edge(side, _) => format!("history-{side}").into(),
                Item::Message(index) => {
                    format!("msg-{}", s.chat.lines[s.chat.rows[index].first].id).into()
                }
                Item::Pending(p) => format!("pending-{}", p.tag).into(),
            },
            move |s: &Window, i| match item(&s.chat, i) {
                Item::Edge(side, edge) => s
                    .margin
                    .quiet(edge_view(edge, side, s.rem()))
                    .no_scroll_anchor(),
                Item::Message(0) => s.render_row(0, compact, device).no_scroll_anchor(),
                Item::Message(index) => s.render_row(index, compact, device),
                Item::Pending(p) => s.margin.quiet(pending::view(s, p, compact)),
            },
        )
        .virtual_rows_version((s.session, s.chat.active, s.chat.row_version()))
        .virtual_rows_append_only()
        .on_visible_rows_detail(|s: &mut Window, range| {
            let near = message_rows(
                &s.chat,
                range.overlapping.start.saturating_sub(1)..range.overlapping.end + 1,
            );
            s.margin.near = s.chat.rows[near]
                .iter()
                .filter(|row| matches!(row.activity, Some(blabbrr_core::Activity::Margin { .. })))
                .map(|row| s.chat.lines[row.first].id)
                .collect();
            s.keep_margin();
            s.mentions_shown.overlapping = s.chat.rows[message_rows(&s.chat, range.overlapping)]
                .iter()
                .map(|row| &s.chat.lines[row.first])
                .filter(|line| line.highlight)
                .map(|line| (line.buffer, line.id))
                .collect();
            s.show_mentions();
            false
        })
        .on_visible_rows(|s: &mut Window, range| {
            let visible = message_rows(&s.chat, range);
            let loading = s.paging.observe(&mut s.chat, visible);
            s.load_media();
            loading
        });
    col()
        .w_full()
        .min_h_frac(1.)
        .justify_end()
        .opacity(if history.settling {
            layout::MSGSETTLING
        } else {
            1.
        })
        .child(rows)
}
