use super::*;

const SAMPLE: &str = "local fixture";

fn visit(rt: &mut Runtime<Window>, server: &str) {
    if rt.find("change-server").is_some() {
        click(rt, "change-server");
    }
    replace_input(rt, "server", server);
    click(rt, "login");
}

fn compare(rt: &mut Runtime<Window>, web: &Value, feedback: &str) {
    let views = web["views"].as_array().unwrap();
    assert_eq!(views.len(), 3);
    for view in views {
        let width = view["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 800.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        assert!(elements.iter().any(|e| {
            !e.exiting
                && e.key.as_deref() == Some(feedback)
                && e.role == "alert"
                && e.text.as_deref() == web["reason"].as_str()
        }));
        compare_boxes(rt, &elements, &view["boxes"], width);
    }
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
}

fn refuse_gate(rt: &mut Runtime<Window>, web: &Value, server: &str, fields: &[&str]) {
    replace_input(rt, "username", "fox");
    for field in fields {
        replace_input(rt, field, SAMPLE);
    }
    let remember = rt.find("remember").is_some();
    if remember {
        click(rt, "remember");
    }
    click(rt, "login");
    wait_for(rt, |s| !s.submitting() && !s.form.error.is_empty());
    assert_eq!(rt.state.form.error, web["reason"].as_str().unwrap());
    assert_eq!(rt.state.form.get("username"), "fox");
    assert_eq!(rt.state.form.get("server"), server);
    assert_eq!(rt.state.form.on("remember"), !remember);
    for field in fields {
        assert!(rt.state.form.get(field).is_empty(), "kept {field}");
    }
    compare(rt, web, "gate-feedback");
}

#[test]
#[ignore = "web/e2e/passwords.mjs opens each password form over plain HTTP"]
fn refused_over_http() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let remote = web["remote"].as_str().unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_for(&mut rt, |s| s.chat.auth == Auth::Setup);
    let local = rt.state.form.get("server").to_owned();
    visit(&mut rt, remote);
    wait_for(&mut rt, |s| s.chat.auth == Auth::Setup);
    refuse_gate(&mut rt, &web["setup"], remote, &["password", "again"]);
    advance_fixture();
    visit(&mut rt, remote);
    wait_for(&mut rt, |s| s.chat.auth == Auth::Locked);
    refuse_gate(&mut rt, &web["login"], remote, &["password"]);

    visit(&mut rt, &local);
    wait_for(&mut rt, |s| s.chat.auth == Auth::Locked);
    replace_input(&mut rt, "username", "fox");
    replace_input(&mut rt, "password", SAMPLE);
    click(&mut rt, "login");
    wait_for(&mut rt, |s| s.chat.synced);
    let change = |rt: &mut Runtime<Window>| {
        click(rt, "settings");
        click(rt, "section-Account");
        for i in 0..3 {
            replace_input(rt, &format!("password-input-{i}"), SAMPLE);
        }
        edit_click(rt, "save-password");
    };
    change(&mut rt);
    wait_until(&mut rt, |rt| {
        rt.elements().iter().any(|e| {
            e.text.as_deref() == Some("Password changed. Every other device is signed out.")
        })
    });

    let mut other = focused_window((1280., 800.));
    wait_for(&mut other, |s| s.chat.synced);
    other.update(|s, _| {
        s.clear_local_session();
        s.form.set("server", remote);
        s.check_server();
    });
    wait_for(&mut other, |s| s.chat.synced);
    assert!(!other.state.chat.secure());
    change(&mut other);
    wait_until(&mut other, |rt| rt.find("password-feedback").is_some());
    compare(&mut other, &web["account"], "password-feedback");
    assert!(other.state.form.account.is_empty());
    assert_eq!(other.state.chat.auth, Auth::Open);
}
