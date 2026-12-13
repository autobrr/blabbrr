use super::*;

#[test]
#[ignore = "web/e2e/activity.mjs drops text and files and switches rooms during a paste"]
fn composer_transfers() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR_ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("text-84").is_some());
    replace_input(&mut rt, "composer", "maple draft");
    rt.update(|_, tx| tx.request_paste());
    let requests = rt.take_paste_requests();
    assert_eq!(requests.len(), 1);
    click(&mut rt, "room-4");
    edit_click(&mut rt, "composer");
    assert_eq!(rt.state.chat.active, Some(4));
    assert_focused(&rt, "composer");
    rt.complete_paste(
        requests[0].id,
        Some(rune::ClipboardContent::new("late clipboard text")),
    );
    rt.frame(0.016);
    assert_eq!(rt.state.draft.text, "");
    rt.update(|_, tx| tx.request_paste());
    let requests = rt.take_paste_requests();
    assert_eq!(requests.len(), 1);
    assert!(rt.complete_paste(
        requests[0].id,
        Some(rune::ClipboardContent::new("new draft"))
    ));
    rt.frame(0.016);
    rt.drop_text(" with tea ☕\nsecond line", rt.find("composer"));
    rt.frame(0.016);
    assert_eq!(rt.state.draft.text, web["draft"]);
    click(&mut rt, "room-3");
    wait_until(&mut rt, |rt| rt.find("text-84").is_some());
    assert_eq!(rt.state.draft.text, "maple draft");
    for key in ["composer", "text-84"] {
        rt.drop_files(
            vec!["web/e2e/picker-keys.json".into()],
            Some(rt.find(key).unwrap()),
        );
        rt.frame(0.016);
        assert_eq!(rt.state.draft.text, "maple draft");
    }
    click(&mut rt, "room-4");
    assert_eq!(rt.state.draft.text, web["draft"]);
}

#[test]
#[ignore = "web/e2e/activity.mjs holds a history page during selection"]
fn history_selection() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR_ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_for(&mut rt, |s| s.chat.lines.len() == 100);
    rt.update(|_, tx| tx.scroll_key_to("history-before", 0.));
    wait_until(&mut rt, |rt| {
        rt.state.chat.loading && rt.find("text-8").is_some()
    });
    rt.settle_all();
    rt.frame(0.016);
    let select = |rt: &mut Runtime<Window>, start: &str, end: &str| {
        let (x, y) = text_point(rt, start, 2);
        let (u, v) = text_point(rt, end, 4);
        rt.pointer_down(x, y);
        rt.pointer_move(u, v);
        rt.pointer_up(u, v);
        rt.frame(0.016);
    };
    select(&mut rt, "text-8", "text-11");
    assert_eq!(copy_selected(&mut rt), web["initial"]);
    advance_fixture();
    wait_for(&mut rt, |s| s.chat.lines.len() == 103);
    assert_eq!(copy_selected(&mut rt), web["initial"]);
    rt.update(|_, tx| tx.scroll_to_bottom_instant("timeline"));
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    assert!(rt.find("text-103").is_some());
    assert!(
        rt.find("text-11")
            .is_none_or(|(_, y)| y < rt.state.timeline_top)
    );
    assert_eq!(copy_selected(&mut rt), web["initial"]);
    rt.update(|_, tx| tx.scroll_key_to("msg-1", 0.));
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    assert_eq!(copy_selected(&mut rt), web["initial"]);
    select(&mut rt, "text-2", "text-8");
    assert_eq!(copy_selected(&mut rt), web["across"]);
}
