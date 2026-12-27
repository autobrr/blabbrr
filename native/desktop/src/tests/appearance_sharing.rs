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
