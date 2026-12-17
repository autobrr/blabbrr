use super::*;
use rune::{CloseResponse, TrayItem};

#[test]
fn closing_hides_only_behind_a_visible_icon() {
    assert!(tray::hides(true, true, Some(true)));
    for (name, enabled, signed_in, host) in [
        ("with the choice off", false, true, Some(true)),
        ("while signed out", true, false, Some(true)),
        ("before a tray answered", true, true, None),
        ("without a tray", true, true, Some(false)),
    ] {
        assert!(!tray::hides(enabled, signed_in, host), "hid {name}");
    }
    let mut rt = app().headless_runtime((1280., 800.), Env::new(true, 1.));
    rt.frame(0.016);
    rt.update(|s, _| s.tray_host(true));
    assert_eq!(rt.state.tray.host, None, "a removed icon reported a tray");
    rt.update(|s, _| s.set_tray(true));
    assert_eq!(rt.state.settings["tray"], true);
    rt.update(|s, _| s.tray_host(true));
    assert_eq!(rt.state.tray.host, Some(true));
    rt.update(|s, _| s.set_tray(false));
    assert_eq!(
        rt.state.tray.host, None,
        "turning the choice off kept the tray"
    );
    rt.update(|s, _| s.set_tray(true));
    rt.update(|s, _| s.tray_host(true));
    assert_eq!(
        rt.request_close(),
        CloseResponse::Close,
        "sign in stayed open with nothing to keep running"
    );
}

#[test]
fn menu_mutes_sounds() {
    let labels = |muted, alerts| -> Vec<_> {
        tray::menu(muted, alerts)
            .into_iter()
            .map(|item| match item {
                TrayItem::Action { label, enabled, .. } => (label, enabled, false),
                TrayItem::Check {
                    label,
                    enabled,
                    checked,
                    ..
                } => (label, enabled, checked),
                _ => Default::default(),
            })
            .collect()
    };
    let row = |label: &str, enabled, checked| (label.to_owned(), enabled, checked);
    assert_eq!(
        labels(true, true),
        [
            row("Show blabbrr", true, false),
            row("Mute notification sounds", true, true),
            row("", false, false),
            row("Quit blabbrr", true, false),
        ]
    );
    assert_eq!(
        labels(false, false)[1],
        row("Mute notification sounds", false, false)
    );
    let mut rt = app().headless_runtime((1280., 800.), Env::new(true, 1.));
    for muted in [true, false] {
        rt.update(|s, tx| s.tray_pick("mute", tx));
        assert_eq!(rt.state.settings["silent"], muted);
    }
}
