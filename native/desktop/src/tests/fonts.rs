use super::{appearance_offer::open, provider::Keyring, *};
use blabbrr_core::SessionStore;
use std::sync::Arc;

fn ready(rt: &mut Runtime<Window>) {
    rt.settle_all();
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
}

#[track_caller]
fn element(rt: &Runtime<Window>, key: &str) -> rune::ElementInfo {
    rt.elements()
        .into_iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some(key))
        .unwrap_or_else(|| panic!("missing {key}"))
}

#[track_caller]
fn family(rt: &Runtime<Window>, key: &str) -> String {
    let found = element(rt, key);
    found
        .text_style
        .and_then(|style| style.family)
        .unwrap_or_else(|| panic!("no font for {key}"))
        .to_string()
}

#[track_caller]
fn compare_families(rt: &Runtime<Window>, web: &Value) {
    let room = format!("room-{}-name", rt.state.chat.active.unwrap());
    for (place, key) in [
        ("message", "text-84"),
        ("composer", "composer"),
        ("sidebar", room.as_str()),
    ] {
        assert_eq!(family(rt, key), platform_family(&web[place]), "{place}");
    }
}

fn preview_keys(rt: &Runtime<Window>) -> Vec<String> {
    let group = element(rt, "font-preview").path;
    rt.elements()
        .into_iter()
        .filter(|e| !e.exiting && e.path.starts_with(&group))
        .filter_map(|e| e.key)
        .filter(|key| key.starts_with("text-"))
        .collect()
}

fn preview_family(rt: &Runtime<Window>) -> String {
    let found: Vec<_> = preview_keys(rt).iter().map(|key| family(rt, key)).collect();
    assert!(!found.is_empty(), "No preview line");
    assert!(found.iter().all(|face| *face == found[0]), "{found:?}");
    found[0].clone()
}

fn chosen(rt: &Runtime<Window>) -> Vec<String> {
    rt.elements()
        .into_iter()
        .filter(|e| !e.exiting && e.item_selected)
        .filter_map(|e| Some(e.key?.strip_prefix("font-")?.to_owned()))
        .collect()
}

fn open_appearance(rt: &mut Runtime<Window>) {
    rt.key(Key::Command(',').into());
    rt.frame(0.016);
    click(rt, "section-Appearance");
    ready(rt);
}

fn use_look(rt: &mut Runtime<Window>, sample: &Value) {
    let theme = string(&sample["theme"]);
    let look = json!({
        "theme": theme,
        "light": sample["mode"] == "light",
        "variations": match sample["variation"].as_str() {
            Some(id) => json!({theme: id}),
            None => json!({}),
        },
        "chatFont": sample["font"],
        "size": sample["size"],
    });
    put_on(rt, look);
    ready(rt);
}

fn try_fonts(rt: &mut Runtime<Window>, web: &Value) {
    let (before, kept) = (&web["before"], &web["kept"]);
    replace_input(rt, "composer", "0O draft 🦀");
    rt.update(|_, tx| tx.scroll_to_instant("timeline", 0., 800.));
    ready(rt);
    let reading = visible(rt);
    assert!(rt.state.away && !reading.is_empty());
    compare_families(rt, before);

    open_appearance(rt);
    let controls = family(rt, "setting-title-2");
    assert_eq!(chosen(rt), ["theme"]);
    assert_eq!(preview_family(rt), platform_family(&before["message"]));
    assert!(element(rt, "font-cancel").disabled && element(rt, "font-keep").disabled);

    click(rt, "font-jetbrains-mono");
    ready(rt);
    assert_eq!(preview_family(rt), platform_family(&kept["message"]));
    assert_eq!(family(rt, "setting-title-2"), controls);
    compare_families(rt, before);
    assert_eq!(rt.state.look["chatFont"], "theme");
    let drawer = element(rt, "drawer").rect;
    let save = element(rt, "font-keep").rect;
    assert!(save[1] + save[3] <= drawer[1] + drawer[3] + 1.);
    click(rt, "font-cancel");
    ready(rt);
    assert_eq!(preview_family(rt), platform_family(&before["message"]));
    assert_eq!(chosen(rt), ["theme"]);
    assert_focused(rt, "font-theme");

    rt.update(|_, tx| tx.scroll_to_instant("drawer", 0., 0.));
    ready(rt);
    click(rt, "font-jetbrains-mono");
    rt.key(Key::Escape.into());
    ready(rt);
    assert_eq!(rt.state.screen, Screen::None);
    compare_families(rt, before);
    assert_eq!(rt.state.look["chatFont"], "theme");

    open_appearance(rt);
    assert_eq!(chosen(rt), ["theme"]);
    rt.update(|_, tx| tx.focus("font-theme", true));
    rt.frame(0.016);
    for key in ["font-inter", "font-jetbrains-mono"] {
        rt.key(Key::Right.into());
        rt.frame(0.016);
        assert_focused(rt, key);
    }
    assert_eq!(chosen(rt), ["theme"], "Arrow keys must not choose a font");
    rt.key(Key::Text(" ".into()).into());
    ready(rt);
    rt.update(|_, tx| tx.focus("font-keep", true));
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    ready(rt);
    assert_eq!(chosen(rt), ["jetbrains-mono"]);
    assert_focused(rt, "font-jetbrains-mono");
    assert_eq!(rt.state.look["chatFont"], "jetbrains-mono");
    assert_eq!(
        element(rt, "summary-Appearance").text.as_deref(),
        web["summary"].as_str()
    );
    rt.key(Key::Escape.into());
    ready(rt);
    compare_families(rt, kept);
    assert_eq!(visible(rt), reading, "The messages being read moved");
    assert_eq!(rt.state.draft.text, "0O draft 🦀");
}

fn narrow_preview(rt: &mut Runtime<Window>) {
    use_look(
        rt,
        &json!({"theme": "phosphor", "mode": "dark", "font": "theme", "size": 3}),
    );
    rt.set_viewport((640., 640.), 1.);
    ready(rt);
    open_appearance(rt);
    for dark in [false, true] {
        rt.set_system_dark(dark);
        for width in [640., 412., 320.] {
            rt.set_viewport((width, 640.), 1.);
            ready(rt);
            let elements = rt.elements();
            for key in ["system", "light", "dark", "size-1", "font-source-code-pro"] {
                let button = element(rt, key);
                let label = elements
                    .iter()
                    .find(|e| !e.exiting && e.path.starts_with(&button.path) && e.text.is_some())
                    .unwrap_or_else(|| panic!("missing label for {key}"));
                assert!(
                    !label.text_cut,
                    "{key} label {:?} clipped at {width}",
                    label.text
                );
            }
        }
    }
    rt.update(|_, tx| tx.scroll_into_view("font-roboto-mono"));
    ready(rt);
    click(rt, "font-roboto-mono");
    ready(rt);
    let drawer = element(rt, "drawer").rect;
    let preview = element(rt, "font-preview").rect;
    let save = element(rt, "font-keep").rect;
    assert!(preview[1] >= drawer[1] - 1.);
    assert!(save[1] + save[3] <= drawer[1] + drawer[3] + 1.);
    click(rt, "font-cancel");
    rt.key(Key::Escape.into());
    ready(rt);
    rt.set_viewport((1280., 800.), 1.);
    ready(rt);
}

fn compare_samples(rt: &mut Runtime<Window>, web: &Value) {
    let samples = items(&web["samples"]);
    assert_eq!(samples.len(), layout::CHAT_FONTS.len() * 6);
    for sample in samples {
        use_look(rt, sample);
        compare_families(rt, &sample["families"]);
        for (id, height) in sample["heights"].as_object().unwrap() {
            let native = element(rt, &format!("text-{id}")).rect[3];
            let slack = if id == "81" { 2. } else { 1.1 };
            assert!(
                (native - height.as_f64().unwrap() as f32).abs() <= slack,
                "Line {id} is {native} tall in Rune: {sample}"
            );
        }
    }
}

fn preview_boxes(rt: &Runtime<Window>, web: &Value) -> Value {
    let native = element(rt, "font-preview").rect[3] as f64;
    let mut boxes = web.clone();
    let top = web["font-preview"][1].as_f64().unwrap();
    let drift = native - web["font-preview"][3].as_f64().unwrap();
    let speakers = preview_keys(rt).len() as f64;
    assert!(
        drift.abs() <= 2. * speakers,
        "The preview is {drift} taller in Rune"
    );
    for (key, bounds) in boxes.as_object_mut().unwrap() {
        if key == "font-preview" || key == "setting-2" {
            bounds[3] = json!(bounds[3].as_f64().unwrap() + drift);
        } else if bounds[1].as_f64().unwrap() > top {
            bounds[1] = json!(bounds[1].as_f64().unwrap() + drift);
        }
    }
    boxes
}

fn compare_sections(rt: &mut Runtime<Window>, web: &Value) {
    let expected: Vec<_> = ["maple", "spruce"]
        .into_iter()
        .flat_map(|room| [1280, 640, 390, 320].map(|width| (room.to_owned(), width)))
        .collect();
    let views = measured_cases(&web["sections"], &expected, |view| {
        (
            string(&view["room"]).to_owned(),
            view["width"].as_u64().unwrap(),
        )
    });
    for view in views {
        if view["room"] == "spruce" && rt.state.chat.active == Some(3) {
            rt.set_viewport((1280., 900.), 1.);
            ready(rt);
            click(rt, "room-4");
            wait_for(rt, |s| s.chat.active == Some(4) && !s.chat.loading);
        }
        let width = view["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 900.), 1.);
        ready(rt);
        open_appearance(rt);
        let elements = rt.elements();
        compare_boxes(rt, &elements, &preview_boxes(rt, &view["boxes"]), width);
        let lines: Vec<_> = preview_keys(rt)
            .iter()
            .map(|key| element(rt, key).text.unwrap())
            .collect();
        assert_eq!(json!(lines), view["lines"], "Preview at {width}");
        for (key, label) in [("font-cancel", "cancel"), ("font-keep", "keep")] {
            assert_eq!(element(rt, key).label.as_deref(), view[label].as_str());
        }
        rt.key(Key::Escape.into());
        ready(rt);
    }
}

fn open_picker(rt: &mut Runtime<Window>) {
    open_appearance(rt);
    click(rt, "choose-theme");
    ready(rt);
    assert_eq!(rt.state.screen, Screen::Themes);
    replace_input(rt, "filter", "napster");
    ready(rt);
    rt.key(Key::Escape.into());
    ready(rt);
    assert_eq!(rt.state.screen, Screen::Settings);
    assert_eq!(rt.state.form.section(), Some(layout::Section::Appearance));
    assert_eq!(rt.state.look["theme"], "meridian");
    rt.key(Key::Escape.into());
    ready(rt);
}

#[test]
#[ignore = "web/e2e/activity.mjs measures each chat font"]
fn chat_fonts() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("msg-84").is_some());
    put_on(
        &mut rt,
        json!({"theme": "meridian", "light": false, "chatFont": "theme"}),
    );
    ready(&mut rt);
    try_fonts(&mut rt, &web);
    let server = string(&rt.state.settings["server"]).to_owned();
    let settings = json!({
        "server": server, "remember": true, "appearance": rt.state.settings["appearance"],
    });
    drop(rt);

    let keyring = Arc::new(Keyring::default());
    keyring.save(&format!("{server}/api"), Some("session=fixture"));
    let mut rt = open(settings, &server, &keyring);
    wait_until(&mut rt, |rt| rt.find("msg-84").is_some());
    ready(&mut rt);
    compare_families(&rt, &web["kept"]);
    let from = text_point(&rt, "text-83", 2);
    let to = text_point(&rt, "text-84", 4);
    rt.pointer_down(from.0, from.1);
    rt.pointer_move(to.0, to.1);
    rt.pointer_up(to.0, to.1);
    rt.frame(0.016);
    assert_eq!(copy_selected(&mut rt), web["copied"]);
    compare_samples(&mut rt, &web);
    narrow_preview(&mut rt);
    let rest =
        json!({"theme": "meridian", "mode": "dark", "font": "theme", "size": layout::DEFAULT_SIZE});
    use_look(&mut rt, &rest);
    open_picker(&mut rt);
    compare_sections(&mut rt, &web);
}
