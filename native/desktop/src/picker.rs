use super::*;
use rune_kit_core::list_nav::NavStep;

pub(super) enum PickerKey {
    Enter,
    Move(PickerMove),
}

pub(super) struct PickerMove {
    step: NavStep,
    group: bool,
    opens_list: bool,
}

impl PickerKey {
    pub(super) fn opens_list(&self) -> bool {
        match self {
            Self::Enter => true,
            Self::Move(step) => step.opens_list,
        }
    }

    fn decode(ev: &KeyEvent) -> Option<Self> {
        let control = ev.mods.ctrl && !ev.mods.shift;
        let step = match &ev.key {
            Key::Enter => return Some(Self::Enter),
            Key::Home => NavStep::Home,
            Key::End => NavStep::End,
            Key::Up => NavStep::Up,
            Key::Down => NavStep::Down,
            Key::Command('n' | 'j') if control => NavStep::Down,
            Key::Command('p') if control => NavStep::Up,
            Key::Text(c) if control && matches!(c.as_str(), "n" | "j") => NavStep::Down,
            Key::Text(c) if control && c == "p" => NavStep::Up,
            _ => return None,
        };
        let step = match (ev.mods.logo, step) {
            (true, NavStep::Up) => NavStep::Home,
            (true, NavStep::Down) => NavStep::End,
            _ => step,
        };
        Some(Self::Move(PickerMove {
            step,
            group: ev.mods.alt,
            opens_list: matches!(ev.key, Key::Up | Key::Down),
        }))
    }
}

impl PickerMove {
    pub(super) fn target(self, current: usize, len: usize) -> Option<usize> {
        self.step.target(Some(current), len, true)
    }

    pub(super) fn grouped(self, current: usize, palette: &blabbrr_core::Palette) -> Option<usize> {
        let mut start = 0;
        let mut previous = None;
        for group in &palette.groups {
            if group.items.is_empty() {
                continue;
            }
            let end = start + group.items.len();
            if self.group {
                match self.step {
                    NavStep::Up if start <= current && current < end && previous.is_some() => {
                        return previous;
                    }
                    NavStep::Down if current < start => return Some(start),
                    _ => {}
                }
            }
            previous = Some(start);
            start = end;
        }
        self.target(current, start)
    }
}

impl Form {
    pub(super) fn picker_filter(
        &self,
        title: &str,
        handle: impl Fn(&mut Window, PickerKey, &mut Tx) + 'static,
    ) -> El {
        self.filter(title, move |s, ev, tx| {
            let Some(key) = PickerKey::decode(ev) else {
                return false;
            };
            handle(s, key, tx);
            true
        })
        .role("combobox")
    }
}
