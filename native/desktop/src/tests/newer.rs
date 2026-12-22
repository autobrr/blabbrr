use super::*;

#[test]
#[ignore = "web/e2e/activity.mjs supplies a sign-in mode this client does not know"]
fn sign_in() {
    closed_gate();
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies one unknown value of each kind"]
fn chat() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("msg-84").is_some());
    let text = |rt: &Runtime<Window>, key: &str| {
        rt.elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .and_then(|e| e.text)
    };
    let names = |rt: &Runtime<Window>| {
        let mut names: Vec<_> = rt
            .state
            .chat
            .channels
            .iter()
            .map(|room| room.name.clone())
            .collect();
        names.sort();
        names
    };
    let expected: Vec<String> = serde_json::from_value(web["names"].clone()).unwrap();
    assert_eq!(names(&rt), expected);
    assert!(rt.find("room-3").is_some() && rt.find("room-9").is_none());
    let network = rt
        .elements()
        .into_iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some("network-2"))
        .unwrap();
    assert_eq!(network.help.as_deref(), web["waiting"].as_str());
    let line = |rt: &Runtime<Window>, id: u64| {
        rt.state
            .chat
            .lines
            .iter()
            .find(|line| line.id == id)
            .cloned()
            .unwrap()
    };
    assert_eq!(line(&rt, 82).kind, "notice");
    assert_eq!(line(&rt, 83).role, None);
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.key.as_deref() == Some("reply-snippet")
                && e.text.as_deref() == Some("Line 7"))
    );
    assert!(rt.find("composer").is_some() && rt.find("attach").is_none());
    advance_fixture();
    wait_until(&mut rt, |rt| rt.find("msg-86").is_some());
    assert_eq!(names(&rt), expected);
    assert!(rt.state.chat.lines.iter().all(|line| line.id != 85));
    assert!(
        rt.state.notices.view(1280., rt.state.rem()).is_none(),
        "showed a notice"
    );

    click(&mut rt, "find");
    replace_input(&mut rt, "filter", "line");
    wait_until(&mut rt, |rt| rt.find("hit-80").is_some());
    let hits = rt
        .elements()
        .into_iter()
        .filter(|e| {
            !e.exiting
                && e.key
                    .as_deref()
                    .is_some_and(|key| key.starts_with("hit-text-"))
        })
        .count();
    assert_eq!(hits, web["hits"].as_array().unwrap().len());
    rt.key(Key::Escape.into());
    rt.frame(0.016);

    click(&mut rt, "settings");
    click(&mut rt, "section-Account");
    assert_eq!(
        text(&rt, "setting-hint-0").as_deref(),
        web["account"].as_str()
    );
    assert!(rt.find("save-password").is_none() && rt.find("logout").is_some());
    click(&mut rt, "section-Uploads");
    assert!(rt.find("destination-list").is_some() && rt.find("destination-add").is_none());
    assert!(
        rt.elements()
            .iter()
            .any(|e| !e.exiting && e.text.as_deref() == web["uploads"].as_str())
    );
    click(&mut rt, "section-Storage");
    wait_until(&mut rt, |rt| rt.find("storage-error").is_some());
    assert_eq!(
        text(&rt, "storage-error").as_deref(),
        web["storage"].as_str()
    );
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    rt.settle_all();
    assert!(rt.find("msg-86").is_some() && rt.find("card-84-0").is_none());
}
