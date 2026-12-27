use super::*;

fn panel(rt: &Runtime<Window>) -> blabbrr_core::storage::StoragePanel {
    let s = &rt.state;
    s.chat
        .settings_panel(s.form.section(), true, 0, s.device_state(), 0, &json!({}))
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
    choose_room(rt, "#lounge");
}

fn choose_room(rt: &mut Runtime<Window>, name: &str) {
    edit_click(rt, "storage-choose");
    replace_input(rt, "storage-search", name);
    let list = panel(rt).picker.unwrap();
    assert_eq!(
        list.search,
        name,
        "typed {:?}",
        rt.state.form.get("storage-search")
    );
    assert_eq!(list.choices.len(), 1);
    assert!(list.choices[0].label.starts_with(&format!("{name} · ")));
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
        &std::fs::read_to_string(env::var("BLABBRR__WEB_LAYOUT").unwrap()).unwrap(),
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
    event_settings(rt, &web["logging"]);
    past_events(rt, &web["cleanup"]);
    hidden_conversation(rt, &web["deletion"]);
}

fn say(rt: &mut Runtime<Window>, text: &str) {
    click(rt, "composer");
    rt.key(Key::Text(text.into()).into());
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    rt.frame(0.016);
}

fn hidden_conversation(rt: &mut Runtime<Window>, web: &Value) {
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    wait_for(rt, |s| s.screen == Screen::None);
    say(rt, "/join #archive");
    wait_for(rt, |s| {
        s.chat.channel().is_some_and(|c| c.name == "#archive")
    });
    let id = rt.state.chat.active.unwrap();
    say(rt, "archived notes");
    wait_for(rt, |s| {
        s.chat
            .lines
            .iter()
            .any(|m| m.text == "archived notes" && m.mine)
    });
    say(rt, "/part");
    wait_for(rt, |s| {
        s.chat.channels.iter().any(|c| c.id == id && c.closed)
    });
    open(rt);
    choose_room(rt, "#archive");
    let deletion = panel(rt)
        .scope
        .unwrap()
        .deletion
        .expect("a hidden conversation");
    assert_eq!(deletion.room, id);
    assert_eq!(deletion.title, web["title"]);
    assert_eq!(deletion.help, web["help"]);
    assert_eq!(deletion.action, web["action"]);
    named_control(&rt.elements(), "storage-delete", "button", &web["action"]);
    let counted = |s: &Window| {
        matches!(
            s.overlay,
            Some(menus::Overlay::Delete {
                messages: Some(_),
                ..
            })
        )
    };
    edit_click(rt, "storage-delete");
    wait_for(rt, counted);
    rt.settle_all();
    rt.frame(0.016);
    assert_focused(rt, "cancel-delete");
    let elements = rt.elements();
    let text = |key: &str| {
        elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .and_then(|e| e.text.clone())
    };
    assert_eq!(
        text("alert-title").as_deref(),
        web["prompt"]["title"].as_str()
    );
    assert_eq!(
        text("alert-warning").as_deref(),
        web["prompt"]["warning"].as_str()
    );
    click(rt, "cancel-delete");
    assert!(rt.state.overlay.is_none());
    rt.frame(0.016);
    assert_focused(rt, "storage-delete");
    assert!(rt.state.chat.channels.iter().any(|c| c.id == id));
    edit_click(rt, "storage-delete");
    wait_for(rt, counted);
    click(rt, "confirm-delete");
    wait_until(rt, |rt| {
        rt.state.overlay.is_none() && panel(rt).saved.as_deref() == Some("Conversation deleted.")
    });
    assert!(!rt.state.chat.channels.iter().any(|c| c.id == id));
    assert!(panel(rt).scope.unwrap().deletion.is_none());
}

fn event_settings(rt: &mut Runtime<Window>, web: &Value) {
    let change = |rt: &mut Runtime<Window>, target: &str, key: &str| {
        edit_click(rt, "storage-choose");
        let choices = panel(rt).picker.unwrap().choices;
        let index = choices.iter().position(|v| v.label == target).unwrap();
        edit_click(rt, &format!("storage-choice-{index}"));
        ready(rt);
        edit_click(rt, "storage-edit-events");
        let join = &panel(rt).logging.unwrap().rows[0];
        if target == "All networks" {
            assert_eq!(join.options.len(), 2);
        } else if key == "join-save" {
            assert_eq!(join.detail.as_deref(), Some("Skipped · All networks"));
        }
        edit_click(rt, &format!("storage-event-{key}"));
        edit_click(rt, "storage-event-save");
        ready(rt);
    };
    change(rt, "All networks", "join-skip");
    change(rt, "Simnet", "join-save");
    choose(rt);
    edit_click(rt, "storage-edit-events");
    let rows = panel(rt).logging.unwrap().rows;
    assert_eq!(rows[0].detail.as_deref(), Some("Saved · Network"));
    assert_eq!(rows.len(), 7);
    for width in [1280., 640., 639., 390., 320., 1280.] {
        rt.set_viewport((width, 800.), 1.);
        rt.settle_all();
        rt.frame(0.016);
        for row in &rows {
            for option in &row.options {
                let key = format!("storage-event-{}", option.key);
                let (x, _) = rt.find(&key).unwrap_or_else(|| panic!("{key} at {width}"));
                assert!((0.0..width).contains(&x), "{key} at {width}");
            }
        }
    }
    for (i, event) in rows.iter().enumerate() {
        assert_eq!(event.title, web["events"][i]);
        assert_eq!(event.options.len(), 3);
        assert!(event.options[0].selected);
        edit_click(rt, &format!("storage-event-{}-skip", event.key));
        assert!(panel(rt).logging.unwrap().rows[i].options[2].selected);
    }
    edit_click(rt, "storage-event-cancel");
    edit_click(rt, "storage-edit-events");
    assert!(!panel(rt).logging.unwrap().dirty);
    for key in ["join-skip", "quit-save", "part-skip", "part-inherit"] {
        edit_click(rt, &format!("storage-event-{key}"));
    }
    assert_eq!(panel(rt).logging.unwrap().summary, web["summary"]);
    edit_click(rt, "storage-event-save");
    ready(rt);
    assert_eq!(panel(rt).saved.as_deref(), Some("Event settings saved."));
    assert_eq!(
        panel(rt).scope.unwrap().events.as_deref(),
        web["summary"].as_str()
    );
    edit_click(rt, "storage-edit-events");
    let saved = panel(rt).logging.unwrap();
    assert!(
        saved.rows[0].options[2].selected
            && saved.rows[1].options[0].selected
            && saved.rows[2].options[1].selected
    );
    edit_click(rt, "storage-event-reset");
    edit_click(rt, "storage-event-save");
    ready(rt);
    assert_eq!(
        panel(rt).scope.unwrap().events.as_deref(),
        Some("All event types are saved.")
    );
    change(rt, "Simnet", "reset");
    change(rt, "All networks", "reset");
}

fn past_events(rt: &mut Runtime<Window>, web: &Value) {
    choose_room(rt, "#help");
    named_control(&rt.elements(), "storage-clean", "button", &web["clean"]);
    edit_click(rt, "storage-clean");
    ready(rt);
    let initial = panel(rt).cleanup.unwrap();
    assert_eq!(initial.choices.len(), 7);
    assert!(!initial.can_review && !initial.include_earlier);
    for width in [1280., 640., 639., 390., 320., 1280.] {
        rt.set_viewport((width, 800.), 1.);
        rt.settle_all();
        rt.frame(0.016);
        for row in &initial.choices {
            let (x, _) = rt.find(&format!("cleanup-{}", row.key)).unwrap();
            assert!(
                (0.0..width).contains(&x),
                "{} center {x} at {width}",
                row.key
            );
        }
    }
    for row in &initial.choices {
        let key = format!("cleanup-{}", row.key);
        edit_click(rt, &key);
        let draft = panel(rt).cleanup.unwrap();
        assert_eq!(draft.choices.iter().filter(|row| row.selected).count(), 1);
        assert!(draft.can_review);
        edit_click(rt, &key);
    }
    edit_click(rt, "cleanup-part");
    edit_click(rt, "cleanup-earlier");
    named_control(&rt.elements(), "cleanup-review", "button", &web["review"]);
    edit_click(rt, "cleanup-review");
    ready(rt);
    let review = panel(rt).cleanup.unwrap().review.unwrap();
    assert_eq!(review.rows.len(), 1);
    assert!(review.rows[0].starts_with("Parts · "));
    assert_eq!(review.range, "Includes imports and pre-upgrade history.");
    edit_click(rt, "cleanup-cancel");
    assert!(panel(rt).cleanup.unwrap().include_earlier);
    edit_click(rt, "cleanup-earlier");
    edit_click(rt, "cleanup-review");
    ready(rt);
    assert_eq!(
        panel(rt).cleanup.unwrap().review.unwrap().range,
        "Excludes imports and pre-upgrade history."
    );
    named_control(&rt.elements(), "cleanup-confirm", "button", &web["remove"]);
    edit_click(rt, "cleanup-confirm");
    ready(rt);
    wait_until(rt, |rt| {
        panel(rt)
            .progress
            .is_some_and(|p| p.title == "Event cleanup complete")
    });
    assert!(panel(rt).can_clean);
    edit_click(rt, "storage-clean");
    edit_click(rt, "cleanup-part");
    edit_click(rt, "cleanup-review");
    ready(rt);
    let review = panel(rt).cleanup.unwrap().review.unwrap();
    assert_eq!(review.heading, "No events to remove");
    assert!(review.confirm.is_none() && rt.find("cleanup-confirm").is_none());
    edit_click(rt, "cleanup-cancel");
    edit_click(rt, "cleanup-cancel");
    choose_room(rt, "#announce");
    edit_click(rt, "storage-clean");
    edit_click(rt, "cleanup-nick");
    edit_click(rt, "cleanup-review");
    ready(rt);
    let total = web["nickChanges"].as_u64().unwrap();
    assert_eq!(
        panel(rt).cleanup.unwrap().review.unwrap().heading,
        format!("Permanently delete {total} events?")
    );
    edit_click(rt, "cleanup-confirm");
    wait_until(rt, |rt| {
        rt.state
            .chat
            .channels
            .iter()
            .any(|room| room.name == "#announce" && room.history_version > 0)
            && rt.find("storage-stop").is_some()
    });
    named_control(&rt.elements(), "storage-stop", "button", &web["stop"]);
    edit_click(rt, "storage-stop");
    wait_until(rt, |rt| {
        panel(rt)
            .progress
            .is_some_and(|p| p.title == web["stopped"])
    });
    assert!(rt.find("storage-stop").is_none());
    let progress = panel(rt).progress.unwrap();
    let removed: u64 = progress.detail.split_once(' ').unwrap().0.parse().unwrap();
    assert!(removed > 0 && removed < total);
    let status = format!("{} · {removed} of {total} events deleted", progress.title);
    assert!(rt.elements().iter().any(|e| !e.exiting
        && e.key.as_deref() == Some("storage-progress")
        && e.text.as_deref() == Some(&status)));
    edit_click(rt, "storage-clean");
    edit_click(rt, "cleanup-nick");
    edit_click(rt, "cleanup-review");
    ready(rt);
    assert_eq!(
        panel(rt).cleanup.unwrap().review.unwrap().heading,
        format!("Permanently delete {} events?", total - removed)
    );
    named_control(&rt.elements(), "cleanup-confirm", "button", &web["remove"]);
}
