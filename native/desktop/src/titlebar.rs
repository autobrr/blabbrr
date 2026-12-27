//! The title bar blabbrr draws in place of the desktop's: Back, Forward and Jump to.

use super::*;

pub(super) const SETTING: &str = "titlebar";
pub(super) const TITLE: &str = "Title bar";
pub(super) const SYSTEM: &str = "System";
pub(super) const OWN: &str = "blabbrr";

/// Rems. Rune keeps its window buttons in a band this tall.
const HEIGHT: f32 = 2.5;
const ARROW: f32 = 1.75;
const FIELD: f32 = 22.5;
/// The narrowest field worth centring in the window. Below it the field takes the room left.
const CENTRED: f32 = 14.;

/// Only Linux lets Rune's frame stand in for the desktop's by choice.
pub(super) fn offered() -> bool {
    cfg!(target_os = "linux")
}

pub(super) fn chosen(settings: &Value) -> bool {
    offered() && settings[SETTING] == true
}

/// Rune picks the frame as it creates the window, so a new choice waits for the next start.
pub(super) fn hint(chosen: bool, running: bool) -> &'static str {
    if chosen == running {
        "blabbrr’s title bar has Back, Forward and Jump to. A change takes effect the next time blabbrr starts."
    } else {
        "Restart blabbrr to change the title bar."
    }
}

pub(super) fn height(rem: f32) -> f32 {
    HEIGHT * rem
}

/// What the app declares to Rune before the window opens.
pub(super) fn declared(settings: &Value) -> Option<rune::Titlebar> {
    chosen(settings).then(|| {
        rune::Titlebar::new(height(settings::rem_of(&account::opening_look(settings))))
            .own_frame(true)
    })
}

fn arrow(s: &Window, key: &str, title: &str, glyph: &'static rune::Icon, back: bool) -> El {
    let rem = s.rem();
    let button = row()
        .key(key.to_owned())
        .role("button")
        .label(title.to_owned())
        .help(title.to_owned())
        .size(ARROW * rem, ARROW * rem)
        .center()
        .radius(radius_md(rem))
        .child(rune::icon(glyph, rem).color(sidebar_colors().fg));
    // A dimmed arrow still takes its presses. Left to the strip, the clicks after the last step
    // would move the window or maximize it.
    let able = s.can_travel(back);
    let button = button
        .aria_disabled(!able)
        .on_press(move |s: &mut Window, tx: &mut Tx| {
            if able && s.travel(back, tx) {
                tx.focus("composer", false);
            }
        });
    if able {
        button.cursor(Cursor::Pointer).hover(hover())
    } else {
        button.opacity(0.4)
    }
}

fn jump(rem: f32, width: f32) -> El {
    let side = sidebar_colors();
    let size = 0.8125 * rem;
    let mut field = row()
        .key("titlebar-jump")
        .role("button")
        .label(layout::JUMP_TITLE)
        .cursor(Cursor::Pointer)
        .w(width)
        .h(1.625 * rem)
        .px(0.625 * rem)
        .gap(0.5 * rem)
        .items_center()
        .radius(radius_md(rem))
        .fill(muted())
        .border(1., side.border)
        .hover(hover())
        .child(rune::icon(&chrome::FIND, 0.875 * rem).color(side.dim))
        .child(
            label(layout::JUMP_PLACEHOLDER, size, 400., side.dim)
                .grow(1.)
                .min_w(0.)
                .truncate(),
        );
    if width >= CENTRED * rem {
        field = field.child(label(
            chrome::shortcut(&layout::JUMP_KEY.to_string()),
            0.6875 * rem,
            400.,
            side.quiet,
        ));
    }
    field.on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Jump, tx))
}

/// The strip also moves the window. Its controls take the pointer only and Tab passes them by;
/// the keys reach Back, Forward and Jump to from anywhere. A press on it leaves typing where
/// it was.
pub(super) fn view(s: &Window, insets: rune::ChromeInsets, width: f32) -> El {
    let rem = s.rem();
    let side = sidebar_colors();
    let pad = 0.5 * rem;
    let mut bar = row()
        .key("titlebar")
        .w_full()
        .h(insets.height - 1.)
        .items_center()
        .preserve_focus_on_press(true)
        .window_drag();
    if s.chatting() {
        let gap = 0.25 * rem;
        let left = insets.leading + 2. * pad + 2. * ARROW * rem + gap;
        let right = insets.trailing + pad;
        let even = left.max(right);
        let (left, right) = if width - 2. * even >= CENTRED * rem {
            (even, even)
        } else {
            (left, right)
        };
        bar = bar
            .child(
                row()
                    .w(left)
                    .pl(insets.leading + pad)
                    .gap(gap)
                    .items_center()
                    .child(arrow(s, "history-back", "Back", &chrome::LEFT, true))
                    .child(arrow(
                        s,
                        "history-forward",
                        "Forward",
                        &chrome::RIGHT,
                        false,
                    )),
            )
            .child(spacer())
            .child(jump(rem, (width - left - right).clamp(0., FIELD * rem)))
            .child(spacer())
            .child(el().w(right));
    } else {
        bar = bar.pl(insets.leading + pad + 0.25 * rem).child(label(
            "blabbrr",
            0.8125 * rem,
            600.,
            side.dim,
        ));
    }
    col()
        .w_full()
        .h(insets.height)
        .fill(side.bg)
        .child(bar)
        .child(el().w_full().h(1.).fill(side.border))
}

/// A hairline around a window that floats, which the desktop gives no shadow.
pub(super) fn outline() -> El {
    el().key("window-outline")
        .pin(Some(0.), Some(0.), Some(0.), Some(0.))
        .border(1., sidebar_colors().border)
        .inert()
}

impl Window {
    pub(super) fn set_titlebar(&mut self, on: bool) {
        self.settings[SETTING] = json!(on);
        self.version += 1;
        self.persist();
    }
}
