use super::*;

const STRIP: f32 = 40.;
/// Three of Rune's round window buttons at the right.
const BUTTONS: f32 = 116.;

fn rect(rt: &Runtime<Window>, key: &str) -> [f32; 4] {
    rt.elements()
        .into_iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some(key))
        .unwrap_or_else(|| panic!("missing {key}"))
        .rect
}

fn disabled(rt: &Runtime<Window>, key: &str) -> bool {
    rt.elements()
        .into_iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some(key))
        .unwrap_or_else(|| panic!("missing {key}"))
        .disabled
}

/// Rune reports a title bar height only for a frame it draws, which a run without a window
/// never has.
fn frame(rt: &mut Runtime<Window>, shown: bool) {
    let mut insets = rune::ChromeInsets::default();
    if shown {
        insets.height = STRIP;
        insets.trailing = BUTTONS;
    }
    rt.set_chrome_insets(insets);
    rt.settle_all();
    rt.frame(0.016);
}

#[test]
fn only_linux_declares_the_saved_choice() {
    let on = json!({"titlebar": true, "size": layout::SIZES.len() - 1});
    assert!(titlebar::declared(&json!({})).is_none());
    assert!(titlebar::declared(&json!({"titlebar": false})).is_none());
    let declared = titlebar::declared(&on);
    assert_eq!(declared.is_some(), cfg!(target_os = "linux"));
    if let Some(declared) = declared {
        assert!(declared.has_own_frame(), "KDE and X11 kept their frame");
        assert!(declared.has_controls());
        assert_eq!(
            declared.height(),
            2.5 * layout::SIZES[layout::SIZES.len() - 1]
        );
    }
    assert_eq!(titlebar::height(16.), STRIP);
    let wait = "A change takes effect the next time blabbrr starts.";
    for same in [false, true] {
        assert!(titlebar::hint(same, same).ends_with(wait));
        assert_eq!(
            titlebar::hint(same, !same),
            "Restart blabbrr to change the title bar."
        );
    }
}

#[test]
fn sign_in_sits_below_the_strip() {
    let mut rt = app().headless_runtime((1280., 800.), Env::new(true, 1.));
    rt.frame(0.016);
    assert!(
        rt.find("titlebar").is_none(),
        "the desktop's frame drew a strip"
    );
    let card = rect(&rt, "gate-card");
    frame(&mut rt, true);
    assert_eq!(rect(&rt, "titlebar"), [0., 0., 1280., STRIP - 1.]);
    let below = rect(&rt, "gate-card");
    assert_eq!(below[2..], card[2..], "the strip resized sign in");
    assert_eq!(below[0], card[0]);
    assert_eq!(below[1], card[1] + STRIP / 2., "sign in left the middle");
    assert!(below[1] >= STRIP && below[1] + below[3] <= 800.);
    for key in ["history-back", "history-forward", "titlebar-jump"] {
        assert!(rt.find(key).is_none(), "{key} before signing in");
    }
    assert_eq!(rect(&rt, "window-outline"), [0., 0., 1280., 800.]);
    rt.set_maximized(true);
    rt.frame(0.016);
    assert!(
        rt.find("window-outline").is_none(),
        "outlined a full screen"
    );
    rt.set_maximized(false);
    rt.set_viewport((320., 480.), 1.);
    rt.settle_all();
    rt.frame(0.016);
    let small = rect(&rt, "gate-card");
    assert!(small[0] >= 0. && small[0] + small[2] <= 320.);
    assert!(small[1] >= STRIP);
    frame(&mut rt, false);
    assert!(rt.find("titlebar").is_none());
    assert!(rt.find("window-outline").is_none());
}

/// Runs inside the conversations scenario, with `query` open and `to` one step back.
pub(super) fn strip(rt: &mut Runtime<Window>, to: u64, query: u64) {
    let (width, height) = (1280., 800.);
    let moved = ["header", "sidebar", "timeline", "compose-area"];
    let menu = |rt: &mut Runtime<Window>| {
        let (x, y) = rt.find(&format!("room-{to}")).expect("sidebar room");
        rt.pointer_move(x, y);
        rt.frame(0.016);
        rt.secondary_down(x, y);
        rt.secondary_up(x, y);
        rt.settle_all();
        rt.frame(0.016);
        let first = rt
            .elements()
            .into_iter()
            .filter(|e| {
                !e.exiting
                    && e.key
                        .as_deref()
                        .is_some_and(|k| k.starts_with("room-action-"))
            })
            .map(|e| e.rect)
            .min_by(|a, b| a[1].total_cmp(&b[1]))
            .expect("room menu");
        rt.key(Key::Escape.into());
        rt.settle_all();
        rt.frame(0.016);
        assert!(rt.state.overlay.is_none());
        [first[0] - x, first[1] - y]
    };
    let notice = |rt: &mut Runtime<Window>| {
        rt.update(|s, tx| s.notices.note("Below the title bar", tx));
        rt.settle_all();
        rt.frame(0.016);
        let region = rect(rt, "toast-region");
        rt.update(|s, _| s.notices = Default::default());
        rt.frame(0.016);
        region
    };
    // An earlier notice would cover the header at phone width.
    rt.update(|s, _| s.chat.dismiss_notice());
    rt.set_viewport((width, height), 1.);
    rt.settle_all();
    rt.frame(0.016);
    assert!(rt.find("titlebar").is_none());
    assert!(rt.find("jump-to").is_some());
    let native: Vec<_> = moved.iter().map(|key| rect(rt, key)).collect();
    let native_menu = menu(rt);
    let native_notice = notice(rt);

    frame(rt, true);
    assert_eq!(rect(rt, "titlebar"), [0., 0., width, STRIP - 1.]);
    // The strip takes its height from the sidebar and the transcript. The composer keeps the
    // bottom of the window.
    for (key, before) in moved.iter().zip(&native) {
        let [x, y, w, h] = *before;
        let expected = match *key {
            "header" => [x, y + STRIP, w, h],
            "compose-area" => [x, y, w, h],
            _ => [x, y + STRIP, w, h - STRIP],
        };
        assert_eq!(rect(rt, key), expected, "{key} beside the strip");
    }
    assert_eq!(menu(rt), native_menu, "a menu opened away from the pointer");
    let toast = notice(rt);
    assert_eq!(
        toast[1],
        native_notice[1] + STRIP,
        "a notice covered the strip"
    );
    assert!(rt.find("jump-to").is_none(), "Jump to is offered twice");
    assert!(rt.find("search").is_some());
    let outline = rt
        .elements()
        .into_iter()
        .find(|e| e.key.as_deref() == Some("window-outline"))
        .unwrap();
    assert!(outline.inert);
    assert_eq!(outline.rect, [0., 0., width, height]);

    let ways = |rt: &Runtime<Window>| {
        [
            !disabled(rt, "history-back"),
            !disabled(rt, "history-forward"),
        ]
    };
    assert_eq!(ways(rt), [true, false]);
    replace_input(rt, "composer", "kept behind the strip");
    click(rt, "history-forward");
    assert_eq!(rt.state.chat.active, Some(query), "a dimmed arrow moved");
    assert_focused(rt, "composer");
    // A press on the empty strip moves the window and leaves typing alone.
    let (x, y) = (rect(rt, "titlebar-jump")[0] - 24., STRIP / 2.);
    rt.pointer_down(x, y);
    rt.pointer_up(x, y);
    rt.frame(0.016);
    assert_focused(rt, "composer");
    click(rt, "history-back");
    wait_for(rt, |s| s.chat.active == Some(to));
    assert_eq!(ways(rt), [true, true]);
    assert_focused(rt, "composer");
    click(rt, "history-forward");
    wait_for(rt, |s| s.chat.active == Some(query));
    assert_eq!(ways(rt), [true, false]);
    assert_eq!(rt.state.draft.text, "kept behind the strip");
    assert_focused(rt, "composer");
    replace_input(rt, "composer", "");

    let field = rect(rt, "titlebar-jump");
    assert_eq!(
        field[0] + field[2] / 2.,
        width / 2.,
        "Jump to left the middle"
    );
    assert_eq!(field[2], 22.5 * rt.state.rem());
    click(rt, "titlebar-jump");
    assert_eq!(rt.state.screen, Screen::Jump);
    rt.settle_all();
    rt.frame(0.016);
    assert_eq!(ways(rt), [false, false], "arrows stayed lit under a dialog");
    let dialog = rect(rt, "filter");
    assert!(dialog[1] > STRIP, "Jump to opened under the strip");
    // A press on the strip is a press outside the dialog: it closes and the room stays.
    click(rt, "history-back");
    rt.settle_all();
    rt.frame(0.016);
    assert_eq!(
        rt.state.chat.active,
        Some(query),
        "went back under a dialog"
    );
    assert_eq!(rt.state.screen, Screen::None);
    assert_eq!(ways(rt), [true, false]);

    // A confirmation may be waiting on its request. It holds the whole window, the strip too.
    rt.update(|s, _| {
        s.overlay = Some(menus::Overlay::Confirm {
            room: query,
            nick: "someone".into(),
            draft: Default::default(),
            restore_header: false,
        })
    });
    rt.frame(0.016);
    click(rt, "titlebar-jump");
    assert_eq!(rt.state.screen, Screen::None, "Jump to replaced a prompt");
    assert!(rt.state.overlay.is_some(), "Jump to dropped a prompt");
    rt.update(|s, _| s.overlay = None);
    rt.frame(0.016);

    for narrow in [639., 320.] {
        rt.set_viewport((narrow, height), 1.);
        rt.settle_all();
        rt.frame(0.016);
        let forward = rect(rt, "history-forward");
        let field = rect(rt, "titlebar-jump");
        assert!(
            forward[0] + forward[2] <= field[0],
            "arrows under Jump to at {narrow}"
        );
        assert!(
            field[0] + field[2] <= narrow - BUTTONS,
            "Jump to under the window buttons at {narrow}"
        );
        assert!(
            field[2] >= 4. * rt.state.rem(),
            "no room for Jump to at {narrow}"
        );
    }
    // The slide-out channel list leaves Jump to out as the docked one does.
    click(rt, "channels");
    rt.settle_all();
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::Channels);
    assert!(rt.find("jump-to").is_none());
    assert!(rect(rt, "channels-panel")[1] >= STRIP);
    rt.key(Key::Escape.into());
    rt.settle_all();
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::None);

    rt.set_viewport((width, height), 1.);
    frame(rt, false);
    assert!(rt.find("titlebar").is_none());
    assert!(rt.find("window-outline").is_none());
    assert!(rt.find("jump-to").is_some());
    let restored: Vec<_> = moved.iter().map(|key| rect(rt, key)).collect();
    assert_eq!(restored, native);
}
