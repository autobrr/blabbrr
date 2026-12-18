use super::*;

#[test]
#[ignore = "web/e2e/activity.mjs saves image settings before Rune starts"]
fn synced_images() {
    let saved: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| {
        rt.find("text-84").is_some() && rt.find("attach").is_some()
    });
    assert_eq!(rt.state.chat.preferences, saved);
    rt.state.chat.upload_store(|_, _, _| true).unwrap();
    rt.drop_files(
        vec!["web/src/core/media/display-p3.test.png".into()],
        Some(rt.find("composer").unwrap()),
    );
    wait_for(&mut rt, |s| s.draft.text.ends_with(".jpeg "));
    let draft = rt.state.draft.text.clone();
    rt.set_viewport((390., 800.), 1.);
    rt.frame(0.016);
    for action in ["upload-cancel", "upload-confirm"] {
        rt.drop_files(
            vec!["web/public/icon-192.png".into()],
            Some(rt.find("composer").unwrap()),
        );
        wait_until(&mut rt, |rt| rt.find("upload-confirm").is_some());
        assert_eq!(rt.state.draft.text, draft);
        let prompt = rt.state.chat.upload.as_ref().unwrap();
        assert_eq!(prompt.action, "Use PNG");
        assert!(prompt.choices.is_empty());
        assert_focused(&rt, "upload-cancel");
        click(&mut rt, action);
        wait_until(&mut rt, |rt| rt.state.chat.upload.is_none());
    }
    wait_for(&mut rt, |s| s.draft.text.ends_with(".png "));
    let image = image::RgbImage::from_pixel(2048, 512, image::Rgb([70, 80, 90]));
    let mut encoded = std::io::Cursor::new(Vec::new());
    image
        .write_to(&mut encoded, image::ImageFormat::Png)
        .unwrap();
    replace_input(&mut rt, "composer", "Resized photo ");
    assert_focused(&rt, "composer");
    rt.update(|_, tx| tx.request_paste());
    let requests = rt.take_paste_requests();
    assert!(
        rt.complete_paste(
            requests[0].id,
            Some(
                rune::ClipboardContent::default()
                    .with_image(rune::ClipboardImage::from_png(encoded.into_inner()).unwrap()),
            ),
        )
    );
    wait_for(&mut rt, |s| s.draft.text.ends_with(".jpeg "));
    replace_input(&mut rt, "composer", "Album ");
    rt.drop_files(
        vec![
            "web/src/core/media/pq.test.heic".into(),
            "web/src/core/media/mirror.test.heic".into(),
        ],
        Some(rt.find("composer").unwrap()),
    );
    wait_until(&mut rt, |rt| rt.find("upload-confirm").is_some());
    assert_eq!(rt.state.draft.text, "Album ");
    assert_eq!(
        rt.state.chat.upload.as_ref().unwrap().action,
        "Original file"
    );
    assert_focused(&rt, "upload-cancel");
    click(&mut rt, "upload-cancel");
    wait_for(&mut rt, |s| s.draft.text.ends_with(".jpeg "));
    assert!(rt.state.draft.text.starts_with("Album "));
    assert_eq!(rt.state.chat.preferences, saved);
}

fn paste_copied_files(rt: &mut Runtime<Window>, text: Option<&str>) {
    let paths = ["web/e2e/picker-keys.json", "web/e2e/panel-cases.json"]
        .map(|path| std::fs::canonicalize(path).unwrap());
    let labels = paths
        .each_ref()
        .map(|path| path.to_str().unwrap())
        .join("\r\n");
    let content = rune::ClipboardContent::new(text.unwrap_or(&labels)).with_files(paths);
    rt.update(|_, tx| tx.request_paste());
    let requests = rt.take_paste_requests();
    assert!(rt.complete_paste(requests[0].id, Some(content)));
    rt.frame(0.016);
}

#[test]
#[ignore = "web/e2e/activity.mjs drops text and files and switches rooms during a paste"]
fn composer_transfers() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("text-84").is_some());
    assert!(rt.find("attach").is_none());
    replace_input(&mut rt, "composer", "maple draft");
    rt.update(|_, tx| tx.request_paste());
    let requests = rt.take_paste_requests();
    assert_eq!(requests.len(), 1);
    click(&mut rt, "room-4");
    edit_click(&mut rt, "composer");
    assert_eq!(rt.state.chat.active, Some(4));
    assert_focused(&rt, "composer");
    rt.complete_paste(
        requests[0].id,
        Some(rune::ClipboardContent::new("late clipboard text")),
    );
    rt.frame(0.016);
    assert_eq!(rt.state.draft.text, "");
    rt.update(|_, tx| tx.request_paste());
    let requests = rt.take_paste_requests();
    assert_eq!(requests.len(), 1);
    assert!(rt.complete_paste(
        requests[0].id,
        Some(rune::ClipboardContent::new("new draft"))
    ));
    rt.frame(0.016);
    rt.drop_text(
        " https://example.test/ ☕\nsecond line",
        rt.find("composer"),
    );
    rt.frame(0.016);
    assert_eq!(rt.state.draft.text, web["draft"]);
    click(&mut rt, "room-3");
    wait_until(&mut rt, |rt| rt.find("text-84").is_some());
    assert_eq!(rt.state.draft.text, "maple draft");
    edit_click(&mut rt, "composer");
    paste_copied_files(&mut rt, None);
    wait_for(&mut rt, |s| {
        s.chat.session_notice.as_deref() == web["refused"].as_str()
    });
    assert_eq!(rt.state.draft.text, "maple draft");
    rt.update(|_, tx| tx.request_paste());
    let requests = rt.take_paste_requests();
    let image = std::fs::read("web/public/icon-192.png").unwrap();
    rt.complete_paste(
        requests[0].id,
        Some(
            rune::ClipboardContent::default()
                .with_image(rune::ClipboardImage::from_png(image).unwrap()),
        ),
    );
    rt.frame(0.016);
    assert_eq!(rt.state.draft.text, "maple draft");
    for key in ["composer", "text-84"] {
        rt.drop_files(
            vec!["web/e2e/picker-keys.json".into()],
            Some(rt.find(key).unwrap()),
        );
        rt.frame(0.016);
        assert_eq!(rt.state.draft.text, "maple draft");
    }
    click(&mut rt, "room-4");
    assert_eq!(rt.state.draft.text, web["draft"]);
}

#[test]
#[ignore = "web/e2e/activity.mjs takes, refuses and holds uploads"]
fn composer_uploads() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| {
        rt.find("text-84").is_some() && rt.find("attach").is_some()
    });
    rt.settle_all();
    rt.frame(0.016);
    let elements = rt.elements();
    let attach = named_control(&elements, "attach", "button", &web["control"]["label"]);
    assert_eq!(attach.help.as_deref(), web["control"]["hint"].as_str());
    let boxes = &web["boxes"];
    let boxes =
        json!({"attach": boxes["attach"], "composer": boxes["field"], "send": boxes["send"]});
    compare_boxes(&rt, &elements, &boxes, 1280.);

    let approvals = env::temp_dir().join(format!("blabbrr-approvals-{}", std::process::id()));
    std::fs::create_dir(&approvals).unwrap();
    let dir = approvals.clone();
    rt.state
        .chat
        .upload_store(move |key, version, save| {
            blabbrr_core::upload_approval(&dir, &key, &version, save)
        })
        .unwrap();
    let approve = |rt: &mut Runtime<Window>, expected: &Value| {
        wait_until(rt, |rt| rt.find("upload-dialog").is_some());
        rt.frame(0.016);
        assert_focused(rt, "upload-cancel");
        let prompt = rt.state.chat.upload.as_ref().unwrap();
        assert_eq!(prompt.title, expected["title"]);
        assert_eq!(prompt.warning, expected["warning"]);
        assert_eq!(prompt.action, expected["label"]);
        assert_eq!(
            json!(prompt.details.iter().map(|d| &d.value).collect::<Vec<_>>()),
            expected["values"]
        );
        for case in expected["layouts"].as_array().unwrap() {
            let width = case["width"].as_f64().unwrap() as f32;
            rt.set_viewport((width, 800.), 1.);
            rt.frame(0.016);
            rt.settle_all();
            rt.frame(0.016);
            compare_boxes(rt, &rt.elements(), &case["boxes"], width);
        }
        rt.key(Key::Tab.into());
        rt.frame(0.016);
        assert_focused(rt, "upload-confirm");
        rt.key(Key::Enter.into());
        rt.frame(0.016);
        assert_focused(rt, "composer");
    };
    rt.drop_files(
        vec!["web/e2e/calendar.json".into()],
        Some(rt.find("composer").unwrap()),
    );
    wait_until(&mut rt, |rt| rt.find("upload-dialog").is_some());
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert!(rt.state.chat.upload.is_none());
    assert_eq!(rt.state.draft.text, "");

    replace_input(&mut rt, "composer", "look at this");
    for _ in 0.." at this".len() {
        rt.key(Key::Left.into());
    }
    rt.key(KeyEvent {
        key: Key::Tab,
        mods: rune::Mods {
            shift: true,
            ..Default::default()
        },
    });
    rt.frame(0.016);
    assert_focused(&rt, "attach");
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    let modes = |rt: &mut Runtime<Window>, cases: &Value| {
        wait_until(rt, |rt| rt.find("upload-optimized").is_some());
        rt.frame(0.016);
        assert_focused(rt, "upload-cancel");
        for case in cases.as_array().unwrap() {
            let width = case["width"].as_f64().unwrap() as f32;
            rt.set_viewport((width, 800.), 1.);
            rt.frame(0.016);
            rt.settle_all();
            rt.frame(0.016);
            compare_boxes(rt, &rt.elements(), &case["boxes"], width);
        }
    };
    modes(&mut rt, &web["menu"]);
    rt.key(Key::Tab.into());
    rt.frame(0.016);
    assert_focused(&rt, "upload-confirm");
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert!(rt.file_dialog_multiple());
    rt.resolve_file_dialog_files(Some(vec!["web/e2e/picker-keys.json".into()]))
        .unwrap();
    approve(&mut rt, &web["destination"]);
    wait_for(&mut rt, |s| s.draft.text == web["picked"]);
    let picked = web["picked"].as_str().unwrap();
    assert_eq!(rt.state.draft.focus, picked.len() - " at this".len());
    assert_eq!(rt.state.draft.anchor, rt.state.draft.focus);
    assert_focused(&rt, "composer");

    let next_original = |rt: &mut Runtime<Window>| {
        click(rt, "attach");
        click(rt, "upload-original");
        wait_until(rt, |rt| rt.find("upload-clear-mode").is_some());
    };
    next_original(&mut rt);
    click(&mut rt, "upload-clear-mode");
    next_original(&mut rt);
    rt.drop_files(
        vec![
            "web/public/icon-192.png".into(),
            "web/e2e/panel-cases.json".into(),
        ],
        Some(rt.find("text-84").unwrap()),
    );
    wait_until(&mut rt, |rt| rt.find("upload-cancel").is_some());
    click(&mut rt, "upload-cancel");
    wait_for(&mut rt, |s| s.draft.text == web["dropped"]);
    next_original(&mut rt);

    rt.update(|s, _| {
        s.draft.focus = s.draft.text.len();
        s.draft.anchor = s.draft.focus;
    });
    rt.update(|_, tx| tx.request_paste());
    let requests = rt.take_paste_requests();
    assert_eq!(requests.len(), 1);
    let image = std::fs::read("web/public/icon-192.png").unwrap();
    assert!(
        rt.complete_paste(
            requests[0].id,
            Some(
                rune::ClipboardContent::default()
                    .with_image(rune::ClipboardImage::from_png(image).unwrap())
            ),
        )
    );
    approve(&mut rt, &web["original"]);
    wait_for(&mut rt, |s| s.draft.text.ends_with("/image.png "));
    let clip = approvals.join("clip.mov");
    std::fs::write(&clip, b"original video").unwrap();
    rt.drop_files(
        vec![clip.clone(), clip.clone()],
        Some(rt.find("composer").unwrap()),
    );
    wait_until(&mut rt, |rt| rt.find("upload-cancel").is_some());
    click(&mut rt, "upload-cancel");
    wait_until(&mut rt, |rt| rt.find("upload-cancel").is_some());
    assert_focused(&rt, "upload-cancel");
    std::fs::rename(&clip, approvals.join("moved.mov")).unwrap();
    std::fs::write(&clip, b"replaced video").unwrap();
    click(&mut rt, "upload-confirm");
    wait_for(&mut rt, |s| s.draft.text == web["pasted"]);

    replace_input(&mut rt, "composer", "");
    rt.update(|_, tx| tx.request_paste());
    let requests = rt.take_paste_requests();
    let image = std::fs::read("web/public/icon-192.png").unwrap();
    let content = rune::ClipboardContent::new("image.png")
        .with_image(rune::ClipboardImage::from_png(image).unwrap());
    assert!(rt.complete_paste(requests[0].id, Some(content)));
    rt.frame(0.016);
    assert_eq!(rt.state.draft.text, "image.png");

    replace_input(&mut rt, "composer", "");
    paste_copied_files(&mut rt, Some("just some text"));
    assert_eq!(rt.state.draft.text, "just some text");
    replace_input(&mut rt, "composer", "Files ");
    paste_copied_files(&mut rt, None);
    wait_for(&mut rt, |s| s.draft.text == web["copied"]);

    replace_input(&mut rt, "composer", "check");
    rt.drop_files(
        vec!["web/src/core/media/display-p3.test.png".into()],
        Some(rt.find("composer").unwrap()),
    );
    wait_for(&mut rt, |s| s.draft.text.ends_with(".webp "));
    click(&mut rt, "attach");
    click(&mut rt, "upload-confirm");
    rt.resolve_file_dialog_files(Some(vec!["web/src/core/media/display-p3.test.png".into()]))
        .unwrap();
    modes(&mut rt, &web["imageModes"]);
    click(&mut rt, "upload-resolution");
    wait_for(&mut rt, |s| s.draft.text.ends_with(".png "));
    replace_input(&mut rt, "composer", web["pasted"].as_str().unwrap());

    let notice = |rt: &mut Runtime<Window>, expected: &Value| {
        wait_for(rt, |s| {
            s.chat.session_notice.as_deref() == expected.as_str()
        });
        rt.frame(0.016);
        let elements = rt.elements();
        let message = elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some("session-message"))
            .expect("session notice");
        assert_eq!(message.text.as_deref(), expected.as_str());
        assert_eq!(rt.state.draft.text, web["pasted"]);
    };
    rt.drop_files(
        vec!["web/e2e/activity.mjs".into()],
        Some(rt.find("composer").unwrap()),
    );
    notice(&mut rt, &web["large"]);
    rt.drop_files(
        vec!["web/e2e/moved-away.json".into()],
        Some(rt.find("composer").unwrap()),
    );
    notice(
        &mut rt,
        &json!("moved-away.json was not uploaded: it could not be read."),
    );
    rt.drop_files(vec!["web/e2e".into()], Some(rt.find("composer").unwrap()));
    notice(
        &mut rt,
        &json!("e2e was not uploaded: it could not be read."),
    );
    #[cfg(unix)]
    {
        let name = format!("blabbrr-{}.pipe", std::process::id());
        let pipe = env::temp_dir().join(&name);
        let made = std::process::Command::new("mkfifo").arg(&pipe).status();
        assert!(made.is_ok_and(|status| status.success()));
        rt.drop_files(vec![pipe.clone()], Some(rt.find("composer").unwrap()));
        notice(
            &mut rt,
            &json!(format!("{name} was not uploaded: it could not be read.")),
        );
        std::fs::remove_file(pipe).unwrap();
    }

    let note = |rt: &Runtime<Window>| {
        rt.elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some("composer-note"))
            .and_then(|e| e.text)
    };
    let layouts = |rt: &mut Runtime<Window>, cases: &Value| {
        for case in cases.as_array().unwrap() {
            let width = case["width"].as_f64().unwrap() as f32;
            rt.set_viewport((width, 800.), 1.);
            rt.frame(0.016);
            rt.settle_all();
            rt.frame(0.016);
            compare_boxes(rt, &rt.elements(), &case["boxes"], width);
            assert_eq!(note(rt).as_deref(), case["note"].as_str());
        }
    };
    rt.drop_files(
        vec![
            "web/e2e/calendar.json".into(),
            "web/e2e/panel-cases.json".into(),
        ],
        Some(rt.find("composer").unwrap()),
    );
    wait_for(&mut rt, |s| s.draft.text == web["mixed"]);
    assert_eq!(note(&rt).as_deref(), web["failed"].as_str());
    layouts(&mut rt, &web["failures"]);
    rt.update(|_, tx| tx.focus("upload-retry", true));
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert!(!rt.file_dialog_multiple());
    rt.resolve_file_dialog(None).unwrap();
    rt.frame(0.016);
    assert_eq!(note(&rt).as_deref(), web["failed"].as_str());
    click(&mut rt, "upload-retry");
    rt.resolve_file_dialog(Some("web/e2e/calendar.json".into()))
        .unwrap();
    wait_for(&mut rt, |s| s.draft.text == web["retried"]);
    rt.drop_files(
        vec!["web/e2e/calendar.json".into()],
        Some(rt.find("composer").unwrap()),
    );
    wait_until(&mut rt, |rt| rt.find("upload-retry").is_some());
    click(&mut rt, "settings");
    click(&mut rt, "section-Account");
    assert!(
        rt.elements()
            .iter()
            .any(|el| el.text.as_deref() == web["warning"].as_str())
    );
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    let disconnected = |rt: &mut Runtime<Window>| {
        advance_fixture();
        wait_until(rt, |rt| rt.find("connect").is_some());
        assert!(rt.find("composer").is_none());
        assert!(rt.find("upload-retry").is_none());
    };
    disconnected(&mut rt);
    layouts(&mut rt, &web["stoppedFailures"]);
    assert_eq!(note(&rt).as_deref(), web["failed"].as_str());
    click(&mut rt, "upload-stop");
    assert_eq!(note(&rt), None);
    advance_fixture();
    wait_until(&mut rt, |rt| rt.find("composer").is_some());
    assert_eq!(rt.state.draft.text, web["retried"]);
    rt.drop_files(
        vec!["web/e2e/browser.mjs".into()],
        Some(rt.find("composer").unwrap()),
    );
    wait_until(&mut rt, |rt| rt.find("upload-stop").is_some());
    let received = std::thread::spawn(advance_fixture);
    wait_until(&mut rt, |_| received.is_finished());
    received.join().unwrap();
    layouts(&mut rt, &web["pending"]);
    disconnected(&mut rt);
    layouts(&mut rt, &web["stoppedPending"]);
    assert_eq!(note(&rt).as_deref(), Some("Uploading browser.mjs…"));
    click(&mut rt, "upload-stop");
    advance_fixture();
    assert_eq!(note(&rt), None);
    advance_fixture();
    wait_until(&mut rt, |rt| rt.find("composer").is_some());
    assert_eq!(rt.state.draft.text, web["retried"]);
    rt.drop_files(
        vec!["web/e2e/notices.mjs".into()],
        Some(rt.find("composer").unwrap()),
    );
    wait_until(&mut rt, |rt| note(rt).is_some());
    assert_eq!(note(&rt).as_deref(), web["note"].as_str());
    let edited = format!("edited since {}", rt.state.draft.text);
    replace_input(&mut rt, "composer", &edited);
    click(&mut rt, "room-4");
    wait_for(&mut rt, |s| s.chat.active == Some(4));
    assert_eq!(note(&rt), None);
    replace_input(&mut rt, "composer", "spruce draft");
    let released = std::thread::spawn(advance_fixture);
    wait_until(&mut rt, |_| released.is_finished());
    released.join().unwrap();
    wait_for(&mut rt, |s| {
        s.drafts
            .get(&3)
            .is_some_and(|(draft, _, _)| draft.text == web["maple"])
    });
    click(&mut rt, "room-3");
    wait_for(&mut rt, |s| s.chat.active == Some(3));
    assert_eq!(rt.state.draft.text, web["maple"]);
    assert_eq!(note(&rt), None);
    click(&mut rt, "room-4");
    assert_eq!(rt.state.draft.text, "spruce draft");
    advance_fixture();
    rt.drop_files(
        vec!["web/e2e/panel-cases.json".into()],
        Some(rt.find("composer").unwrap()),
    );
    wait_until(&mut rt, |rt| rt.find("upload-dialog").is_some());
    assert_eq!(rt.state.draft.text, "spruce draft");
    approve(&mut rt, &web["moved"]);
    wait_for(&mut rt, |s| s.draft.text == web["resumed"]);
    replace_input(&mut rt, "composer", "spruce draft");
    advance_fixture();
    rt.update(|s, _| {
        s.chat.apply(json!({"op":"network"}));
    });
    wait_until(&mut rt, |rt| {
        rt.state.chat.link == Link::Live && rt.find("attach").is_some()
    });
    rt.drop_files(
        vec!["web/e2e/calendar.json".into()],
        Some(rt.find("composer").unwrap()),
    );
    wait_until(&mut rt, |rt| rt.find("upload-dialog").is_some());
    let prompt = rt.state.chat.upload.as_ref().unwrap();
    assert_eq!(
        json!(prompt.details.iter().map(|d| &d.value).collect::<Vec<_>>()),
        web["changed"]
    );
    click(&mut rt, "upload-cancel");
    assert_eq!(rt.state.draft.text, "spruce draft");
    rt.state
        .chat
        .upload_store(move |key, version, save| {
            blabbrr_core::upload_approval(&clip, &key, &version, save)
        })
        .unwrap();
    let image = || blabbrr_core::Attachment::Bytes {
        name: "renamed.bin".into(),
        bytes: std::fs::read("web/public/icon-192.png").unwrap(),
    };
    next_original(&mut rt);
    rt.update(|s, _| s.chat.attach(4, vec![image(), image()], None));
    wait_until(&mut rt, |rt| rt.find("upload-confirm").is_some());
    assert_eq!(
        rt.state.chat.upload.as_ref().unwrap().action,
        "Allow uploads"
    );
    click(&mut rt, "upload-confirm");
    assert_eq!(
        rt.state.chat.upload.as_ref().unwrap().action,
        "Original file"
    );
    click(&mut rt, "upload-cancel");
    assert_eq!(
        rt.state.chat.upload.as_ref().unwrap().action,
        "Allow uploads"
    );
    click(&mut rt, "upload-cancel");
    assert_eq!(rt.state.draft.text, "spruce draft");
    std::fs::remove_dir_all(approvals).unwrap();
}

#[test]
#[ignore = "web/e2e/activity.mjs holds a history page during selection"]
fn history_selection() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_for(&mut rt, |s| s.chat.lines.len() == 100);
    rt.update(|_, tx| tx.scroll_key_to("history-before", 0.));
    wait_until(&mut rt, |rt| {
        rt.state.chat.loading && rt.find("text-8").is_some()
    });
    rt.settle_all();
    rt.frame(0.016);
    let select = |rt: &mut Runtime<Window>, start: &str, end: &str| {
        let (x, y) = text_point(rt, start, 2);
        let (u, v) = text_point(rt, end, 4);
        rt.pointer_down(x, y);
        rt.pointer_move(u, v);
        rt.pointer_up(u, v);
        rt.frame(0.016);
    };
    select(&mut rt, "text-8", "text-11");
    assert_eq!(copy_selected(&mut rt), web["initial"]);
    advance_fixture();
    wait_for(&mut rt, |s| s.chat.lines.len() == 103);
    assert_eq!(copy_selected(&mut rt), web["initial"]);
    rt.update(|_, tx| tx.scroll_to_bottom_instant("timeline"));
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    assert!(rt.find("text-103").is_some());
    assert!(
        rt.find("text-11")
            .is_none_or(|(_, y)| y < rt.state.timeline_top)
    );
    assert_eq!(copy_selected(&mut rt), web["initial"]);
    rt.update(|_, tx| tx.scroll_key_to("msg-1", 0.));
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    assert_eq!(copy_selected(&mut rt), web["initial"]);
    select(&mut rt, "text-2", "text-8");
    assert_eq!(copy_selected(&mut rt), web["across"]);
}

#[test]
#[ignore = "web/e2e/destinations.mjs provides an approved HTTPS host"]
fn external_uploads() {
    let dir = std::path::PathBuf::from(env::var("BLABBRR__DEMO_DIR").unwrap());
    let base = std::fs::read_to_string(dir.join("provider")).unwrap();
    let mut rt = focused_window((1280., 840.));
    wait_until(&mut rt, |rt| rt.find("attach").is_some());
    rt.state
        .chat
        .trust_upload_fixture(&std::fs::read(dir.join("ca.pem")).unwrap());
    rt.update(|s, tx| s.show(Screen::Settings, tx));
    rt.frame(0.016);
    click(&mut rt, "section-Uploads");
    wait_until(&mut rt, |rt| rt.find("destination-edit-0").is_some());
    edit_click(&mut rt, "destination-edit-0");
    assert_eq!(rt.state.form.get("destination-apiKey"), "");
    assert_eq!(rt.state.form.get("destination-uploadBase"), base);
    compare_destination_fields(&mut rt, dir.join("destinations.json"), 4);
    replace_input(&mut rt, "destination-name", "Travel photos");
    edit_click(&mut rt, "destination-save");
    settled(&mut rt);
    wait_until(&mut rt, |rt| rt.find("destination-edit-0").is_some());
    {
        edit_click(&mut rt, "destination-add");
        replace_input(&mut rt, "destination-name", "Disposable");
        replace_input(&mut rt, "destination-uploadBase", &base);
        replace_input(&mut rt, "destination-readBase", &base);
        replace_input(&mut rt, "destination-apiKey", "fixture-disposable");
        edit_click(&mut rt, "destination-save");
        settled(&mut rt);
        wait_until(&mut rt, |rt| rt.find("destination-edit-2").is_some());
        edit_click(&mut rt, "destination-edit-2");
        edit_click(&mut rt, "destination-clear");
        edit_click(&mut rt, "destination-save");
        settled(&mut rt);
        wait_until(&mut rt, |rt| rt.find("destination-remove-2").is_some());
        edit_click(&mut rt, "destination-remove-2");
        edit_click(&mut rt, "destination-save");
        settled(&mut rt);
        wait_until(&mut rt, |rt| {
            rt.find("destination-add").is_some() && rt.find("destination-edit-2").is_none()
        });
    }
    click(&mut rt, "close");
    rt.settle_all();
    rt.frame(0.016);
    let path = dir.join("rune.txt");
    std::fs::write(
        &path,
        "Generated on Rune after integrating image settings.\n",
    )
    .unwrap();
    for approve in [false, true] {
        rt.drop_files(vec![path.clone()], Some(rt.find("composer").unwrap()));
        wait_until(&mut rt, |rt| rt.find("upload-dialog").is_some());
        assert!(rt.find("upload-route-1").is_some());
        click(&mut rt, "upload-route-0");
        wait_until(&mut rt, |rt| rt.find("upload-confirm").is_some());
        let prompt = rt.state.chat.upload.as_ref().unwrap();
        assert_eq!(prompt.title, "Upload to this service?");
        assert_eq!(prompt.details[1].value, base);
        if !approve {
            click(&mut rt, "upload-cancel");
            assert!(rt.state.draft.text.is_empty());
        } else {
            click(&mut rt, "upload-confirm");
            wait_for(&mut rt, |s| s.draft.text.starts_with(&base));
            std::fs::write(dir.join("rune-link"), rt.state.draft.text.trim()).unwrap();
        }
    }
}

fn compare_destination_fields(rt: &mut Runtime<Window>, path: std::path::PathBuf, count: usize) {
    let cases: Value = serde_json::from_slice(&std::fs::read(path).unwrap()).unwrap();
    assert_eq!(cases.as_array().unwrap().len(), 4);
    for case in cases.as_array().unwrap() {
        let width = case["width"].as_f64().unwrap() as f32;
        assert_eq!(case["fields"].as_object().unwrap().len(), count);
        rt.set_viewport((width, 840.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        for (key, expected) in case["fields"].as_object().unwrap() {
            let [x, _, w, h] = elements
                .iter()
                .find(|e| !e.exiting && e.key.as_ref() == Some(key))
                .unwrap()
                .rect;
            let browser: [f32; 3] = serde_json::from_value(expected.clone()).unwrap();
            let native = [x, w, h];
            assert!(
                native
                    .iter()
                    .zip(browser)
                    .all(|(a, b)| (a - b).abs() <= 1.1),
                "{width}px {key} x, width, height: {native:?} vs {browser:?}"
            );
        }
    }
}

#[test]
#[ignore = "web/e2e/zipline.mjs provides two destinations and a local HTTPS host"]
fn zipline_uploads() {
    let dir = std::path::PathBuf::from(env::var("BLABBRR__DEMO_DIR").unwrap());
    let read = |name| std::fs::read_to_string(dir.join(name)).unwrap();
    let base = read("provider");
    let public = read("public");
    let mut rt = focused_window((1280., 840.));
    wait_until(&mut rt, |rt| rt.find("attach").is_some());
    rt.state
        .chat
        .trust_upload_fixture(read("ca.pem").as_bytes());
    rt.update(|s, tx| s.show(Screen::Settings, tx));
    rt.frame(0.016);
    click(&mut rt, "section-Uploads");
    wait_until(&mut rt, |rt| rt.find("destination-edit-0").is_some());
    edit_click(&mut rt, "destination-edit-0");
    assert_eq!(rt.state.form.get("destination-apiKey"), "");
    assert_eq!(rt.state.form.get("destination-readBase"), public);
    assert!(rt.elements().iter().any(|el| {
        !el.exiting
            && el.text.as_deref()
                == Some(
                    "If Zipline returns links on a different address from the upload URL, enter it here. Leave blank to use the upload origin. Set any custom domain in Zipline too. Changing either URL clears the token and resets approval.",
                )
    }));
    let (_, token) = rt.find("destination-apiKey").unwrap();
    let (_, clear) = rt.find("mark-destination-clear").unwrap();
    assert!(
        (26.0..=38.0).contains(&(token - clear)),
        "token and clear centres: {token}, {clear}"
    );
    edit_click(&mut rt, "destination-clear");
    assert!(rt.state.form.on("destination-clear"));
    edit_click(&mut rt, "destination-cancel");
    edit_click(&mut rt, "destination-add");
    replace_input(&mut rt, "destination-apiKey", "other-key");
    rt.update(|_, tx| {
        tx.scroll_into_view("destination-services");
        tx.focus("destination-service-chibisafe", true)
    });
    rt.frame(0.016);
    rt.key(Key::Right.into());
    rt.frame(0.016);
    assert_focused(&rt, "destination-service-zipline");
    rt.key(Key::Text(" ".into()).into());
    rt.frame(0.016);
    assert_focused(&rt, "destination-service-zipline");
    compare_radios(
        &rt.elements(),
        "destination-services",
        &json!("Upload service"),
        &json!("Zipline"),
    );
    assert_eq!(rt.state.form.get("destination-apiKey"), "");
    compare_destination_fields(&mut rt, dir.join("zipline.json"), 6);
    let (centre, _) = rt.find("destination-service-zipline").unwrap();
    let [left, _, width, _] = rt
        .elements()
        .iter()
        .find(|e| !e.exiting && e.text.as_deref() == Some("Zipline"))
        .unwrap()
        .rect;
    assert!((left + width / 2. - centre).abs() <= 1.);
    replace_input(&mut rt, "destination-name", "Local");
    replace_input(&mut rt, "destination-uploadBase", &base);
    replace_input(&mut rt, "destination-apiKey", &read("fixture-token"));
    edit_click(&mut rt, "destination-save");
    settled(&mut rt);
    wait_until(&mut rt, |rt| rt.find("destination-edit-2").is_some());
    click(&mut rt, "close");
    rt.settle_all();
    rt.frame(0.016);
    let path = dir.join("rune.txt");
    std::fs::write(&path, "rune").unwrap();
    for (index, address) in [(2, &base), (0, &public)] {
        rt.drop_files(vec![path.clone()], Some(rt.find("composer").unwrap()));
        wait_until(&mut rt, |rt| rt.find("upload-route-2").is_some());
        click(&mut rt, &format!("upload-route-{index}"));
        wait_until(&mut rt, |rt| rt.find("upload-confirm").is_some());
        let prompt = rt.state.chat.upload.as_ref().unwrap();
        assert_eq!(prompt.details[1].value, base);
        assert_eq!(&prompt.details[2].value, address);
        if index == 2 {
            click(&mut rt, "upload-cancel");
            assert!(rt.state.draft.text.is_empty());
        } else {
            click(&mut rt, "upload-confirm");
            wait_for(&mut rt, |s| s.draft.text.starts_with(&public));
            std::fs::write(dir.join("rune-link"), rt.state.draft.text.trim()).unwrap();
        }
    }
    let note = |rt: &Runtime<Window>| {
        rt.elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some("composer-note"))
            .and_then(|e| e.text)
    };
    let wrong = dir.join("wrong.txt");
    let lost = dir.join("lost.txt");
    std::fs::write(&wrong, "wrong").unwrap();
    std::fs::write(&lost, "lost").unwrap();
    rt.drop_files(vec![wrong, lost], Some(rt.find("composer").unwrap()));
    wait_until(&mut rt, |rt| rt.find("upload-route-0").is_some());
    click(&mut rt, "upload-route-0");
    for _ in 0..2 {
        wait_until(&mut rt, |rt| rt.find("upload-confirm").is_some());
        click(&mut rt, "upload-confirm");
    }
    wait_until(&mut rt, |rt| rt.find("upload-retry").is_some());
    let mismatch = "Zipline accepted wrong.txt, but the link did not match the Public file URL. The file can already be public. Update the Public file URL in Settings.";
    assert_eq!(note(&rt).as_deref(), Some(mismatch));
    rt.set_viewport((390., 840.), 1.);
    rt.frame(0.016);
    assert_eq!(note(&rt).as_deref(), Some(mismatch));
    rt.set_viewport((1280., 840.), 1.);
    rt.frame(0.016);
    click(&mut rt, "upload-stop");
    assert_eq!(
        note(&rt).as_deref(),
        Some("Couldn’t confirm the upload of lost.txt. It may be public.")
    );
    click(&mut rt, "upload-stop");
    assert_eq!(note(&rt), None);
    assert_eq!(
        rt.state.draft.text.trim(),
        format!("{public}Bob's%20photo.txt")
    );
}

#[test]
#[ignore = "web/e2e/upload-default.mjs saves the default and supplies two HTTPS destinations"]
fn upload_default() {
    let dir = std::path::PathBuf::from(env::var("BLABBRR__DEMO_DIR").unwrap());
    let [photos, team]: [String; 2] =
        serde_json::from_slice(&std::fs::read(dir.join("hosts.json")).unwrap()).unwrap();
    let mut rt = focused_window((1280., 840.));
    wait_until(&mut rt, |rt| rt.find("attach").is_some());
    rt.state
        .chat
        .trust_upload_fixture(&std::fs::read(dir.join("ca.pem")).unwrap());
    let approvals = dir.join("approvals");
    rt.state
        .chat
        .upload_store(move |key, version, save| {
            blabbrr_core::upload_approval(&approvals, &key, &version, save)
        })
        .unwrap();
    let make = |name: &str| {
        let path = dir.join(format!("{name}.txt"));
        std::fs::write(&path, name).unwrap();
        path
    };
    rt.drop_files(vec![make("native")], Some(rt.find("composer").unwrap()));
    wait_until(&mut rt, |rt| rt.find("upload-confirm").is_some());
    assert_eq!(
        rt.state.chat.upload.as_ref().unwrap().details[1].value,
        photos
    );
    click(&mut rt, "upload-confirm");
    wait_for(&mut rt, |s| s.draft.text.starts_with(&photos));
    click(&mut rt, "attach");
    click(&mut rt, "upload-confirm");
    rt.resolve_file_dialog_files(Some(vec![make("picked")]))
        .unwrap();
    wait_until(&mut rt, |rt| rt.find("upload-route-2").is_some());
    compare_destination_fields(&mut rt, dir.join("routes.json"), 2);
    rt.update(|_, tx| tx.focus("upload-route-2", true));
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    wait_until(&mut rt, |rt| rt.find("upload-confirm").is_some());
    assert_eq!(
        rt.state.chat.upload.as_ref().unwrap().details[1].value,
        team
    );
    click(&mut rt, "upload-confirm");
    wait_for(&mut rt, |s| s.draft.text.contains(&team));
    assert_focused(&rt, "composer");
    rt.update(|_, tx| tx.request_paste());
    let request = rt.take_paste_requests()[0].id;
    assert!(rt.complete_paste(
        request,
        Some(rune::ClipboardContent::default().with_files([make("pasted")]))
    ));
    wait_for(&mut rt, |s| s.draft.text.matches(&photos).count() == 2);
    rt.update(|s, tx| s.show(Screen::Settings, tx));
    rt.frame(0.016);
    click(&mut rt, "section-Uploads");
    wait_until(&mut rt, |rt| rt.find("destination-default-0").is_some());
    assert!(rt.find("destination-default-1").is_none());
    edit_click(&mut rt, "destination-default-2");
    wait_until(&mut rt, |rt| {
        rt.find("destination-default-1").is_some() && rt.state.form.busy.is_none()
    });
    compare_destination_fields(&mut rt, dir.join("defaults.json"), 5);
    edit_click(&mut rt, "destination-default-0");
    wait_until(&mut rt, |rt| {
        rt.find("destination-default-0").is_none() && rt.state.form.busy.is_none()
    });
    click(&mut rt, "close");
    settled(&mut rt);
    rt.drop_files(vec![make("local")], Some(rt.find("composer").unwrap()));
    wait_until(&mut rt, |rt| rt.find("upload-confirm").is_some());
    assert_eq!(
        rt.state.chat.upload.as_ref().unwrap().title,
        "Upload to this server?"
    );
    click(&mut rt, "upload-confirm");
    wait_for(&mut rt, |s| s.draft.text.contains("/uploads/"));
    let links: Vec<_> = rt.state.draft.text.split_whitespace().collect();
    assert_eq!(links.len(), 4);
    assert!(
        links[0].starts_with(&photos)
            && links[1].starts_with(&team)
            && links[2].starts_with(&photos)
    );
    std::fs::write(dir.join("local-link"), links[3]).unwrap();
    rt.update(|s, tx| s.show(Screen::Settings, tx));
    rt.frame(0.016);
    click(&mut rt, "section-Uploads");
    edit_click(&mut rt, "destination-default-1");
    wait_until(&mut rt, |rt| {
        rt.find("destination-default-0").is_some() && rt.state.form.busy.is_none()
    });
    for index in [2, 1] {
        let remove = format!("destination-remove-{index}");
        edit_click(&mut rt, &remove);
        edit_click(&mut rt, "destination-save");
        wait_until(&mut rt, |rt| {
            rt.find("destination-add").is_some()
                && rt.find(&remove).is_none()
                && rt.state.form.busy.is_none()
        });
    }
    click(&mut rt, "close");
    settled(&mut rt);
    for name in ["lost", "again"] {
        rt.drop_files(vec![make(name)], Some(rt.find("composer").unwrap()));
        wait_until(&mut rt, |rt| rt.find("upload-route-0").is_some());
        let prompt = rt.state.chat.upload.as_ref().unwrap();
        assert_eq!(prompt.routes.len(), 1);
        assert!(prompt.warning.contains("unavailable"));
        assert_eq!(
            rt.state.draft.text.matches("/uploads/").count(),
            if name == "lost" { 1 } else { 2 }
        );
        if name == "lost" {
            click(&mut rt, "upload-route-0");
            wait_for(&mut rt, |s| s.draft.text.matches("/uploads/").count() == 2);
        } else {
            click(&mut rt, "upload-cancel");
        }
    }
}

#[test]
#[ignore = "web/e2e/s3.mjs provides a bucket and a second destination"]
fn s3_uploads() {
    let dir = std::path::PathBuf::from(env::var("BLABBRR__DEMO_DIR").unwrap());
    let read = |name| std::fs::read_to_string(dir.join(name)).unwrap();
    let base = read("provider");
    let public = read("public");
    let mut rt = focused_window((1280., 840.));
    wait_until(&mut rt, |rt| rt.find("attach").is_some());
    rt.state
        .chat
        .trust_upload_fixture(read("ca.pem").as_bytes());
    let approvals = dir.join("approvals");
    rt.state
        .chat
        .upload_store(move |key, version, save| {
            blabbrr_core::upload_approval(&approvals, &key, &version, save)
        })
        .unwrap();
    rt.update(|s, tx| s.show(Screen::Settings, tx));
    rt.frame(0.016);
    click(&mut rt, "section-Uploads");
    wait_until(&mut rt, |rt| rt.find("destination-edit-0").is_some());
    assert!(rt.find("destination-default-0").is_none());
    edit_click(&mut rt, "destination-edit-0");
    for id in ["accessKeyId", "apiKey", "sessionToken"] {
        assert_eq!(rt.state.form.get(&format!("destination-{id}")), "");
    }
    assert_eq!(rt.state.form.get("destination-bucket"), "travel");
    edit_click(&mut rt, "destination-cancel");
    edit_click(&mut rt, "destination-add");
    edit_click(&mut rt, "destination-service-s3");
    compare_destination_fields(&mut rt, dir.join("s3.json"), 11);
    edit_click(&mut rt, "destination-addressing-virtual");
    assert_eq!(rt.state.form.get("destination-addressing"), "virtual");
    edit_click(&mut rt, "destination-addressing-path");
    for (id, value) in [
        ("name", "Local"),
        ("uploadBase", &base),
        ("readBase", &public),
        ("bucket", "travel"),
        ("region", "us-east-1"),
        ("accessKeyId", "synthetic149"),
        ("apiKey", &read("fixture-token")),
    ] {
        replace_input(&mut rt, &format!("destination-{id}"), value);
    }
    edit_click(&mut rt, "destination-save");
    settled(&mut rt);
    wait_until(&mut rt, |rt| rt.find("destination-edit-2").is_some());
    click(&mut rt, "close");
    rt.settle_all();
    rt.frame(0.016);
    let path = dir.join("rune.txt");
    std::fs::write(&path, "rune").unwrap();
    for index in [0, 2] {
        if index == 0 {
            rt.drop_files(vec![path.clone()], Some(rt.find("composer").unwrap()));
        } else {
            click(&mut rt, "attach");
            click(&mut rt, "upload-confirm");
            rt.resolve_file_dialog_files(Some(vec![path.clone()]))
                .unwrap();
            wait_until(&mut rt, |rt| rt.find("upload-route-2").is_some());
            let routes = &rt.state.chat.upload.as_ref().unwrap().routes;
            assert_eq!(routes[0].selected.as_deref(), Some("Default"));
            assert_eq!(
                routes[2].address.as_ref().unwrap(),
                &format!("{base}travel/")
            );
            click(&mut rt, "upload-route-2");
        }
        wait_until(&mut rt, |rt| rt.find("upload-confirm").is_some());
        let prompt = rt.state.chat.upload.as_ref().unwrap();
        assert_eq!(
            prompt.details[0].value,
            if index == 0 { "Photos" } else { "Local" }
        );
        assert_eq!(prompt.details[1].value, format!("{base}travel/"));
        assert_eq!(prompt.details[2].value, public);
        if index == 0 {
            click(&mut rt, "upload-cancel");
            assert!(rt.state.draft.text.is_empty());
        } else {
            click(&mut rt, "upload-confirm");
            wait_for(&mut rt, |s| s.draft.text.starts_with(&public));
            std::fs::write(dir.join("rune-link"), rt.state.draft.text.trim()).unwrap();
        }
    }
    rt.drop_files(
        vec![dir.join("location.png")],
        Some(rt.find("composer").unwrap()),
    );
    wait_until(&mut rt, |rt| rt.find("upload-confirm").is_some());
    assert_eq!(
        rt.state.chat.upload.as_ref().unwrap().details[0].value,
        "Photos"
    );
    click(&mut rt, "upload-confirm");
    wait_for(&mut rt, |s| s.draft.text.trim().ends_with(".webp"));
    std::fs::write(
        dir.join("rune-photo"),
        rt.state.draft.text.split_whitespace().last().unwrap(),
    )
    .unwrap();
    let files = ["denied", "lost", "redirect", "unexpected", "last"]
        .into_iter()
        .map(|name| {
            let path = dir.join(format!("{name}.txt"));
            std::fs::write(&path, name).unwrap();
            path
        })
        .collect();
    rt.drop_files(files, Some(rt.find("composer").unwrap()));
    wait_until(&mut rt, |rt| {
        rt.find("upload-retry").is_some() && rt.state.draft.text.split_whitespace().count() >= 3
    });
    let links: Vec<_> = rt.state.draft.text.split_whitespace().collect();
    assert_eq!(links.len(), 3);
    std::fs::write(dir.join("rune-last"), links[2]).unwrap();
}

#[test]
#[ignore = "web/e2e/gofile.mjs provides the first guest upload and local HTTPS service"]
fn gofile_uploads() {
    let dir = std::path::PathBuf::from(env::var("BLABBRR__DEMO_DIR").unwrap());
    let mut rt = focused_window((1280., 840.));
    wait_until(&mut rt, |rt| rt.find("attach").is_some());
    rt.state.chat.trust_gofile_fixture(
        &std::fs::read(dir.join("ca.pem")).unwrap(),
        std::fs::read_to_string(dir.join("port"))
            .unwrap()
            .parse()
            .unwrap(),
    );
    rt.update(|s, tx| s.show(Screen::Settings, tx));
    rt.frame(0.016);
    click(&mut rt, "section-Uploads");
    wait_until(&mut rt, |rt| rt.find("destination-edit-0").is_some());
    edit_click(&mut rt, "destination-edit-0");
    assert!(rt.find("destination-apiKey").is_none());
    assert!(rt.find("destination-uploadBase").is_none());
    compare_destination_fields(&mut rt, dir.join("gofile.json"), 2);
    edit_click(&mut rt, "destination-clear");
    assert!(rt.state.form.on("destination-clear"));
    edit_click(&mut rt, "destination-cancel");
    click(&mut rt, "close");
    rt.settle_all();
    rt.frame(0.016);
    let path = dir.join("rune.txt");
    std::fs::write(&path, "rune").unwrap();
    for approve in [false, true] {
        rt.drop_files(vec![path.clone()], Some(rt.find("composer").unwrap()));
        wait_until(&mut rt, |rt| rt.find("upload-confirm").is_some());
        let prompt = rt.state.chat.upload.as_ref().unwrap();
        assert_eq!(prompt.details[1].value, "https://upload.gofile.io/");
        assert_eq!(prompt.details[2].label, "Page URL prefix");
        assert_eq!(prompt.details[2].value, "https://gofile.io/d/");
        assert!(
            prompt.warning.contains("download page")
                && prompt.warning.contains("no guaranteed lifetime")
        );
        if approve {
            click(&mut rt, "upload-confirm");
            wait_for(&mut rt, |s| {
                s.draft.text.trim() == "https://gofile.io/d/rune0001"
            });
        } else {
            click(&mut rt, "upload-cancel");
            assert!(rt.state.draft.text.is_empty());
        }
    }
}
