use super::*;
use rune::{Drag, Phase, icon};
use rune_kit_core::headless::{Toast, ToastEntry, ToastEvent, ToastRegion, ToastStack, toast};

enum Kind {
    Session,
    Note,
    Error,
    Success,
    Preview { label: String, undo: media::Undo },
}

struct Notice {
    message: String,
    kind: Kind,
}

#[derive(Default)]
pub(super) struct Notices {
    watching_soju: bool,
    stack: ToastStack<Notice>,
    swipe: Option<(u64, f32)>,
}

impl Notices {
    fn step(&mut self, event: ToastEvent<Notice>, tx: &mut Tx) {
        let _ = self.stack.step(event);
        if let Some(due) = self.stack.next_due() {
            tx.wake_at(due);
        }
    }

    fn session(&self) -> Option<&ToastEntry<Notice>> {
        self.stack
            .entries()
            .iter()
            .find(|e| matches!(e.options.kind, Kind::Session))
    }

    fn show(&mut self, kind: Kind, message: String, tx: &mut Tx) {
        if message.is_empty() {
            return;
        }
        let (key, duration) = match &kind {
            Kind::Session => ("session".into(), layout::SESSIONNOTICEMS),
            Kind::Success => ("success".into(), layout::TOASTMS),
            Kind::Preview {
                undo: media::Undo::Room(room, _),
                ..
            } => (format!("preview-{room}"), layout::TOASTMS),
            _ => (message.clone(), layout::TOASTMS),
        };
        self.step(
            ToastEvent::Shown {
                key,
                options: Notice { message, kind },
                secs: Some(f64::from(duration) / 1000.),
                now: tx.clock(),
            },
            tx,
        );
    }

    pub(super) fn note(&mut self, message: &str, tx: &mut Tx) {
        self.show(Kind::Note, message.into(), tx);
    }

    pub(super) fn success(&mut self, message: String, tx: &mut Tx) {
        self.show(Kind::Success, message, tx);
    }

    pub(super) fn preview(
        &mut self,
        message: String,
        label: String,
        undo: media::Undo,
        tx: &mut Tx,
    ) {
        self.show(Kind::Preview { label, undo }, message, tx);
    }

    fn dismiss(&mut self, id: u64, tx: &mut Tx) {
        self.step(
            ToastEvent::Dismissed {
                id: Some(id),
                now: tx.clock(),
            },
            tx,
        );
    }

    pub(super) fn view(&self, width: f32, rem: f32) -> Option<El> {
        let front = self.stack.front()?;
        let (side, top) = if width <= 600. {
            (layout::TOASTMOBILEOFFSET, layout::TOASTMOBILEOFFSET)
        } else {
            ((width - 356.) / 2., layout::TOASTOFFSET)
        };
        let region = ToastRegion::new()
            .pin(Some(side), Some(top), Some(side), None)
            .gap(layout::TOASTGAP)
            .on_hover_change(|s: &mut Window, over, tx| {
                let now = tx.clock();
                s.notices.step(
                    if over {
                        ToastEvent::PointerOver { now }
                    } else {
                        ToastEvent::PointerLeft { now }
                    },
                    tx,
                );
            });
        let entries = self.stack.entries().iter().rev().take(toast::VISIBLE);
        if self.stack.stack().expanded() {
            return Some(
                region
                    .toasts(entries.map(|entry| self.card(entry, rem)))
                    .build(),
            );
        }
        let mut region = region;
        for i in (1..entries.len()).rev() {
            let offset = i as f32 * layout::TOASTGAP;
            region = region.toast(surface(rem).scale(1. - toast::SHRINK * i as f32).pin(
                Some(0.),
                Some(offset),
                Some(0.),
                Some(-offset),
            ));
        }
        Some(region.toast(self.card(front, rem)).build())
    }

    fn card(&self, entry: &ToastEntry<Notice>, rem: f32) -> El {
        let id = entry.id;
        let notice = &entry.options;
        let key = match notice.kind {
            Kind::Session => "session".to_owned(),
            Kind::Success => "success".to_owned(),
            Kind::Preview { .. } if self.stack.front().is_some_and(|front| front.id == id) => {
                "preview".to_owned()
            }
            _ => format!("notice-{id}"),
        };
        let mut body = surface(rem).w_full().padding(17.).center_y().gap(6.);
        let symbol = match notice.kind {
            Kind::Error => Some(&chrome::ERROR),
            Kind::Success => Some(&chrome::SUCCESS),
            _ => None,
        };
        if let Some(glyph) = symbol {
            body = body.child(icon(glyph, 16.).color(popover_ink()).mr(1.));
        }
        body = body.child(
            text(notice.message.clone())
                .key(format!("{key}-message"))
                .font(TextStyle::new(13., 500.).lh(19.5))
                .color(popover_ink())
                .grow(1.)
                .min_w(0.)
                .wrap(),
        );
        if let Kind::Preview { label, .. } = &notice.kind {
            let button = if self.stack.front().is_some_and(|front| front.id == id) {
                "undo-preview".to_owned()
            } else {
                format!("undo-preview-{id}")
            };
            body = body.child(
                row()
                    .key(button)
                    .label(label.clone())
                    .role("button")
                    .focusable(true)
                    .cursor(Cursor::Pointer)
                    .min_w(layout::TOASTACTIONMINWIDTH)
                    .px(8.)
                    .h(24.)
                    .center()
                    .fill(popover_ink())
                    .radius(4.)
                    .child(
                        text(label.clone())
                            .color(popover())
                            .font(TextStyle::new(12., 500.)),
                    )
                    .on_press(move |s: &mut Window, tx: &mut Tx| s.undo_notice(id, tx)),
            );
        }
        if let Some((target, dy)) = self.swipe
            && target == id
        {
            body = body.transform_matrix([1., 0., 0., 1., 0., dy]);
        }
        Toast::new(format!("{key}-toast"))
            .label(notice.message.clone())
            .content(body.on_drag(move |s: &mut Window, drag, tx| s.swipe_notice(id, drag, tx)))
            .build()
    }
}

fn surface(rem: f32) -> El {
    row()
        .fill(popover())
        .border(1., edge())
        .radius(0.55 * rem)
        .shadow(4., 12., Color::BLACK.alpha(0.1))
}

impl Window {
    pub(super) fn poll_notices(&mut self, now: f64, tx: &mut Tx) -> bool {
        let mut changed = false;
        let watching = self.screen == Screen::Soju && self.form.data["progress"].is_boolean();
        if watching != self.notices.watching_soju {
            self.notices.watching_soju = watching;
            self.chat.watch_soju(watching);
        }
        if !self.chat.problem.is_empty() {
            self.notices
                .show(Kind::Error, std::mem::take(&mut self.chat.problem), tx);
            changed = true;
        }
        let session = self.notices.session();
        if self.chat.session_notice.as_deref() != session.map(|e| e.options.message.as_str()) {
            if let Some(message) = self.chat.session_notice.clone() {
                self.notices.show(Kind::Session, message, tx);
            } else if let Some(entry) = session {
                self.notices.dismiss(entry.id, tx);
            }
            changed = true;
        }
        if let Some(due) = self.notices.stack.next_due() {
            if due > now {
                tx.wake_at(due);
            } else {
                self.notices.step(ToastEvent::Tick { now }, tx);
                if self.chat.session_notice.is_some() && self.notices.session().is_none() {
                    self.chat.dismiss_notice();
                }
                changed = true;
            }
        }
        changed
    }

    fn undo_notice(&mut self, id: u64, tx: &mut Tx) {
        let Some(entry) = self.notices.stack.entries().iter().find(|e| e.id == id) else {
            return;
        };
        if let Kind::Preview { undo, .. } = &entry.options.kind {
            let undo = undo.clone();
            self.notices.dismiss(id, tx);
            self.undo_preview(undo);
            if self.screen == Screen::None && self.overlay.is_none() {
                tx.focus("composer", false);
            }
        }
    }

    fn swipe_notice(&mut self, id: u64, drag: &mut Drag, tx: &mut Tx) {
        let now = tx.clock();
        match drag.phase {
            Phase::Down => {
                drag.data = now as f32;
                self.notices.step(ToastEvent::Pressed { now }, tx);
            }
            Phase::Move => self.notices.swipe = Some((id, drag.dy.min(0.))),
            Phase::Up => {
                self.notices.swipe = None;
                self.notices.step(ToastEvent::Released { now }, tx);
                let travel = -drag.dy;
                if !drag.cancelled()
                    && travel > 4.
                    && (travel >= 45. || travel > 110. * (now as f32 - drag.data))
                {
                    if self.notices.session().is_some_and(|e| e.id == id) {
                        self.chat.dismiss_notice();
                    }
                    self.notices.dismiss(id, tx);
                }
            }
        }
    }
}
