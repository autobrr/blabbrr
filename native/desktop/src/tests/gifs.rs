use super::*;

fn element(rt: &Runtime<Window>, key: &str) -> rune::ElementInfo {
    rt.elements()
        .into_iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some(key))
        .unwrap_or_else(|| panic!("missing {key}"))
}

fn label(rt: &Runtime<Window>, id: &str) -> Option<String> {
    let key = format!("gif-{id}");
    rt.elements()
        .into_iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some(&key))
        .and_then(|e| e.accessible_name)
}

fn compare(rt: &Runtime<Window>, id: &str, web: &Value) {
    let control = element(rt, &format!("gif-{id}"));
    assert_eq!(control.role, "button");
    assert_eq!(control.accessible_name.as_deref(), web["label"].as_str());
    assert_eq!(control.opacity, 1.);
    let [x, y, w, h] = control.rect;
    let [left, top, ..] = element(rt, &format!("card-image-{id}")).rect;
    let bounds: [f32; 4] = serde_json::from_value(web["bounds"].clone()).unwrap();
    let actual = [x - left, y - top, w, h];
    assert!(
        bounds.iter().zip(actual).all(|(a, b)| (a - b).abs() <= 1.),
        "GIF {id} bounds {actual:?}, browser {bounds:?}"
    );
    compare_ink(control.effective_fill.unwrap(), &web["fill"], id);
    let ink = rt
        .elements()
        .iter()
        .find(|e| !e.exiting && e.path.starts_with(&control.path) && e.text_color.is_some())
        .and_then(|e| e.text_color)
        .unwrap();
    compare_ink(ink, &web["ink"], id);
}

fn pixels(rt: &mut Runtime<Window>, id: &str) -> Vec<u8> {
    let frame = rt
        .capture_subtree_pixels(&format!("card-image-{id}"))
        .unwrap();
    let (width, height) = frame.size();
    let stride = width as usize * 4;
    let start = height as usize / 2 * stride;
    frame.rgba()[start..start + stride].to_vec()
}

fn moving(rt: &mut Runtime<Window>, id: &str) {
    let first = pixels(rt, id);
    for _ in 0..6 {
        rt.frame(0.1);
        if pixels(rt, id) != first {
            return;
        }
    }
    panic!("GIF {id} stayed on one frame");
}

fn settle(rt: &mut Runtime<Window>) {
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
}

#[test]
#[ignore = "web/e2e/activity.mjs serves the GIFs and measures their controls"]
fn playback() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let rt = &mut focused_window((1280., 1320.));
    wait_until(rt, |rt| rt.find("msg-84").is_some());
    assert!(rt.find("card-84-0").is_none());
    advance_fixture();
    wait_until(rt, |rt| {
        ["82-0", "83-0", "84-0", "84-1", "84-2", "84-4"]
            .iter()
            .all(|id| label(rt, id).as_deref() == Some("Pause GIF"))
            && rt.find("card-image-84-3").is_some()
    });
    settle(rt);
    let links: Vec<_> = rt
        .elements()
        .into_iter()
        .filter(|e| {
            !e.exiting
                && e.role == "link"
                && e.key.as_deref().is_some_and(|k| k.starts_with("card-84-"))
        })
        .map(|e| e.label.unwrap())
        .collect();
    assert_eq!(links.len(), 5);
    assert_eq!(web["links"], json!(links));
    assert!(rt.find("gif-84-3").is_none());
    assert_eq!(element(rt, "gif-84-0").opacity, 0.);
    for id in ["84-0", "84-1", "84-2", "82-0", "84-4"] {
        moving(rt, id);
    }
    let hover = |rt: &mut Runtime<Window>| {
        let (x, y) = rt.find("card-image-84-0").unwrap();
        rt.pointer_move(x, y);
        settle(rt);
    };
    hover(rt);
    assert_eq!(element(rt, "gif-84-0").opacity, 1.);
    rt.pointer_move(2., 2.);
    rt.set_live_visible(false);
    settle(rt);
    assert!(rt.state.hidden);
    assert!(label(rt, "84-0").is_none());
    let first = pixels(rt, "84-0");
    assert!(
        first[4 * 30] > 220 && first[4 * 90] < 60,
        "the circle starts on the left"
    );
    rt.frame(0.2);
    assert!(
        pixels(rt, "84-0") == first,
        "GIF did not return to the first frame"
    );
    rt.set_live_visible(true);
    settle(rt);
    assert_eq!(label(rt, "84-0").as_deref(), Some("Pause GIF"));
    rt.wheel_event(rune::WheelEvent::new(0., 200.).at(820., 500.));
    settle(rt);
    assert!(rt.find("card-image-84-4").is_some());
    assert!(label(rt, "84-4").is_none());
    assert_eq!(label(rt, "84-0").as_deref(), Some("Pause GIF"));
    rt.update(|_, tx| tx.scroll_to_bottom_instant("timeline"));
    wait_until(rt, |rt| label(rt, "84-4").is_some());
    for view in measured_cases(
        &web["views"],
        &["meridian".to_owned(), "darcula".to_owned()],
        |v| v["theme"].as_str().unwrap().to_owned(),
    ) {
        rt.state.settings["theme"] = view["theme"].clone();
        rt.state.settings["light"] = json!(false);
        rt.state.version += 1;
        rt.update(|_, tx| tx.focus("card-84-0", true));
        rt.frame(0.016);
        assert_focused(rt, "card-84-0");
        assert_eq!(element(rt, "gif-84-0").opacity, 1.);
        rt.key(Key::Tab.into());
        settle(rt);
        assert_focused(rt, "gif-84-0");
        compare(rt, "84-0", &view["pause"]);
        rt.set_system_reduced_motion(true);
        settle(rt);
        compare(rt, "84-0", &view["play"]);
        compare(rt, "82-0", &view["wide"]);
        compare(rt, "84-4", &view["thumb"]);
        assert!(
            pixels(rt, "84-0") == first,
            "GIF did not return to the first frame"
        );
        rt.set_system_reduced_motion(false);
        settle(rt);
        moving(rt, "84-0");
    }
    advance_fixture();
    wait_until(rt, |rt| label(rt, "84-0").as_deref() == Some("Play GIF"));
    assert!(
        pixels(rt, "84-0") == first,
        "GIF did not return to the first frame"
    );
    hover(rt);
    assert_eq!(label(rt, "84-0").as_deref(), Some("Pause GIF"));
    moving(rt, "84-0");
    rt.pointer_move(2., 2.);
    settle(rt);
    assert!(
        pixels(rt, "84-0") == first,
        "GIF did not return to the first frame"
    );
    assert_focused(rt, "gif-84-0");
    let (x, y) = rt.find("gif-84-0").unwrap();
    rt.pointer_move(x, y);
    settle(rt);
    assert_eq!(label(rt, "84-0").as_deref(), Some("Pause GIF"));
    rt.set_live_visible(false);
    rt.pointer_leave();
    settle(rt);
    assert!(label(rt, "84-0").is_none());
    rt.set_live_visible(true);
    settle(rt);
    assert_eq!(label(rt, "84-0").as_deref(), Some("Play GIF"));
    rt.update(|_, tx| tx.focus("gif-84-0", true));
    settle(rt);
    rt.key(Key::Enter.into());
    settle(rt);
    assert_eq!(label(rt, "84-0").as_deref(), Some("Pause GIF"));
    assert_eq!(label(rt, "83-0").as_deref(), Some("Play GIF"));
    assert_eq!(label(rt, "84-4").as_deref(), Some("Play GIF"));
    moving(rt, "84-0");
    rt.key(Key::Text(" ".into()).into());
    hover(rt);
    assert_eq!(label(rt, "84-0").as_deref(), Some("Play GIF"));
    assert!(
        pixels(rt, "84-0") == first,
        "GIF did not return to the first frame"
    );
    rt.pointer_move(2., 2.);
    rt.set_viewport((390., 1320.), 1.);
    settle(rt);
    let tap = |rt: &mut Runtime<Window>, time: f64| {
        let (x, y) = rt.find("gif-84-0").unwrap();
        rt.touch(1, rune::TouchPhase::Started, x, y, time);
        rt.touch(1, rune::TouchPhase::Ended, x, y, time + 0.05);
        rt.frame(0.016);
    };
    tap(rt, 1.);
    rt.pointer_move(2., 2.);
    rt.update(|_, tx| tx.focus("composer", false));
    settle(rt);
    compare(rt, "84-0", &web["phone"]);
    tap(rt, 2.);
    rt.pointer_move(2., 2.);
    rt.set_viewport((1280., 1320.), 1.);
    settle(rt);
    click(rt, "gif-84-4");
    rt.pointer_move(2., 2.);
    settle(rt);
    assert_eq!(label(rt, "84-4").as_deref(), Some("Pause GIF"));
    assert_eq!(label(rt, "83-0").as_deref(), Some("Play GIF"));
    assert_eq!(label(rt, "84-0").as_deref(), Some("Play GIF"));
    assert!(rt.take_url_requests().is_empty());
    assert!(rt.state.viewer.is_none());
    click(rt, "card-84-0");
    assert_eq!(rt.state.viewer.as_ref().unwrap().link, links[0]);
    for _ in 0..2 {
        rt.frame(0.2);
        let image = rt.capture_subtree_pixels("image-viewer-picture").unwrap();
        let (w, h) = image.size();
        let data = image.rgba();
        let red = |x| data[((h / 2 * w + x) * 4) as usize];
        assert!(
            red(w / 6) > 220 && red(w / 2) < 60,
            "the viewer shows frame zero"
        );
    }
    rt.key(Key::Escape.into());
    settle(rt);
    assert_focused(rt, "card-84-0");
    let (x, y) = rt.find("card-84-0").unwrap();
    rt.button_down(x, y, PointerButton::Middle);
    rt.button_up(x, y, PointerButton::Middle);
    rt.frame(0.016);
    assert_eq!(rt.take_url_requests(), links[0..1]);
    rt.physical_input(rune::PhysicalInput::Modifiers(rune::Mods {
        shift: true,
        ..Default::default()
    }));
    click(rt, "card-84-0");
    rt.physical_input(rune::PhysicalInput::Modifiers(rune::Mods::default()));
    assert_eq!(rt.take_url_requests(), links[0..1]);
    assert!(rt.state.viewer.is_none());
    click(rt, "room-4");
    wait_for(rt, |s| s.chat.active == Some(4) && !s.chat.loading);
    click(rt, "room-3");
    wait_until(rt, |rt| label(rt, "84-4").is_some());
    assert_eq!(label(rt, "84-4").as_deref(), Some("Pause GIF"));
    assert_eq!(label(rt, "84-0").as_deref(), Some("Play GIF"));
    rt.update(|s, tx| s.jump(3, 83, tx));
    settle(rt);
    assert_eq!(rt.state.chat.flash, Some(83));
    assert_eq!(label(rt, "84-4").as_deref(), Some("Pause GIF"));
    advance_fixture();
    wait_until(rt, |rt| rt.find("card-84-4").is_none());
    assert_eq!(label(rt, "83-0").as_deref(), Some("Play GIF"));
    advance_fixture();
    wait_until(rt, |rt| label(rt, "84-4").is_some());
    assert_eq!(label(rt, "83-0").as_deref(), Some("Pause GIF"));
    assert_eq!(label(rt, "84-0").as_deref(), Some("Play GIF"));
    moving(rt, "83-0");
    assert!(
        pixels(rt, "84-0") == first,
        "GIF did not return to the first frame"
    );
    advance_fixture();
    wait_until(rt, |rt| rt.find("card-84-0").is_none());
}
