use super::*;
use rune::{Drag, Phase};
use rune_kit_core::sortable::{
    KeyboardStep, SortableEffect, SortableEvent, SortableGroupLayout, SortableItemLayout,
    SortableLayout,
};
use std::{cell::Cell, rc::Rc};

#[derive(Default)]
pub(crate) struct NetworkDrag {
    pub(super) bounds: HashMap<u64, [f32; 4]>,
    pub(super) scroll: Rc<Cell<rune::ScrollPos>>,
    pub(super) viewport: [f32; 4],
    pub(super) key: String,
    lifted: bool,
    last: f64,
}

fn closest_center(items: &mut [SortableItemLayout], from: usize, grab: f32) {
    let centers: Vec<_> = items
        .iter()
        .map(|item| item.rect[1] + item.rect[3] * 0.5)
        .collect();
    for (i, item) in items.iter_mut().enumerate() {
        let adjacent = if i < from {
            i + 1
        } else if i > from {
            i - 1
        } else {
            i
        };
        let boundary = (centers[i] + centers[adjacent]) * 0.5 - grab;
        item.rect[1] = boundary.next_up() - item.rect[3] * 0.5;
    }
}

#[derive(Clone, Copy)]
pub(super) struct Grip {
    pub id: u64,
    pub quiet: bool,
}

impl Grip {
    pub(super) fn button(&self, control: El, press: impl Fn(&mut Window, &mut Tx) + 'static) -> El {
        self.bind(control.on_press(move |s: &mut Window, tx: &mut Tx| {
            if tx.press_point().is_none() || !s.network_drag.lifted {
                press(s, tx);
            }
        }))
    }

    pub(super) fn bind(&self, control: El) -> El {
        let grip = *self;
        let key = control.key_ref().unwrap().to_owned();
        control
            .drag_threshold(layout::DRAGSLACKPX)
            .on_drag(move |s: &mut Window, drag, tx| {
                if drag.phase == Phase::Down {
                    s.network_drag.key.clone_from(&key);
                    s.network_drag.lifted = false;
                }
                grip.handle(s, Input::Pointer(drag), tx);
            })
    }

    pub(super) fn key(&self, s: &mut Window, event: &KeyEvent, tx: &mut Tx) -> bool {
        if event.mods
            != (rune::Mods {
                alt: true,
                ..Default::default()
            })
        {
            return false;
        }
        let step = match event.key {
            Key::Up => KeyboardStep::Up,
            Key::Down => KeyboardStep::Down,
            _ => return false,
        };
        self.handle(s, Input::Key(step), tx);
        true
    }

    fn handle(&self, s: &mut Window, input: Input, tx: &mut Tx) {
        let state = if self.quiet {
            &mut s.quiet_sort
        } else {
            &mut s.following_sort
        };
        let m = &mut s.network_drag;
        let id = self.id;
        let sections = if self.quiet {
            &s.chat.sidebar.quiet
        } else {
            &s.chat.sidebar.following
        };
        let tucked =
            self.quiet && s.settings["showMuted"] != true && matches!(input, Input::Pointer(_));
        let ids: Vec<_> = sections
            .iter()
            .filter(|row| !tucked || row.holds_active)
            .map(|row| row.id)
            .collect();
        let Some(index) = ids.iter().position(|&n| n == id) else {
            state.cancel();
            return;
        };
        let Some(items) = ids
            .iter()
            .map(|n| {
                Some(SortableItemLayout {
                    id: n.to_string(),
                    label: String::new(),
                    rect: match input {
                        Input::Key(_) => [0.; 4],
                        Input::Pointer(_) => *m.bounds.get(n)?,
                    },
                })
            })
            .collect::<Option<Vec<_>>>()
        else {
            state.cancel();
            return;
        };
        let mut layout = SortableLayout {
            groups: vec![SortableGroupLayout {
                id: None,
                label: String::new(),
                header_rect: None,
                body_rect: None,
                collapsed: false,
                items,
            }],
            scroll_offset: m.scroll.get().offset[1],
            max_scroll: m.scroll.get().max[1],
            viewport_rect: Some(m.viewport),
        };
        let resting = matches!(&input, Input::Pointer(drag) if drag.phase == Phase::Move
            && !state.is_active()
            && drag.dx.hypot(drag.dy) <= layout::DRAGSLACKPX);
        use rune_kit_core::sortable::SortablePhase;
        if matches!(input, Input::Pointer(_))
            && matches!(state.phase(),SortablePhase::Pressed {from_index,..}|SortablePhase::PointerDragging {from_index,..} if *from_index != index)
        {
            state.cancel();
            return;
        }
        let previous = state.lift_offset();
        let target = state.target().cloned();
        let event = match input {
            Input::Key(step) => SortableEvent::KeyboardDirectMove {
                item_id: id.to_string(),
                item_label: s
                    .chat
                    .networks
                    .iter()
                    .find(|n| n.id == id)
                    .unwrap()
                    .name
                    .clone(),
                group: None,
                index,
                step,
            },
            Input::Pointer(drag) => {
                let mut point = drag.window_point();
                if resting {
                    point = [point[0] - drag.dx, point[1] - drag.dy];
                }
                let dt_secs = (tx.clock() - m.last) as f32;
                m.last = tx.clock();
                if drag.phase == Phase::Down {
                    let rect = layout.groups[0].items[index].rect;
                    let grab_offset = [point[0] - rect[0], point[1] - rect[1]];
                    drag.data = rect[3] * 0.5 - grab_offset[1];
                    SortableEvent::PointerDown {
                        item_id: id.to_string(),
                        item_label: String::new(),
                        group: None,
                        index,
                        point,
                        grab_offset,
                    }
                } else {
                    closest_center(&mut layout.groups[0].items, index, drag.data);
                    let motion = SortableEvent::PointerMove {
                        point,
                        dt_secs: if state.is_active() { dt_secs } else { 0. },
                        repeat: tx.drag_repeat(),
                    };
                    if drag.phase == Phase::Move {
                        motion
                    } else {
                        if state.is_active() && !drag.cancelled() {
                            state.step(motion, &layout);
                        }
                        SortableEvent::PointerUp {
                            cancelled: drag.cancelled(),
                        }
                    }
                }
            }
        };
        let effects = state.step(event, &layout);
        m.lifted |= state.is_active();
        if previous != state.lift_offset() || state.target() != target.as_ref() {
            tx.animated();
        } else if tx.drag_repeat() {
            tx.live_only();
        }
        for effect in effects {
            match effect {
                SortableEffect::Commit(change) => s.move_network(id, ids[change.to_index]),
                SortableEffect::ScrollTo(y) => tx.scroll_to_y("rooms", y),
                SortableEffect::DragRepeatAfter(delay) => tx.drag_repeat_after(delay),
                SortableEffect::ScrollIntoView(_) => {
                    tx.scroll_into_view(format!("network-row-{id}"))
                }
                SortableEffect::Announce(text) => tx.announce(text, rune::LiveRegion::Polite),
                SortableEffect::Focus(_) => {}
            }
        }
    }
}

enum Input<'a> {
    Key(KeyboardStep),
    Pointer(&'a mut Drag),
}
