use super::*;

fn stages(rt: &mut Runtime<Window>, layouts: &Value) {
    for layout in items(layouts) {
        let width = layout["width"].as_u64().unwrap() as f32;
        rt.set_viewport((width, 900.), 1.);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        let key = if layout["boxes"]["import"].is_array() {
            "import"
        } else {
            "direct-next"
        };
        let button = named_control(&elements, key, "button", &layout["action"]);
        assert_eq!(button.disabled, layout["disabled"]);
        assert_eq!(
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some("panel-title"))
                .unwrap()
                .text
                .as_deref(),
            layout["title"].as_str()
        );
        let shown = elements
            .iter()
            .filter(|e| !e.exiting)
            .filter_map(|e| {
                let key = e.key.as_deref()?;
                if key.starts_with("setup-label-direct-") {
                    e.text.as_deref()
                } else if key.starts_with("direct-") && e.role == "checkbox" {
                    e.label.as_deref()
                } else {
                    None
                }
            })
            .collect::<Vec<_>>();
        assert_eq!(json!(shown), layout["labels"]);
        compare_boxes(rt, &elements, &layout["boxes"], width);
    }
    rt.set_viewport((1280., 900.), 1.);
    rt.frame(0.016);
}

fn open(rt: &mut Runtime<Window>, key: &str) {
    edit_click(rt, key);
    settled(rt);
    let server = rt.state.form.get("direct-address");
    assert!(server.starts_with("127.0.0.1:"));
    assert_ne!(server, rt.state.form.get("address"));
    assert_eq!(rt.state.form.get("direct-password"), "");
    assert_eq!(rt.state.form.get("direct-pass"), "");
}

fn confirm(rt: &mut Runtime<Window>) {
    click(rt, "direct-next");
    for key in ["direct-backup", "direct-paused"] {
        assert!(
            rt.elements()
                .iter()
                .any(|e| !e.exiting && e.key.as_deref() == Some("direct-next") && e.disabled)
        );
        edit_click(rt, key);
    }
}

fn choose_connection(rt: &mut Runtime<Window>, choice: &Value) {
    open(rt, "move-soju-2");
    rt.update(|s, _| {
        s.form.data["review"]["targets"] = choice["targets"].clone();
        s.form.set("direct-stage", "match");
        s.form.set("direct-target", "");
    });
    rt.frame(0.016);
    click(rt, "direct-choice-21");
    rt.key(Key::Down.into());
    rt.frame(0.016);
    let elements = rt.elements();
    compare_radios(
        &elements,
        "direct-target",
        &choice["label"],
        &choice["selected"],
    );
    assert!(named_control(&elements, "direct-choice-22", "radio", &choice["selected"]).focused);
    assert_eq!(rt.state.form.get("direct-target"), "22");
    click(rt, "direct-next");
    assert_eq!(rt.state.form.get("direct-stage"), "login");
    edit_click(rt, "back");
    edit_click(rt, "back");
}

fn save(rt: &mut Runtime<Window>, name: &str) -> u64 {
    click(rt, "direct-next");
    settled(rt);
    assert_eq!(rt.state.screen, Screen::None);
    wait_for(rt, |s| {
        s.chat
            .networks
            .iter()
            .any(|network| network.name == name && network.phase == "ready")
    });
    rt.state
        .chat
        .networks
        .iter()
        .find(|n| n.name == name)
        .unwrap()
        .id
}

#[test]
#[ignore = "web/e2e/direct.mjs moves new and existing networks to simulated IRC"]
fn switch_from_soju() {
    let web: Value = serde_json::from_str(
        &std::fs::read_to_string(env::var("BLABBRR__WEB_LAYOUT").unwrap()).unwrap(),
    )
    .unwrap();
    let rt = &mut focused_window((1280., 900.));
    wait_for(rt, |s| s.chat.synced);
    discover_soju(rt);
    stages(rt, &web["picker"]);
    choose_connection(rt, &web["choice"]);
    open(rt, "move-soju-2");
    replace_input(rt, "direct-password", "temporary");
    edit_click(rt, "back");
    assert_eq!(rt.state.form.get("direct-password"), "");
    open(rt, "move-soju-2");
    click(rt, "direct-next");
    edit_click(rt, "direct-join-#dock");
    confirm(rt);
    save(rt, "Harbor");
    discover_soju(rt);
    assert!(rt.find("move-soju-2").is_none());
    click(rt, "import");
    settled(rt);
    wait_for(rt, |s| {
        s.chat
            .networks
            .iter()
            .any(|network| network.name == "Lantern" && network.phase == "ready")
    });
    let id = rt
        .state
        .chat
        .networks
        .iter()
        .find(|n| n.name == "Lantern")
        .unwrap()
        .id;
    discover_soju(rt);
    open(rt, "move-soju-1");
    stages(rt, &web["login"]);
    replace_input(rt, "direct-user", "silt-user");
    click(rt, "direct-next");
    edit_click(rt, "direct-join-#berth");
    stages(rt, &web["channels"]);
    confirm(rt);
    stages(rt, &web["review"]);
    rt.click("direct-next");
    assert!(rt.state.switching_direct());
    rt.key(Key::Command(',').into());
    wait_for(rt, |s| s.form.busy.is_none());
    assert_eq!(rt.state.screen, Screen::Soju);
    assert_eq!(rt.state.form.error, web["error"]);
    edit_click(rt, "back");
    edit_click(rt, "direct-keys");
    replace_input(rt, "direct-key-#berth", "ticket");
    replace_input(rt, "direct-extra", "#extra");
    confirm(rt);
    assert_eq!(save(rt, "Lantern"), id);
    discover_soju(rt);
    assert!(rt.find("move-soju-1").is_none());
    assert!(rt.find("move-soju-2").is_none());
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.key.as_deref() == Some("import") && e.disabled)
    );
    click(rt, "close");
}
