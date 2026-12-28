use super::provider::Keyring;
use super::*;
use crate::account::{adopt_look, opening_look};
use std::sync::Arc;

const SAMPLE: &str = "local fixture";

fn saved_look() -> Value {
    json!({
        "theme": "nord", "light": false, "variations": {"catppuccin": "peach"},
        "chatFont": "inter", "size": size("large"),
    })
}

fn size(id: &str) -> usize {
    layout::SIZE_IDS
        .iter()
        .position(|known| *known == id)
        .unwrap()
}

pub(super) fn open(settings: Value, server: &str, keyring: &Arc<Keyring>) -> Runtime<Window> {
    let mut rt = focused_window((1280., 800.));
    rt.update(|s, _| {
        s.clear_local_session();
        s.demo = false;
        s.keyring = Some(keyring.clone());
        s.look = opening_look(&settings);
        s.session_look = Some((0, s.look.clone()));
        s.settings = settings;
        s.form.set("server", server);
        s.check_server();
    });
    rt
}

pub(super) fn sign_in(rt: &mut Runtime<Window>, username: &str) {
    wait_for(rt, |s| s.chat.auth == Auth::Locked);
    assert_eq!(rt.state.look["theme"], "blabbrr", "The gate keeps defaults");
    replace_input(rt, "username", username);
    replace_input(rt, "password", SAMPLE);
    click(rt, "login");
    wait_for(rt, |s| s.chat.auth == Auth::Open);
    rt.frame(0.016);
}

pub(super) fn sign_out(rt: &mut Runtime<Window>) {
    click(rt, "settings");
    click(rt, "section-Account");
    edit_click(rt, "logout");
    wait_for(rt, |s| s.chat.auth == Auth::Locked);
}

fn compare(rt: &mut Runtime<Window>, web: &Value) {
    let offer = rt.state.chat.appearance.offer.clone().unwrap();
    assert_eq!(offer.title, web["title"]);
    assert_eq!(offer.hint, web["hint"]);
    let labels: Vec<_> = offer.actions.iter().map(|action| &action.label).collect();
    assert_eq!(json!(labels), web["actions"]);
    let views = items(&web["views"]);
    assert_eq!(views.len(), 3);
    for view in views {
        let width = view["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 800.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        compare_boxes(rt, &rt.elements(), &view["boxes"], width);
    }
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
}

#[test]
#[ignore = "web/e2e/appearance-offer.mjs signs two people in on one device"]
fn returning_users() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let server = format!(
        "http://127.0.0.1:{}",
        env::var("BLABBRR__DEMO_PORT").unwrap()
    );
    let keyring = Arc::new(Keyring::default());
    let mut settings = saved_look();
    adopt_look(&mut settings);
    let mut rt = open(settings, &server, &keyring);

    sign_in(&mut rt, "fox");
    assert!(rt.state.asking());
    assert!(rt.find("composer").is_none(), "The offer comes before chat");
    assert_eq!(rt.state.look["theme"], "blabbrr");
    assert_focused(&rt, "appearance-keep");
    compare(&mut rt, &web["gate"]);
    rt.key(Key::Escape.into());
    wait_until(&mut rt, |rt| rt.find("composer").is_some());
    assert_eq!(rt.state.look["theme"], "blabbrr");
    click(&mut rt, "settings");
    click(&mut rt, "section-Appearance");
    compare(&mut rt, &web["settings"]);
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    sign_out(&mut rt);

    sign_in(&mut rt, "elm");
    assert!(rt.state.asking());
    rt.key(Key::Enter.into());
    wait_until(&mut rt, |rt| rt.find("composer").is_some());
    assert_eq!(rt.state.look, saved_look());
    assert_eq!(rt.state.settings["appearance"]["legacy"], "retired");
    sign_out(&mut rt);

    sign_in(&mut rt, "fox");
    wait_until(&mut rt, |rt| rt.find("composer").is_some());
    assert_eq!(rt.state.look["theme"], "blabbrr");
    assert!(rt.state.chat.appearance.offer.is_none());
    sign_out(&mut rt);

    sign_in(&mut rt, "elm");
    wait_until(&mut rt, |rt| rt.find("composer").is_some());
    assert_eq!(rt.state.look, saved_look());
    sign_out(&mut rt);

    advance_fixture();
    let settings = rt.state.settings.clone();
    drop(rt);
    let mut rt = open(settings, &server, &keyring);
    sign_in(&mut rt, "elm");
    wait_until(&mut rt, |rt| rt.find("composer").is_some());
    assert_eq!(rt.state.look["theme"], "blabbrr");
    rt.update(|s, _| s.wear(json!({"theme": "dracula"})));
    assert_eq!(rt.state.look["theme"], "dracula");
    let settings = rt.state.settings.clone();
    assert_eq!(opening_look(&settings)["theme"], "dracula");
    drop(rt);

    let mut other = open(settings.clone(), &format!("{server}/other"), &keyring);
    wait_for(&mut other, |s| s.chat.synced);
    assert_eq!(other.state.look["theme"], "blabbrr");
    drop(other);
    let mut rt = open(settings, &server, &keyring);
    wait_for(&mut rt, |s| s.chat.synced);
    assert_eq!(rt.state.look["theme"], "dracula");
    let settings = rt.state.settings.clone();
    drop(rt);

    advance_fixture();
    let mut rt = open(settings, &server, &keyring);
    wait_for(&mut rt, |s| s.asking());
    assert_eq!(rt.state.look, saved_look());
    rt.frame(0.016);
    click(&mut rt, "appearance-decline");
    wait_until(&mut rt, |rt| rt.find("composer").is_some());
    assert_eq!(rt.state.look, saved_look());
    let records = rt.state.settings["appearance"].as_object().unwrap();
    assert!(records.keys().all(|key| !key.starts_with("local:")));
}

#[test]
fn older_settings_become_an_offer_for_their_account() {
    let mut settings = saved_look();
    settings["server"] = json!("https://IRC.example.invalid/chat");
    settings["username"] = json!("fox");
    settings["tray"] = json!(true);
    adopt_look(&mut settings);
    assert_eq!(
        settings,
        json!({
            "server": "https://IRC.example.invalid/chat", "username": "fox", "tray": true,
            "appearance": {"legacy": {
                "server": "https://irc.example.invalid/chat/", "username": "fox",
                "previous": {
                    "theme": "nord", "mode": "dark", "variations": {"catppuccin": "peach"},
                    "font": "inter", "size": size("large"),
                },
            }},
        })
    );
    let adopted = settings.clone();
    adopt_look(&mut settings);
    assert_eq!(settings, adopted);
    settings["theme"] = json!("dracula");
    adopt_look(&mut settings);
    let mut expected = adopted;
    expected["appearance"]["rolledBack"] = json!({
        "server": "https://irc.example.invalid/chat/", "username": "fox",
        "previous": {
            "theme": "dracula", "mode": "system", "variations": null, "font": null, "size": null,
        },
    });
    assert_eq!(
        settings, expected,
        "A later edit leaves the first record intact"
    );
}

#[test]
fn a_session_from_before_another_person_signed_in_does_not_paint() {
    let mut settings = json!({
        "server": "https://irc.example.invalid", "username": "elm", "remember": true,
        "light": true,
        "appearance": {
            "legacy": "retired",
            "user:https://irc.example.invalid/#user-fox": {"choices": {"theme": "nord"}},
            "resume:https://irc.example.invalid/": {
                "tag": "a", "username": "fox", "id": "user-fox", "choices": {"theme": "nord"},
            },
        },
    });
    let mut same = settings.clone();
    same["username"] = json!("fox");
    adopt_look(&mut same);
    assert_eq!(opening_look(&same)["theme"], "nord");
    adopt_look(&mut settings);
    assert_eq!(opening_look(&settings)["theme"], "blabbrr");
    let records = settings["appearance"].as_object().unwrap();
    assert!(!records.contains_key("resume:https://irc.example.invalid/"));
    assert!(records.contains_key("user:https://irc.example.invalid/#user-fox"));
    assert_eq!(records["rolledBack"]["username"], "elm");
}

#[test]
fn a_remembered_session_paints_its_own_look() {
    let mut settings = json!({
        "server": "https://irc.example.invalid", "remember": true,
        "appearance": {
            "legacy": {"choices": {"theme": "napster"}},
            "resume:https://irc.example.invalid/": {
                "tag": "a", "username": "fox", "id": "user-fox",
                "choices": {"theme": "nord", "mode": "light", "size": "large"},
            },
        },
    });
    let look = opening_look(&settings);
    assert_eq!(look["theme"], "nord");
    assert_eq!(look["light"], true);
    assert_eq!(look["size"], size("large"));
    settings["remember"] = json!(false);
    assert_eq!(opening_look(&settings)["theme"], "blabbrr");
    settings["remember"] = json!(true);
    settings["server"] = json!("https://irc.example.invalid/other");
    assert_eq!(opening_look(&settings)["theme"], "blabbrr");

    let mut rt = focused_window((1280., 800.));
    settings["server"] = json!("https://irc.example.invalid");
    rt.state.settings = settings;
    rt.update(|s, _| s.clear_local_session());
    let records = rt.state.settings["appearance"].as_object().unwrap();
    assert!(records.keys().all(|key| !key.starts_with("resume:")));
    assert!(records.contains_key("legacy"));
    assert_eq!(rt.state.look["theme"], "blabbrr");
}
