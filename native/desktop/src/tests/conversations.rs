use super::*;

fn compare_widths(rt: &mut Runtime<Window>, web: &Value, name: &str) {
    for width in [1040, 640, 639, 390, 320, 1280] {
        rt.set_viewport((width as f32, 800.), 1.);
        rt.settle_all();
        rt.frame(0.016);
        compare_dialog(rt, &web["dialogs"], &format!("{name}{width}"));
    }
}

fn choose_mentions(rt: &mut Runtime<Window>, query: u64) {
    use blabbrr_core::{NetworkCommand, RoomCommand};
    let offers = |s: &Window, wanted: RoomCommand| {
        let menu = s.chat.room_menu(query, &s.collapsed()).unwrap();
        menu.groups.iter().flatten().any(|i| i.command == wanted)
    };
    for (action, next) in [
        ("Exclude", RoomCommand::Include),
        ("Include", RoomCommand::Exclude),
    ] {
        room_menu(rt, query);
        click(rt, &format!("room-action-{action}"));
        wait_for(rt, |s| offers(s, next));
    }
    let network = rt.state.chat.channel().unwrap().network;
    let included = |s: &Window| {
        let menu = s.chat.network_menu(network, false);
        let mut items = menu.into_iter().flatten();
        items
            .find(|i| i.command == NetworkCommand::Notices)
            .and_then(|i| i.checked)
    };
    assert_eq!(included(&rt.state), Some(false));
    for wanted in [true, false] {
        click(rt, &format!("manage-{network}-trigger"));
        click(rt, "network-action-Notices");
        wait_for(rt, |s| included(s) == Some(wanted));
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
    let edge = |key: &str| {
        let elements = rt.elements();
        let [_, y, _, height] = elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap()
            .rect;
        y + height
    };
    assert!(
        edge("drawer-top") <= edge("drawer"),
        "Show the last shortcut at desktop size"
    );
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
    choose_mentions(rt, query);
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
            wait_for(rt, |s| {
                s.chat
                    .nick_actions("CopperComet")
                    .iter()
                    .any(|entry| entry.label == "Unignore")
            });
            rt.secondary_down(x, y);
            rt.secondary_up(x, y);
            rt.frame(0.016);
            assert!(rt.find("ignore-nick").is_none());
            click(rt, "unignore-nick");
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
        ("Unpin", false, query),
        ("Up", false, june),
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
    close_from_rows(rt, &web["conversations"]["close"], june, query, help);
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
    navigation_keys(rt, &web["conversations"]["keys"], network, room);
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
    delete_from_menu(rt, &web["conversations"]["deletion"]);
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
    let side = |rt: &mut Runtime<Window>, button| {
        rt.button_down(640., 400., button);
        rt.button_up(640., 400., button);
        rt.frame(0.016);
    };
    let history = |back: bool| {
        if cfg!(target_os = "macos") {
            KeyEvent {
                key: Key::Command(if back { '[' } else { ']' }),
                mods: rune::Mods {
                    cmd: true,
                    ..Default::default()
                },
            }
        } else {
            KeyEvent {
                key: if back { Key::Left } else { Key::Right },
                mods: rune::Mods {
                    alt: true,
                    ..Default::default()
                },
            }
        }
    };
    side(rt, PointerButton::Back);
    wait_for(rt, |s| s.chat.active == Some(to));
    side(rt, PointerButton::Forward);
    wait_for(rt, |s| s.chat.active == Some(query));
    rt.key(history(true));
    wait_for(rt, |s| s.chat.active == Some(to));
    rt.key(history(false));
    wait_for(rt, |s| s.chat.active == Some(query));
    replace_input(rt, "composer", "kept while going back");
    side(rt, PointerButton::Back);
    wait_for(rt, |s| s.chat.active == Some(to));
    assert_eq!(rt.state.draft.text, "");
    side(rt, PointerButton::Forward);
    wait_for(rt, |s| s.chat.active == Some(query));
    assert_eq!(rt.state.draft.text, "kept while going back");
    replace_input(rt, "composer", "");
    rt.key(Key::Command('k').into());
    rt.frame(0.016);
    side(rt, PointerButton::Back);
    rt.key(history(true));
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::Jump);
    assert_eq!(rt.state.chat.active, Some(query));
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    strip::strip(rt, to, query);
    operator_sign_in(rt, &web, network, room);
}

fn close_from_rows(rt: &mut Runtime<Window>, web: &Value, open: u64, other: u64, channel: u64) {
    let part = |rt: &Runtime<Window>, key: &str| {
        rt.elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap_or_else(|| panic!("missing {key}"))
    };
    let row =
        |id: u64| ["", "-name", "-network", "-close"].map(|suffix| format!("room-{id}{suffix}"));
    let still = |rt: &mut Runtime<Window>, (x, y): (f32, f32)| {
        rt.pointer_move(x, y);
        rt.frame(0.016);
    };
    let close = |id: u64| format!("room-{id}-close");
    assert!(rt.find(&close(channel)).is_none());
    for (id, name) in [(other, "ordinary"), (open, "selected")] {
        still(rt, (700., 500.));
        rt.settle_all();
        let bounds = |rt: &Runtime<Window>| row(id).map(|key| part(rt, &key).rect);
        let idle = bounds(rt);
        let web = &web[name];
        assert!(
            idle[2][0] + idle[2][2] <= idle[3][0],
            "Close covers the network name"
        );
        assert_eq!(part(rt, &close(id)).opacity, 0.);
        let fill = part(rt, &row(id)[0]).fill;
        for key in [&row(id)[0], &close(id)] {
            let at = rt.find(key).unwrap();
            still(rt, at);
            assert_eq!(
                part(rt, &close(id)).opacity,
                1.,
                "{name} on the first frame"
            );
            assert_eq!(bounds(rt), idle, "{name} must not move");
            let painted = part(rt, &row(id)[0]).effective_fill;
            let wanted = if id == open {
                fill
            } else {
                sidebar_colors().room_hover
            };
            compare_ink(painted.unwrap(), &json!(wanted.to_oklab()), name);
        }
        let button = part(rt, &close(id));
        assert_eq!(
            json!(button.label.as_ref().unwrap().rsplit_once(' ').unwrap().0),
            json!(string(&web["name"]).rsplit_once(' ').unwrap().0)
        );
        let icon = part(rt, &format!("{}-icon", close(id)));
        compare_ink(icon.text_color.unwrap(), &web["ink"], name);
        let [x, y, ..] = idle[0];
        let shown = [
            idle[3][0] - x,
            idle[3][1] - y,
            idle[3][2],
            idle[3][3],
            idle[0][3],
        ];
        let wanted = items(&web["bounds"]).iter().chain([&web["row"]]);
        for (actual, expected) in shown.iter().zip(wanted) {
            let expected = expected.as_f64().unwrap() as f32;
            assert!((actual - expected).abs() < 0.6, "{name} {shown:?} {web}");
        }
    }
    let state = |s: &Window| {
        let room = s.chat.channels.iter().find(|c| c.id == other).unwrap();
        (room.closed, room.pinned, room.muted)
    };
    for (enter, leave, key) in [
        (None, None, Key::Enter),
        (Some("Pin"), Some("Unpin"), Key::Text(" ".into())),
        (Some("Mute"), Some("Unmute"), Key::Enter),
    ] {
        let before = state(&rt.state);
        if let Some(action) = enter {
            room_menu(rt, other);
            click(rt, &format!("room-action-{action}"));
            wait_for(rt, |s| state(s) != before);
        }
        let (_, pinned, muted) = state(&rt.state);
        replace_input(rt, "composer", "still writing");
        still(rt, (700., 500.));
        rt.update(|_, tx| tx.focus(format!("room-{other}"), true));
        rt.frame(0.016);
        assert_eq!(part(rt, &close(other)).opacity, 1., "keyboard focus");
        rt.key(Key::Tab.into());
        rt.frame(0.016);
        assert!(part(rt, &close(other)).focused);
        assert_eq!(part(rt, &close(other)).opacity, 1.);
        rt.key(key.into());
        rt.frame(0.016);
        wait_for(rt, |s| state(s).0);
        assert_eq!(rt.state.chat.active, Some(open));
        assert_eq!(rt.state.draft.text, "still writing");
        assert!(rt.find(&format!("room-{other}")).is_none());
        rt.key(Key::Tab.into());
        rt.frame(0.016);
        let mut in_list = false;
        rt.update(|_, tx| in_list = tx.focus_within("rooms"));
        assert!(in_list, "Tab stays in the chat list after closing a chat");
        replace_input(rt, "composer", "/query CopperComet");
        rt.key(Key::Enter.into());
        wait_for(rt, |s| {
            s.chat.active == Some(other) && s.chat.lines.iter().any(|m| m.text == "Hello from Rune")
        });
        assert_eq!(state(&rt.state), (false, pinned, muted));
        if let Some(action) = leave {
            room_menu(rt, other);
            click(rt, &format!("room-action-{action}"));
            wait_for(rt, |s| state(s) == before);
        }
        click(rt, &format!("room-{open}"));
        wait_for(rt, |s| s.chat.active == Some(open) && !s.chat.loading);
        clear_composer(rt);
    }
    let [x, y, w, h] = part(rt, &close(other)).rect;
    let (x, y) = (x + w / 2., y + h / 2.);
    rt.touch(1, rune::TouchPhase::Started, x, y, 10.);
    rt.touch(1, rune::TouchPhase::Ended, x, y, 10.05);
    wait_for(rt, |s| s.chat.active == Some(other));
    assert!(
        !state(&rt.state).0,
        "a touch cannot press the hidden button"
    );
    click(rt, &format!("room-{open}"));
    wait_for(rt, |s| s.chat.active == Some(open) && !s.chat.loading);
}

fn navigation_keys(rt: &mut Runtime<Window>, web: &Value, network: u64, lounge: u64) {
    let press = |rt: &mut Runtime<Window>, key: Key, mods: rune::Mods| {
        rt.key(KeyEvent { key, mods });
        rt.frame(0.016);
    };
    let named = |s: &Window, name: &str| {
        s.chat
            .channels
            .iter()
            .find(|c| c.name == name && !c.closed)
            .unwrap_or_else(|| panic!("missing {name}"))
            .id
    };
    let order: Vec<_> = items(&web["order"])
        .iter()
        .map(|name| named(&rt.state, name.as_str().unwrap()))
        .collect();
    assert_eq!(order[0], lounge);
    let other = rt
        .state
        .chat
        .channels
        .iter()
        .find(|c| c.name == "#op-proof")
        .unwrap()
        .network;
    for &room in &order[1..] {
        click(rt, &format!("room-{room}"));
        wait_for(rt, |s| s.chat.active == Some(room) && !s.chat.loading);
        clear_composer(rt);
    }
    click(rt, &format!("room-{lounge}"));
    wait_for(rt, |s| s.chat.active == Some(lounge) && !s.chat.loading);
    if !rt.state.folded.contains(&other) {
        click(rt, &format!("fold-{other}"));
    }
    replace_input(rt, "composer", "kept while stepping");
    let around = order.iter().skip(1).chain(&order[..1]);
    for (next, mods) in [
        (Key::Down, rune::Mods::ALT),
        (Key::PageDown, rune::Mods::CMD),
    ] {
        for &room in around.clone() {
            press(rt, next.clone(), mods);
            assert_eq!(rt.state.chat.active, Some(room), "{next:?}");
            assert_focused(rt, "composer");
            let kept = if room == lounge {
                "kept while stepping"
            } else {
                ""
            };
            assert_eq!(rt.state.draft.text, kept, "{next:?} to {room}");
        }
    }
    for (back, mods) in [(Key::Up, rune::Mods::ALT), (Key::PageUp, rune::Mods::CMD)] {
        rt.update(|_, tx| tx.blur());
        rt.frame(0.016);
        assert!(!rt.elements().iter().any(|el| el.focused));
        press(rt, back, mods);
        assert_eq!(rt.state.chat.active, order.last().copied());
        press(rt, Key::Down, rune::Mods::ALT);
        assert_eq!(rt.state.chat.active, Some(lounge));
    }

    press(rt, Key::Down, rune::Mods::ALT);
    for _ in 0..3 {
        rt.repeat_key(KeyEvent {
            key: Key::Down,
            mods: rune::Mods::ALT,
        });
        rt.frame(0.016);
    }
    assert_eq!(rt.state.chat.active, Some(order[1]), "held key");
    press(rt, Key::Up, rune::Mods::ALT);
    rt.update(move |_, tx| tx.focus(format!("room-{lounge}"), true));
    rt.frame(0.016);
    press(rt, Key::Down, rune::Mods::ALT);
    assert_eq!(rt.state.chat.active, Some(order[1]), "focused sidebar row");
    press(rt, Key::Up, rune::Mods::ALT);

    room_menu(rt, lounge);
    press(rt, Key::Down, rune::Mods::ALT);
    assert_eq!(rt.state.chat.active, Some(lounge), "open menu");
    press(rt, Key::Escape, rune::Mods::NONE);
    rt.update(move |_, tx| tx.focus(format!("manage-{network}-trigger"), true));
    rt.frame(0.016);
    press(rt, Key::Up, rune::Mods::ALT);
    assert_eq!(rt.state.chat.active, Some(lounge), "options button");
    press(rt, Key::Command('k'), rune::Mods::NONE);
    press(rt, Key::Down, rune::Mods::ALT);
    assert_eq!(rt.state.screen, Screen::Jump);
    assert_eq!(rt.state.chat.active, Some(lounge), "open dialog");
    press(rt, Key::Escape, rune::Mods::NONE);

    clear_composer(rt);
    choose_reply(rt, Key::Up);
    assert!(rt.state.reply.is_some());
    choose_reply(rt, Key::Down);
    assert!(rt.state.reply.is_none());
    replace_input(rt, "composer", "a filled box");
    choose_reply(rt, Key::Up);
    assert_eq!(rt.state.reply.is_some(), !cfg!(target_os = "macos"));
    press(rt, Key::Escape, rune::Mods::NONE);
    assert!(rt.state.reply.is_none());

    let unread = named(&rt.state, web["unread"].as_str().unwrap());
    let muted = named(&rt.state, web["muted"].as_str().unwrap());
    assert!(
        rt.state
            .chat
            .channels
            .iter()
            .any(|c| c.id == muted && c.muted)
    );
    let behind = |s: &Window, (id, message): (u64, u64)| {
        s.chat
            .channels
            .iter()
            .any(|c| c.id == id && c.read_up_to < message)
    };
    let [unread, muted] = [unread, muted].map(|room| {
        click(rt, &format!("room-{room}"));
        wait_for(rt, |s| s.chat.active == Some(room) && !s.chat.loading);
        let message = rt
            .state
            .chat
            .lines
            .iter()
            .rev()
            .find(|m| !m.mine && m.kind == "message")
            .unwrap()
            .id;
        rt.update(|s, _| {
            s.ticket += 1;
            s.chat.request(s.ticket, Call::MarkUnread(room, message));
        });
        wait_for(rt, |s| behind(s, (room, message)));
        click(rt, &format!("room-{lounge}"));
        wait_for(rt, |s| s.chat.active == Some(lounge) && !s.chat.loading);
        assert!(behind(&rt.state, (room, message)));
        (room, message)
    });
    clear_composer(rt);
    choose_reply(rt, Key::Up);
    rt.key(Key::Text("kept reply".into()).into());
    press(rt, Key::Command('k'), rune::Mods::NONE);
    press(rt, Key::Escape, rune::Mods::SHIFT);
    assert_eq!(rt.state.screen, Screen::None);
    rt.repeat_key(KeyEvent {
        key: Key::Escape,
        mods: rune::Mods::SHIFT,
    });
    for _ in 0..10 {
        rt.frame(0.016);
    }
    assert!(behind(&rt.state, unread), "closing a dialog read a room");
    press(rt, Key::Escape, rune::Mods::SHIFT);
    wait_for(rt, |s| !behind(s, unread));
    assert!(behind(&rt.state, muted), "read a muted room");
    assert!(rt.state.reply.is_some());
    assert_eq!(rt.state.draft.text, "kept reply");
    press(rt, Key::Escape, rune::Mods::NONE);
    clear_composer(rt);
    click(rt, &format!("fold-{other}"));
}

fn delete_from_menu(rt: &mut Runtime<Window>, web: &Value) {
    let say = |rt: &mut Runtime<Window>, text: &str| {
        click(rt, "composer");
        rt.key(Key::Text(text.into()).into());
        rt.frame(0.016);
        rt.key(Key::Enter.into());
        rt.frame(0.016);
    };
    wait_for(rt, |s| s.chat.network().is_some_and(|n| n.nick == "silt"));
    say(rt, "/join #garden");
    wait_for(rt, |s| {
        s.chat.channel().is_some_and(|c| c.name == "#garden")
    });
    let id = rt.state.chat.active.unwrap();
    say(rt, "garden notes");
    wait_for(rt, |s| {
        s.chat
            .lines
            .iter()
            .any(|m| m.mine && m.text == "garden notes")
    });
    let counted = |s: &Window| {
        matches!(
            s.overlay,
            Some(menus::Overlay::Delete {
                messages: Some(_),
                ..
            })
        )
    };
    rt.update(|_, tx| tx.focus(format!("room-{id}"), true));
    rt.frame(0.016);
    rt.key(Key::ContextMenu.into());
    rt.frame(0.016);
    assert_eq!(menu_labels(rt, "room-action-"), web["menu"]);
    rt.key(Key::End.into());
    rt.frame(0.016);
    assert_focused(rt, "room-action-Delete");
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    wait_for(rt, counted);
    rt.settle_all();
    rt.frame(0.016);
    assert_focused(rt, "cancel-delete");
    rt.key(Key::Tab.into());
    rt.frame(0.016);
    assert_focused(rt, "confirm-delete");
    for width in [1280., 640., 639., 390., 320.] {
        rt.set_viewport((width, 800.), 1.);
        rt.settle_all();
        rt.frame(0.016);
        let expected = &web["widths"][(width as u32).to_string()];
        let elements = rt.elements();
        let find = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap_or_else(|| panic!("missing {key} at {width}"))
        };
        assert_eq!(find("delete-conversation").role, "alertdialog");
        assert_eq!(
            find("alert-title").text.as_deref(),
            expected["title"].as_str()
        );
        assert_eq!(
            find("alert-warning").text.as_deref(),
            expected["warning"].as_str()
        );
        for (i, key) in ["cancel-delete", "confirm-delete"].iter().enumerate() {
            let button = find(key);
            assert_eq!(
                button.label.as_deref(),
                expected["buttons"][i]["label"].as_str()
            );
            assert_eq!(button.disabled, expected["buttons"][i]["disabled"]);
        }
        compare_boxes(rt, &elements, &expected["boxes"], width);
    }
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert!(rt.state.overlay.is_none());
    assert!(
        rt.state
            .chat
            .channels
            .iter()
            .any(|c| c.id == id && !c.closed)
    );
    room_menu(rt, id);
    click(rt, "room-action-Delete");
    wait_for(rt, counted);
    click(rt, "confirm-delete");
    wait_for(rt, |s| {
        s.overlay.is_none() && !s.chat.channels.iter().any(|c| c.id == id)
    });
    assert!(rt.find(&format!("room-{id}")).is_none());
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
    wait_until(rt, |rt| {
        let elements = rt.elements();
        rt.state.draft.text.is_empty()
            && rt.state.chat.lines.iter().any(|m| {
                let key = format!("activity-{}", m.id);
                m.id > previous
                    && elements.iter().any(|e| {
                        e.key.as_deref() == Some(key.as_str())
                            && e.text.as_deref() == Some("MO: Unknown command")
                    })
            })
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
