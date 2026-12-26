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
        } else if layout["boxes"]["close-progress"].is_array() {
            "close-progress"
        } else {
            "direct-next"
        };
        if let Some(expected) = layout["certificate"].as_str() {
            let part = |key| {
                elements
                    .iter()
                    .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                    .and_then(|e| e.text.as_deref())
                    .unwrap()
            };
            assert_eq!(
                format!(
                    "{}\n{}\n{}",
                    part("certificate-message"),
                    part("certificate-label"),
                    part("certificate-pin").replace('\n', "")
                ),
                expected
            );
        }
        if key == "close-progress" {
            let part = |key: &str| {
                elements
                    .iter()
                    .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                    .and_then(|e| e.text.as_deref())
            };
            assert_eq!(part("soju-hint"), layout["hint"].as_str());
            let blabbrr_core::SojuBody::Progress { rows, .. } = rt.state.soju_panel().unwrap().body
            else {
                panic!("the progress is not open")
            };
            let jobs: Vec<_> = rows
                .iter()
                .map(|job| {
                    json!([
                        job.name,
                        part(&format!("job-detail-{}", job.network)).unwrap()
                    ])
                })
                .collect();
            assert_eq!(json!(jobs), layout["jobs"]);
        }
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
                } else if (key.starts_with("direct-") || key == "history") && e.role == "checkbox" {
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
    click(rt, "direct-next");
    settled(rt);
    assert_eq!(
        rt.state.form.get("direct-certificate"),
        web["certificate"]["pin"]
    );
    stages(rt, &web["refusal"]);
    click(rt, "direct-next");
    stages(rt, &web["trust"]);
    let harbor = save(rt, "Harbor");
    rt.update(|s, tx| s.show(Screen::Network(harbor), tx));
    settled(rt);
    assert_eq!(
        json!(rt.state.form.pins),
        json!([web["certificate"]["pin"]])
    );
    click(rt, "close");
    certificates(rt, &web["certificate"]);
    discover_soju(rt);
    assert!(rt.find("move-soju-2").is_none());
    click(rt, "import");
    settled(rt);
    wait_for(rt, |s| {
        s.chat
            .soju_progress()
            .is_some_and(|panel| match panel.body {
                blabbrr_core::SojuBody::Progress { rows, .. } => {
                    rows.iter().any(|job| job.detail.ends_with("added"))
                }
                _ => false,
            })
    });
    stages(rt, &web["progress"]);
    click(rt, "another-login");
    assert!(rt.find("address").is_some());
    assert!(!rt.state.form.on("tls"));
    click(rt, "close");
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
