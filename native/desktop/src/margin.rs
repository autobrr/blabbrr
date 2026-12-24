use super::*;
use blabbrr_core::{Activity, MarginLine, MarginMark};
use rune::{Align, Anim, Curve, Easing, Side, Spring, Transition};
use rune_kit_core::{ScrollBar, ScrollBarStyle};

const MOST_MARKS: usize = 4;
const FRESH_MS: i64 = 3000;

const REACH: f32 = 30.;
const BOTTOM: f32 = 3.;
const KEYS: f32 = 2.35;
const THUMB_EDGE: f32 = layout::MSGSCROLLLANE - layout::MSGSCROLLTHUMB;

pub(super) const ROOM: f32 = layout::MSGMARGINSLIM + layout::MSGSCROLLLANE;

const SLIDE: Spring = Spring::new(layout::MARGINSLIDEMS / 1000., layout::MARGINSLIDEBOUNCE);

#[derive(Default)]
pub struct Bar {
    pub near: Vec<u64>,
    held: Option<u64>,
    centers: HashMap<u64, f32>,
    pointer: Option<f32>,
    resting: bool,
    keyed: bool,
    pinned: bool,
    clicked: bool,
}

impl Bar {
    pub fn holds(&self, id: u64) -> bool {
        self.held == Some(id)
    }

    pub fn reading(&self) -> bool {
        self.held.is_some()
    }

    pub fn quiet(&self, content: El) -> El {
        content
            .opacity(if self.reading() {
                layout::MSGMARGINQUIET
            } else {
                1.
            })
            .opacity_motion(Anim::INSTANT)
    }

    fn hold(&mut self, next: Option<u64>) -> bool {
        let changed = next != self.held;
        self.held = next;
        self.pinned &= next.is_some();
        changed
    }

    fn nearest(&self, y: f32, top: f32, bottom: f32) -> Option<u64> {
        let most = if self.held.is_some() {
            f32::INFINITY
        } else {
            REACH
        };
        self.visible(top, bottom)
            .map(|(id, center)| (id, (center - y).abs()))
            .filter(|(_, away)| *away < most)
            .min_by(|a, b| a.1.total_cmp(&b.1))
            .map(|(id, _)| id)
    }

    pub fn clear(&mut self) {
        *self = Self {
            keyed: self.keyed,
            clicked: self.clicked,
            ..Self::default()
        };
    }

    fn visible(&self, top: f32, bottom: f32) -> impl Iterator<Item = (u64, f32)> {
        self.near
            .iter()
            .filter_map(|id| Some((*id, *self.centers.get(id)?)))
            .filter(move |(_, center)| (top..=bottom).contains(center))
    }

    fn track(&mut self, top: f32, bottom: f32) -> bool {
        if self.pinned || self.resting {
            return false;
        }
        let next = self.pointer.and_then(|y| self.nearest(y, top, bottom));
        self.hold(next)
    }
}

fn settle(changed: bool, tx: &mut Tx) {
    if !changed {
        tx.live_only();
    }
}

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
        .w(layout::MSGMARGINSLIM)
        .items_end()
        .gap(layout::MSGMARGINPITCH - layout::MSGMARGINHEIGHT)
        .pr(layout::MSGMARGINEDGE)
}

pub(super) fn marks(id: u64, text: &str, lines: &[MarginLine]) -> El {
    let now = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map_or(0, |time| time.as_millis() as i64);
    let shown = lines.len().min(MOST_MARKS) as f32;
    let height =
        shown * layout::MSGMARGINPITCH - (layout::MSGMARGINPITCH - layout::MSGMARGINHEIGHT);
    let mut marks = stack(-ROOM)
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
    row()
        .w_full()
        .h(0.)
        .on_layout_tx(move |s: &mut Window, [_, y, _, _], tx| {
            let center = y - BOTTOM - height / 2.;
            let before = s.margin.centers.insert(id, center);
            let changed = s.track_margin();
            if !changed && s.margin.holds(id) && before != Some(center) {
                tx.instant();
            } else {
                settle(changed, tx);
            }
        })
        .child(marks)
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

    pub(super) fn keep_margin(&mut self) {
        let Some(held) = self.margin.held else {
            return;
        };
        let next = self.chat.rows.iter().find_map(|row| match &row.activity {
            Some(Activity::Margin { lines, .. }) if lines.iter().any(|line| line.id == held) => {
                Some(self.chat.lines[row.first].id)
            }
            _ => None,
        });
        self.margin.hold(next);
    }

    fn track_margin(&mut self) -> bool {
        self.margin
            .track(self.timeline_top, self.timeline_top + self.timeline_height)
    }

    fn press_margin(&mut self, tx: &mut Tx) {
        let (top, bottom) = (self.timeline_top, self.timeline_top + self.timeline_height);
        let next = tx
            .press_point()
            .and_then(|point| self.margin.nearest(point.window_y, top, bottom))
            .filter(|id| !(self.margin.pinned && self.margin.holds(*id)));
        self.margin.pointer = None;
        self.margin.resting = false;
        self.margin.pinned = true;
        self.margin.hold(next);
        if next.is_some() {
            self.margin.clicked = true;
            tx.focus("margin-bar", false);
        }
    }

    pub(super) fn margin_key(&mut self, ev: &KeyEvent, tx: &mut Tx) -> bool {
        if !self.margin.keyed || ev.mods.cmd || ev.mods.ctrl || ev.mods.alt {
            return false;
        }
        match (&ev.key, self.margin.held) {
            (Key::Up | Key::Down, _) => self.step_margin(ev.key == Key::Up, tx),
            (Key::Escape, Some(_)) => {
                self.margin.hold(None);
                settle(true, tx);
            }
            (Key::PageUp | Key::PageDown, Some(held)) => {
                tx.scroll_page(
                    format!("margin-lines-{held}"),
                    if ev.key == Key::PageUp { -1 } else { 1 },
                );
            }
            _ => return false,
        }
        true
    }

    fn step_margin(&mut self, older: bool, tx: &mut Tx) {
        let (top, bottom) = (self.timeline_top, self.timeline_top + self.timeline_height);
        let groups: Vec<(u64, &str)> = self
            .chat
            .rows
            .iter()
            .filter_map(|row| match &row.activity {
                Some(Activity::Margin { text, .. }) => {
                    Some((self.chat.lines[row.first].id, text.as_str()))
                }
                _ => None,
            })
            .collect();
        let at = self
            .margin
            .held
            .and_then(|held| groups.iter().position(|(id, _)| *id == held));
        let next = match at {
            Some(at) if older => at.checked_sub(1),
            Some(at) => Some(at + 1),
            None => self
                .margin
                .visible(top, bottom)
                .max_by(|a, b| a.1.total_cmp(&b.1))
                .and_then(|(newest, _)| groups.iter().position(|(id, _)| *id == newest)),
        };
        let Some((id, text)) = next.and_then(|next| groups.get(next)) else {
            settle(false, tx);
            return;
        };
        let id = *id;
        tx.announce(*text, rune::LiveRegion::Polite);
        self.margin.pointer = None;
        self.margin.resting = false;
        self.margin.pinned = true;
        self.margin.hold(Some(id));
        settle(true, tx);
        if !self
            .margin
            .visible(top, bottom)
            .any(|(shown, _)| shown == id)
        {
            tx.scroll_key_to(
                format!("msg-{id}"),
                self.timeline_height * layout::TARGETOFFSETRATIO,
            );
            self.away = true;
        }
    }

    pub(super) fn margin_scroll(&self, list: El) -> El {
        if !self.in_margin() {
            return list;
        }
        let thumb = mix(bg(), dim(), layout::MSGSCROLLINK);
        list.scroll_bar_styled(
            ScrollBarStyle::menu_scroll(thumb, thumb)
                .webkit_parts(layout::MSGSCROLLTHUMB + 2. * THUMB_EDGE, THUMB_EDGE, 0.)
                .min_thumb(48.)
                .track_offset(0., layout::MSGMARGINSLIM - THUMB_EDGE),
        )
    }

    pub(super) fn margin_bar(&self, transcript: El) -> El {
        if !self.in_margin() {
            return transcript;
        }
        let bar = el().key("margin-bar");
        let bar = if self.margin.clicked {
            bar.no_focus_ring()
        } else {
            bar.focus_ring(2., -2., ring())
        };
        transcript
            .on_pointer_move_local(|s: &mut Window, p, tx| {
                let popup = tx.is_hovered("margin-callout");
                if s.margin.pinned || p.pressing && (popup || !s.margin.resting) {
                    tx.live_only();
                    return;
                }
                let beside =
                    (s.timeline_top..=s.timeline_top + s.timeline_height).contains(&p.window_y);
                let over = !popup && beside && p.x >= p.w - layout::MSGMARGINSLIM;
                let between = beside && !over && p.x >= p.w - ROOM && !p.pressing;
                s.margin.pointer = over.then_some(p.window_y);
                s.margin.resting = s.margin.reading() && (popup || between);
                let changed = s.track_margin();
                settle(changed, tx);
            })
            .on_hover_change(|s: &mut Window, inside, tx| {
                if !inside {
                    s.margin.pointer = None;
                    s.margin.resting = false;
                    let changed = s.track_margin();
                    settle(changed, tx);
                }
            })
            .child(
                bar.pin(None, Some(0.), Some(0.), Some(0.))
                    .w(layout::MSGMARGINSLIM)
                    .role("group")
                    .label("Joins and leaves")
                    .focusable(true)
                    .keyboard_focus_only()
                    .preserve_focus_on_press(true)
                    .wheel_passes_below()
                    .on_press(Window::press_margin)
                    .on_focus_change(|s: &mut Window, focused, tx| {
                        s.margin.keyed = focused;
                        if focused {
                            if !s.margin.pinned {
                                s.margin.hold(None);
                                s.step_margin(false, tx);
                            }
                        } else {
                            s.margin.pinned = false;
                            s.margin.clicked = false;
                            let changed = s.track_margin();
                            settle(changed, tx);
                        }
                    }),
            )
    }

    pub(super) fn margin_callout(&self, compact: bool) -> Option<El> {
        let held = self.margin.held?;
        let lines = self.chat.rows.iter().find_map(|row| match &row.activity {
            Some(Activity::Margin { lines, .. }) if self.chat.lines[row.first].id == held => {
                Some(lines)
            }
            _ => None,
        })?;
        let rem = self.rem();
        let words = col()
            .key(format!("margin-lines-{held}"))
            .w_full()
            .max_h(24. * rem)
            .min_h(0.)
            .shrink()
            .scroll(ScrollSpec::default())
            .px(0.85 * rem)
            .py(0.6 * rem)
            .children(lines.iter().map(|line| {
                activity::event_line(&line.text, rem, compact)
                    .key(format!("margin-text-{}", line.id))
                    .w_full()
                    .py(1.)
                    .transition_motion(Anim::INSTANT, Anim::INSTANT)
            }))
            .transition_motion(Anim::INSTANT, Anim::INSTANT);
        let callout = shadow_lg(col(), rem)
            .key("margin-callout")
            .w(layout::MSGCALLOUTWIDTH * rem)
            .radius(radius_md(rem))
            .border(1., edge())
            .fill(panel())
            .clip_rounded(radius_md(rem))
            .motion(SLIDE)
            .anchored_fit("margin-spot", Side::Left, Align::Center, 0.)
            .anchored_in("transcript")
            .transition_motion(Anim::INSTANT, Anim::INSTANT)
            .on_press(|_: &mut Window, tx: &mut Tx| tx.live_only())
            .preserve_focus_on_press(true)
            .child(words);
        Some(if self.margin.pinned {
            callout.child(
                drawer::key_hints(
                    Typeface::default(),
                    "margin-keys",
                    layout::MARGIN_KEYS,
                    rem,
                    KEYS * rem,
                )
                .px(0.85 * rem)
                .fill(panel())
                .border(1., edge())
                .corners([0., 0., radius_md(rem), radius_md(rem)])
                .transition_motion(Anim::INSTANT, Anim::INSTANT),
            )
        } else {
            callout
        })
    }

    pub(super) fn margin_spot(&self) -> Option<El> {
        let center = self.margin.centers.get(&self.margin.held?)?;
        let below = if self.margin.pinned {
            (KEYS * self.rem() + 1.) / 2.
        } else {
            0.
        };
        Some(
            el().key("margin-spot")
                .pin(
                    None,
                    Some(center + below - self.timeline_top - 0.5),
                    Some(0.),
                    None,
                )
                .w(ROOM)
                .h(1.)
                .motion(SLIDE),
        )
    }
}
