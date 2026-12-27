use super::*;

fn refused(rt: &Runtime<Window>) -> Vec<String> {
    let tree = rt.accessibility_tree();
    tree.nodes
        .iter()
        .filter(|(_, node)| node.invalid().is_some())
        .filter_map(|(_, node)| node.author_id().map(str::to_owned))
        .collect()
}

fn stages(rt: &mut Runtime<Window>, layouts: &Value) {
    assert!(!items(layouts).is_empty());
    for layout in items(layouts) {
        let width = layout["width"].as_u64().unwrap() as f32;
        rt.set_viewport((width, 900.), 1.);
        rt.settle_all();
        rt.update(|_, tx| tx.scroll_to_instant("drawer", 0., 0.));
        rt.frame(0.016);
        rt.frame(0.016);
        let elements = rt.elements();
        let find = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
        };
        let text = |key: &str| find(key).and_then(|e| e.text.as_deref());
        assert_eq!(text("panel-title"), layout["title"].as_str());
        let submit = if layout["boxes"]["import"].is_array() {
            "import"
        } else {
            "close-progress"
        };
        let button = named_control(&elements, submit, "button", &layout["action"]);
        assert_eq!(button.disabled, layout["disabled"]);
        for wanted in items(&layout["texts"]) {
            assert!(
                elements
                    .iter()
                    .any(|e| !e.exiting && e.text.as_deref() == wanted.as_str()),
                "{width}px: Rune does not show {wanted}"
            );
        }
        let marks: Vec<_> = elements
            .iter()
            .filter(|e| !e.exiting && e.role == "checkbox")
            .filter(|e| e.key.as_deref().is_some_and(|key| key.starts_with("soju-")))
            .map(|e| json!([e.key, ticked(rt, e.key.as_deref().unwrap()), e.disabled]))
            .collect();
        assert_eq!(json!(marks), layout["marks"]);
        for way in items(&layout["ways"]) {
            let radio = elements
                .iter()
                .find(|e| !e.exiting && e.role == "radio" && e.label.as_deref() == way[0].as_str())
                .unwrap();
            assert_eq!(radio.item_selected, way[1]);
        }
        assert_eq!(text("soju-error"), layout["error"].as_str());
        assert_eq!(json!(refused(rt)), layout["invalid"]);
        if let Some(expected) = layout["certificate"].as_str() {
            let shown = [
                "certificate-message",
                "certificate-label",
                "certificate-pin",
            ]
            .map(|key| text(key).unwrap().replace('\n', ""))
            .join("\n");
            assert_eq!(shown, expected);
        }
        compare_boxes(rt, &elements, &layout["boxes"], width);
    }
    rt.set_viewport((1280., 900.), 1.);
    rt.frame(0.016);
}

fn certificates(rt: &mut Runtime<Window>, web: &Value) {
    let pin = web["pin"].as_str().unwrap();
    let wrong = web["wrong"].as_str().unwrap();
    click(rt, "add-network");
    settled(rt);
    click(rt, "custom");
    replace_input(rt, "address", web["server"].as_str().unwrap());
    replace_input(rt, "field-nick", "willow");
    replace_input(rt, "setup-name", "Willow");
    assert!(rt.find("pinText").is_none());
    edit_click(rt, "more");
    replace_input(rt, "pinText", "ab:cd");
    edit_click(rt, "more");
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.key.as_deref() == Some("more") && e.disabled && e.expanded == Some(true))
    );
    edit_click(rt, "tls");
    assert!(rt.find("pinText").is_some());
    click(rt, "create");
    assert_focused(rt, "pinText");
    edit_click(rt, "tls");
    assert!(rt.state.form.error.is_empty());
    click(rt, "create");
    assert!(rt.state.form.busy.is_none());
    assert!(!rt.state.form.error.is_empty());
    assert_focused(rt, "pinText");
    let clear = |rt: &mut Runtime<Window>, key: &str| {
        edit_click(rt, key);
        rt.key(Key::End.into());
        for _ in 0..rt.state.form.get(key).len() {
            rt.key(Key::Backspace.into());
        }
        rt.frame(0.016);
        assert_eq!(rt.state.form.get(key), "");
    };
    clear(rt, "pinText");
    assert!(rt.state.form.error.is_empty());
    assert!(rt.find("pinText").is_some());
    replace_input(rt, "pinText", "ab:cd");
    click(rt, "create");
    assert!(!rt.state.form.error.is_empty());
    clear(rt, "field-nick");
    clear(rt, "pinText");
    assert!(rt.state.form.error.is_empty());
    replace_input(rt, "field-nick", "willow");
    edit_click(rt, "more");
    assert!(rt.find("pinText").is_none());
    edit_click(rt, "more");
    replace_input(rt, "pinText", &wrong.to_uppercase());
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.key.as_deref() == Some("setup-label-pinText")
                && e.text.as_deref() == web["fingerprints"].as_str())
    );
    click(rt, "create");
    settled(rt);
    wait_for(rt, |s| {
        s.chat
            .networks
            .iter()
            .any(|n| n.name == "Willow" && n.phase == "waiting")
    });
    let id = rt
        .state
        .chat
        .networks
        .iter()
        .find(|n| n.name == "Willow")
        .unwrap()
        .id;
    let review = format!("trust-{id}");
    named_control(&rt.elements(), &review, "button", &web["trust"]);
    assert!(rt.elements().iter().any(|e| {
        e.text
            .as_ref()
            .is_some_and(|text| text.replace('\n', "") == pin)
    }));
    edit_click(rt, &review);
    settled(rt);
    assert!(!rt.state.form.on("trustCertificate"));
    assert_eq!(rt.state.form.pins, [wrong]);
    assert!(rt.elements().iter().any(|e| {
        e.text
            .as_ref()
            .is_some_and(|text| text.replace('\n', "") == pin)
    }));
    named_control(
        &rt.elements(),
        "trustCertificate",
        "checkbox",
        &web["trust"],
    );
    edit_click(rt, "trustCertificate");
    named_control(&rt.elements(), "save-network", "button", &web["action"]);
    let save = |rt: &mut Runtime<Window>, phase: &str| {
        click(rt, "save-network");
        settled(rt);
        wait_for(rt, |s| {
            s.chat
                .networks
                .iter()
                .any(|n| n.id == id && n.phase == phase)
        });
    };
    save(rt, "ready");
    rt.update(|s, tx| s.show(Screen::Network(id), tx));
    settled(rt);
    assert_eq!(rt.state.form.pins, [wrong, pin]);
    named_control(
        &rt.elements(),
        &format!("pin-{pin}"),
        "button",
        &web["remove"],
    );
    edit_click(rt, &format!("pin-{pin}"));
    edit_click(rt, &format!("pin-{wrong}"));
    save(rt, "waiting");
    edit_click(rt, &review);
    settled(rt);
    assert!(rt.state.form.pins.is_empty());
    let colon = pin
        .as_bytes()
        .chunks(2)
        .map(|p| std::str::from_utf8(p).unwrap())
        .collect::<Vec<_>>()
        .join(":");
    replace_input(rt, "pinText", &colon);
    save(rt, "ready");
    rt.update(|s, tx| s.show(Screen::Network(id), tx));
    settled(rt);
    assert_eq!(rt.state.form.pins, [pin]);
    click(rt, "close");
}

fn clear_input(rt: &mut Runtime<Window>, key: &str) {
    edit_click(rt, key);
    for _ in 0..rt.state.form.get(key).len() {
        rt.key(Key::Backspace.into());
    }
    rt.frame(0.016);
    assert_eq!(rt.state.form.get(key), "");
}

fn progress(rt: &mut Runtime<Window>, summary: &str) {
    wait_until(rt, |rt| {
        rt.elements()
            .iter()
            .any(|e| !e.exiting && e.text.as_deref() == Some(summary))
    });
}

fn pins(rt: &mut Runtime<Window>, name: &str) -> Value {
    let id = rt
        .state
        .chat
        .networks
        .iter()
        .find(|n| n.name == name)
        .unwrap()
        .id;
    rt.update(|s, tx| s.show(Screen::Network(id), tx));
    settled(rt);
    let pins = json!(rt.state.form.pins);
    click(rt, "close");
    pins
}

#[test]
#[ignore = "web/e2e/direct.mjs moves new networks to simulated IRC"]
fn switch_from_soju() {
    let web: Value = serde_json::from_str(
        &std::fs::read_to_string(env::var("BLABBRR__WEB_LAYOUT").unwrap()).unwrap(),
    )
    .unwrap();
    let rt = &mut focused_window((1280., 900.));
    wait_for(rt, |s| s.chat.synced);
    discover_soju(rt);
    assert_focused(rt, "soju-0-pick");
    stages(rt, &web["picker"]);
    click(rt, "soju-way-move");
    stages(rt, &web["move"]);
    click(rt, "soju-0-pick");
    named_control(&rt.elements(), "import", "button", &json!("Move 1 network"));
    click(rt, "soju-1-pick");
    let none = named_control(&rt.elements(), "import", "button", &json!("Move networks")).disabled;
    assert!(none);
    click(rt, "soju-1-pick");
    click(rt, "soju-0-pick");
    edit_click(rt, "soju-0-connection");
    replace_input(rt, "soju-0-account", "silt");
    edit_click(rt, "soju-0-connection");
    assert!(rt.find("soju-0-password").is_none());
    edit_click(rt, "soju-1-connection");
    let nick = rt.state.form.get("soju-1-nick").to_owned();
    clear_input(rt, "soju-1-nick");
    click(rt, "import");
    rt.frame(0.016);
    rt.settle_all();
    assert!(rt.state.form.busy.is_none());
    assert_focused(rt, "soju-0-password");
    stages(rt, &web["refusal"]);
    clear_input(rt, "soju-0-account");
    assert!(rt.state.form.error.is_empty());
    click(rt, "import");
    rt.frame(0.016);
    assert_eq!(rt.state.form.error, "Lantern: Enter your nick.");
    assert_focused(rt, "soju-1-nick");
    replace_input(rt, "soju-1-nick", &nick);
    edit_click(rt, "soju-1-connection");
    edit_click(rt, "soju-0-connection");
    edit_click(rt, "soju-1-channels");
    edit_click(rt, "soju-1-join-#berth");
    stages(rt, &web["channels"]);
    click(rt, "import");
    settled(rt);
    assert_eq!(rt.state.form.get("password"), "");
    assert!(
        !rt.state
            .form
            .fields
            .keys()
            .any(|key| key.starts_with("soju-"))
    );
    progress(rt, "1 network moved. 1 network didn’t move.");
    progress(rt, "Added 472 old messages");
    assert_eq!(rt.state.chat.session_notice, None);
    stages(rt, &web["progress"]);
    click(rt, "close-progress");
    assert_eq!(rt.state.screen, Screen::None);
    click(rt, "add-network");
    settled(rt);
    click(rt, "soju");
    let harbor = rt
        .state
        .chat
        .networks
        .iter()
        .find(|n| n.name == "Harbor")
        .unwrap()
        .id;
    let again = format!("retry-move-{harbor}");
    edit_click(rt, &again);
    settled(rt);
    stages(rt, &web["retry"]);
    click(rt, "back");
    edit_click(rt, &again);
    settled(rt);
    edit_click(rt, "soju-0-trust");
    click(rt, "import");
    settled(rt);
    progress(rt, "2 networks moved.");
    stages(rt, &web["moved"]);
    assert_eq!(pins(rt, "Harbor"), json!([web["certificate"]["pin"]]));
    certificates(rt, &web["certificate"]);
    discover_soju(rt);
    stages(rt, &web["done"]);
    click(rt, "close");
}
