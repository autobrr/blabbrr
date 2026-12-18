use super::*;

#[test]
#[ignore = "Chromium and Rune use the same local IRC visitor"]
fn composer_emoji() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__EMOJI").unwrap()).unwrap();
    let rt = &mut focused_window((1280., 800.));
    wait_for(rt, |s| s.chat.synced);
    let room = rt
        .state
        .chat
        .channels
        .iter()
        .find(|c| c.name == "#lounge")
        .unwrap()
        .id;
    click(rt, &format!("room-{room}"));
    wait_for(rt, |s| {
        s.chat.active == Some(room)
            && s.chat
                .lines
                .iter()
                .any(|m| m.text == "literal :smiley_cat: :D")
    });
    assert_eq!(rt.state.chat.preferences["emoticons"], false);
    assert_eq!(rt.state.chat.preferences["emojiTone"], 3);
    assert!(rt.state.mentions.recent.is_empty());
    for (sample, width) in web["layouts"]
        .as_array()
        .unwrap()
        .iter()
        .zip([320., 390., 639., 640., 831., 832., 1087., 1088., 1280.])
    {
        assert_eq!(sample["width"], width as u32);
        rt.set_viewport((width, 800.), 1.);
        rt.frame(0.016);
        click(rt, "emoji");
        rt.frame(0.25);
        let elements = rt.elements();
        let trigger = elements
            .iter()
            .find(|e| e.key.as_deref() == Some("emoji"))
            .unwrap();
        assert_eq!(trigger.fill, hover());
        compare_boxes(rt, &elements, &sample["boxes"], width);
        click(rt, "close");
    }
    replace_input(rt, "composer", ":gri");
    let panel = rt.state.suggestions().unwrap();
    let choices = panel
        .options
        .iter()
        .map(|hit| (&hit.glyph, &hit.nick))
        .collect::<Vec<_>>();
    assert_eq!(json!(choices), web["choices"]);
    let key = |rt: &mut Runtime<Window>, key: Key| {
        rt.key(key.into());
        rt.frame(0.016);
    };
    replace_input(rt, "composer", " ");
    replace_input(rt, "composer", " ");
    rt.update(|_, tx| tx.request_paste());
    let requests = rt.take_paste_requests();
    assert!(rt.complete_paste(requests[0].id, Some(rune::ClipboardContent::new(":smile:"))));
    rt.frame(0.016);
    assert_eq!(rt.state.draft.text, " :smile:");
    replace_input(rt, "composer", ":gri");
    key(rt, Key::Escape);
    replace_input(rt, "composer", "@a");
    assert!(rt.state.suggestions().is_some());
    replace_input(rt, "composer", ":gri");
    key(rt, Key::Up);
    assert_eq!(rt.state.suggestions().unwrap().active, Some(7));
    key(rt, Key::Down);
    assert_eq!(rt.state.suggestions().unwrap().active, Some(0));
    for _ in 0..web["index"].as_u64().unwrap() {
        key(rt, Key::Down);
    }
    key(rt, Key::Tab);
    assert_eq!(rt.state.draft.text, "😬");
    replace_input(rt, "composer", ":smiley_cat");
    key(rt, Key::Enter);
    assert_eq!(rt.state.draft.text, "😺");
    replace_input(rt, "composer", ":grimacng");
    click(rt, "complete-0");
    assert_eq!(rt.state.draft.text, "😬");
    replace_input(rt, "composer", ":smiley_cat:");
    assert_eq!(rt.state.draft.text, "😺");
    key(rt, Key::Backspace);
    assert_eq!(rt.state.draft.text, ":smiley_cat:");
    replace_input(rt, "composer", ":sm");
    rt.key(KeyEvent {
        key: Key::Enter,
        mods: rune::Mods::SHIFT,
    });
    rt.frame(0.016);
    assert_eq!(rt.state.draft.text, ":sm\n");
    rt.key(KeyEvent {
        key: Key::Up,
        mods: rune::Mods::ALT,
    });
    rt.frame(0.016);
    replace_input(rt, "composer", "reply :gri");
    key(rt, Key::Escape);
    assert!(rt.state.reply.is_some() && rt.state.suggestions().is_none());
    assert_eq!(rt.state.draft.text, "reply :gri");
    replace_input(rt, "composer", "before old after");
    rt.update(|s, _| s.draft.set_selection(7, 10));
    rt.frame(0.016);
    click(rt, "emoji");
    assert_focused(rt, "filter");
    rt.update(|_, tx| tx.scroll_to_bottom_instant("emoji-grid"));
    rt.frame(0.016);
    assert_eq!(rt.scroll_at_bottom("emoji-grid"), Some(true));
    click(rt, "emoji-category-3");
    assert_eq!(rt.scroll_at_bottom("emoji-grid"), Some(false));
    rt.update(|_, tx| tx.focus("emoji-0", true));
    rt.frame(0.016);
    key(rt, Key::Tab);
    assert_focused(rt, "emoji-1");
    assert!(rt.state.form.get("emoji-hint").contains(":monkey:"));
    let (x, y) = rt.find("emoji-0").unwrap();
    rt.pointer_move(x, y);
    rt.frame(0.016);
    assert!(rt.state.form.get("emoji-hint").contains("monkey face"));
    key(rt, Key::Escape);
    assert_eq!(rt.state.draft.range(), (7, 10));
    click(rt, "emoji");
    replace_input(rt, "filter", "grinning cat");
    let (x, y) = rt.find("emoji-0").unwrap();
    rt.physical_input(rune::PhysicalInput::Modifiers(rune::Mods::SHIFT));
    rt.pointer_move(x, y);
    rt.pointer_down(x, y);
    rt.pointer_up(x, y);
    rt.physical_input(rune::PhysicalInput::Modifiers(rune::Mods::NONE));
    rt.frame(0.016);
    assert_eq!(rt.state.draft.text, "before 😺 after");
    assert_eq!(rt.state.screen, Screen::Emoji);
    click(rt, "emoji-1");
    assert_eq!(rt.state.draft.text, web["multiple"]);
    assert_eq!(rt.state.draft.focus, "before 😺😸".len());
    assert!(rt.state.reply.is_some());
    assert_focused(rt, "composer");
    key(rt, Key::Escape);
    replace_input(rt, "composer", "EmojiVi");
    key(rt, Key::Tab);
    assert_eq!(rt.state.draft.text, "EmojiVisitor: ");
    replace_input(rt, "composer", "Rune :+1:");
    key(rt, Key::Text(" :D".into()));
    assert_eq!(rt.state.draft.text, "Rune 👍🏽 :D");
    key(rt, Key::Enter);
    wait_for(rt, |s| {
        s.chat.pending.is_empty() && s.chat.lines.iter().any(|m| m.text == "Rune 👍🏽 :D")
    });
}
