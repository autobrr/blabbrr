use super::*;

fn compare(rt: &mut Runtime<Window>, layouts: &Value) {
    let rows = items(layouts);
    assert_eq!(rows.len(), 5);
    for row in rows {
        let width = row["width"].as_u64().unwrap() as f32;
        rt.set_viewport((width, 900.), 1.);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        let dialog = elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some("autobrr"))
            .unwrap();
        assert_eq!(dialog.role, "alertdialog");
        assert_eq!(dialog.label.as_deref(), row["title"].as_str());
        assert_eq!(dialog.description.as_deref(), row["warning"].as_str());
        named_control(&elements, "autobrr-cancel", "button", &row["cancel"]);
        if row["action"].is_string() {
            named_control(&elements, "autobrr-confirm", "button", &row["action"]);
        } else {
            assert!(rt.find("autobrr-confirm").is_none());
        }
        compare_boxes(rt, &elements, &row["boxes"], width);
    }
    rt.set_viewport((1280., 900.), 1.);
    rt.frame(0.016);
}

#[test]
#[ignore = "web/e2e/autobrr.mjs and Rune each have a grant on the local simulator"]
fn confirm_revocation() {
    let web: Value = serde_json::from_str(
        &std::fs::read_to_string(env::var("BLABBRR__WEB_LAYOUT").unwrap()).unwrap(),
    )
    .unwrap();
    let rt = &mut focused_window((1280., 900.));
    wait_for(rt, |s| s.chat.synced);
    let leave = "/part #announce away for dinner";
    replace_input(rt, "composer", leave);
    rt.key(Key::Enter.into());
    wait_for(rt, |s| s.chat.autobrr.is_some());
    named_control(
        &rt.elements(),
        "autobrr-confirm",
        "button",
        &json!("Leave and revoke"),
    );
    click(rt, "autobrr-cancel");
    wait_for(rt, |s| s.chat.autobrr.is_none() && !s.chat.running);
    assert_eq!(rt.state.draft.text, leave);
    let id = rt.state.chat.networks[0].id;
    let open = |rt: &mut Runtime<Window>| {
        rt.update(|s, tx| s.show(Screen::Network(id), tx));
        settled(rt);
    };
    open(rt);
    let original = rt.state.form.get("account").to_owned();
    replace_input(rt, "nick", "aspen");
    click(rt, "save-network");
    settled(rt);
    assert_eq!(rt.state.screen, Screen::None);
    open(rt);
    replace_input(rt, "account", "brook");
    click(rt, "save-network");
    wait_for(rt, |s| s.chat.autobrr.is_some());
    compare(rt, &web["warning"]);
    rt.key(Key::Escape.into());
    settled(rt);
    assert!(rt.state.chat.autobrr.is_none());
    assert_eq!(rt.state.form.get("account"), "brook");
    click(rt, "save-network");
    wait_for(rt, |s| s.chat.autobrr.is_some());
    assert_focused(rt, "autobrr-cancel");
    rt.key(Key::Tab.into());
    rt.frame(0.016);
    assert_focused(rt, "autobrr-confirm");
    rt.key(Key::Enter.into());
    settled(rt);
    assert_eq!(rt.state.screen, Screen::None);
    assert_focused(rt, "autobrr-cancel");
    compare(rt, &web["revoked"]);
    click(rt, "autobrr-cancel");
    open(rt);
    assert_eq!(rt.state.form.get("account"), "brook");
    replace_input(rt, "account", &original);
    click(rt, "save-network");
    settled(rt);
    assert_eq!(rt.state.screen, Screen::None);
    assert!(rt.state.chat.autobrr.is_none());
}
