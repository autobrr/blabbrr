use super::*;

fn panel(rt: &Runtime<Window>) -> blabbrr_core::storage::StoragePanel {
    let s = &rt.state;
    s.chat
        .settings_panel(s.form.section(), true, 0, s.device_state(), 0)
        .and_then(|p| p.storage)
        .expect("Storage is open")
}

fn ready(rt: &mut Runtime<Window>) {
    wait_until(rt, |rt| panel(rt).busy.is_none());
    rt.settle_all();
    let state = panel(rt);
    assert_eq!(state.problem, None);
    assert!(state.scope.is_some());
}

fn open(rt: &mut Runtime<Window>) {
    rt.key(Key::Command(',').into());
    rt.frame(0.016);
    edit_click(rt, "section-Storage");
    ready(rt);
}

fn choose(rt: &mut Runtime<Window>) {
    edit_click(rt, "storage-choose");
    replace_input(rt, "storage-search", "#lounge");
    let list = panel(rt).picker.unwrap();
    assert_eq!(
        list.search,
        "#lounge",
        "typed {:?}",
        rt.state.form.get("storage-search")
    );
    assert_eq!(list.choices.len(), 1);
    assert!(list.choices[0].label.starts_with("#lounge · "));
    edit_click(rt, "storage-choice-0");
    ready(rt);
}

#[test]
fn search_notices_expiry_even_when_another_room_disappears() {
    let mut window = Window::default();
    window.chat.channels = vec![
        blabbrr_core::Channel {
            id: 1,
            history_version: 1,
            ..Default::default()
        },
        blabbrr_core::Channel {
            id: 2,
            ..Default::default()
        },
    ];
    let before = window.search_revision();
    window.chat.channels.reverse();
    assert_eq!(window.search_revision(), before);
    window.chat.channels.pop();
    window.chat.channels[0].history_version = 1;
    assert_ne!(window.search_revision(), before);
}

#[test]
#[ignore = "web/e2e/storage.mjs reviews history on the same simulated network"]
fn history_settings() {
    let web: Value = serde_json::from_str(
        &std::fs::read_to_string(env::var("BLABBRR_WEB_LAYOUT").unwrap()).unwrap(),
    )
    .unwrap();
    let rt = &mut focused_window((1280., 900.));
    wait_for(rt, |s| s.chat.synced);
    open(rt);
    assert_eq!(panel(rt).warning.as_deref(), web["warning"].as_str());
    assert!(
        panel(rt)
            .usage
            .as_deref()
            .is_some_and(|s| s.contains("of 1.0 MiB server budget"))
    );
    assert!(rt.find("storage-pressure").is_some());
    for (key, name) in [
        ("storage-choose", "pick"),
        ("storage-forever", "forever"),
        ("storage-limited", "limited"),
        ("storage-review", "review"),
    ] {
        named_control(&rt.elements(), key, "button", &web["names"][name]);
    }
    assert_eq!(panel(rt).draft.mode, "forever");
    choose(rt);
    assert_eq!(panel(rt).draft.mode, "inherit");
    edit_click(rt, "storage-announce");
    ready(rt);
    assert_eq!(panel(rt).scope.unwrap().channel.unwrap().r#type, "announce");
    assert_eq!(panel(rt).draft.mode, "inherit");
    edit_click(rt, "storage-limited");
    edit_click(rt, "storage-review");
    assert!(panel(rt).problem.is_some());
    replace_input(rt, "storage-days", "365");
    replace_input(rt, "storage-count", "25");
    edit_click(rt, "storage-earlier");
    let draft = panel(rt).draft;
    assert_eq!(
        (draft.days.as_str(), draft.count.as_str(), draft.earlier),
        ("365", "25", true)
    );
    edit_click(rt, "storage-review");
    ready(rt);
    let review = panel(rt).review.unwrap();
    assert_eq!(review.summary, web["summary"]);
    assert_eq!(review.policy, web["policy"]);
    assert_focused(rt, "storage-cancel");
    named_control(
        &rt.elements(),
        "storage-confirm",
        "button",
        &web["names"]["save"],
    );
    for width in [1280., 640., 639., 390., 320., 1280.] {
        rt.set_viewport((width, 800.), 1.);
        rt.settle_all();
        rt.frame(0.016);
        for key in [
            "storage-summary",
            "storage-policy",
            "storage-confirm",
            "storage-cancel",
        ] {
            let (x, _) = rt.find(key).unwrap_or_else(|| panic!("{key} at {width}"));
            assert!((0.0..width).contains(&x), "{key} at {width}");
        }
    }
    edit_click(rt, "storage-cancel");
    assert_eq!(panel(rt).draft.count, "25");
    replace_input(rt, "storage-count", "50000");
    edit_click(rt, "storage-earlier");
    edit_click(rt, "storage-review");
    ready(rt);
    let other = &mut focused_window((1280., 900.));
    wait_for(other, |s| s.chat.synced);
    open(other);
    choose(other);
    edit_click(other, "storage-limited");
    replace_input(other, "storage-days", "12");
    replace_input(other, "storage-count", "90");
    edit_click(rt, "storage-confirm");
    ready(rt);
    assert_eq!(panel(rt).saved.as_deref(), Some("Retention saved."));
    edit_click(other, "storage-review");
    wait_until(other, |rt| panel(rt).problem.is_some());
    assert_eq!(panel(other).draft.days, "365");
    assert_eq!(panel(other).draft.count, "50000");
    for (key, value) in [("storage-days", "365"), ("storage-count", "50000")] {
        other.update(|_, tx| tx.focus(key, true));
        other.frame(0.016);
        assert_focused(other, key);
        assert_eq!(other.state.form.get(key), value, "{key} on focus");
        other.key(Key::End.into());
        other.key(Key::Text("7".into()).into());
        other.frame(0.016);
    }
    let edited = panel(other).draft;
    assert_eq!(
        (edited.days.as_str(), edited.count.as_str()),
        ("3657", "500007")
    );
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    open(rt);
    choose(rt);
    assert_eq!(panel(rt).draft.count, "50000");
    assert_eq!(panel(rt).scope.unwrap().channel.unwrap().r#type, "announce");
    for kind in ["chat", "auto"] {
        edit_click(rt, &format!("storage-{kind}"));
        ready(rt);
        assert_eq!(panel(rt).scope.unwrap().channel.unwrap().r#type, kind);
        assert_eq!(panel(rt).draft.mode, "limited");
    }
    edit_click(rt, "storage-inherit");
    edit_click(rt, "storage-review");
    ready(rt);
    edit_click(rt, "storage-confirm");
    ready(rt);
    assert_eq!(panel(rt).draft.mode, "inherit");
}
