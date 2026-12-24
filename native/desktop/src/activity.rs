use super::*;
use blabbrr_core::{Activity, Row};

fn event_size(rem: f32, compact: bool) -> (f32, f32) {
    let size = rem
        * if compact {
            layout::MSGEVENTSIZE
        } else {
            layout::MESSAGE
        };
    (size, (size * layout::LINEHEIGHT).round())
}

pub(super) fn event_line(value: &str, rem: f32, compact: bool) -> El {
    let (size, leading) = event_size(rem, compact);
    text(value.to_owned())
        .font(TextStyle::new(size, 400.).lh(leading))
        .color(dim())
        .wrap_anywhere()
}

impl Window {
    pub(super) fn dividers(&self, mut block: El, item: &Row, message: &Message) -> El {
        let id = message.id;
        let rem = self.rem();
        let size = rem * layout::MSGDIVIDERSIZE;
        let bar = |name: &str, title: &str, color: Color, rule: Color, centered: bool| {
            let line = |side: &str| {
                el().key(format!("{name}-{side}-{id}"))
                    .h(1.)
                    .grow(1.)
                    .fill(rule)
            };
            let bar = row()
                .key(format!("{name}-{id}"))
                .w_full()
                .center_y()
                .px(layout::GUTTER * rem)
                .gap(layout::MSGDIVIDERGAP * rem)
                .mt(layout::MSGDIVIDERTOP)
                .child(line("start"))
                .child(
                    text(title.to_owned())
                        .key(format!("{name}-label-{id}"))
                        .font(TextStyle::new(size, 650.).lh((size * layout::LINEHEIGHT).round()))
                        .color(color),
                );
            if centered {
                bar.child(line("end"))
            } else {
                bar
            }
        };
        if let Some(day) = &item.day_label {
            let day = bar("day", day, dim(), edge(), true);
            block = block.child(if item.unread.is_some() {
                day
            } else {
                day.mb(layout::MSGDIVIDERBOTTOM)
            });
        }
        if let Some(title) = &item.unread {
            let room = message.buffer;
            let divider = self.chat.jumps.unread.as_ref().map(|jump| jump.id);
            let unread = bar("unread", title, blue(), blue(), false)
                .mb(layout::MSGDIVIDERBOTTOM)
                .on_layout_tx(move |s: &mut Window, [_, y, _, h], tx| {
                    if s.chat.active == Some(room)
                        && divider != s.seen_divider
                        && divider.is_some()
                        && s.timeline_height > 0.
                        && y + h > s.timeline_top
                        && y < s.timeline_top + s.timeline_height
                    {
                        s.seen_divider = divider;
                        tx.instant();
                    } else {
                        tx.live_only();
                    }
                });
            block = block.child(unread);
        }
        block
    }

    pub(super) fn activity(&self, message: &Message, activity: &Activity, compact: bool) -> El {
        let rem = self.rem();
        let id = message.id;
        let (size, leading) = event_size(rem, compact);
        let body = |value: &str| event_line(value, rem, compact);
        let gutter = layout::GUTTER * rem;
        let indent = if compact { gutter } else { self.indent() };
        let gap = rem
            * if compact {
                layout::COMPACTGAP
            } else {
                layout::GAP
            };
        let mut block = message::hover_row(col().w_full().py(1.)).key(format!("line-{id}"));
        match activity {
            Activity::Margin { text, lines } => {
                return margin::marks(id, text, lines);
            }
            Activity::Group { text, lines } => {
                let open = self.expanded.contains(&id);
                let summary = row()
                    .key(format!("group-{id}"))
                    .role("button")
                    .label(text.clone())
                    .expanded(open)
                    .focusable(true)
                    .cursor(Cursor::Pointer)
                    .w_full()
                    .hover_group()
                    .child(
                        rune::icon(if open { &chrome::DOWN } else { &chrome::RIGHT }, size)
                            .mt((leading - size) / 2.)
                            .color(dim())
                            .group_color(foreground()),
                    )
                    .child(
                        body(text)
                            .selectable_text(true)
                            .min_w(0.)
                            .grow(1.)
                            .group_color(foreground()),
                    )
                    .on_press(move |s: &mut Window| {
                        if !s.expanded.remove(&id) {
                            s.expanded.insert(id);
                        }
                        s.version += 1;
                    });
                block = block.pl(indent).pr(gutter).child(summary);
                if open {
                    let mut list = col().w_full().py(2.).pl(layout::MSGLISTINDENT * rem);
                    for line in lines {
                        list = list.child(
                            body(&line.text)
                                .key(format!("activity-{}", line.id))
                                .w_full()
                                .selectable_text(true),
                        );
                    }
                    block = block.child(list);
                }
            }
            Activity::Event { text } | Activity::Single { text } => {
                let mut entry = row().w_full().hover_group().pr(gutter + gap);
                if !compact && matches!(activity, Activity::Event { .. }) {
                    entry = entry.child(
                        timestamp(message.ts, rem, false)
                            .key(format!("activity-time-{id}"))
                            .font(TextStyle::new(0.75 * rem, 400.).lh(leading))
                            .group_opacity(0., 1.)
                            .mt(1.)
                            .ml(gutter)
                            .w(layout::TIME * rem)
                            .mr(indent - gutter - layout::TIME * rem),
                    );
                } else {
                    entry = entry.pl(if compact { gutter + gap } else { indent });
                }
                block = block.child(
                    entry.child(
                        body(text)
                            .key(format!("activity-{id}"))
                            .grow(1.)
                            .min_w(0.)
                            .selectable_text(true),
                    ),
                );
            }
        }
        block
    }

    pub(super) fn timeline_jumps(&self, mut chat: El) -> El {
        let rem = self.rem();
        let size = layout::MSGPILLSIZE * rem;
        let gap = layout::MSGPILLGAP * rem;
        let offset = layout::MSGPILLEDGE * rem;
        let right = layout::MSGPILLRIGHT * rem + if self.in_margin() { margin::ROOM } else { 0. };
        let pill = |key: &'static str, title: &str, up: bool, highlight: bool| {
            let ink = if highlight {
                contrast_text(primary())
            } else {
                foreground()
            };
            shadow_lg(row(), rem)
                .key(key)
                .role("button")
                .label(title.to_owned())
                .focusable(true)
                .cursor(Cursor::Pointer)
                .pin(
                    None,
                    up.then_some(offset),
                    Some(right),
                    (!up).then_some(offset),
                )
                .center_y()
                .gap(gap)
                .py(1. + gap)
                .pl(1. + layout::MSGPILLSTART * rem)
                .pr(1. + layout::MSGPILLEND * rem)
                .radius(radius_2xl(rem))
                .fill(if highlight { primary() } else { panel() })
                .border(1., if highlight { blue() } else { edge() })
                .hover(if highlight {
                    primary()
                } else {
                    mix(panel(), foreground(), 0.18)
                })
                .child(
                    rune::icon(
                        if up {
                            &chrome::ARROW_UP
                        } else {
                            &chrome::ARROW_DOWN
                        },
                        14.,
                    )
                    .color(ink),
                )
                .child(settings::body_text(title, size, 650., ink))
        };
        if let Some(unread) = &self.chat.jumps.unread
            && Some(unread.id) != self.seen_divider
            && let Some(room) = self.chat.active
        {
            let id = unread.id;
            chat = chat.child(pill("jump-unread", &unread.text, true, false).on_press(
                move |s: &mut Window, tx: &mut Tx| {
                    s.chat.jump_unread(room, id);
                    s.land(tx);
                    s.read();
                },
            ));
        }
        if let Some(latest) = &self.chat.jumps.latest {
            chat = chat
                .child(pill("jump", &latest.text, false, latest.mentions).on_press(Window::latest));
        }
        chat
    }
}
