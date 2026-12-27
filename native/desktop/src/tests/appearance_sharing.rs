use super::appearance_offer::{open, sign_in, sign_out};
use super::provider::Keyring;
use super::*;
use blabbrr_core::AppearanceSharing;
use std::sync::Arc;

fn show(rt: &mut Runtime<Window>) {
    click(rt, "settings");
    click(rt, "section-Appearance");
}

fn share(rt: &mut Runtime<Window>) {
    edit_click(rt, "share-appearance");
}

fn compare(rt: &mut Runtime<Window>, web: &Value, state: AppearanceSharing) {
    wait_for(rt, |s| {
        s.chat.appearance.share.as_ref().map(|share| share.state) == Some(state)
    });
    let views = items(&web["views"]);
    assert_eq!(views.len(), 5);
    for view in views {
        let width = view["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 800.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.update(|_, tx| tx.scroll_into_view("setting-3"));
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        compare_boxes(rt, &elements, &view["boxes"], width);
        for (key, words) in view["words"].as_object().unwrap() {
            let element = elements
                .iter()
                .find(|e| !e.exiting && e.key.as_ref() == Some(key));
            let shown = element.and_then(|e| {
                if key == "share-appearance" {
                    e.label.as_deref()
                } else {
                    e.text.as_deref()
                }
            });
            assert_eq!(shown, words.as_str(), "{key}");
        }
        let busy = elements
            .iter()
            .any(|e| e.key.as_deref() == Some("share-appearance") && e.disabled);
        assert_eq!(busy, view["busy"]);
    }
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
}

fn worn(rt: &Runtime<Window>) -> [&Value; 3] {
    ["theme", "chatFont", "size"].map(|key| &rt.state.look[key])
}

#[test]
#[ignore = "web/e2e/appearance-sharing.mjs shares a look between devices"]
fn one_look_for_every_device() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let server = format!(
        "http://127.0.0.1:{}",
        env::var("BLABBRR__DEMO_PORT").unwrap()
    );
    let device = || {
        let keyring = Arc::new(Keyring::default());
        open(json!({}), &server, &keyring)
    };
    let mut rt = device();
    sign_in(&mut rt, "fox");
    wait_until(&mut rt, |rt| rt.find("composer").is_some());
    let usual = rt.state.look["size"].clone();
    rt.update(|s, _| s.wear(json!({"theme": "nord", "mode": "dark", "font": "inter"})));
    show(&mut rt);
    compare(&mut rt, &web["ready"], AppearanceSharing::Ready);
    share(&mut rt);
    compare(&mut rt, &web["failed"], AppearanceSharing::Failed);
    assert_eq!(worn(&rt), [&json!("nord"), &json!("inter"), &usual]);
    share(&mut rt);
    assert_focused(&rt, "share-appearance");
    rt.key(Key::Enter.into());
    compare(&mut rt, &web["pending"], AppearanceSharing::Pending);
    rt.update(|s, _| s.wear(json!({"theme": "darcula"})));
    advance_fixture();
    compare(&mut rt, &web["saved"], AppearanceSharing::Saved);
    assert_eq!(worn(&rt), [&json!("darcula"), &json!("inter"), &usual]);
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert_eq!(
        rt.state.screen,
        Screen::None,
        "Escape still closes Settings"
    );

    let mut other = device();
    sign_in(&mut other, "fox");
    wait_for(&mut other, |s| s.look["theme"] == "nord");
    assert_eq!(worn(&other), [&json!("nord"), &json!("inter"), &usual]);
    show(&mut other);
    compare(&mut other, &web["shared"], AppearanceSharing::Shared);
    drop(other);
    sign_out(&mut rt);

    sign_in(&mut rt, "elm");
    wait_until(&mut rt, |rt| rt.find("composer").is_some());
    assert_eq!(rt.state.look["theme"], "blabbrr");
    rt.update(|s, _| s.wear(json!({"theme": "darcula", "mode": "dark"})));
    show(&mut rt);
    share(&mut rt);
    compare(&mut rt, &web["conflict"], AppearanceSharing::Conflict);
    assert_eq!(rt.state.look["theme"], "darcula");
    assert_ne!(rt.state.look["size"], usual);
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    sign_out(&mut rt);

    advance_fixture();
    sign_in(&mut rt, "elm");
    wait_for(&mut rt, |s| s.chat.synced);
    show(&mut rt);
    assert!(rt.find("choose-theme").is_some());
    assert!(
        rt.find("setting-3").is_none(),
        "An older server has no Shared appearance"
    );
}

fn compare_scopes(rt: &mut Runtime<Window>, web: &Value) {
    let views = items(web);
    assert_eq!(views.len(), 5);
    for view in views {
        let width = view["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 800.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        let scopes = view["scopes"].as_object().unwrap();
        for (name, id, value) in [
            ("theme", "0", "choose-theme"),
            ("mode", "mode", "appearance-modes"),
            ("accent", "accent", "appearance-accents"),
            ("size", "1", "setting-options-1"),
            ("font", "2", "setting-options-2"),
        ] {
            let setting = format!("setting-{id}");
            let key = format!("scope-{name}");
            let Some(expected) = scopes.get(name) else {
                assert!(rt.find(&key).is_none(), "{width}px: only Rune shows {name}");
                continue;
            };
            rt.update(|_, tx| tx.scroll_into_view(setting.clone()));
            rt.frame(0.016);
            rt.settle_all();
            rt.frame(0.016);
            let mut elements = rt.elements();
            let find = |key: &str| {
                elements
                    .iter()
                    .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                    .unwrap_or_else(|| panic!("{width}px: Rune is missing {key}"))
            };
            let title = find(&format!("setting-title-{id}"));
            assert_eq!(title.text.as_deref(), expected["title"].as_str());
            assert_eq!(find(&setting).label, title.text);
            let hint = format!("setting-hint-{id}");
            let hint = elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(&hint));
            assert_eq!(
                hint.and_then(|e| e.text.as_deref()),
                expected["hint"].as_str()
            );
            for part in [&key, value] {
                assert!(
                    find(part).path.starts_with(&find(&setting).path),
                    "{width}px: {part} is outside {setting}"
                );
            }
            let position = |key: &str| elements.iter().position(|e| e.key.as_deref() == Some(key));
            assert!(position(&title.key.clone().unwrap()) < position(&key));
            assert!(position(&key) < position(value));
            let restriction = elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some("scheme-restriction"))
                .filter(|e| name == "mode" && e.path.starts_with(&find(&setting).path));
            assert_eq!(
                restriction.and_then(|e| e.text.as_deref()),
                expected["restriction"].as_str()
            );
            assert_eq!(find(&key).label.as_deref(), expected["label"].as_str());
            for (place, choice) in ["device", "shared"].iter().zip(items(&expected["choices"])) {
                let button = find(&format!("{key}-{place}"));
                assert_eq!(button.label.as_deref(), choice[0].as_str());
                let label = elements
                    .iter()
                    .find(|e| e.path.starts_with(&button.path) && e.text.is_some())
                    .unwrap();
                assert!(!label.text_cut, "{width}px: {name} {place} is cut short");
                let index = usize::from(*place == "shared");
                let style = &expected["styles"][index];
                let size = label.text_style.as_ref().unwrap().size;
                assert!(
                    (size - style["size"].as_f64().unwrap() as f32).abs() < 0.01,
                    "{width}px: {name} {place} has {size}px text"
                );
                compare_ink(label.text_color.unwrap(), &style["ink"], &key);
                let marker = find(&format!("{key}-{place}-marker"));
                compare_ink(marker.border_color.unwrap(), &style["marker"], &key);
                assert_eq!(button.fill.a, 0., "{width}px: {name} {place} is filled");
                assert_eq!(
                    Some(button.item_selected),
                    choice[1].as_bool(),
                    "{width}px: {name} {place}"
                );
            }
            let top = find(&setting).rect[1];
            for element in &mut elements {
                element.rect[1] -= top;
            }
            compare_boxes(rt, &elements, &expected["boxes"], width);
        }
    }
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
}

fn compare_quick(rt: &mut Runtime<Window>, web: &Value) {
    rt.settle_all();
    rt.frame(0.016);
    let elements = rt.elements();
    let hint = elements
        .iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some("quick-scope"));
    assert_eq!(hint.and_then(|e| e.text.as_deref()), web["text"].as_str());
    compare_boxes(rt, &elements, &web["boxes"], 1280.);
}

fn accent(rt: &Runtime<Window>) -> &Value {
    &rt.state.look["variations"]["catppuccin"]
}

#[test]
#[ignore = "web/e2e/appearance-sharing.mjs keeps single settings on one device"]
fn one_setting_for_one_device() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let server = format!(
        "http://127.0.0.1:{}",
        env::var("BLABBRR__DEMO_PORT").unwrap()
    );
    let size = |id: &str| json!(layout::SIZE_IDS.iter().position(|known| *known == id));
    let keyring = Arc::new(Keyring::default());
    let mut rt = open(json!({}), &server, &keyring);
    sign_in(&mut rt, "fox");
    wait_for(&mut rt, |s| s.look["theme"] == "catppuccin");
    assert_eq!(rt.state.look["light"], false);
    assert_eq!(accent(&rt), "peach");
    show(&mut rt);
    compare_scopes(&mut rt, &web["following"]);
    compare(
        &mut rt,
        &web["states"]["following"],
        AppearanceSharing::Shared,
    );

    let large = layout::SIZE_IDS.iter().position(|id| *id == "large");
    let larger = layout::SIZE_IDS.iter().position(|id| *id == "larger");
    edit_click(&mut rt, "scope-size-device");
    edit_click(&mut rt, &format!("size-{}", larger.unwrap()));
    assert_eq!(rt.state.look["size"], size("larger"));
    compare_scopes(&mut rt, &web["larger"]);
    edit_click(&mut rt, &format!("size-{}", large.unwrap()));
    edit_click(&mut rt, "scope-accent-device");
    edit_click(&mut rt, "font-inter");
    assert_eq!(rt.state.look["size"], size("large"));
    advance_fixture();
    wait_for(&mut rt, |s| s.look["theme"] == "kanagawa-wave");
    assert_eq!(rt.state.look["chatFont"], "fira-code");
    assert!(
        rt.elements().iter().any(|e| {
            !e.exiting && e.key.as_deref() == Some("font-fira-code") && e.item_selected
        })
    );
    assert_eq!(rt.state.look["size"], size("large"));
    compare_scopes(&mut rt, &web["mixed"]);
    edit_click(&mut rt, "scope-size-shared");
    assert_eq!(rt.state.look["size"], size("small"));

    edit_click(&mut rt, "light");
    assert_eq!(rt.state.look["light"], true);
    compare(&mut rt, &web["states"]["saving"], AppearanceSharing::Saving);
    advance_fixture();
    compare(&mut rt, &web["states"]["shared"], AppearanceSharing::Shared);
    edit_click(&mut rt, &format!("size-{}", larger.unwrap()));
    compare(
        &mut rt,
        &web["states"]["unsaved"],
        AppearanceSharing::Unsaved,
    );
    assert_eq!(rt.state.look["size"], size("small"));
    rt.key(Key::Escape.into());
    rt.frame(0.016);

    click(&mut rt, "appearance");
    compare_quick(&mut rt, &web["quick"]["shared"]);
    rt.key(Key::Down.into());
    wait_for(&mut rt, |s| s.form.picker.preview.is_some());
    let tried = rt.state.form.picker.preview;
    assert_ne!(tried, Some("kanagawa-wave"));
    advance_fixture();
    wait_for(&mut rt, |s| s.look["theme"] == "dracula");
    assert_eq!(rt.state.form.picker.preview, tried);
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::None);
    assert_eq!(rt.state.look["theme"], "dracula");
    assert_eq!(rt.state.look["light"], true);

    click(&mut rt, "appearance");
    replace_input(&mut rt, "filter", "catppuccin");
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert_eq!(rt.state.look["theme"], "catppuccin");
    assert_eq!(accent(&rt), "peach");
    click(&mut rt, "appearance");
    compare_quick(&mut rt, &web["quick"]["mixed"]);
    click(&mut rt, "variation-green");
    assert_eq!(accent(&rt), "green");
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    show(&mut rt);
    edit_click(&mut rt, "scope-accent-shared");
    assert_eq!(accent(&rt), "peach");
    edit_click(&mut rt, "variation-blue");
    assert_eq!(accent(&rt), "blue");
    wait_for(&mut rt, |s| {
        s.chat.appearance.share.as_ref().map(|share| share.state) == Some(AppearanceSharing::Shared)
    });

    advance_fixture();
    wait_for(&mut rt, |s| s.look["theme"] == "phosphor");
    assert_eq!(rt.state.look["size"], size("larger"));
    compare_scopes(&mut rt, &web["single"]);
    let mode = |rt: &Runtime<Window>| rt.state.chat.appearance.scopes.as_ref().unwrap().mode.scope;
    edit_click(&mut rt, "scope-mode-device");
    assert_eq!(mode(&rt), blabbrr_core::AppearanceScope::Device);
    edit_click(&mut rt, "scope-mode-shared");
    assert_eq!(mode(&rt), blabbrr_core::AppearanceScope::Shared);
}
