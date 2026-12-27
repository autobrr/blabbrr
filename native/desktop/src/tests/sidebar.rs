use super::*;

#[test]
fn room_contrast() {
    for theme in theme::catalog() {
        let id = string(&theme["id"]);
        let variations = items(&theme["variations"]);
        for mode in theme["swatch"].as_object().unwrap().keys() {
            for variation in variations
                .iter()
                .chain(variations.is_empty().then_some(&Value::Null))
            {
                let accent = string(&variation["id"]);
                let settings = json!({ "theme": id, "variations": { (id): accent } });
                let _ = use_theme(&settings, mode == "dark", None);
                let side = sidebar_colors();
                let name = format!("{id} {mode} {accent}");
                for ink in [side.read, side.unread, side.detail] {
                    check_contrast(ink, side.bg, &name);
                    check_contrast(ink, side.room_hover, &name);
                }
                check_contrast(side.active_fg, side.active, &name);
            }
        }
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs renames an open DM"]
fn direct_names() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    rt.state.look["theme"] = json!("meridian");
    rt.state.look["light"] = json!(false);
    for sample in measured_cases(&web, &["CopperComet", "Spruce"].map(Value::from), |v| {
        v["recipient"].clone()
    }) {
        if sample["recipient"] == "Spruce" {
            advance_fixture();
        }
        wait_until(&mut rt, |rt| {
            rt.find("text-84").is_some()
                && rt
                    .state
                    .chat
                    .channel()
                    .is_some_and(|c| c.name == sample["recipient"])
        });
        rt.settle_all();
        rt.frame(0.016);
        let chat = &rt.state.chat;
        assert!(chat.roster.members().is_empty());
        let row = chat.rows.last().unwrap();
        let line =
            conversation::inline(&row.pieces, &row.links, None, rt.state.rem(), foreground());
        let pieces: Vec<_> = line
            .spans
            .iter()
            .map(|span| {
                if let Some(color) = span.color {
                    compare_ink(color, &sample["ink"], "DM recipient");
                }
                (
                    &line.body[span.start as usize..span.end as usize],
                    span.color.is_some(),
                )
            })
            .collect();
        assert_eq!(json!(pieces), sample["pieces"]);
    }
}

fn compare_badge(rt: &mut Runtime<Window>, key: &str, expected: &Value) {
    let elements = rt.elements();
    let parent = elements
        .iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some(key))
        .unwrap();
    let badge = elements
        .iter()
        .find(|e| {
            !e.exiting
                && e.path.starts_with(&parent.path)
                && matches!(e.label.as_deref(), Some("1 unread" | "1 mention"))
        })
        .unwrap();
    if key == "room-4" {
        let tag = elements
            .iter()
            .find(|e| e.key.as_deref() == Some("room-4-network"))
            .unwrap();
        assert!(badge.rect[0] + badge.rect[2] < tag.rect[0]);
    }
    let digit = elements
        .iter()
        .find(|e| !e.exiting && e.path.starts_with(&badge.path) && e.text.as_deref() == Some("1"))
        .unwrap();
    compare_ink(badge.fill, &expected["fill"], key);
    let ink = digit.text_color.unwrap();
    compare_ink(ink, &expected["ink"], key);
    check_contrast(ink, badge.fill, key);
    let font = digit.text_style.as_ref().unwrap();
    for (name, value) in [
        ("size", font.size),
        ("weight", font.weight),
        ("line", font.line_height),
    ] {
        assert!(
            (value - expected[name].as_f64().unwrap() as f32).abs() < 0.1,
            "{key} {name}"
        );
    }
    let [x, y, w, h] = badge.rect;
    assert!((h - expected["height"].as_f64().unwrap() as f32).abs() < 0.1);
    assert!((badge.radius - expected["corners"][0].as_f64().unwrap() as f32).abs() < 0.1);
    let (width, _, pixels) = rt.capture_subtree_pixels(key).unwrap().to_rgba().unwrap();
    let left = (x - parent.rect[0]).round() as usize;
    let top = (y - parent.rect[1]).round() as usize;
    let at = 4 * ((top + (h / 2.) as usize) * width as usize + left + 3);
    let fill: [u8; 4] = serde_json::from_value(expected["pixel"].clone()).unwrap();
    assert!(
        pixels[at..at + 4]
            .iter()
            .zip(fill)
            .all(|(a, b)| a.abs_diff(b) <= 3),
        "{key} Rune {:?} Chromium {fill:?}",
        &pixels[at..at + 4]
    );
    assert!(w >= h - 0.1);
    let ink = ink.premul_srgb(1.);
    let painted = (top + 3..top + h as usize - 3).any(|y| {
        let start = 4 * (y * width as usize + left + 4);
        pixels[start..start + 4 * (w as usize - 8)]
            .as_chunks::<4>()
            .0
            .iter()
            .any(|pixel| {
                pixel
                    .iter()
                    .zip(ink)
                    .all(|(&value, color)| (value as f32 / 255. - color).abs() < 0.2)
            })
    });
    assert!(painted, "Missing digit in {key}");
}

#[test]
#[ignore = "web/e2e/activity.mjs delivers unread and highlighted private messages"]
fn unread_badges() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("msg-84").is_some());
    let cases = [
        ("meridian", "dark"),
        ("meridian", "light"),
        ("kanagawa-wave", "dark"),
        ("bubblegum", "light"),
    ];
    let expected: Vec<_> = [false, true]
        .into_iter()
        .flat_map(|mention| cases.map(|(theme, mode)| json!([mention, theme, mode])))
        .collect();
    for sample in measured_cases(&web["styles"], &expected, |v| {
        json!([v["mention"], v["theme"], v["scheme"]])
    }) {
        let mention = sample["mention"].as_bool().unwrap();
        if sample["theme"] == "meridian" && sample["scheme"] == "dark" {
            if mention {
                let tag = rt.find("room-4-network").unwrap();
                advance_fixture();
                wait_for(&mut rt, |s| {
                    s.chat.preferences["unreadBadges"] == "mentions"
                });
                assert_eq!(rt.find("room-4-network").unwrap(), tag);
                assert!(rt.state.chat.sidebar.has_unread());
                assert!(rt.state.chat.sidebar.direct_badge.is_none());
                let room = rt.state.chat.channels.iter().find(|c| c.id == 4).unwrap();
                assert!(room.waiting && room.badge.is_none());
                rt.key(Key::Command('k').into());
                rt.frame(0.016);
                assert!(rt.find("goto-4").is_some());
                rt.key(Key::Escape.into());
                rt.frame(0.016);
            }
            advance_fixture();
            wait_for(&mut rt, |s| {
                s.chat
                    .channels
                    .iter()
                    .any(|c| c.id == 4 && c.badge.as_ref().is_some_and(|b| b.mention == mention))
            });
        }
        rt.state.look["theme"] = sample["theme"].clone();
        rt.state.look["light"] = json!(sample["scheme"] == "light");
        rt.state.version += 1;
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        assert_eq!(rt.state.chat.sidebar.mentions, u64::from(mention));
        let elements = rt.elements();
        let name = elements
            .iter()
            .find(|e| e.key.as_deref() == Some("room-4-name"))
            .unwrap();
        compare_ink(
            name.text_color.unwrap(),
            &sample["name"]["ink"],
            "unread name",
        );
        assert_eq!(name.text_style.as_ref().unwrap().weight, 600.);
        compare_badge(&mut rt, "room-4", &sample["sidebar"]);
        if mention {
            compare_badge(&mut rt, "mentions", &sample["sidebar"]);
        }
        rt.key(Key::Command('k').into());
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        compare_badge(&mut rt, "goto-4", &sample["jump"]);
        rt.key(Key::Escape.into());
        rt.frame(0.016);
    }
    click(&mut rt, "directClosed");
    assert!(rt.find("room-4").is_none());
    click(&mut rt, "directClosed");
    rt.settle_all();
    rt.frame(0.016);
    let tag = rt.find("room-4-network").unwrap();
    assert_eq!(items(&web["actions"]).len(), 3);
    for (i, action) in ["Mute", "Unmute", "Read"].iter().enumerate() {
        room_menu(&mut rt, 4);
        assert_eq!(menu_labels(&rt, "room-action-"), web["actions"][i]);
        click(&mut rt, &format!("room-action-{action}"));
        let shown = i == 1;
        wait_for(&mut rt, |s| s.chat.networks[0].revision == i as u64 + 2);
        assert_eq!(rt.state.chat.sidebar.mentions, u64::from(shown));
        assert_eq!(rt.find("room-4-network").unwrap(), tag);
        assert_eq!(rt.state.chat.active, Some(3));
        assert_eq!(
            rt.state
                .chat
                .channels
                .iter()
                .find(|c| c.id == 4)
                .unwrap()
                .badge
                .is_some(),
            shown
        );
    }
    room_menu(&mut rt, 4);
    assert!(rt.find("room-action-Read").is_none());
    assert!(rt.find("room-action-Mute").is_some());
}

#[test]
#[ignore = "web/e2e/activity.mjs drags through a folded network and the muted group"]
fn scroll_headers() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| {
        rt.find("muted-networks").is_some() && !rt.state.chat.lines.is_empty()
    });
    let active = rt.state.chat.active;
    click(&mut rt, "muted-networks");
    click(&mut rt, "fold-2");
    assert!(rt.state.folded.contains(&2));
    rt.set_viewport((1280., 320.), 1.);
    let order = |rt: &Runtime<Window>| {
        let sidebar = &rt.state.chat.sidebar;
        let names = sidebar
            .following
            .iter()
            .chain(&sidebar.quiet)
            .map(|section| {
                rt.state
                    .chat
                    .networks
                    .iter()
                    .find(|n| n.id == section.id)
                    .unwrap()
                    .name
                    .as_str()
            })
            .collect::<Vec<_>>();
        json!(names)
    };
    let toggle = |rt: &mut Runtime<Window>, folded: bool| {
        rt.update(|_, tx| tx.scroll_into_view("network-row-2"));
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        click(rt, "fold-2");
        assert_eq!(
            rt.state.folded.contains(&2),
            folded,
            "ordinary click after drag"
        );
        assert_eq!(rt.state.chat.active, active);
    };
    for (down, cancel, step) in [(true, true, 0), (true, false, 0), (false, false, 1)] {
        let (from, neighbor) = if down {
            ("network-1", "network-2")
        } else {
            ("network-4", "network-3")
        };
        rt.update(|_, tx| {
            if down {
                tx.scroll_to_instant("rooms", 0., 0.)
            } else {
                tx.scroll_to_bottom_instant("rooms")
            }
        });
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let before = order(&rt);
        let (x, y) = rt.find(from).unwrap();
        let rect = rt
            .elements()
            .into_iter()
            .find(|e| e.key.as_deref() == Some("rooms"))
            .unwrap()
            .rect;
        let edge = rect[1] + if down { rect[3] - 2. } else { 2. };
        assert!(
            y > rect[1] && y < rect[1] + rect[3],
            "visible grip {from} y={y} in {rect:?}"
        );
        rt.pointer_move(x, y);
        rt.pointer_down(x, y);
        rt.pointer_move(x + layout::DRAGSLACKPX + 2., y);
        rt.frame(0.016);
        rt.pointer_move(x, edge);
        for _ in 0..60 {
            rt.frame(0.016);
        }
        let sort = if down {
            &rt.state.following_sort
        } else {
            &rt.state.quiet_sort
        };
        assert_eq!(sort.target().unwrap().index, usize::from(down));
        assert_eq!(rt.scroll_at_bottom("rooms"), Some(down));
        let lifted = rt.find(from).unwrap().1;
        assert!(
            (lifted - edge).abs() < 2.,
            "{from} at {lifted}, expected {edge}"
        );
        assert_eq!(rt.find(neighbor).unwrap().1 < lifted, down);
        assert_eq!(order(&rt), before);
        if cancel {
            rt.key(Key::Escape.into());
        }
        rt.pointer_up(x, edge);
        rt.frame(0.016);
        if cancel {
            assert_eq!(order(&rt), before);
            toggle(&mut rt, false);
            toggle(&mut rt, true);
        } else {
            wait_for(&mut rt, |s| s.chat.networks[0].revision == step as u64 + 2);
            assert_eq!(order(&rt), web[step]);
        }
        assert_eq!(rt.state.chat.active, active);
        assert!(rt.state.folded.contains(&2));
    }
    toggle(&mut rt, false);
}

#[test]
#[ignore = "web/e2e/activity.mjs checks problem dots across all network phases"]
fn network_problem_dots() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| {
        rt.state.chat.networks.len() == 6 && rt.find("sidebar-phase-2").is_some()
    });
    let expected = [json!(["meridian", "dark"]), json!(["meridian", "light"])];
    let check_dots = |rt: &Runtime<Window>,
                      dot_prefix: &str,
                      tip_prefix: &str,
                      fills: &Value,
                      tooltips: &Value,
                      height: f32,
                      label: &str| {
        let elements = rt.elements();
        for id in 1..=6 {
            let index = id - 1;
            let key = format!("{dot_prefix}-{id}");
            let dot = elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key.as_str()))
                .unwrap_or_else(|| panic!("{label}: missing {key}"));
            assert!(
                (dot.rect[2] - height).abs() < 0.5 && (dot.rect[3] - height).abs() < 0.5,
                "{label}: {key} Rune {:?}, Chromium {height}",
                dot.rect
            );
            if id == 1 {
                assert_eq!(
                    dot.fill,
                    Color::TRANSPARENT,
                    "{label}: {key} should be clear"
                );
            } else {
                compare_ink(dot.fill, &fills[index], &format!("{label} {key}"));
            }
            let tip_key = format!("{tip_prefix}-{id}");
            let holder = elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(tip_key.as_str()))
                .unwrap_or_else(|| panic!("{label}: missing {tip_key}"));
            assert_eq!(
                holder.help.as_deref(),
                tooltips[index].as_str(),
                "{label}: {tip_key} tooltip"
            );
        }
    };
    for sample in measured_cases(&web, &expected, |v| json!([v["theme"], v["scheme"]])) {
        rt.state.look["theme"] = sample["theme"].clone();
        rt.state.look["light"] = json!(sample["scheme"] == "light");
        rt.state.version += 1;
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let size = sample["size"].as_f64().unwrap() as f32;
        let mode = format!("{} {}", sample["theme"], sample["scheme"]);
        check_dots(
            &rt,
            "sidebar-phase",
            "network",
            &sample["sidebar"],
            &sample["tooltips"],
            size,
            &format!("sidebar {mode}"),
        );
        for word in [
            "Connecting",
            "Signing in",
            "Joining channels",
            "Reconnecting",
            "Off",
        ] {
            assert!(
                rt.elements()
                    .iter()
                    .all(|e| e.exiting || e.text.as_deref() != Some(word)),
                "sidebar {mode}: unexpected inline phase text {word}"
            );
        }
        rt.state.chat.preferences["networkClick"] = json!("fold");
        rt.frame(0.016);
        check_dots(
            &rt,
            "sidebar-phase",
            "network",
            &sample["sidebar"],
            &sample["tooltips"],
            size,
            &format!("sidebar fold {mode}"),
        );
        rt.state.chat.preferences["networkClick"] = json!("open");
        rt.frame(0.016);
        click(&mut rt, "settings");
        click(&mut rt, "section-Networks");
        rt.frame(0.016);
        check_dots(
            &rt,
            "network-phase",
            "network-status",
            &sample["settings"],
            &sample["tooltips"],
            size,
            &format!("settings {mode}"),
        );
        let elements = rt.elements();
        let text_x = |id: u64| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(&format!("connection-{id}")))
                .unwrap()
                .rect[0]
        };
        let aligned = text_x(1);
        for id in 2..=6 {
            assert!(
                (text_x(id) - aligned).abs() < 0.5,
                "settings {mode}: connection-{id} x shifted from {aligned}"
            );
        }
        rt.key(Key::Escape.into());
        rt.frame(0.016);
    }
    advance_fixture();
    wait_for(&mut rt, |s| s.chat.link == blabbrr_core::Link::Reconnecting);
    rt.frame(0.016);
    let elements = rt.elements();
    let ready_dot = elements
        .iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some("sidebar-phase-1"))
        .expect("reserved dot slot on ready network");
    assert_eq!(ready_dot.fill, Color::TRANSPARENT);
    let dot = elements
        .iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some("sidebar-phase-2"))
        .expect("problem dot while stream reconnects");
    assert_eq!(dot.fill, danger());
}

#[test]
#[ignore = "web/e2e/activity.mjs moves pins across networks"]
fn mixed_pins() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| {
        rt.find("room-7").is_some() && !rt.state.chat.lines.is_empty()
    });
    let names = |s: &Window, rooms: &[usize]| -> Vec<String> {
        let name = |index: &usize| s.chat.channels[*index].name.clone();
        rooms.iter().map(name).collect()
    };
    let shown = |s: &Window| {
        let sidebar = &s.chat.sidebar;
        json!({"pinned":names(s, &sidebar.pinned),"direct":names(s, &sidebar.direct)})
    };
    let painted = |rt: &mut Runtime<Window>| {
        rt.settle_all();
        rt.frame(0.016);
        let sidebar = &rt.state.chat.sidebar;
        let rows: Vec<_> = sidebar
            .pinned
            .iter()
            .chain(&sidebar.direct)
            .map(|index| {
                let id = rt.state.chat.channels[*index].id;
                rt.find(&format!("room-{id}")).unwrap().1
            })
            .collect();
        assert!(rows.is_sorted_by(|a, b| a < b), "{rows:?}");
    };
    let id = |rt: &Runtime<Window>, name: &Value| {
        let mut rooms = rt.state.chat.channels.iter();
        rooms.find(|room| room.name == *name).unwrap().id
    };
    assert_eq!(shown(&rt.state), web["initial"]);
    assert!(rt.state.chat.sidebar.pinned_badge.is_none());
    painted(&mut rt);
    click(&mut rt, "composer");
    rt.key(Key::Text("kept while moving".into()).into());
    rt.frame(0.016);
    for (step, (action, keys)) in items(&web["steps"]).iter().zip([
        ("Up", true),
        ("Up", false),
        ("Down", true),
        ("Up", false),
        ("Up", false),
        ("Unpin", true),
        ("Pin", true),
        ("Unpin", false),
        ("Pin", false),
    ]) {
        let room = id(&rt, &step["name"]);
        let row = format!("room-{room}");
        if keys {
            rt.update(|_, tx| tx.focus(&row, true));
            rt.frame(0.016);
            keyboard_menu(&mut rt);
        } else {
            room_menu(&mut rt, room);
        }
        assert_eq!(menu_labels(&rt, "room-action-"), step["menu"]);
        let item = format!("room-action-{action}");
        if keys {
            rt.update(|_, tx| tx.focus(&item, true));
            rt.frame(0.016);
            assert_focused(&rt, &item);
            rt.key(Key::Enter.into());
            rt.frame(0.016);
        } else {
            click(&mut rt, &item);
        }
        let notice = step["notice"].as_str();
        wait_for(&mut rt, |s| {
            json!(shown(s)["pinned"]) == step["pinned"]
                && shown(s)["direct"] == step["direct"]
                && (notice.is_none() || s.chat.session_notice.as_deref() == notice)
        });
        painted(&mut rt);
        if keys {
            assert_focused(&rt, &row);
        }
    }
    click(&mut rt, "muted-networks");
    let quiet = &rt.state.chat.sidebar.quiet[0].rooms;
    assert_eq!(names(&rt.state, quiet), ["fir"]);
    click(&mut rt, "muted-networks");
    advance_fixture();
    wait_for(&mut rt, |s| shown(s) == web["older"]);
    painted(&mut rt);
    advance_fixture();
    advance_fixture();
    wait_for(&mut rt, |s| s.chat.networks[0].name == "East");
    assert_eq!(shown(&rt.state), web["older"]);
    painted(&mut rt);
    assert_eq!(rt.state.draft.text, "kept while moving");
}

fn drawn_tops(rt: &Runtime<Window>) -> HashMap<String, f32> {
    let scroll = rt.scroll_offset_f64("rooms").unwrap().1 as f32;
    let heads = [
        "pinnedClosed",
        "directClosed",
        "networksClosed",
        "muted-networks",
    ];
    let elements = rt
        .elements()
        .into_iter()
        .filter(|el| !el.exiting && el.opacity > 0.);
    let tops = elements.filter_map(|el| {
        let key = el.key?.replace("added-pinned", "pinnedClosed");
        Some((key, el.rect[1] + scroll))
    });
    tops.filter(|(key, _)| {
        heads.contains(&key.as_str())
            || key.starts_with("room-row-")
            || key.starts_with("network-row-")
    })
    .collect()
}

fn assert_tops(rt: &Runtime<Window>, expected: &HashMap<String, f32>, what: &str) {
    let tops = drawn_tops(rt);
    assert_eq!(tops.len(), expected.len(), "{what}");
    for (key, top) in tops {
        assert!((top - expected[&key]).abs() < 0.1, "{what}: {key} {top}");
    }
}

fn settle_slides(rt: &mut Runtime<Window>) {
    rt.settle_all();
    rt.frame(0.016);
}

fn slide_frames(
    rt: &mut Runtime<Window>,
    [from, over, neighbor]: [&str; 3],
    down: bool,
) -> Vec<f32> {
    settle_slides(rt);
    let top = |rt: &Runtime<Window>, key: &str| drawn_tops(rt)[key];
    let rest = top(rt, neighbor);
    let (x, y) = rt.find(from).unwrap();
    let target = rt.find(over).unwrap().1 + if down { 40. } else { -8. };
    rt.pointer_move(x, y);
    rt.pointer_down(x, y);
    rt.pointer_move(x, y + if down { 6. } else { -6. });
    rt.frame(0.016);
    rt.pointer_move(x, target);
    let mut frames = vec![];
    for _ in 0..20 {
        rt.frame(0.016);
        frames.push(top(rt, neighbor) - rest);
    }
    rt.settle_all();
    rt.frame(0.016);
    let whole = top(rt, neighbor) - rest;
    assert!(whole.abs() > 20., "{neighbor} moved {whole}");
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    let back = top(rt, neighbor) - rest;
    rt.pointer_up(x, target);
    settle_slides(rt);
    assert!((top(rt, neighbor) - rest).abs() < 0.5);
    frames.push(back);
    frames.iter().map(|by| by / whole).collect()
}

fn compare_slides(rt: &mut Runtime<Window>) {
    let network = (["fold-1", "network-row-2", "network-row-2"], true);
    let rooms = [
        ["room-12", "room-row-3", "room-row-3"],
        ["room-13", "sidebar-group-pinnedClosed", "network-row-1"],
    ];
    let expected = slide_frames(rt, network.0, network.1);
    assert!(
        expected[0] < 0.5 && expected.iter().any(|part| (0.2..0.8).contains(part)),
        "{expected:?}"
    );
    for keys in rooms {
        let slid = slide_frames(rt, keys, false);
        for (network, room) in expected.iter().zip(&slid) {
            assert!((network - room).abs() < 0.02, "{keys:?} {network} {room}");
        }
    }
    rt.set_system_reduced_motion(true);
    for (keys, down) in [network, (rooms[0], false), (rooms[1], false)] {
        let frames = slide_frames(rt, keys, down);
        assert!((frames[1] - 1.).abs() < 0.01, "{keys:?} {frames:?}");
    }
    rt.set_system_reduced_motion(false);
}

#[test]
#[ignore = "web/e2e/activity.mjs drags conversations between lists"]
fn dragged_rooms() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("room-13").is_some());
    let shown = |s: &Window| {
        let sidebar = &s.chat.sidebar;
        let names = |rooms: &[usize]| -> Vec<String> {
            let name = |index: &usize| s.chat.channels[*index].name.clone();
            rooms.iter().map(name).collect()
        };
        let network = |id| names(&sidebar.section(id).unwrap().rooms);
        json!({"pinned":names(&sidebar.pinned),"direct":names(&sidebar.direct),"north":network(1),"south":network(2)})
    };
    let same = |s: &Window, step: &Value| {
        let lists = shown(s);
        ["pinned", "direct", "north", "south"]
            .iter()
            .all(|list| lists[list] == step[list])
    };
    let rect = |rt: &Runtime<Window>, key: &str| {
        let mut shown = rt.elements().into_iter().filter(|el| !el.exiting);
        shown
            .find(|el| el.key.as_deref() == Some(key))
            .map(|el| el.rect)
    };
    let at_top = |rt: &Runtime<Window>| {
        let top = |key: &str| rect(rt, key).unwrap()[1];
        top("sidebar-group-pinnedClosed") >= top("rooms") - 1.
    };
    assert!(same(&rt.state, &web["initial"]));
    let active = rt.state.chat.active;
    compare_slides(&mut rt);
    let mut before = shown(&rt.state);
    for step in items(&web["steps"]) {
        let id = step["id"].as_u64().unwrap();
        let list = step["list"].as_str().unwrap();
        let scroll = step["scroll"] == true;
        if step["folded"] == true {
            click(&mut rt, "pinnedClosed");
        }
        if step["stage"] == true {
            advance_fixture();
            advance_fixture();
            wait_for(&mut rt, |s| same(s, &step["before"]));
            before = shown(&rt.state);
        }
        rt.settle_all();
        rt.frame(0.016);
        if scroll {
            rt.set_viewport((1280., 360.), 1.);
            rt.settle_all();
            rt.frame(0.016);
            rt.update(move |_, tx| tx.scroll_into_view(format!("room-row-{id}")));
            rt.settle_all();
            rt.frame(0.016);
            assert!(!at_top(&rt));
        }
        if step["muted"] == true {
            click(&mut rt, "muted-networks");
            settle_slides(&mut rt);
        }
        let rest = drawn_tops(&rt);
        let others = |rt: &Runtime<Window>| -> Vec<[f32; 4]> {
            let sidebar = &rt.state.chat.sidebar;
            let rooms = match list {
                "pinned" if step["folded"] == true => return Vec::new(),
                "pinned" => &sidebar.pinned,
                "direct" => &sidebar.direct,
                "muted" => return Vec::new(),
                "network:1" => &sidebar.section(1).unwrap().rooms,
                _ => &sidebar.section(2).unwrap().rooms,
            };
            let ids = rooms.iter().map(|index| rt.state.chat.channels[*index].id);
            ids.filter(|&room| room != id)
                .map(|room| rect(rt, &format!("room-row-{room}")).unwrap())
                .collect()
        };
        let (x, y) = rt.find(&format!("room-{id}")).unwrap();
        rt.pointer_move(x, y);
        if step["quick"] == true {
            let top = others(&rt)[0][1] + 1.;
            rt.pointer_down(x, y);
            rt.pointer_move(x, top);
            rt.pointer_up(x, top);
            wait_for(&mut rt, |s| same(s, step));
            assert_eq!(rt.state.chat.active, active, "a drag opens nothing");
            before = shown(&rt.state);
            continue;
        }
        rt.pointer_down(x, y);
        rt.pointer_move(x, y + 3.);
        rt.frame(0.016);
        assert!(
            !rt.state.room_drag.is_active(),
            "a small move is still a click"
        );
        rt.pointer_move(x, y + 6.);
        rt.frame(0.016);
        assert!(rt.state.room_drag.is_active(), "{step}");
        rt.frame(0.016);
        let others = others(&rt);
        let index = step["index"].as_u64().unwrap() as usize;
        let bottom = |rect: &[f32; 4]| rect[1] + rect[3];
        let target = match (others.get(index), others.last()) {
            (Some(row), _) => row[1] + 1.,
            (None, Some(last)) => bottom(last) - 2.,
            _ if list == "muted" => rt.find("muted-networks").unwrap().1,
            _ if step["folded"] == true && step["first"] != true => {
                rt.find("pinnedClosed").unwrap().1
            }
            _ => {
                let zone = rect(&rt, "empty-pinned").expect("Pinned should open for its first row");
                zone[1] + zone[3] * 0.5
            }
        };
        let target = target - step["left"].as_f64().unwrap() as f32;
        if scroll {
            rt.pointer_move(x, rect(&rt, "rooms").unwrap()[1] + 4.);
            for _ in 0..60 {
                rt.frame(0.016);
            }
            assert!(at_top(&rt), "edge scroll");
        } else {
            for part in 1..=4 {
                rt.pointer_move(x, y + (target - y) * part as f32 / 4.);
                rt.frame(0.016);
            }
        }
        rt.frame(0.016);
        assert_eq!(shown(&rt.state), before, "a preview leaves the lists alone");
        settle_slides(&mut rt);
        let preview = drawn_tops(&rt);
        let row_key = format!("room-row-{id}");
        let slid: serde_json::Map<String, Value> = preview
            .iter()
            .filter(|(key, _)| **key != row_key)
            .filter_map(|(key, top)| Some((key, (top - rest.get(key)?).round())))
            .filter(|(_, by)| *by != 0.)
            .map(|(key, by)| (key.clone(), json!(by as i64)))
            .collect();
        assert_eq!(json!(slid), step["slid"], "{step}");
        if step["first"] == true {
            let zone = rect(&rt, "added-pinned").unwrap();
            let list = rect(&rt, "rooms").unwrap();
            let over = rt.drawn_above(&row_key);
            assert!(over.is_empty(), "{over:?} covers the lifted row");
            assert!(zone[0] + zone[2] < list[0] + list[2], "{zone:?} {list:?}");
        }
        if step["first"] == true {
            let slot = if step["folded"] == true {
                target + 15.
            } else {
                bottom(&rect(&rt, "added-pinned").unwrap()) + rect(&rt, &row_key).unwrap()[3] / 2.
            };
            rt.pointer_move(x, slot);
            for _ in 0..6 {
                rt.frame(0.016);
                assert!(
                    rect(&rt, "added-pinned").is_some(),
                    "the edge of Pinned flickers"
                );
            }
        }
        if !scroll {
            for by in [1., 0.] {
                rt.pointer_move(x, target + by);
                rt.frame(0.016);
            }
            settle_slides(&mut rt);
            assert_tops(&rt, &preview, "sliding rows leave the target alone");
            if step["last"] == true && step["cancel"] == true {
                for (at, tops) in [(y, &rest), (target, &preview)] {
                    rt.pointer_move(x, at);
                    rt.frame(0.016);
                    settle_slides(&mut rt);
                    let others = |tops: &HashMap<String, f32>| {
                        let mut tops = tops.clone();
                        tops.remove(&row_key);
                        tops
                    };
                    assert_eq!(others(&drawn_tops(&rt)).len(), others(tops).len());
                    for (key, top) in others(&drawn_tops(&rt)) {
                        assert!((top - tops[&key]).abs() < 0.1, "{key} on the way back");
                    }
                }
            }
        }
        let at = if scroll {
            rect(&rt, "rooms").unwrap()[1] + 4.
        } else {
            target
        };
        if step["cancel"] == true {
            rt.key(Key::Escape.into());
            rt.frame(0.016);
        }
        rt.pointer_up(x, at);
        rt.frame(0.016);
        assert!(!rt.state.room_drag.is_active());
        if (step["last"] == true || step["first"] == true) && step["cancel"] != true {
            for _ in 0..20 {
                for (key, top) in drawn_tops(&rt) {
                    let held = preview.get(&key).filter(|_| key != row_key);
                    assert!(
                        held.is_none_or(|held| (top - held).abs() < 0.5),
                        "{key} after the drop"
                    );
                }
                rt.frame(0.016);
            }
        }
        if step["cancel"] == true || step["refused"] == true {
            settle_slides(&mut rt);
            assert_tops(&rt, &rest, "every row goes back");
        }
        let notice = step["notice"].as_str();
        if let Some(notice) = notice {
            wait_until(&mut rt, |rt| {
                rt.accessibility_tree()
                    .nodes
                    .iter()
                    .any(|(_, node)| node.label().is_some_and(|label| label.contains(notice)))
            });
        }
        wait_for(&mut rt, |s| same(s, step));
        if step["cancel"] != true && notice.is_none() {
            settle_slides(&mut rt);
            let landed = drawn_tops(&rt);
            for (key, top) in preview.iter().filter(|(key, _)| **key != row_key) {
                assert!(
                    (landed[key] - top).abs() < 0.5,
                    "{key} jumped on the drop of {id}"
                );
            }
        }
        if step["muted"] == true {
            click(&mut rt, "muted-networks");
        }
        if step["folded"] == true {
            click(&mut rt, "pinnedClosed");
        }
        if scroll {
            rt.set_viewport((1280., 800.), 1.);
        }
        assert_eq!(rt.state.chat.active, active, "a drag opens nothing");
        before = shown(&rt.state);
    }
    advance_fixture();
    advance_fixture();
    wait_for(&mut rt, |s| {
        same(s, &web["older"]) && s.chat.sidebar.arrange.is_none()
    });
    rt.settle_all();
    rt.frame(0.016);
    room_menu(&mut rt, 9);
    let menu = menu_labels(&rt, "room-action-");
    assert!(items(&menu).contains(&json!("Move down")));
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    let (x, y) = rt.find("room-9").unwrap();
    rt.pointer_move(x, y);
    rt.pointer_down(x, y);
    rt.pointer_move(x, y - 50.);
    rt.frame(0.016);
    assert!(
        !rt.state.room_drag.is_active(),
        "an older server offers no drag"
    );
    rt.pointer_up(x, y - 50.);
    rt.frame(0.016);
    assert!(same(&rt.state, &web["older"]));
    click(&mut rt, "room-9");
    wait_for(&mut rt, |s| s.chat.active == Some(9));
}

#[test]
#[ignore = "web/e2e/activity.mjs moves and sorts one list at a time"]
fn list_orders() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    rt.state.settings["theme"] = json!("meridian");
    let shown = |s: &Window| {
        let sidebar = &s.chat.sidebar;
        let names = |rooms: &[usize]| -> Vec<String> {
            let name = |index: &usize| s.chat.channels[*index].name.clone();
            rooms.iter().map(name).collect()
        };
        let network = |id| names(&sidebar.section(id).unwrap().rooms);
        json!({"north":network(1),"south":network(2),"direct":names(&sidebar.direct)})
    };
    let painted = |rt: &mut Runtime<Window>, ids: &[u64]| {
        rt.settle_all();
        rt.frame(0.016);
        let rows: Vec<_> = ids
            .iter()
            .map(|id| rt.find(&format!("room-{id}")).unwrap().1)
            .collect();
        assert!(rows.is_sorted_by(|a, b| a < b), "{rows:?}");
    };
    let menu = |rt: &mut Runtime<Window>, control: &str, prefix: &str| {
        rt.update(|_, tx| tx.focus(control, true));
        rt.frame(0.016);
        keyboard_menu(rt);
        menu_labels(rt, prefix)
    };
    let asked = |rt: &mut Runtime<Window>, expected: &Value| {
        rt.settle_all();
        rt.frame(0.016);
        assert_focused(rt, "cancel-reset");
        for width in [1280., 390.] {
            rt.set_viewport((width, 800.), 1.);
            rt.settle_all();
            rt.frame(0.016);
            let expected = &expected[(width as u32).to_string()];
            let elements = rt.elements();
            let find = |key: &str| {
                let mut shown = elements.iter().filter(|e| !e.exiting);
                shown.find(|e| e.key.as_deref() == Some(key)).unwrap()
            };
            assert_eq!(find("reset-order").role, "alertdialog");
            for (key, text) in [("alert-title", "title"), ("alert-warning", "warning")] {
                assert_eq!(find(key).text.as_deref(), expected[text].as_str());
            }
            for (i, key) in ["cancel-reset", "confirm-reset"].iter().enumerate() {
                assert_eq!(find(key).label.as_deref(), expected["buttons"][i].as_str());
            }
            compare_boxes(rt, &elements, &expected["boxes"], width);
        }
        rt.set_viewport((1280., 800.), 1.);
        rt.settle_all();
        rt.frame(0.016);
    };

    wait_until(&mut rt, |rt| {
        rt.find("room-3").is_some() && !rt.state.chat.lines.is_empty()
    });
    assert_eq!(shown(&rt.state), web["initial"]);
    rt.settle_all();
    rt.frame(0.016);
    compare_boxes(&rt, &rt.elements(), &web["heading"], 1280.);
    click(&mut rt, "composer");
    rt.key(Key::Text("kept while sorting".into()).into());
    rt.frame(0.016);

    click(&mut rt, "fold-1");
    rt.settle_all();
    rt.frame(0.016);
    assert!(rt.find("room-11").is_none());
    let labels = menu(&mut rt, "room-5", "room-action-");
    assert_eq!(labels, web["channelMenu"]);
    click(&mut rt, "room-action-Up");
    wait_for(&mut rt, |s| shown(s) == web["moved"]);
    painted(&mut rt, &[5, 3]);
    assert_focused(&rt, "room-5");
    click(&mut rt, "fold-1");
    painted(&mut rt, &[5, 11, 3]);

    let labels = menu(&mut rt, "network-1", "network-action-");
    assert_eq!(labels, web["networkLabels"]);
    click(&mut rt, "network-action-Reset");
    asked(&mut rt, &web["channels"]);
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert!(rt.state.overlay.is_none());
    assert_focused(&rt, "network-1");
    assert_eq!(shown(&rt.state), web["moved"]);
    click(&mut rt, "manage-1-trigger");
    click(&mut rt, "network-action-Reset");
    click(&mut rt, "confirm-reset");
    wait_for(&mut rt, |s| {
        s.overlay.is_none() && shown(s) == web["sortedChannels"]
    });
    painted(&mut rt, &[11, 5, 3]);
    assert_focused(&rt, "manage-1-trigger");

    let labels = menu(&mut rt, "directClosed", "direct-action-");
    assert_eq!(labels, web["directLabels"]);
    click(&mut rt, "direct-action-Reset");
    asked(&mut rt, &web["chats"]);
    click(&mut rt, "cancel-reset");
    assert!(rt.state.overlay.is_none());
    assert_focused(&rt, "directClosed");
    assert_eq!(shown(&rt.state), web["sortedChannels"]);
    click(&mut rt, "manage-direct-trigger");
    click(&mut rt, "direct-action-Reset");
    click(&mut rt, "confirm-reset");
    wait_for(&mut rt, |s| {
        s.overlay.is_none() && shown(s) == web["sortedDirect"]
    });
    painted(&mut rt, &[9, 8]);
    assert_focused(&rt, "manage-direct-trigger");
    menu(&mut rt, "room-8", "room-action-");
    click(&mut rt, "room-action-Up");
    wait_for(&mut rt, |s| shown(s) == web["movedAgain"]);
    painted(&mut rt, &[8, 9]);
    assert_focused(&rt, "room-8");

    menu(&mut rt, "network-2", "network-action-");
    click(&mut rt, "network-action-Reset");
    click(&mut rt, "confirm-reset");
    wait_for(&mut rt, |s| !s.form.error.is_empty());
    rt.frame(0.016);
    let alert = rt.elements().into_iter().find(|e| e.role == "alert");
    assert_eq!(alert.unwrap().text.as_deref(), web["refusal"].as_str());
    assert_eq!(shown(&rt.state), web["movedAgain"]);
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert!(rt.state.overlay.is_none() && rt.state.form.error.is_empty());

    let unread = |s: &Window| {
        let mut rooms = s.chat.channels.iter();
        rooms.find(|room| room.id == 9).unwrap().unread
    };
    advance_fixture();
    wait_for(&mut rt, |s| shown(s) == web["arrived"] && unread(s) == 1);
    painted(&mut rt, &[14, 11, 5, 3]);
    painted(&mut rt, &[8, 9, 15]);
    advance_fixture();
    advance_fixture();
    wait_for(&mut rt, |s| unread(s) == 0);
    assert_eq!(shown(&rt.state), web["arrived"]);
    let pins = &rt.state.chat.sidebar.pinned;
    let pins: Vec<_> = pins
        .iter()
        .map(|index| rt.state.chat.channels[*index].id)
        .collect();
    assert_eq!(pins, [16]);
    advance_fixture();
    wait_for(&mut rt, |s| s.chat.sidebar.direct.is_empty());
    assert!(rt.find("directClosed").is_none());
    click(&mut rt, "manage-direct-trigger");
    click(&mut rt, "direct-action-Reset");
    asked(&mut rt, &web["chats"]);
    click(&mut rt, "cancel-reset");
    assert_focused(&rt, "manage-direct-trigger");
    assert_eq!(rt.state.draft.text, "kept while sorting");
}

fn settle(rt: &mut Runtime<Window>) {
    rt.settle_all();
    rt.frame(0.016);
}

fn compare_chats(rt: &mut Runtime<Window>, expected: &Value, width: f32) {
    rt.update(|_, tx| tx.scroll_to_instant("drawer", 0., 0.));
    settle(rt);
    let panel = rt.state.direct_chats().unwrap();
    assert_eq!(panel.title, string(&expected["title"]));
    assert_eq!(panel.result, string(&expected["result"]));
    let elements = rt.elements();
    let shown = |key: &str| {
        let mut shown = elements.iter().filter(|e| !e.exiting);
        shown.find(|e| e.key.as_deref() == Some(key))
    };
    assert_eq!(
        shown("chats-hint").unwrap().text.as_deref(),
        expected["hint"].as_str()
    );
    assert_eq!(
        shown("chats-result").and_then(|e| e.text.as_deref()),
        expected["result"].as_str().filter(|text| !text.is_empty())
    );
    for (key, button) in [
        ("choose-read-chats", "all"),
        ("clear-chats", "clear"),
        ("close-chats", "action"),
    ] {
        let control = shown(key).unwrap();
        assert_eq!(control.label.as_deref(), expected[button]["label"].as_str());
        assert_eq!(control.disabled, expected[button]["disabled"], "{key}");
    }
    assert_eq!(panel.find, string(&expected["find"]));
    let notes: Vec<_> = ["chats-hidden", "chats-none"]
        .into_iter()
        .filter_map(|key| shown(key)?.text.as_deref())
        .collect();
    assert_eq!(json!(notes), expected["notes"]);
    let mut boxes = expected["boxes"].clone();
    let networks = items(&expected["networks"]);
    let choices = panel.networks.map(|networks| networks.choices);
    let choices = choices.unwrap_or_default();
    assert_eq!(choices.len(), networks.len());
    for (index, (choice, expected)) in choices.iter().zip(networks).enumerate() {
        let id = choice.id.map(|id| id.to_string()).unwrap_or_default();
        let key = format!("chats-network-{id}");
        let option = shown(&key).unwrap();
        assert_eq!(option.role, "radio");
        assert_eq!(
            json!({"label":option.label,"checked":option.fill == theme::selection()}),
            *expected
        );
        let bounds = boxes.as_object_mut().unwrap();
        let bounds = bounds.remove(&format!("network-{index}"));
        boxes[key] = bounds.unwrap();
    }
    let rows = items(&expected["rows"]);
    assert_eq!(panel.rows.len(), rows.len());
    for (index, (chat, expected)) in panel.rows.iter().zip(rows).enumerate() {
        let filled = |parts: [&str; 2]| {
            parts
                .map(str::to_owned)
                .into_iter()
                .filter(|p| !p.is_empty())
        };
        let origin = filled([&chat.network, &chat.activity]).collect::<Vec<_>>();
        let detail: Vec<_> = filled([&origin.join(" · "), &chat.detail]).collect();
        let key = format!("chat-choice-{}", chat.id);
        let row = shown(&key).unwrap();
        assert_eq!(row.role, "checkbox");
        assert_eq!(
            json!({"name":chat.name,"detail":detail,"checked":chat.checked,"disabled":row.disabled}),
            *expected
        );
        let bounds = boxes
            .as_object_mut()
            .unwrap()
            .remove(&format!("row-{index}"));
        boxes[key] = bounds.unwrap();
    }
    compare_boxes(rt, &elements, &boxes, width);
}

fn compare_close_prompt(rt: &mut Runtime<Window>, expected: &Value, width: f32) {
    settle(rt);
    let elements = rt.elements();
    let shown = |key: &str| {
        let mut shown = elements.iter().filter(|e| !e.exiting);
        shown.find(|e| e.key.as_deref() == Some(key)).unwrap()
    };
    assert_eq!(shown("close-chats-prompt").role, "alertdialog");
    for (key, text) in [
        ("alert-title", "title"),
        ("alert-warning", "warning"),
        ("close-chats-counts", "counts"),
    ] {
        assert_eq!(shown(key).text.as_deref(), expected[text].as_str());
    }
    for (index, key) in ["cancel-close-chats", "confirm-close-chats"]
        .iter()
        .enumerate()
    {
        assert_eq!(
            shown(key).label.as_deref(),
            expected["buttons"][index].as_str()
        );
    }
    let consent = elements
        .iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some("close-drafts"));
    assert_eq!(
        json!(consent.map(|check| json!({"label":check.label,"checked":shown("mark-close-drafts").fill == theme::blue()}))),
        expected["drafts"]
    );
    assert_eq!(shown("confirm-close-chats").disabled, expected["blocked"]);
    compare_boxes(rt, &elements, &expected["boxes"], width);
}

#[test]
#[ignore = "web/e2e/activity.mjs serves the chats, the refusals and the lost answer"]
fn manage_chats() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    rt.state.settings["theme"] = json!("meridian");
    let chosen = |s: &Window| s.direct_chats().unwrap();
    let id = |s: &Window, name: &str| {
        let mut rooms = s.chat.channels.iter();
        rooms.find(|room| room.name == name).unwrap().id
    };
    let choice = |s: &Window, name: &str| format!("chat-choice-{}", id(s, name));

    wait_until(&mut rt, |rt| {
        rt.find("room-8").is_some() && !rt.state.chat.lines.is_empty()
    });
    click(&mut rt, "room-8");
    wait_for(&mut rt, |s| s.chat.active == Some(8) && !s.chat.loading);
    click(&mut rt, "composer");
    rt.key(Key::Text("kept while closing".into()).into());
    rt.frame(0.016);
    click(&mut rt, "room-9");
    wait_for(&mut rt, |s| s.chat.active == Some(9) && !s.chat.loading);
    click(&mut rt, "manage-direct-trigger");
    assert_eq!(menu_labels(&rt, "direct-action-")[0], web["entry"]);
    click(&mut rt, "direct-action-Manage");
    assert_eq!(rt.state.screen, Screen::Chats);
    for width in [390., 1280.] {
        rt.set_viewport((width, 800.), 1.);
        compare_chats(&mut rt, &web["initial"][(width as u32).to_string()], width);
    }

    let press = |rt: &mut Runtime<Window>, name: &str| {
        let key = choice(&rt.state, name);
        rt.update(|_, tx| tx.focus(key, true));
        rt.frame(0.016);
        rt.key(Key::Text(" ".into()).into());
        rt.frame(0.016);
    };
    press(&mut rt, "fir");
    assert_eq!(chosen(&rt.state).clear.rooms, [id(&rt.state, "fir")]);
    click(&mut rt, "clear-chats");
    assert!(chosen(&rt.state).disabled);
    click(&mut rt, "choose-read-chats");
    press(&mut rt, "ash");
    press(&mut rt, "alder");
    compare_chats(&mut rt, &web["selected"], 1280.);

    click(&mut rt, "close-chats");
    settle(&mut rt);
    assert_focused(&rt, "cancel-close-chats");
    for width in [390., 1280.] {
        rt.set_viewport((width, 800.), 1.);
        compare_close_prompt(&mut rt, &web["asked"][(width as u32).to_string()], width);
    }
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert!(rt.state.overlay.is_none());
    assert_focused(&rt, "close-chats");
    compare_chats(&mut rt, &web["selected"], 1280.);
    click(&mut rt, "close-chats");
    advance_fixture();
    let unread = |s: &Window| {
        let elm = id(s, "elm");
        let mut rooms = s.chat.channels.iter();
        rooms.find(|room| room.id == elm).unwrap().unread
    };
    wait_for(&mut rt, |s| unread(s) == 1);
    compare_close_prompt(&mut rt, &web["changed"], 1280.);
    click(&mut rt, "confirm-close-chats");
    wait_for(&mut rt, |s| {
        let panel = chosen(s);
        !panel.result.is_empty() && !panel.rows.iter().any(|chat| chat.name == "fir")
    });
    for width in [390., 1280.] {
        rt.set_viewport((width, 800.), 1.);
        compare_chats(&mut rt, &web["closed"][(width as u32).to_string()], width);
    }
    assert_eq!(unread(&rt.state), 1);
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::None);

    rt.key(Key::Command('k').into());
    rt.frame(0.016);
    rt.key(Key::Text("private chats".into()).into());
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::Chats);
    assert_eq!(string(&web["jump"]), layout::TOOL_MANAGEDIRECT);
    assert!(chosen(&rt.state).result.is_empty());
    click(&mut rt, "choose-read-chats");
    click(&mut rt, "close-chats");
    click(&mut rt, "confirm-close-chats");
    wait_for(&mut rt, |s| !chosen(s).result.is_empty());
    compare_chats(&mut rt, &web["retried"], 1280.);
    advance_fixture();
    advance_fixture();
    wait_for(&mut rt, |s| s.screen == Screen::None);
    settle(&mut rt);
    click(&mut rt, "manage-direct-trigger");
    assert_eq!(menu_labels(&rt, "direct-action-"), web["older"]);
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    click(&mut rt, "room-8");
    wait_for(&mut rt, |s| {
        s.chat.active == Some(8) && s.draft.text == "kept while closing"
    });
}

#[test]
#[ignore = "web/e2e/activity.mjs serves two networks and checks the chats that close"]
fn filter_chats() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    rt.state.settings["theme"] = json!("meridian");
    let compare_widths = |rt: &mut Runtime<Window>, expected: &Value| {
        for width in [390., 1280.] {
            rt.set_viewport((width, 800.), 1.);
            compare_chats(rt, &expected[(width as u32).to_string()], width);
        }
    };
    let write = |rt: &mut Runtime<Window>, text: &str| {
        rt.key(Key::Text(text.into()).into());
        rt.frame(0.016);
    };
    let filter = |rt: &mut Runtime<Window>, text: &str| {
        click(rt, "chats-filter");
        rt.key(Key::Command('a').into());
        rt.key(Key::Backspace.into());
        rt.frame(0.016);
        if !text.is_empty() {
            write(rt, text);
        }
    };
    let pick = |rt: &mut Runtime<Window>, room: u64| {
        let key = format!("chat-choice-{room}");
        rt.update(|_, tx| tx.focus(key, true));
        rt.frame(0.016);
        write(rt, " ");
    };
    wait_until(&mut rt, |rt| {
        rt.find("room-15").is_some() && !rt.state.chat.lines.is_empty()
    });
    click(&mut rt, "room-15");
    wait_for(&mut rt, |s| s.chat.active == Some(15) && !s.chat.loading);
    click(&mut rt, "composer");
    write(&mut rt, "kept for oak");
    click(&mut rt, "room-16");
    wait_for(&mut rt, |s| s.chat.active == Some(16) && !s.chat.loading);
    click(&mut rt, "manage-direct-trigger");
    click(&mut rt, "direct-action-Manage");
    compare_widths(&mut rt, &web["everything"]);

    click(&mut rt, "chats-filter");
    write(&mut rt, "fio");
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert_focused(&rt, "chats-filter");
    assert!(rt.state.overlay.is_none());
    compare_chats(&mut rt, &web["duplicates"], 1280.);
    click(&mut rt, "chats-network-2");
    pick(&mut rt, 9);
    compare_chats(&mut rt, &web["south"], 1280.);
    filter(&mut rt, "zzz");
    compare_widths(&mut rt, &web["none"]);
    click(&mut rt, "chats-network-");
    filter(&mut rt, "fi");
    click(&mut rt, "choose-read-chats");
    compare_chats(&mut rt, &web["added"], 1280.);
    filter(&mut rt, "");
    for room in [10, 13, 14, 15, 16] {
        pick(&mut rt, room);
    }
    compare_widths(&mut rt, &web["exceptions"]);
    advance_fixture();
    let late = string(&web["arrived"]["rows"][3]["detail"][0]).to_owned();
    wait_for(&mut rt, |s| {
        let panel = s.direct_chats().unwrap();
        let chat = panel.rows.iter().find(|chat| chat.id == 9).unwrap();
        late.ends_with(&chat.activity)
    });
    compare_chats(&mut rt, &web["arrived"], 1280.);

    click(&mut rt, "close-chats");
    settle(&mut rt);
    assert_focused(&rt, "cancel-close-chats");
    for width in [390., 1280.] {
        rt.set_viewport((width, 800.), 1.);
        compare_close_prompt(&mut rt, &web["asked"][(width as u32).to_string()], width);
    }
    click(&mut rt, "confirm-close-chats");
    assert!(rt.state.overlay.is_some());
    click(&mut rt, "close-drafts");
    compare_close_prompt(&mut rt, &web["accepted"], 1280.);
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert!(rt.state.overlay.is_none());
    assert_focused(&rt, "close-chats");
    click(&mut rt, "close-chats");
    compare_close_prompt(&mut rt, &web["asked"]["1280"], 1280.);
    click(&mut rt, "close-drafts");
    click(&mut rt, "confirm-close-chats");
    wait_for(&mut rt, |s| {
        let panel = s.direct_chats().unwrap();
        !panel.result.is_empty() && !panel.rows.iter().any(|chat| chat.id == 16)
    });
    compare_widths(&mut rt, &web["closed"]);
    let name = rt.state.chat.active.and_then(|id| {
        let mut rooms = rt.state.chat.channels.iter();
        rooms.find(|room| room.id == id)
    });
    assert_eq!(name.map(|room| json!(room.name)), Some(web["next"].clone()));
    advance_fixture();
    wait_for(&mut rt, |s| {
        let panel = s.direct_chats().unwrap();
        panel.rows.iter().any(|chat| chat.id == 15)
    });
    compare_chats(&mut rt, &web["reopened"], 1280.);
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    click(&mut rt, "room-15");
    wait_for(&mut rt, |s| {
        let kept = s.chat.lines.iter().any(|line| line.id == 45);
        s.chat.active == Some(15) && s.draft.text == "kept for oak" && kept
    });
}
