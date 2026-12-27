use super::*;
use blabbrr_core::{ConversationDrag, ConversationDrop};
use rune::{Anim, Drag, Live, Phase};
use rune_kit_core::SortableState;
use rune_kit_core::sortable::{
    SortableEffect, SortableEvent, SortableGroupLayout, SortableItemLayout, SortableLayout,
};
use std::cell::RefCell;

pub(super) const PINNED_ZONE: &str = "pinned";
pub(super) const DIRECT_ZONE: &str = "direct";

pub(super) fn network_zone(id: u64) -> String {
    format!("network:{id}")
}

#[derive(PartialEq)]
struct Line {
    key: String,
    below: bool,
}

struct Aim {
    list: String,
    index: usize,
    drop: Option<ConversationDrop>,
    line: Option<Line>,
}

#[derive(Default)]
pub(crate) struct RoomDrag {
    rects: RefCell<HashMap<String, Live<[f32; 4]>>>,
    sort: SortableState,
    id: u64,
    drag: Option<ConversationDrag>,
    dragged: bool,
    aim: Option<Aim>,
    last: f64,
}

#[derive(Hash)]
pub(super) struct RowState {
    movable: bool,
    lift: Option<u32>,
    refused: bool,
    line: Option<bool>,
}

impl RoomDrag {
    pub(crate) fn is_active(&self) -> bool {
        self.sort.is_active()
    }

    fn refused(&self) -> bool {
        let drop = self.aim.as_ref().and_then(|aim| aim.drop.as_ref());
        matches!(drop, Some(ConversationDrop::Refused { .. }))
    }

    fn track(&self, key: &str) -> Live<[f32; 4]> {
        let mut rects = self.rects.borrow_mut();
        let rect = rects.entry(key.to_owned());
        rect.or_insert_with(|| Live::new([0.; 4])).clone()
    }

    fn rect(&self, key: &str) -> Option<[f32; 4]> {
        let rect = self.rects.borrow().get(key)?.get();
        (rect[3] > 1.).then_some(rect)
    }

    fn line(&self, key: &str) -> Option<bool> {
        let line = self.aim.as_ref()?.line.as_ref()?;
        (line.key == key).then_some(line.below)
    }
}

fn drop_line(below: bool) -> El {
    el().key("drop-line").h(2.).radius(1.).fill(ring()).pin(
        Some(-layout::DROPLINEOVERHANGPX),
        (!below).then_some(-1.),
        Some(-layout::DROPLINEOVERHANGPX),
        below.then_some(-1.),
    )
}

pub(super) struct DropZone {
    rect: Live<[f32; 4]>,
    line: Option<bool>,
}

impl DropZone {
    pub(super) fn wrap(self, contents: El) -> El {
        let contents = contents.drawn_rect_into(&self.rect);
        match self.line {
            Some(below) => contents.child(drop_line(below)),
            None => contents,
        }
    }
}

pub(super) fn row_key(id: u64) -> String {
    format!("room-row-{id}")
}

impl Window {
    pub(super) fn row_state(&self, id: u64) -> RowState {
        let drag = &self.room_drag;
        let lifted = drag.is_active() && drag.id == id;
        RowState {
            movable: self.chat.sidebar.arrange.is_some(),
            lift: lifted.then(|| drag.sort.lift_offset().unwrap_or_default().to_bits()),
            refused: lifted && drag.refused(),
            line: drag.line(&row_key(id)),
        }
    }

    pub(super) fn drag_button(&self, id: u64, button: El, state: &RowState) -> El {
        if !state.movable {
            return button;
        }
        button
            .drag_threshold(layout::DRAGSLACKPX)
            .touch_drag_axis(true)
            .on_secondary_press(move |s: &mut Window, point, _| {
                s.overlay = Some(Overlay::Room { id, point })
            })
            .on_drag(move |s: &mut Window, drag, tx| s.drag_room(id, drag, tx))
    }

    pub(super) fn drag_row(&self, id: u64, row: El, state: &RowState) -> El {
        let mut row = row.drawn_rect_into(&self.room_drag.track(&row_key(id)));
        if let Some(offset) = state.lift {
            row = row
                .offset(0., f32::from_bits(offset))
                .offset_motion(Anim::INSTANT)
                .raise()
                .fill(sidebar_colors().bg)
                .radius(radius_lg(self.rem()))
                .border(1., if state.refused { danger() } else { edge() })
                .shadow(14., 28., Color::BLACK.alpha(0.3));
        }
        match state.line {
            Some(below) => row.child(drop_line(below)),
            None => row,
        }
    }

    pub(super) fn drop_zone(&self, zone: &str) -> DropZone {
        DropZone {
            rect: self.room_drag.track(zone),
            line: self.room_drag.line(zone),
        }
    }

    pub(super) fn empty_zone(&self, zone: &'static str, rooms: &[usize]) -> Option<El> {
        let labels = self.chat.sidebar.arrange.as_ref()?;
        let lifted = self.room_drag.drag.as_ref()?;
        let accepts = lifted.targets.iter().any(|target| target.list == zone);
        if !rooms.is_empty() || !accepts || !self.room_drag.is_active() {
            return None;
        }
        let rem = self.rem();
        let pinned = zone == PINNED_ZONE;
        let title = if pinned {
            labels.empty.as_str()
        } else {
            layout::GROUP_DIRECT
        };
        let hint = row()
            .key(format!("empty-{zone}"))
            .center_y()
            .px(0.5 * rem)
            .radius(radius_lg(rem))
            .border(1., sidebar_colors().border)
            .fill(sidebar_colors().bg)
            .child(sidebar_note(title, rem).pl(0.));
        let hint = self.drop_zone(zone).wrap(hint);
        Some(if pinned {
            let top = self.network_drag.scroll.get().offset[1];
            let inset = layout::SIDEINSET * rem;
            hint.h(2. * rem + 2.)
                .raise()
                .pin(Some(inset), Some(top), Some(inset), None)
        } else {
            hint.w_full().h(layout::SIDEROW * rem)
        })
    }

    fn aim_room(&self, id: u64, y: f32, targets: &[blabbrr_core::DropTarget]) -> Option<Aim> {
        let drag = &self.room_drag;
        let sidebar = &self.chat.sidebar;
        let collapsed = self.collapsed();
        let shown = |section: &&NetworkSection| !collapsed.muted || section.holds_active;
        let following = sidebar.following.iter().filter(|_| !collapsed.following);
        let networks = following
            .chain(sidebar.quiet.iter().filter(shown))
            .map(|section| network_zone(section.id));
        let distance = |[_, top, _, height]: [f32; 4]| (top - y).max(y - top - height).max(0.);
        let list = [PINNED_ZONE.to_owned(), DIRECT_ZONE.to_owned()]
            .into_iter()
            .chain(networks)
            .filter_map(|zone| drag.rect(&zone).map(|rect| (zone, rect)))
            .min_by(|a, b| distance(a.1).total_cmp(&distance(b.1)))?
            .0;
        let closed =
            (list == PINNED_ZONE && collapsed.pinned) || (list == DIRECT_ZONE && collapsed.direct);
        let target = targets.iter().find(|target| target.list == list);
        let others: Vec<_> = target
            .filter(|_| !closed)
            .iter()
            .flat_map(|target| &target.rooms)
            .filter(|&&room| room != id)
            .filter_map(|&room| Some((row_key(room), drag.rect(&row_key(room))?)))
            .collect();
        let above = |rect: &[f32; 4]| rect[1] + rect[3] * 0.5 < y;
        let index = others.iter().filter(|(_, rect)| above(rect)).count();
        let drop = self.chat.conversation_drop(id, &collapsed, &list, index);
        let line = matches!(drop, Some(ConversationDrop::Move { .. })).then(|| {
            let below = index == others.len();
            let row = others.get(index).or(others.last());
            Line {
                key: row.map_or_else(|| list.clone(), |(key, _)| key.clone()),
                below,
            }
        });
        Some(Aim {
            list,
            index,
            drop,
            line,
        })
    }

    fn drag_room(&mut self, id: u64, drag: &mut Drag, tx: &mut Tx) {
        if drag.phase == Phase::Down {
            self.room_drag.dragged = false;
        }
        if drag.touch() {
            return tx.live_only();
        }
        let mut point = drag.window_point();
        let clock = tx.clock();
        let state = &mut self.room_drag;
        let key = row_key(id);
        let scroll = self.network_drag.scroll.get();
        let layout = SortableLayout {
            groups: vec![SortableGroupLayout {
                id: None,
                label: String::new(),
                header_rect: None,
                body_rect: None,
                collapsed: false,
                items: vec![SortableItemLayout {
                    id: key.clone(),
                    label: String::new(),
                    rect: state.rect(&key).unwrap_or_default(),
                }],
            }],
            scroll_offset: scroll.offset[1],
            max_scroll: scroll.max[1],
            viewport_rect: Some(self.network_drag.viewport),
        };
        if drag.phase == Phase::Down {
            let rect = layout.groups[0].items[0].rect;
            let grab_offset = [point[0] - rect[0], point[1] - rect[1]];
            drag.data = rect[3] * 0.5 - grab_offset[1];
            let sort = std::mem::take(&mut state.sort);
            *state = RoomDrag {
                rects: std::mem::take(&mut state.rects),
                sort,
                id,
                last: clock,
                ..Default::default()
            };
            let sidebar = &self.chat.sidebar;
            let direct = !sidebar.direct.is_empty() || !sidebar.direct_menu.is_empty();
            for (zone, drawn) in [
                (PINNED_ZONE, !sidebar.pinned.is_empty()),
                (DIRECT_ZONE, direct),
            ] {
                if !drawn && let Some(rect) = state.rects.borrow().get(zone) {
                    rect.set([0.; 4]);
                }
            }
            state.sort.step(
                SortableEvent::PointerDown {
                    item_id: key,
                    item_label: String::new(),
                    group: None,
                    index: 0,
                    point,
                    grab_offset,
                },
                &layout,
            );
            return tx.live_only();
        }
        let active = state.sort.is_active();
        if !active && drag.dx.hypot(drag.dy) <= layout::DRAGSLACKPX {
            point = [point[0] - drag.dx, point[1] - drag.dy];
        }
        let dt_secs = if active {
            (clock - state.last) as f32
        } else {
            0.
        };
        state.last = clock;
        if !drag.cancelled() {
            let motion = SortableEvent::PointerMove {
                point,
                dt_secs,
                repeat: tx.drag_repeat(),
            };
            for effect in state.sort.step(motion, &layout) {
                match effect {
                    SortableEffect::ScrollTo(y) => tx.scroll_to_y("rooms", y),
                    SortableEffect::DragRepeatAfter(delay) => tx.drag_repeat_after(delay),
                    _ => {}
                }
            }
            if !state.sort.is_active() {
                if drag.phase == Phase::Up {
                    state.sort.cancel();
                }
                return tx.live_only();
            }
            let lifted = self.chat.conversation_drag(id, &self.collapsed());
            if !active && let Some(lifted) = &lifted {
                tx.announce(lifted.lifted.clone(), rune::LiveRegion::Polite);
            }
            let targets = lifted.as_ref().map_or(&[][..], |lifted| &lifted.targets);
            let aim = self.aim_room(id, point[1] + drag.data, targets);
            let place = |aim: &Option<Aim>| {
                let aim = aim.as_ref()?;
                aim.drop.is_some().then(|| (aim.list.clone(), aim.index))
            };
            if place(&aim) != place(&self.room_drag.aim)
                && drag.phase == Phase::Move
                && let Some(drop) = aim.as_ref().and_then(|aim| aim.drop.as_ref())
            {
                let (ConversationDrop::Refused { refusal: text }
                | ConversationDrop::Move { over: text, .. }) = drop;
                tx.announce(text.clone(), rune::LiveRegion::Polite);
            }
            let state = &mut self.room_drag;
            state.dragged = true;
            state.aim = aim;
            state.drag = lifted;
        }
        if drag.phase == Phase::Up {
            let state = &mut self.room_drag;
            state.sort.cancel();
            let drop = state.aim.take().and_then(|aim| aim.drop);
            let back = state.drag.take().map(|lifted| lifted.back);
            match drop.filter(|_| !drag.cancelled()) {
                Some(ConversationDrop::Move {
                    change, dropped, ..
                }) => {
                    self.chat.drop_conversation(id, &change);
                    tx.announce(dropped, rune::LiveRegion::Polite);
                }
                Some(ConversationDrop::Refused { refusal }) => self.notices.note(&refusal, tx),
                None => {
                    if let Some(back) = back {
                        tx.announce(back, rune::LiveRegion::Polite);
                    }
                }
            }
        }
    }

    pub(super) fn open_room(&mut self, id: u64, tx: &mut Tx) {
        if self.chat.sidebar.arrange.is_none()
            || tx.press_point().is_none()
            || !self.room_drag.dragged
        {
            self.open(id, tx);
        }
    }
}
