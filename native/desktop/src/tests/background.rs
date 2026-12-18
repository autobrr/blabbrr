use super::*;
use attention::{Dot, Waiting};
use rune::{CloseResponse, TrayItem};
use std::sync::{Arc, Mutex};

#[derive(Clone, Default)]
struct FakeIcon {
    menus: Arc<Mutex<Vec<Vec<TrayItem>>>>,
    dots: Arc<Mutex<Vec<Option<Dot>>>>,
    tooltips: Arc<Mutex<Vec<String>>>,
}

impl tray::Icon for FakeIcon {
    fn set_menu(&self, menu: Vec<TrayItem>) {
        self.menus.lock().unwrap().push(menu)
    }

    fn set_dot(&self, dot: Option<Dot>) {
        self.dots.lock().unwrap().push(dot)
    }

    fn set_tooltip(&self, tooltip: String) {
        self.tooltips.lock().unwrap().push(tooltip)
    }
}

struct FakeButton(Arc<Mutex<Vec<u32>>>);

impl attention::Button for FakeButton {
    fn set_taskbar(&self, state: rune::Taskbar) {
        self.0.lock().unwrap().push(state.count())
    }
}

fn totals(unread: bool, mentions: u64) -> blabbrr_core::Sidebar {
    blabbrr_core::Sidebar {
        mentions,
        direct_badge: unread.then(|| blabbrr_core::Badge {
            label: "1".into(),
            title: "1 unread".into(),
            mention: mentions > 0,
        }),
        ..Default::default()
    }
}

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

#[test]
fn menu_follows_notification_state() {
    let icon = FakeIcon::default();
    let menus = icon.menus.clone();
    let mut rt = app().headless_runtime((1280., 800.), Env::new(true, 1.));
    rt.frame(0.016);
    rt.state.settings["tray"] = json!(true);
    rt.state.tray.icon = Some(Box::new(icon.clone()));
    let mute = |expected: usize| {
        let menus = menus.lock().unwrap();
        assert_eq!(menus.len(), expected, "menus sent to the icon");
        match &menus[expected - 1][1] {
            TrayItem::Check {
                enabled, checked, ..
            } => (*enabled, *checked),
            item => panic!("{item:?} is not the mute item"),
        }
    };
    rt.frame(0.016);
    assert_eq!(mute(1), (false, false));
    rt.frame(0.016);
    rt.update(|s, tx| {
        s.settings["notifications"] = json!(true);
        s.check_device(tx)
    });
    assert_eq!(mute(2), (true, false), "permission left Mute disabled");
    rt.update(|s, _| s.settings["silent"] = json!(true));
    assert_eq!(mute(3), (true, true));
    rt.update(|s, _| s.settings["notifications"] = json!(false));
    assert_eq!(
        mute(4),
        (false, true),
        "turning alerts off left Mute enabled"
    );
}

#[test]
fn waiting_chat_needs_a_signed_in_account() {
    for (name, signed_in, unread, mentions, expected) in [
        ("a read account", true, false, 0, Waiting::Nothing),
        ("unread rooms", true, true, 0, Waiting::Unread),
        ("mentions", true, true, 3, Waiting::Mentions(3)),
        ("a signed-out account", false, true, 3, Waiting::Nothing),
    ] {
        let waiting = Waiting::of(signed_in, &totals(unread, mentions));
        assert_eq!(waiting, expected, "{name}");
    }
    assert_eq!(Waiting::Nothing.tooltip(), "blabbrr");
    assert_eq!(Waiting::Unread.tooltip(), "blabbrr · unread messages");
    assert_eq!(Waiting::Mentions(1).tooltip(), "blabbrr · 1 mention");
    assert_eq!(Waiting::Mentions(12).tooltip(), "blabbrr · 12 mentions");
}

#[test]
fn icon_marks_waiting_chat() {
    let icon = FakeIcon::default();
    let mut rt = app().headless_runtime((1280., 800.), Env::new(true, 1.));
    rt.frame(0.016);
    rt.state.settings["tray"] = json!(true);
    rt.state.tray.icon = Some(Box::new(icon.clone()));
    rt.frame(0.016);
    rt.frame(0.016);
    assert_eq!(*icon.dots.lock().unwrap(), [None], "signed out");
    assert_eq!(*icon.tooltips.lock().unwrap(), ["blabbrr"]);

    let mut tray = tray::Tray::default();
    tray.icon = Some(Box::new(icon.clone()));
    for waiting in [
        Waiting::Unread,
        Waiting::Unread,
        Waiting::Mentions(1),
        Waiting::Mentions(2),
        Waiting::Nothing,
    ] {
        tray.show((false, false), waiting);
    }
    assert_eq!(
        icon.dots.lock().unwrap()[1..],
        [Some(Dot::Unread), Some(Dot::Mention), None],
        "a new count painted the same dot again"
    );
    assert_eq!(
        icon.tooltips.lock().unwrap()[1..],
        [
            "blabbrr · unread messages",
            "blabbrr · 1 mention",
            "blabbrr · 2 mentions",
            "blabbrr",
        ]
    );
    assert_eq!(icon.menus.lock().unwrap().len(), 2, "one menu per icon");
}

#[test]
fn dot_sits_in_the_corner_of_the_icon() {
    let mut icon = image::RgbaImage::new(64, 64);
    attention::paint(&mut icon, Dot::Mention);
    assert_eq!(icon.get_pixel(49, 49).0, [242, 63, 67, 255], "the dot");
    assert_eq!(icon.get_pixel(37, 49).0, [32, 42, 60, 255], "the ring");
    assert_eq!(icon.get_pixel(16, 16).0, [0; 4], "the drawing");
    let icons =
        [None, Some(Dot::Unread), Some(Dot::Mention)].map(|dot| attention::icon(dot).unwrap());
    assert_ne!(icons[0], icons[1]);
    assert_ne!(icons[0], icons[2]);
    assert_ne!(icons[1], icons[2]);
}

#[test]
fn taskbar_counts_mentions() {
    let sent = Arc::new(Mutex::new(Vec::new()));
    let counts = || -> Vec<u32> { sent.lock().unwrap().clone() };
    let mut count = attention::Count::default();
    count.show(Waiting::Mentions(2));
    assert!(counts().is_empty(), "counted without a window");
    count.attach(FakeButton(sent.clone()));
    for waiting in [
        Waiting::Mentions(2),
        Waiting::Mentions(2),
        Waiting::Unread,
        Waiting::Unread,
        Waiting::Mentions(1),
    ] {
        count.show(waiting);
    }
    assert_eq!(counts(), [2, 0, 1], "unread rooms kept a count");
    count.attach(FakeButton(sent.clone()));
    count.show(Waiting::Mentions(1));
    assert_eq!(counts(), [2, 0, 1, 1], "a new window lost the count");
    count.attach(FakeButton(sent.clone()));
    count.show(Waiting::Nothing);
    assert_eq!(
        counts().len(),
        4,
        "a new window cleared a count it never had"
    );
}

#[test]
fn signing_out_clears_the_count() {
    let sent = Arc::new(Mutex::new(Vec::new()));
    let mut rt = app().headless_runtime((1280., 800.), Env::new(true, 1.));
    rt.frame(0.016);
    rt.state.taskbar.attach(FakeButton(sent.clone()));
    rt.state.taskbar.show(Waiting::Mentions(2));
    rt.state.sign_out();
    rt.frame(0.016);
    assert_eq!(*sent.lock().unwrap(), [2, 0], "the last account's count");
}
