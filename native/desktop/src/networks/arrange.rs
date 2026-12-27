use super::*;
use blabbrr_core::{Channel, ConversationDrag, ConversationDrop};
use rune::{Anim, Drag, Phase};
use rune_kit_core::SortableState;
use rune_kit_core::sortable::{
    SortableEffect, SortableEvent, SortableGroupLayout, SortableItemLayout, SortableLayout,
};

const SLIDE: rune::Spring = rune::tok::motion::SNAPPY;
pub(super) const PINNED_ZONE: &str = "pinned";
pub(super) const DIRECT_ZONE: &str = "direct";

pub(super) fn network_zone(id: u64) -> String {
    format!("network:{id}")
}

#[derive(Clone, Copy)]
struct Shift {
    zone: &'static str,
    below: f32,
    by: f32,
}

impl Shift {
    fn at(self, top: f32) -> f32 {
        if top >= self.below { self.by } else { 0. }
    }
}

struct Aim {
    list: String,
    index: usize,
    drop: Option<ConversationDrop>,
    emptied: Option<Shift>,
    added: Option<Shift>,
    removed: f32,
    slides: HashMap<String, f32>,
}

fn slides(
    rects: &HashMap<String, [f32; 4]>,
    from: [f32; 4],
    to: Option<f32>,
    shifts: [Option<Shift>; 2],
) -> HashMap<String, f32> {
    let [_, from, _, height] = from;
    let to = to.unwrap_or(f32::INFINITY);
    let slide = |top: f32| {
        let shifted: f32 = shifts.iter().flatten().map(|shift| shift.at(top)).sum();
        shifted
            + if top >= to && top < from {
                height
            } else if top > from && top < to {
                -height
            } else {
                0.
            }
    };
    let slid = rects
        .iter()
        .map(|(key, rect)| (key.clone(), slide(rect[1])));
    slid.filter(|(_, by)| *by != 0.).collect()
}

#[derive(Default)]
pub(crate) struct RoomDrag {
    rects: HashMap<String, [f32; 4]>,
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
    slide: u32,
    dropped: bool,
}

impl RoomDrag {
    pub(crate) fn is_active(&self) -> bool {
        self.sort.is_active()
    }

    fn refused(&self) -> bool {
        let drop = self.aim.as_ref().and_then(|aim| aim.drop.as_ref());
        matches!(drop, Some(ConversationDrop::Refused { .. }))
    }

    fn rect(&self, key: &str) -> Option<[f32; 4]> {
        self.rects.get(key).copied().filter(|rect| rect[3] > 1.)
    }

    pub(super) fn slide(&self, key: &str) -> f32 {
        let slides = self.aim.as_ref().map(|aim| &aim.slides);
        slides
            .and_then(|slides| slides.get(key))
            .map_or(0., |by| *by)
    }

    pub(super) fn leaves(&self, zone: &str) -> bool {
        self.emptied().is_some_and(|emptied| emptied.zone == zone)
    }

    fn emptied(&self) -> Option<Shift> {
        self.aim.as_ref().and_then(|aim| aim.emptied)
    }

    fn added(&self) -> Option<Shift> {
        self.aim.as_ref().and_then(|aim| aim.added)
    }

    pub(super) fn guide(&self, network: u64, rooms: &[usize], channels: &[Channel]) -> [f32; 2] {
        let top = self.slide(&header_key(network));
        let split = self.aim.as_ref().is_some_and(|aim| {
            aim.list == network_zone(network)
                || rooms.iter().any(|&index| channels[index].id == self.id)
        });
        let shifts = [self.emptied(), self.added()];
        let shifted: f32 = shifts.iter().flatten().map(|shift| shift.by).sum();
        let removed = self.aim.as_ref().map_or(0., |aim| aim.removed);
        [top, if split { shifted - removed } else { top }]
    }
}

pub(super) fn tracked(key: String, contents: El) -> El {
    contents.chain_on_layout_tx(move |s: &mut Window, rect, tx| {
        let drag = &mut s.room_drag;
        match drag.rects.get_mut(&key) {
            Some(saved) => *saved = rect,
            None => {
                drag.rects.insert(key.clone(), rect);
            }
        }
        if drag.sort.dragging_id() == Some(key.as_str()) {
            tx.recheck_held_drag(format!("room-{}", drag.id));
        }
        tx.live_only();
    })
}

pub(super) fn header_key(network: u64) -> String {
    format!("network-row-{network}")
}

pub(super) fn row_key(id: u64) -> String {
    format!("room-row-{id}")
}

impl Window {
    pub(crate) fn arranging(&self) -> bool {
        self.following_sort.is_active() || self.quiet_sort.is_active() || self.room_drag.is_active()
    }

    pub(super) fn row_state(&self, id: u64) -> RowState {
        let drag = &self.room_drag;
        let lifted = drag.is_active() && drag.id == id;
        RowState {
            movable: self.chat.sidebar.arrange.is_some(),
            lift: lifted.then(|| drag.sort.lift_offset().unwrap_or_default().to_bits()),
            refused: lifted && drag.refused(),
            slide: drag.slide(&row_key(id)).to_bits(),
            dropped: drag.dragged && drag.id == id,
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
        let key = row_key(id);
        let mut row = tracked(key.clone(), row).offset(0., f32::from_bits(state.slide));
        if state.dropped {
            row = row.matched(format!("fly-{key}")).matched_motion(SLIDE);
        }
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
        row
    }

    pub(super) fn slide(&self, key: String, contents: El) -> El {
        let by = self.room_drag.slide(&key);
        tracked(key, contents).offset(0., by)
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
        Some(if pinned {
            let hint = if self.room_drag.added().is_some() {
                let heading = group_heading(layout::GROUP_PINNED, false, rem);
                col()
                    .key("added-pinned")
                    .fill(sidebar_colors().bg)
                    .child(heading.child(group_arrow(self.collapsed().pinned)))
            } else {
                hint
            };
            let top = self.network_drag.scroll.get().offset[1];
            let inset = layout::SIDEINSET * rem;
            tracked(zone.to_owned(), hint).h(2. * rem + 2.).raise().pin(
                Some(inset),
                Some(top),
                Some(inset),
                None,
            )
        } else {
            self.slide(zone.to_owned(), hint)
                .w_full()
                .h(layout::SIDEROW * rem)
        })
    }

    fn emptied_by(&self, id: u64) -> Option<Shift> {
        let sidebar = &self.chat.sidebar;
        let manages = sidebar
            .direct_menu
            .iter()
            .flatten()
            .any(|item| item.command == NetworkCommand::Manage);
        let groups = [
            (PINNED_ZONE, &sidebar.pinned, false),
            (DIRECT_ZONE, &sidebar.direct, manages),
        ];
        let (zone, ..) = groups.into_iter().find(|(_, rooms, stays)| {
            !stays && matches!(rooms[..], [index] if self.chat.channels[index].id == id)
        })?;
        let [_, top, _, height] = self.room_drag.rect(zone)?;
        let row = self.room_drag.rect(&row_key(id))?;
        Some(Shift {
            zone,
            below: top + height,
            by: row[3] - height - GROUP_GAP * self.rem(),
        })
    }

    fn aim_room(&self, id: u64, y: f32, targets: &[blabbrr_core::DropTarget]) -> Option<Aim> {
        let emptied = self.emptied_by(id);
        let next = self.aim_past(id, y, targets, emptied);
        if emptied.is_none() || next.as_ref().is_some_and(|aim| aim.emptied.is_some()) {
            return next;
        }
        self.aim_past(id, y, targets, None)
    }

    fn aim_past(
        &self,
        id: u64,
        y: f32,
        targets: &[blabbrr_core::DropTarget],
        emptied: Option<Shift>,
    ) -> Option<Aim> {
        let drag = &self.room_drag;
        let sidebar = &self.chat.sidebar;
        let collapsed = self.collapsed();
        let shown = |section: &&NetworkSection| !collapsed.muted || section.holds_active;
        let following = sidebar.following.iter().filter(|_| !collapsed.following);
        let networks = following
            .chain(sidebar.quiet.iter().filter(shown))
            .filter_map(|section| {
                let rect = self.network_drag.bounds.get(&section.id)?;
                Some((network_zone(section.id), *rect))
            });
        let at = |top: f32| y - emptied.map_or(0., |emptied| emptied.at(top));
        let from = drag.rect(&row_key(id))?;
        let distance = |list: &str, [_, top, _, height]: [f32; 4]| {
            let y = at(top);
            let height = if list == PINNED_ZONE && drag.added().is_some() && !collapsed.pinned {
                layout::SIDEROW * self.rem() + from[3]
            } else {
                height
            };
            (top - y).max(y - top - height).max(0.)
        };
        let (list, zone) = [PINNED_ZONE, DIRECT_ZONE]
            .into_iter()
            .filter_map(|zone| Some((zone.to_owned(), drag.rect(zone)?)))
            .chain(networks)
            .min_by(|a, b| distance(&a.0, a.1).total_cmp(&distance(&b.0, b.1)))?;
        let closed =
            (list == PINNED_ZONE && collapsed.pinned) || (list == DIRECT_ZONE && collapsed.direct);
        let target = targets.iter().find(|target| target.list == list);
        let others: Vec<_> = target
            .filter(|_| !closed)
            .iter()
            .flat_map(|target| &target.rooms)
            .filter(|&&room| room != id)
            .filter_map(|&room| drag.rect(&row_key(room)))
            .collect();
        let above = |rect: &[f32; 4]| rect[1] + rect[3] * 0.5 < at(rect[1]);
        let index = others.iter().filter(|rect| above(rect)).count();
        let drop = self.chat.conversation_drop(id, &collapsed, &list, index);
        let hidden = closed
            || (!self.folded.is_empty()
                && self.chat.active != Some(id)
                && self.chat.channels.iter().any(|room| {
                    room.id == id
                        && !room.waiting
                        && self.folded.contains(&room.network)
                        && list == network_zone(room.network)
                }));
        let adds = list == PINNED_ZONE && sidebar.pinned.is_empty();
        let direct_hint =
            list == DIRECT_ZONE && sidebar.direct.is_empty() && sidebar.direct_menu.is_empty();
        let hint = adds || direct_hint;
        let moves = matches!(drop, Some(ConversationDrop::Move { .. }));
        let emptied = emptied.filter(|emptied| moves && emptied.zone != list);
        let added = (moves && adds).then(|| Shift {
            zone: PINNED_ZONE,
            below: zone[1],
            by: (layout::SIDEROW + GROUP_GAP) * self.rem(),
        });
        let slides = if moves {
            let bottom = |rect: &[f32; 4]| rect[1] + rect[3];
            let empty = if hint && zone[1] < from[1] {
                zone[1]
            } else {
                bottom(&zone)
            };
            let row = others.get(index).map(|rect| rect[1]);
            let next = target
                .and_then(|target| target.next)
                .and_then(|room| drag.rect(&row_key(room)))
                .map(|rect| rect[1]);
            let to = row.or(others.last().map(bottom)).or(next).unwrap_or(empty);
            slides(&drag.rects, from, (!hidden).then_some(to), [emptied, added])
        } else {
            HashMap::new()
        };
        Some(Aim {
            list,
            index,
            drop,
            emptied,
            added,
            removed: if moves && hidden { from[3] } else { 0. },
            slides,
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
                if !drawn {
                    state.rects.remove(zone);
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
        tx.animated();
        tx.motion(SLIDE);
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
