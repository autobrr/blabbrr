use super::*;

fn compare_widths(rt: &mut Runtime<Window>, web: &Value, name: &str) {
    for width in [1040, 640, 639, 390, 320, 1280] {
        rt.set_viewport((width as f32, 800.), 1.);
        rt.settle_all();
        rt.frame(0.016);
        compare_dialog(rt, &web["dialogs"], &format!("{name}{width}"));
    }
}

#[test]
#[ignore = "web/e2e/conversations.mjs opens chats and measures the conversation controls"]
fn everyday_chat() {
    let web: Value = serde_json::from_str(
        &std::fs::read_to_string(env::var("BLABBRR__WEB_LAYOUT").unwrap()).unwrap(),
    )
    .unwrap();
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
    let help = rt
        .state
        .chat
        .channels
        .iter()
        .find(|c| c.name == "#help")
        .unwrap()
        .id;
    click(rt, &format!("room-{room}"));
    wait_for(rt, |s| s.chat.active == Some(room) && !s.chat.loading);
    let network = rt.state.chat.network().unwrap().id;
    rt.key(Key::Command('/').into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::Shortcuts);
    compare_widths(rt, &web, "shortcuts");
    assert_eq!(
        json!(
            layout::SHORTCUT_ROWS
                .iter()
                .map(|(name, _, _)| name)
                .collect::<Vec<_>>()
        ),
        web["conversations"]["shortcuts"]
    );
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    rt.key(KeyEvent {
        key: Key::Command('/'),
        mods: rune::Mods {
            shift: true,
            ..Default::default()
        },
    });
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::Shortcuts);
    rt.key(Key::Command('/').into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::None);
    click(rt, &format!("manage-{network}-trigger"));
    click(rt, "network-action-Join");
    compare_widths(rt, &web, "conversation");
    click(rt, "conversation-key");
    rt.key(Key::Text("masked".into()).into());
    rt.frame(0.016);
    assert!(!rt.state.form.fields["conversation-key"].is_revealed());
    click(rt, "close");
    rt.key(Key::Command('k').into());
    rt.frame(0.016);
    rt.key(Key::Text("dnd".into()).into());
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::Quiet(None));
    compare_widths(rt, &web, "quiet");
    assert_eq!(
        json!(
            rt.state
                .chat
                .quiet_panel(None)
                .choices
                .into_iter()
                .map(|c| c.label)
                .collect::<Vec<_>>()
        ),
        web["conversations"]["quiet"]
    );
    click(rt, "pause--1");
    wait_for(rt, |s| s.chat.preferences["doNotDisturbUntil"] == -1);
    click(rt, "quiet-active");
    click(rt, "close");
    click(rt, "settings");
    click(rt, "section-Notifications");
    rt.update(|_, tx| tx.scroll_key_to("quiet-mode", 0.));
    rt.frame(0.016);
    click(rt, "quiet-mode");
    click(rt, "pause-0");
    assert_eq!(rt.state.screen, Screen::Settings);
    assert_eq!(
        rt.state.form.section(),
        Some(layout::Section::Notifications)
    );
    click(rt, "close");
    wait_until(rt, |rt| rt.find("quiet-active").is_none());
    room_menu(rt, help);
    click(rt, "room-action-Pause");
    click(rt, "pause-15");
    wait_for(rt, |s| {
        s.chat.channels.iter().any(|c| c.id == help && c.muted)
    });
    room_menu(rt, help);
    click(rt, "room-action-Unmute");
    wait_for(rt, |s| {
        s.chat.channels.iter().any(|c| c.id == help && !c.muted)
    });
    click(rt, "composer");
    rt.key(Key::Text("/query CopperComet Hello from Rune".into()).into());
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    wait_for(rt, |s| {
        s.chat.channel().is_some_and(|c| c.kind == "query")
            && s.chat.lines.iter().any(|m| m.text == "Hello from Rune")
    });
    let query = rt.state.chat.active.unwrap();
    room_menu(rt, query);
    click(rt, "room-action-Close");
    wait_for(rt, |s| {
        s.chat.active != Some(query) && s.chat.channels.iter().any(|c| c.id == query && c.closed)
    });
    assert!(rt.state.overlay.is_none());
    assert!(rt.find(&format!("room-{query}")).is_none());
    click(rt, "composer");
    rt.key(Key::Text("/query coppercomet".into()).into());
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    wait_for(rt, |s| {
        s.chat.active == Some(query) && s.chat.lines.iter().any(|m| m.text == "Hello from Rune")
    });
    let key_mark = |s: &Window| s.chat.channel().and_then(|c| c.key_mark.clone());
    let placeholder = |rt: &Runtime<Window>| {
        let blabbrr_core::ComposerBody::Write { placeholder, .. } =
            rt.state.chat.composer("", None).unwrap().body
        else {
            panic!("an open private chat takes messages");
        };
        placeholder
    };
    room_menu(rt, query);
    click(rt, "room-action-Blowfish");
    assert_eq!(rt.state.screen, Screen::Blowfish(query));
    compare_widths(rt, &web, "blowfish");
    assert!(rt.find("blowfish-exchange").is_some());
    click(rt, "save-blowfish");
    assert_eq!(rt.state.screen, Screen::Blowfish(query));
    click(rt, "blowfish-key");
    rt.key(Key::Text("ecb:harbour light".into()).into());
    rt.frame(0.016);
    let typed = rt.state.form.get("blowfish-key").to_owned();
    assert_eq!(typed, "ecb:harbour light");
    assert_eq!(
        rt.state.chat.blowfish(query, &typed, "", "").unwrap().mode,
        "ecb"
    );
    assert!(!rt.state.form.fields["blowfish-key"].is_revealed());
    click(rt, "blowfish-mode-ecb");
    assert_eq!(rt.state.form.get("blowfish-mode"), "");
    assert_eq!(rt.state.form.get("blowfish-key"), "ecb:harbour light");
    click(rt, "blowfish-mode-cbc");
    assert_eq!(rt.state.form.get("blowfish-key"), "cbc:harbour light");
    click(rt, "blowfish-mode-ecb");
    assert_eq!(rt.state.form.get("blowfish-key"), "ecb:harbour light");
    rt.state.form.busy = Some((0, Completion::Then(Window::finish)));
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::Blowfish(query));
    rt.state.form.busy = None;
    click(rt, "blowfish-key");
    rt.key(Key::Enter.into());
    settled(rt);
    wait_for(rt, |s| {
        s.screen == Screen::None && key_mark(s).as_deref() == Some("Blowfish key saved, ECB mode")
    });
    assert!(rt.find("stage-key").is_some());
    assert!(rt.find(&format!("room-{query}-key")).is_some());
    assert_eq!(json!(placeholder(rt)), web["conversations"]["keyed"]);
    for key in [Key::Command('k'), Key::Text("blowfish".into()), Key::Enter] {
        rt.key(key.into());
        rt.frame(0.016);
    }
    assert_eq!(rt.state.screen, Screen::Blowfish(query));
    assert_eq!(rt.state.form.get("blowfish-key"), "");
    assert_eq!(
        json!(rt.state.chat.blowfish(query, "", "", "").unwrap().status),
        web["conversations"]["saved"]
    );
    click(rt, "blowfish-remove");
    settled(rt);
    wait_for(rt, |s| s.screen == Screen::None && key_mark(s).is_none());
    assert!(rt.find("stage-key").is_none());
    assert!(rt.find(&format!("room-{query}-key")).is_none());
    assert_eq!(placeholder(rt), "Message CopperComet");
    click(rt, "composer");
    rt.key(Key::Text("/qu".into()).into());
    rt.frame(0.016);
    let commands = rt
        .state
        .suggestions()
        .unwrap()
        .options
        .into_iter()
        .map(|hit| hit.nick)
        .collect::<Vec<_>>();
    assert_eq!(json!(commands), web["conversations"]["commands"]);
    for key in [Key::Down, Key::Up, Key::Tab] {
        rt.key(key.into());
        rt.frame(0.016);
    }
    assert_eq!(rt.state.draft.text, "/query ");
    rt.key(Key::Text("CopperComet".into()).into());
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    wait_for(rt, |s| s.draft.text.is_empty() && !s.chat.running);
    rt.key(Key::Text("unfinished".into()).into());
    rt.frame(0.016);
    rt.key(Key::Up.into());
    rt.frame(0.016);
    assert_eq!(rt.state.draft.text, "/query CopperComet");
    rt.key(Key::Down.into());
    rt.frame(0.016);
    assert_eq!(rt.state.draft.text, "unfinished");
    click(rt, &format!("room-{room}"));
    wait_for(rt, |s| s.chat.active == Some(room) && !s.chat.loading);
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    for action in ["search-nick", "whois-nick", "ignore-nick", "message-nick"] {
        wait_for(rt, |s| {
            matches!(s.chat.roster.state, RosterState::Ready { .. })
        });
        let (x, y) = rt.find("member-CopperComet").unwrap();
        rt.secondary_down(x, y);
        rt.secondary_up(x, y);
        rt.frame(0.016);
        click(rt, action);
        if action == "search-nick" {
            assert_eq!(rt.state.screen, Screen::Search);
            assert_eq!(rt.state.form.get("filter"), "from:CopperComet");
            click(rt, "close");
        } else if action == "whois-nick" {
            wait_for(rt, |s| {
                s.chat.session_notice.as_deref() == Some("The answer is in the server buffer.")
            });
        } else if action == "ignore-nick" {
            wait_for(rt, |s| {
                s.chat
                    .session_notice
                    .as_deref()
                    .is_some_and(|text| text.starts_with("Ignoring CopperComet!*@*."))
            });
            click(rt, "composer");
            rt.key(Key::Text("/unignore CopperComet".into()).into());
            rt.frame(0.016);
            rt.key(Key::Enter.into());
            wait_for(rt, |s| {
                s.chat.session_notice.as_deref() == Some("No longer ignoring CopperComet!*@*.")
            });
        }
    }
    wait_for(rt, |s| s.chat.active == Some(query));
    click(rt, &format!("manage-{network}-trigger"));
    click(rt, "network-action-Chat");
    compare_widths(rt, &web, "private");
    assert!(rt.find("conversation-key").is_none());
    click(rt, "conversation-name");
    rt.key(Key::Text("JuneBug".into()).into());
    rt.frame(0.016);
    click(rt, "open-conversation");
    settled(rt);
    wait_for(rt, |s| {
        s.chat.channel().is_some_and(|c| c.name == "JuneBug")
    });
    let june = rt.state.chat.active.unwrap();
    for (action, pinned, first) in [
        ("Pin", true, june),
        ("Unpin", false, june),
        ("Down", false, query),
        ("Up", false, june),
    ] {
        room_menu(rt, june);
        click(rt, &format!("room-action-{action}"));
        wait_for(rt, |s| {
            s.chat
                .channel()
                .is_some_and(|c| c.id == june && c.pinned == pinned)
                && s.chat
                    .channels
                    .iter()
                    .find(|c| c.id == june || c.id == query)
                    .is_some_and(|c| c.id == first)
        });
    }
    rt.frame(6.1);
    rt.frame(0.016);
    assert!(rt.find("session-toast").is_none());
    rt.set_viewport((390., 844.), 1.);
    rt.frame(0.016);
    click(rt, "close-chat");
    wait_for(rt, |s| s.chat.active != Some(june));
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    assert!(rt.find(&format!("room-{june}")).is_none());
    for key in [Key::Command('k'), Key::Text("junebug".into()), Key::Enter] {
        rt.key(key.into());
        rt.frame(0.016);
    }
    wait_for(rt, |s| {
        s.chat.channel().is_some_and(|c| c.id == june && !c.closed)
    });
    click(rt, "close-chat");
    wait_for(rt, |s| s.chat.active != Some(june));
    click(rt, &format!("manage-{network}-trigger"));
    click(rt, "network-action-Join");
    assert_eq!(rt.state.form.get("conversation-key"), "");
    click(rt, "conversation-name");
    rt.key(Key::Text("flowers".into()).into());
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    settled(rt);
    wait_for(rt, |s| {
        s.chat.channel().is_some_and(|c| c.name == "#flowers")
    });
    click(rt, &format!("room-{help}"));
    wait_for(rt, |s| {
        s.chat.active == Some(help) && !s.chat.loading && !s.chat.lines.is_empty()
    });
    let id = rt
        .state
        .chat
        .lines
        .iter()
        .rev()
        .find(|m| !m.mine && m.kind == "message" && rt.find(&format!("more-{}", m.id)).is_some())
        .unwrap()
        .id;
    let more = format!("more-{id}");
    let saved = |s: &Window| {
        s.chat
            .rows
            .iter()
            .find(|row| s.chat.lines[row.first].id == id)
            .and_then(|row| row.actions.as_ref())
            .is_some_and(|actions| !actions.save)
    };
    click(rt, &more);
    click(rt, "bookmark");
    wait_for(rt, saved);
    rt.key(Key::Command('k').into());
    rt.frame(0.016);
    rt.key(Key::Text("bookmarks".into()).into());
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::Search);
    assert_eq!(rt.state.form.get("filter"), "is:bookmark");
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    click(rt, &more);
    click(rt, "message-link");
    let write = rt.take_copy_request().unwrap();
    let link = format!(
        "{}/?buffer={help}&message={id}",
        env::var("BLABBRR__URL").unwrap().trim_end_matches('/')
    );
    assert_eq!(write.content().text(), link);
    assert!(rt.complete_copy(write.id().unwrap(), Ok(())));
    rt.frame(0.016);
    click(rt, &more);
    click(rt, "bookmark");
    wait_for(rt, |s| !saved(s));
    click(rt, &more);
    click(rt, "mark-unread");
    wait_for(rt, |s| {
        s.chat
            .channel()
            .is_some_and(|c| c.unread > 0 && c.read_up_to < id)
    });
    click(rt, &format!("room-{query}"));
    wait_for(rt, |s| s.chat.active == Some(query));
    let (to, _) = rt
        .state
        .chat
        .unread_target(false)
        .expect("a room is unread");
    rt.key(KeyEvent {
        key: Key::Down,
        mods: rune::Mods {
            alt: true,
            shift: true,
            ..Default::default()
        },
    });
    wait_for(rt, |s| s.chat.active == Some(to));
    click(rt, &format!("room-{query}"));
    wait_for(rt, |s| s.chat.active == Some(query));
    operator_sign_in(rt, &web, network, room);
}

fn operator_sign_in(rt: &mut Runtime<Window>, web: &Value, first: u64, lounge: u64) {
    const PASSWORD: &str = "simnet operator fixture";
    const WRONG: &str = "rejected operator fixture";
    let safe = |text: &str| !text.contains(PASSWORD) && !text.contains(WRONG);
    let status = |s: &Window| s.chat.sidebar.caption.starts_with("IRC operator");
    let expected = &web["conversations"]["operator"];
    let command = |rt: &mut Runtime<Window>, text: &str| {
        replace_input(rt, "composer", text);
        rt.key(Key::Enter.into());
        rt.frame(0.016);
    };

    click(rt, &format!("manage-{first}-trigger"));
    click(rt, "network-action-Server");
    wait_for(rt, |s| {
        s.chat.channel().is_some_and(|c| c.kind == "server") && !s.chat.loading
    });
    replace_input(rt, "composer", "/wHo");
    let panel = rt.state.suggestions().unwrap();
    assert_eq!(
        json!(
            panel
                .options
                .iter()
                .map(|hit| &hit.nick)
                .collect::<Vec<_>>()
        ),
        expected["commands"]
    );
    assert_eq!(json!(panel.note), expected["who"]);
    rt.key(Key::Down.into());
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert_eq!(rt.state.draft.text, "/whois ");
    replace_input(rt, "composer", "/kLi");
    assert_eq!(
        json!(rt.state.suggestions().unwrap().note),
        expected["kline"]
    );
    rt.key(Key::Tab.into());
    rt.frame(0.016);
    assert_eq!(rt.state.draft.text, "/kline ");
    let previous = rt.state.chat.channel().unwrap().newest;
    command(rt, "/mo");
    wait_for(rt, |s| {
        s.draft.text.is_empty()
            && s.chat
                .lines
                .iter()
                .any(|m| m.id > previous && m.text.contains("Unknown command"))
    });

    let room = rt
        .state
        .chat
        .channels
        .iter()
        .find(|room| room.name == "#op-proof")
        .unwrap()
        .id;
    click(rt, &format!("room-{room}"));
    wait_for(rt, |s| s.chat.active == Some(room) && !s.chat.loading);
    let network = rt.state.chat.network().unwrap().id;
    assert_ne!(network, first);
    for prefix in ["/oper simop ", "/raw @test=value :source oPeR simop "] {
        replace_input(rt, "composer", &format!("{prefix}{PASSWORD}"));
        assert!(safe(&rt.state.draft.text));
    }
    command(rt, "/oper");
    assert_eq!(rt.state.screen, Screen::Operator);
    assert_focused(rt, "operator-name");
    compare_widths(rt, web, "operator");
    let disabled = |rt: &Runtime<Window>| {
        rt.elements()
            .into_iter()
            .find(|e| e.key.as_deref() == Some("operator-submit") && !e.exiting)
            .unwrap()
            .disabled
    };
    assert!(disabled(rt));
    replace_input(rt, "operator-name", "simop");
    assert!(disabled(rt));
    replace_input(rt, "operator-password", PASSWORD);
    assert!(!disabled(rt));
    let input = &rt.state.form.fields["operator-password"];
    assert!(input.is_secure() && !input.is_revealed());
    click(rt, "operator-cancel");
    assert_eq!(rt.state.screen, Screen::None);
    assert!(rt.state.form.get("operator-password").is_empty());
    assert!(!status(&rt.state));
    command(rt, "/oPeR simop");
    assert_eq!(rt.state.form.get("operator-name"), "simop");
    assert_focused(rt, "operator-password");
    assert!(rt.state.form.get("operator-password").is_empty());
    replace_input(rt, "operator-password", PASSWORD);
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::None);
    assert!(rt.state.form.get("operator-password").is_empty() && rt.state.draft.text.is_empty());

    let submit = |rt: &mut Runtime<Window>, password: &str| {
        replace_input(rt, "operator-password", password);
        rt.key(Key::Enter.into());
        rt.frame(0.016);
        assert!(rt.state.form.get("operator-password").is_empty());
    };
    command(rt, "/oper simop");
    submit(rt, WRONG);
    wait_for(rt, |s| {
        s.chat
            .operator
            .as_ref()
            .is_some_and(|form| form.error.is_some())
    });
    let reason = rt
        .state
        .chat
        .operator
        .as_ref()
        .unwrap()
        .error
        .as_deref()
        .unwrap();
    assert!(safe(reason));
    assert_eq!(Some(reason), expected["rejection"].as_str());
    assert!(!status(&rt.state));
    assert_focused(rt, "operator-password");
    submit(rt, PASSWORD);
    wait_for(rt, |s| s.screen == Screen::None && status(s));
    assert_eq!(json!(rt.state.chat.sidebar.caption), expected["status"]);
    rt.key(Key::Up.into());
    rt.frame(0.016);
    assert!(rt.state.draft.text.is_empty());
    click(rt, &format!("room-{lounge}"));
    wait_for(rt, |s| s.chat.active == Some(lounge));
    assert!(!status(&rt.state));
    click(rt, &format!("room-{room}"));
    wait_for(rt, |s| s.chat.active == Some(room) && status(s));
    command(rt, "/quote MODE chime -o");
    wait_for(rt, |s| !status(s) && s.draft.text.is_empty());
    command(rt, "/oper simop");
    submit(rt, PASSWORD);
    wait_for(rt, |s| s.screen == Screen::None && status(s));
    command(rt, "/oper");
    replace_input(rt, "operator-password", PASSWORD);
    for (connected, phase) in [(false, "stopped"), (true, "ready")] {
        rt.update(|s, _| {
            s.ticket += 1;
            s.chat.request(s.ticket, Call::Connect(network, connected));
        });
        wait_for(rt, |s| s.chat.network().is_some_and(|n| n.phase == phase));
        assert_eq!(rt.state.screen, Screen::None);
        assert!(!status(&rt.state));
        assert!(rt.state.form.get("operator-password").is_empty());
    }
    assert!(rt.state.draft.text.is_empty());
    assert!(
        rt.state
            .drafts
            .values()
            .all(|(draft, _, _)| safe(&draft.text))
    );
    assert!(
        safe(&rt.state.chat.problem) && rt.state.chat.lines.iter().all(|line| safe(&line.text))
    );
}
