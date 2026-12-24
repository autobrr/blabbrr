use super::*;
use blabbrr_core::Link;
use rune::{Env, Runtime};
use std::time::{Duration, Instant};
mod appearance_offer;
mod appearance_sharing;
mod autobrr;
mod background;
mod conversations;
mod direct;
mod emoji;
mod fonts;
mod gifs;
mod newer;
mod passwords;
mod provider;
mod sidebar;
mod storage;
mod strip;
mod transfers;
mod versions;

fn focused_window(size: (f32, f32)) -> Runtime<Window> {
    let mut rt = app().headless_runtime(size, Env::new(true, 1.));
    rt.window_focus(true);
    rt
}

fn put_on(rt: &mut Runtime<Window>, look: Value) {
    let mode = match look["light"].as_bool() {
        Some(true) => "light",
        Some(false) => "dark",
        None => "system",
    };
    let size = look["size"].as_u64().unwrap_or(layout::DEFAULT_SIZE) as usize;
    rt.state.wear(json!({
        "theme": look["theme"], "mode": mode, "variations": look["variations"],
        "font": look["chatFont"].as_str().unwrap_or("theme"), "size": layout::SIZE_IDS[size],
    }));
    rt.state.look = look;
    rt.state.version += 1;
}

#[track_caller]
fn wait_for(rt: &mut Runtime<Window>, condition: impl Fn(&Window) -> bool) {
    wait_until(rt, |rt| condition(&rt.state))
}

#[track_caller]
fn wait_until(rt: &mut Runtime<Window>, condition: impl Fn(&Runtime<Window>) -> bool) {
    let until = Instant::now() + Duration::from_secs(12);
    loop {
        rt.frame(1.0 / 60.0);
        if condition(rt) {
            return;
        }
        assert!(
            Instant::now() < until,
            "demo timed out in {:?}, has newer {}, away {}, {:?}, {} rows, loading {}, history failed {}, notice {}, form error {}",
            rt.state
                .chat
                .channel()
                .map(|c| (&c.name, c.read_up_to, c.newest)),
            rt.state.chat.has_newer,
            rt.state.away,
            rt.state.chat.link,
            rt.state.chat.lines.len(),
            rt.state.chat.loading,
            rt.state.chat.history.failed(),
            rt.state.chat.problem,
            rt.state.form.error
        );
        std::thread::sleep(Duration::from_millis(10));
    }
}

fn visible(rt: &Runtime<Window>) -> Vec<(String, f32)> {
    rt.state
        .chat
        .lines
        .iter()
        .filter_map(|m| {
            let key = format!("msg-{}", m.id);
            let (_, y) = rt.find(&key)?;
            (130.0..600.0).contains(&y).then_some((key, y))
        })
        .collect()
}

#[test]
#[ignore = "make rune-check starts the local IRC simulator"]
fn chat_with_the_demo() {
    #[cfg(target_os = "macos")]
    assert!(
        rune_notify::available(),
        "Run Rune inside the macOS app bundle"
    );
    let mut rt = focused_window((1040.0, 760.0));
    wait_for(&mut rt, |s| s.chat.synced);
    for (key, screen) in [
        ('k', Screen::Jump),
        ('f', Screen::Search),
        (',', Screen::Settings),
    ] {
        rt.update(|_, tx| tx.blur());
        rt.frame(0.016);
        assert!(!rt.elements().iter().any(|el| el.focused));
        for (alt, shift) in [(true, false), (false, true)] {
            rt.key(KeyEvent {
                key: Key::Command(key),
                mods: rune::Mods {
                    cmd: true,
                    alt,
                    shift,
                    ..Default::default()
                },
            });
            rt.frame(0.016);
            assert_eq!(rt.state.screen, Screen::None);
        }
        rt.key(Key::Command(key).into());
        rt.frame(0.016);
        assert_eq!(
            rt.state.screen, screen,
            "Shortcut {key} before clicking a room"
        );
        if screen != Screen::Settings {
            assert!(
                rt.elements()
                    .iter()
                    .any(|e| e.focused && e.key.as_deref() == Some("filter"))
            );
        }
        rt.key(
            if screen == Screen::Search {
                Key::Escape
            } else {
                Key::Command(key)
            }
            .into(),
        );
        rt.frame(0.016);
        assert_eq!(rt.state.screen, Screen::None);
    }
    assert_eq!(
        rt.chrome_insets(),
        rune::ChromeInsets::default(),
        "Window controls must stay outside the chat layout"
    );
    let lounge = rt
        .state
        .chat
        .channels
        .iter()
        .find(|c| c.name == "#lounge")
        .unwrap()
        .id;
    if rt.state.chat.active != Some(lounge) {
        rt.click(&format!("room-{lounge}"));
    }
    wait_for(&mut rt, |s| {
        s.chat.active == Some(lounge) && s.chat.lines.len() >= 100
    });
    assert_eq!(rt.state.chat.channel().unwrap().name, "#lounge");
    assert_eq!(rt.scroll_at_bottom("timeline"), Some(true));
    let lounge = rt.state.chat.active.unwrap();
    let help = rt
        .state
        .chat
        .channels
        .iter()
        .find(|c| c.name == "#help")
        .unwrap()
        .id;
    rt.click("composer");
    rt.key(Key::Text("Hei 🦀 世界".into()).into());
    rt.frame(0.016);
    for (key, target) in [('k', Screen::Jump), ('f', Screen::Search)] {
        assert!(rt.state.draft.focused);
        rt.key(Key::Command(key).into());
        rt.frame(0.016);
        assert_eq!(rt.state.screen, target);
        rt.key(Key::Escape.into());
        rt.frame(0.016);
    }
    assert_eq!(rt.state.draft.text, "Hei 🦀 世界");
    rt.click(&format!("room-{help}"));
    wait_for(&mut rt, |s| {
        s.chat.active == Some(help) && s.chat.lines.len() >= 100
    });
    assert!(rt.state.draft.text.is_empty());
    assert!(rt.state.chat.lines.iter().all(|m| m.buffer == help));
    rt.click(&format!("room-{lounge}"));
    wait_for(&mut rt, |s| {
        s.chat.active == Some(lounge) && s.chat.lines.len() >= 100
    });
    assert_eq!(rt.state.draft.text, "Hei 🦀 世界");
    let previous = rt.state.chat.lines.last().unwrap().id;
    rt.click("composer");
    rt.key(Key::Enter.into());
    wait_for(&mut rt, |s| {
        s.chat.pending.is_empty()
            && s.chat
                .lines
                .iter()
                .any(|m| m.id > previous && m.text == "Hei 🦀 世界")
    });
    assert!(rt.state.draft.text.is_empty());

    rt.settle_all();
    rt.frame(0.016);
    let top = rt.state.timeline_top;
    let bottom = top + rt.state.timeline_height;
    let elements = rt.elements();
    let mut messages: Vec<_> = elements
        .iter()
        .filter(|e| {
            let [_, y, _, h] = e.rect;
            !e.exiting
                && e.key.as_deref().is_some_and(|key| key.starts_with("text-"))
                && y >= top
                && y + h <= bottom
                && e.text.as_deref().is_some_and(|text| !text.is_empty())
        })
        .collect();
    messages.sort_by(|a, b| a.rect[1].total_cmp(&b.rect[1]));
    let [first, middle, last, ..] = messages.as_slice() else {
        panic!("need three visible messages to select across rows");
    };
    let [x, y, _, _] = first.rect;
    let [end, line, width, height] = last.rect;
    rt.pointer_down(x + 1., y + 5.);
    rt.pointer_move(end + width - 1., line + height - 5.);
    rt.pointer_up(end + width - 1., line + height - 5.);
    rt.frame(0.016);
    let copied = rt.selected_text().expect("drag selects a transcript");
    assert!(copied.lines().count() >= 3, "{copied:?}");
    assert!(
        copied.contains(middle.text.as_deref().unwrap()),
        "{copied:?}"
    );

    rt.key(KeyEvent {
        key: Key::Command('c'),
        mods: rune::Mods {
            cmd: true,
            ..Default::default()
        },
    });
    rt.frame(0.016);
    let write = rt.take_copy_request().expect("copy the transcript");
    let transcript = write.content().text();
    assert!(transcript.lines().count() >= 3, "{transcript:?}");
    assert!(
        transcript.contains(middle.text.as_deref().unwrap()),
        "{transcript:?}"
    );

    let first = rt.state.chat.lines.first().unwrap().id;
    for _ in 0..8 {
        rt.key(Key::PageUp.into());
        rt.frame(0.016);
        if rt.state.chat.loading {
            break;
        }
    }
    assert!(rt.state.away);
    let (anchor, y) = visible(&rt)[3].clone();
    wait_for(&mut rt, |s| s.chat.lines.first().unwrap().id < first);
    let after_page = rt.find(&anchor).expect("anchor after prepend").1;
    assert!(
        (after_page - y).abs() <= 1.0,
        "paging moved {anchor} from {y} to {after_page}"
    );
    let unseen = rt.state.chat.unseen;
    wait_for(&mut rt, |s| s.chat.unseen > unseen);
    let after_live = rt.find(&anchor).expect("anchor after new line").1;
    assert!(
        (after_live - y).abs() <= 1.0,
        "live line moved {anchor} from {y} to {after_live}"
    );
    assert_eq!(
        rt.state
            .chat
            .lines
            .iter()
            .filter(|m| m.id > previous && m.text == "Hei 🦀 世界")
            .count(),
        1
    );
    for position in [None, Some(160.)] {
        if let Some(offset) = position {
            rt.update(|_, tx| tx.scroll_key_to(&anchor, offset));
            rt.frame(0.016);
        }
        let expected = if position.is_none() {
            y
        } else {
            rt.find(&anchor).unwrap().1
        };
        click(&mut rt, &format!("room-{help}"));
        click(&mut rt, &format!("room-{lounge}"));
        rt.settle_all();
        rt.frame(0.016);
        let after = rt
            .find(&anchor)
            .expect("anchor after returning to the room")
            .1;
        assert!(
            (after - expected).abs() <= 1.0,
            "switching rooms moved {anchor} from {expected} to {after}"
        );
    }
    rt.click("jump");
    wait_for(&mut rt, |s| !s.away);
    assert_eq!(rt.scroll_at_bottom("timeline"), Some(true));
    assert_eq!(rt.state.chat.unseen, 0);
    wait_for(&mut rt, |s| {
        matches!(s.chat.roster.state, RosterState::Ready { .. })
            && !s.chat.people("").rows.is_empty()
    });
    inspect_client(&mut rt);
}

fn click(rt: &mut Runtime<Window>, key: &str) {
    assert!(
        rt.find(key).is_some(),
        "missing {key} in {:?}",
        rt.state.screen
    );
    rt.click(key);
    rt.frame(0.016);
}

fn choose_reply(rt: &mut Runtime<Window>, key: Key) {
    rt.key(KeyEvent {
        key,
        mods: rune::Mods::CMD,
    });
    rt.frame(0.016);
}

fn settled(rt: &mut Runtime<Window>) {
    wait_for(rt, |s| s.form.busy.is_none());
    assert!(rt.state.form.error.is_empty(), "{}", rt.state.form.error);
}

fn named_control<'a>(
    elements: &'a [rune::ElementInfo],
    key: &str,
    role: &str,
    expected: &Value,
) -> &'a rune::ElementInfo {
    let element = elements
        .iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some(key))
        .unwrap_or_else(|| panic!("missing {key}"));
    assert_eq!(element.role, role, "role of {key}");
    assert_eq!(
        element.label.as_deref(),
        Some(expected.as_str().unwrap()),
        "label of {key}"
    );
    element
}

fn compare_radios(elements: &[rune::ElementInfo], key: &str, label: &Value, selected: &Value) {
    let group = named_control(elements, key, "radiogroup", label);
    let active: Vec<_> = elements
        .iter()
        .filter(|e| {
            !e.exiting && e.path.starts_with(&group.path) && e.role == "radio" && e.item_selected
        })
        .map(|e| e.label.as_deref().unwrap())
        .collect();
    assert_eq!(json!(active), json!([selected]), "selection in {key}");
}

#[track_caller]
fn measured_cases<'a, K: std::fmt::Debug + PartialEq>(
    web: &'a Value,
    expected: &[K],
    key: impl Fn(&Value) -> K,
) -> &'a [Value] {
    let views = web
        .as_array()
        .expect("Expected a browser measurement array");
    assert!(!expected.is_empty());
    assert_eq!(
        views.iter().map(key).collect::<Vec<_>>(),
        expected,
        "Incomplete browser measurements"
    );
    views
}

#[track_caller]
fn at_widths<'a>(web: &'a Value, widths: &[u64]) -> &'a [Value] {
    measured_cases(web, widths, |v| v["width"].as_u64().unwrap())
}

fn compare_outline(rt: &Runtime<Window>, key: &str, rect: [f32; 4], style: &Value) {
    let radii: [f32; 4] = serde_json::from_value(style["corners"].clone()).unwrap();
    let sides: [f32; 4] = serde_json::from_value(style["sides"].clone()).unwrap();
    assert!(
        rt.instances().iter().any(|paint| {
            paint
                .rect
                .iter()
                .zip(rect)
                .all(|(a, b)| (a - b).abs() <= 1.)
                && paint.radii == radii
                && (paint.uv == sides || [paint.params[0]; 4] == sides)
        }),
        "{key} should have corners {radii:?} and borders {sides:?} at {:?}",
        rect
    );
}

fn compare_controls(rt: &Runtime<Window>, keys: &[&str], web: &Value) {
    let elements = rt.elements();
    assert_eq!(keys.len(), items(web).len());
    for (key, style) in keys.iter().copied().zip(items(web)) {
        let control = elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap_or_else(|| panic!("missing {key}"));
        let label = elements
            .iter()
            .find(|e| !e.exiting && e.path.starts_with(&control.path) && e.text.is_some())
            .unwrap();
        let font = label.text_style.as_ref().unwrap();
        for (name, actual) in [
            ("height", control.rect[3]),
            ("size", font.size),
            ("line", font.line_height),
            ("weight", font.weight),
        ] {
            let expected = style[name].as_f64().unwrap() as f32;
            assert!(
                (actual - expected).abs() < 0.1,
                "{key} {name} Rune {actual} Chromium {expected}"
            );
        }
        if !style["border"].is_null() {
            compare_ink(control.border_color.unwrap(), &style["border"], key);
        }
        if !style["border"].is_null() || style["fill"][3].as_f64().unwrap() > 0. {
            compare_outline(rt, key, control.rect, style);
        }
        compare_ink(control.fill, &style["fill"], key);
        compare_ink(label.text_color.unwrap(), &style["ink"], key);
    }
}

fn compare_dividers(rt: &Runtime<Window>, web: &Value) {
    let elements = rt.elements();
    for (key, sides) in web["dividers"].as_object().unwrap() {
        let panel = elements
            .iter()
            .find(|e| !e.exiting && e.key.as_ref() == Some(key))
            .unwrap();
        let expected: [f32; 4] = serde_json::from_value(sides.clone()).unwrap();
        assert!(panel.border_color.is_some(), "missing border on {key}");
        assert!(
            rt.instances().iter().any(|paint| {
                paint.uv == expected
                    && paint
                        .rect
                        .iter()
                        .zip(panel.rect)
                        .all(|(a, b)| (a - b).abs() <= 1.)
            }),
            "expected {key} at {:?} to paint {expected:?}",
            panel.rect
        );
    }
}

fn compare_boxes(rt: &Runtime<Window>, elements: &[rune::ElementInfo], boxes: &Value, width: f32) {
    let active = rt.state.chat.active.map(|id| format!("room-{id}"));
    let boxes = boxes.as_object().unwrap();
    assert!(!boxes.is_empty(), "Missing browser bounds at {width}px");
    for (key, expected) in boxes {
        let key = if key == "active-room" {
            active.as_ref().expect("chat layout needs an active room")
        } else {
            key
        };
        let rect = elements
            .iter()
            .find(|e| !e.exiting && e.key.as_ref() == Some(key))
            .map(|e| e.rect);
        if expected.is_null() {
            assert!(rect.is_none(), "{width}px: web hides {key}, Rune shows it");
            continue;
        }
        let native = rect.unwrap_or_else(|| panic!("{width}px: Rune is missing {key}"));
        let browser: [f32; 4] = serde_json::from_value(expected.clone()).unwrap();
        assert!(
            native
                .iter()
                .zip(browser)
                .enumerate()
                .all(|(axis, (a, b))| {
                    // The inline buttons size to the platform font.
                    let label_width = axis == 2 && key.starts_with("network-button-");
                    (a - b).abs() <= if label_width { 2. } else { 1.1 }
                }),
            "{width}px: {key} is {native:?} in Rune and {browser:?} on web. Use the shared layout in web/src/core/presentation/layout.ts"
        );
    }
}

fn theme_samples(web: &Value, accents: bool) -> &[Value] {
    let mut expected = std::collections::BTreeSet::new();
    for theme in theme::catalog() {
        let id = theme["id"].as_str().unwrap();
        let variations = items(&theme["variations"]);
        let modes = theme["swatch"].as_object().unwrap();
        assert!(!modes.is_empty(), "No color schemes for {id}");
        for mode in modes.keys() {
            if accents && !variations.is_empty() {
                for variation in variations {
                    let accent = variation["id"].as_str().unwrap();
                    assert!(expected.insert((id, mode.as_str(), Some(accent))));
                }
            } else {
                assert!(expected.insert((id, mode.as_str(), None)));
            }
        }
    }
    let samples = web.as_array().expect("Expected browser theme measurements");
    assert!(!samples.is_empty());
    for row in samples {
        let key = (
            row["id"].as_str().unwrap(),
            row["mode"].as_str().unwrap(),
            row["variation"].as_str(),
        );
        assert!(
            expected.remove(&key),
            "Duplicate or unexpected theme measurement {key:?}"
        );
    }
    assert!(
        expected.is_empty(),
        "Missing theme measurements {expected:?}"
    );
    samples
}

fn layout_samples(web: &Value) -> &[Value] {
    let wide = (layout::WIDE * 16.) as u64;
    let roomy = (layout::ROOMY * 16.) as u64;
    let mut expected = [1280, roomy, roomy - 1, 1040, wide, wide - 1, 720]
        .map(|width| (width, 800, layout::DEFAULT_SIZE))
        .to_vec();
    expected.extend(
        (0..layout::SIZES.len() as u64)
            .filter(|&size| size != layout::DEFAULT_SIZE)
            .map(|size| (1280, 800, size)),
    );
    measured_cases(web, &expected, |view| {
        let width = view["width"].as_u64().unwrap();
        let controls = [
            "sidebar",
            "conversation",
            "people-panel",
            "jump-to",
            "search",
            "mentions",
            "active-room",
            "add-network",
            "appearance",
            "settings",
            "channels",
            "find",
            "pings",
            "header",
            "attach",
            "composer",
            "send",
        ];
        let people = [
            "people-filter",
            "people-title",
            "close-people",
            "people-total",
            "people",
            "group-owner",
            "member-CopperComet",
        ];
        for key in controls
            .into_iter()
            .chain(people.into_iter().filter(|_| width >= roomy))
        {
            assert!(
                view["boxes"].get(key).is_some(),
                "Missing {key} bounds at {width}px"
            );
        }
        (
            width,
            view["height"].as_u64().unwrap(),
            view["size"].as_u64().unwrap(),
        )
    })
}

fn choose_size(rt: &mut Runtime<Window>, size: u64) {
    rt.key(Key::Command(',').into());
    rt.frame(0.016);
    click(rt, "section-Appearance");
    let option = format!("size-{size}");
    click(rt, &option);
    assert_eq!(rt.state.look["size"], size, "text size was not saved");
    assert!(
        rt.elements()
            .iter()
            .any(|e| !e.exiting && e.key.as_deref() == Some(&option) && e.item_selected),
        "{option} selected"
    );
    click(rt, "close");
    rt.settle_all();
    rt.frame(0.016);
}

fn compare_layout(rt: &mut Runtime<Window>) -> Value {
    let measured =
        env::var("BLABBRR__WEB_LAYOUT").expect("run make rune-check to measure the browser");
    let browser: Value = serde_json::from_slice(&std::fs::read(measured).unwrap()).unwrap();
    for web in layout_samples(&browser["layouts"]) {
        let width = web["width"].as_f64().unwrap() as f32;
        let height = web["height"].as_f64().unwrap() as f32;
        rt.set_viewport((width, height), 1.);
        rt.frame(0.016);
        let size = web["size"].as_u64().unwrap();
        if size != layout::DEFAULT_SIZE {
            choose_size(rt, size);
        }
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        compare_boxes(rt, &elements, &web["boxes"], width);
        let [x, _, message_width, _] = elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref().is_some_and(|key| key.starts_with("body-")))
            .expect("mounted message")
            .rect;
        let expected_width = web["messageWidth"].as_f64().unwrap() as f32;
        assert!(
            (message_width - expected_width).abs() <= 1.1,
            "{width}px: message width is {message_width} in Rune and {expected_width} on web. Keep hover actions out of the text column"
        );
        let line = elements
            .iter()
            .filter(|e| !e.exiting && e.key.as_deref().is_some_and(|key| key.starts_with("text-")))
            .map(|e| e.rect[3])
            .min_by(f32::total_cmp)
            .expect("mounted text");
        let expected_line = web["lineHeight"].as_f64().unwrap() as f32;
        assert!(
            (line - expected_line).abs() < 0.6,
            "{width}px: a line of text is {line} high in Rune and {expected_line} on web. Use the shared line height"
        );
        let start = web["messageStart"].as_f64().unwrap() as f32;
        assert!(
            (x - start).abs() <= 1.1,
            "{width}px: message starts at {x} in Rune and {start} on web. Check the timeline container breakpoint and columns"
        );
    }
    browser
}

fn compare_dialog(rt: &Runtime<Window>, dialogs: &Value, name: &str) {
    let web = &dialogs[name];
    let native = rt
        .elements()
        .into_iter()
        .find(|e| e.key.as_deref() == Some("panel-frame") && !e.exiting)
        .expect("Rune panel")
        .rect;
    for (i, key) in ["x", "y", "width", "height"].iter().enumerate() {
        let expected = web[*key].as_f64().unwrap() as f32;
        assert!(
            (native[i] - expected).abs() <= 1.1,
            "{name} {key} is {} in Rune, {expected} in Chromium. Use the shared panel geometry.",
            native[i]
        );
    }
}

fn compare_colors(rt: &mut Runtime<Window>, colors: &Value) {
    let before = rt.state.look.clone();
    rt.key(Key::Command('k').into());
    rt.frame(0.016);
    let room = format!("room-{}", rt.state.chat.active.unwrap());
    for web in theme_samples(colors, true) {
        let id = web["id"].as_str().unwrap();
        rt.state.look["theme"] = json!(id);
        rt.state.look["light"] = json!(web["mode"] == "light");
        rt.state.look["variations"][id] = web["variation"].clone();
        rt.state.version += 1;
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        let get = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap_or_else(|| panic!("missing {key} with {id}"))
        };
        let (index, chosen) = elements
            .iter()
            .filter(|e| !e.exiting && e.role == "option")
            .enumerate()
            .find(|(_, e)| e.item_selected)
            .unwrap();
        for (name, native) in [
            ("choiceRadius", chosen.radius),
            ("roomRadius", get(&room).radius),
            ("toolRadius", get("add-network").radius),
        ] {
            let expected = web[name].as_f64().unwrap() as f32;
            assert!(
                (native - expected).abs() < 0.01,
                "{id} {name}: Rune {native}, Chromium {expected}"
            );
        }
        for (name, native) in [
            ("chosen", chosen.fill),
            (
                "chosenText",
                get(&format!("jump-name-{index}")).text_color.unwrap(),
            ),
            ("brand", get("brand").text_color.unwrap()),
            ("caption", get("caption").text_color.unwrap()),
            ("sidebar", get("sidebar").fill),
            ("read", sidebar_colors().read),
            ("unread", sidebar_colors().unread),
            ("detail", sidebar_colors().detail),
            ("danger", danger_ink()),
            ("active", get(&room).fill),
            (
                "activeText",
                get(&format!("{room}-name")).text_color.unwrap(),
            ),
            ("border", get("composer-border").fill),
        ] {
            let [l, a, b]: [f32; 3] = serde_json::from_value(web[name].clone()).unwrap();
            let browser = Color::from_oklab([l, a, b, 1.]).to_oklab();
            let actual = native.to_oklab();
            assert!(
                actual
                    .iter()
                    .zip(browser)
                    .all(|(x, y)| (x - y).abs() < 0.002),
                "{id} {} {}: {name} is {actual:?} in Rune, {browser:?} in Chromium. Use the theme CSS colors.",
                web["mode"],
                web["variation"]
            );
        }
    }
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    put_on(rt, before);
}

fn menu_labels(rt: &Runtime<Window>, prefix: &str) -> Value {
    let labels: Vec<_> = rt
        .elements()
        .into_iter()
        .filter(|e| !e.exiting && e.key.as_deref().is_some_and(|k| k.starts_with(prefix)))
        .map(|e| e.label)
        .collect();
    json!(labels)
}

fn room_menu(rt: &mut Runtime<Window>, id: u64) -> Value {
    let (x, y) = rt
        .find(&format!("room-{id}"))
        .expect("sidebar conversation");
    rt.pointer_move(x, y);
    rt.frame(0.016);
    rt.secondary_down(x, y);
    rt.secondary_up(x, y);
    rt.frame(0.016);
    let actions: Vec<_> = rt
        .elements()
        .into_iter()
        .filter(|e| {
            !e.exiting
                && e.key
                    .as_deref()
                    .is_some_and(|k| k.starts_with("room-action-") && k != "room-action-Read")
        })
        .map(|e| e.label)
        .collect();
    json!(actions)
}

fn inspect_conversations(rt: &mut Runtime<Window>, web: &Value) {
    let active = rt.state.chat.active;
    let help = rt
        .state
        .chat
        .channels
        .iter()
        .find(|c| c.name == "#help")
        .unwrap()
        .id;
    assert_ne!(active, Some(help));
    assert_eq!(room_menu(rt, help), web["channel"]);
    click(rt, "room-action-Settings");
    wait_until(rt, |rt| rt.find("moderated").is_some());
    compare_dialog(rt, web, "dialog");
    assert_eq!(rt.state.screen, Screen::Modes(help));
    assert_eq!(rt.state.chat.active, active);
    let elements = rt.elements();
    let text = |key: &str| {
        elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .and_then(|e| e.text.as_deref())
    };
    assert_eq!(text("panel-title"), web["title"].as_str());
    assert_eq!(rt.state.form.get("topic"), web["topic"].as_str().unwrap());
    assert_eq!(rt.find("apply-topic").is_none(), web["locked"] == true);
    let toggles: Vec<_> = elements
        .iter()
        .filter(|e| !e.exiting && e.role == "checkbox")
        .map(|e| {
            let check = format!("check-{}", e.key.as_deref().unwrap());
            json!([e.label, e.disabled, text(&check) == Some("✓")])
        })
        .collect();
    assert_eq!(json!(toggles), web["switches"]);
    assert_eq!(
        json!([text("value-key"), text("value-limit")]),
        web["values"]
    );
    let lists: Vec<_> = elements
        .iter()
        .filter(|e| !e.exiting && e.key.as_deref().is_some_and(|k| k.starts_with("list-")))
        .map(|e| &e.label)
        .collect();
    assert_eq!(json!(lists), web["lists"]);
    assert!(rt.find("apply-key").is_none() && rt.find("apply-limit").is_none());
    click(rt, "close");
    for (choice, enabled) in [("Show", true), ("Hide", false)] {
        room_menu(rt, help);
        click(rt, &format!("room-action-{choice}"));
        wait_for(rt, |s| {
            s.chat
                .channels
                .iter()
                .any(|c| c.id == help && c.previews_shown == enabled)
        });
        assert_eq!(rt.state.chat.active, active);
        assert!(!rt.state.chat.channel().unwrap().previews_shown);
        assert!(rt.find("toast-region").is_some());
    }
    rt.pointer_move(2., 2.);
    rt.frame(0.016);
    rt.frame(4.1);
    assert!(
        rt.find("toast-region").is_none(),
        "preview notices expire before opening the topic"
    );
}

#[track_caller]
fn assert_focused(rt: &Runtime<Window>, key: &str) {
    let elements = rt.elements();
    let active = elements.iter().find(|e| !e.exiting && e.focused);
    assert_eq!(active.and_then(|e| e.key.as_deref()), Some(key));
}

fn keyboard_menu(rt: &mut Runtime<Window>) {
    rt.key(KeyEvent {
        key: Key::Function(10),
        mods: rune::Mods {
            shift: true,
            ..Default::default()
        },
    });
    rt.frame(0.016);
}

fn inspect_moderation(rt: &mut Runtime<Window>, rosters: &Value) {
    click(rt, "members");
    click(rt, "people-filter");
    rt.key(Key::Text("SiteBridge".into()).into());
    rt.frame(0.016);
    let trigger = "moderate-SiteBridge-trigger";
    let (x, y) = rt.find("member-SiteBridge").unwrap();
    rt.secondary_down(x, y);
    rt.secondary_up(x, y);
    rt.frame(0.016);
    let actions = [
        "mention",
        "message-nick",
        "search-nick",
        "whois-nick",
        "ignore-nick",
    ]
    .map(|key| {
        rt.elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap()
            .label
    });
    assert_eq!(json!(actions), rosters["nickActions"]);
    assert!(rt.find("move-ban").is_some());
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert!(rt.state.overlay.is_none());
    assert!(matches!(rt.state.screen, Screen::Members { .. }));
    rt.pointer_move(100., 240.);
    keyboard_menu(rt);
    assert!(rt.find("mention").is_some());
    assert!(rt.find("move-ban").is_some());
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert!(
        rt.elements()
            .iter()
            .any(|el| el.focused && el.label.as_deref() == Some("Mention SiteBridge"))
    );
    rt.key(Key::Tab.into());
    rt.frame(0.016);
    assert_focused(rt, trigger);
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert!(
        rt.find("move-ban").is_some(),
        "Enter on the focused moderation button should open its menu"
    );
    assert!(rt.find("mention").is_none());
    rt.settle_all();
    rt.frame(0.016);
    assert!(
        rt.elements()
            .iter()
            .any(|el| el.key.as_deref() == Some(trigger) && el.opacity == 1.),
        "The open menu's trigger should remain visible"
    );
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert_focused(rt, trigger);
    for kind in ["Ban", "Quiet", "Kick"] {
        let (x, y) = rt.find(trigger).expect("operator menu");
        rt.pointer_move(x, y);
        rt.frame(0.016);
        click(rt, trigger);
        let actions: Vec<_> = rt
            .elements()
            .into_iter()
            .filter(|e| !e.exiting && e.key.as_deref().is_some_and(|k| k.starts_with("move-")))
            .map(|e| e.label)
            .collect();
        assert_eq!(json!(actions), rosters["actions"]);
        assert!(rt.find("mention").is_none());
        click(rt, &format!("move-{}", kind.to_lowercase()));
        rt.frame(0.016);
        let expected = &rosters["prompts"][kind];
        let elements = rt.elements();
        let find = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
        };
        let text = |key: &str| find(key).and_then(|e| e.text.as_deref());
        let rect = find("moderate").expect("confirmation dialog").rect;
        assert_eq!(rect[2], expected["width"].as_f64().unwrap() as f32);
        assert!(rect[1] > 0. && rect[1] + rect[3] < 760., "{rect:?}");
        assert_eq!(text("alert-title"), expected["title"].as_str());
        assert_eq!(text("move-mask"), expected["mask"].as_str());
        assert_eq!(find("reason").is_some(), !expected["reason"].is_null());
        assert_eq!(find("kick-too").is_some(), !expected["kick"].is_null());
        if let Some(limit) = expected["reason"].as_u64() {
            assert!(find("reason").unwrap().focused);
            rt.key(Key::Text("🦀".repeat(limit as usize)).into());
            rt.frame(0.016);
            assert_eq!(
                rt.state.form.get("reason").encode_utf16().count(),
                limit as usize
            );
        }
        if kind == "Ban" {
            assert_eq!(
                find("mark-kick-too").unwrap().fill == blue(),
                expected["kick"] == "true"
            );
            if let Some(account) = find("reach-account") {
                assert!(account.disabled);
            }
            if find("reach-host").is_some_and(|choice| !choice.disabled) {
                click(rt, "reach-host");
                assert!(
                    rt.elements()
                        .iter()
                        .any(|e| e.key.as_deref() == Some("move-mask")
                            && e.text.as_deref().is_some_and(|v| v.starts_with("*!*@")))
                );
            }
            click(rt, "kick-too");
            rt.settle_all();
            rt.frame(0.016);
            assert!(
                rt.elements()
                    .iter()
                    .any(|e| e.key.as_deref() == Some("mark-kick-too") && e.fill == bg())
            );
            click(rt, "cancel-move");
        } else {
            rt.key(Key::Escape.into());
            rt.frame(0.016);
        }
        assert!(rt.state.overlay.is_none());
        assert!(matches!(rt.state.screen, Screen::Members { .. }));
        assert_focused(rt, trigger);
        assert_eq!(rt.state.people_filter.text, "SiteBridge");
        assert!(rt.state.form.busy.is_none());
    }
    for (kind, role) in [("voice", "voice"), ("devoice", "")] {
        click(rt, trigger);
        click(rt, &format!("move-{kind}"));
        assert!(rt.state.overlay.is_none());
        settled(rt);
        wait_for(rt, |s| {
            s.chat
                .roster
                .members()
                .iter()
                .any(|m| m.nick == "SiteBridge" && m.role.as_deref().unwrap_or_default() == role)
        });
    }
    click(rt, "close-people");
    assert_focused(rt, "members");
}

fn inspect_modes(rt: &mut Runtime<Window>, room: u64) {
    let scroll = |rt: &mut Runtime<Window>, key: &str| {
        rt.update(|_, tx| tx.scroll_into_view(key.to_owned()));
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
    };
    let enabled = |rt: &Runtime<Window>, key: &str| {
        rt.elements()
            .iter()
            .any(|e| !e.exiting && e.key.as_deref() == Some(key) && !e.disabled)
    };
    wait_until(rt, |rt| enabled(rt, "moderated"));
    for checked in [true, false] {
        click(rt, "moderated");
        assert!(rt.elements().iter().any(|e| !e.exiting
            && e.key.as_deref() == Some("check-moderated")
            && (e.text.as_deref() == Some("✓")) == checked));
        wait_until(rt, |rt| enabled(rt, "moderated"));
        assert_eq!(rt.state.screen, Screen::Modes(room));
    }
    for (field, value) in [("key", "simkey"), ("limit", "50")] {
        scroll(rt, field);
        assert!(!enabled(rt, &format!("apply-{field}")));
        click(rt, field);
        if field == "limit" {
            rt.key(Key::Text("0".into()).into());
            rt.key(Key::Enter.into());
            rt.frame(0.016);
            assert!(rt.find("mode-error").is_some());
            assert!(rt.find("remove-limit").is_none());
            rt.key(Key::Backspace.into());
        }
        rt.key(Key::Text(value.into()).into());
        rt.frame(0.016);
        assert!(rt.find("mode-error").is_none());
        assert!(enabled(rt, &format!("apply-{field}")));
        rt.key(Key::Enter.into());
        let remove = format!("remove-{field}");
        wait_until(rt, |rt| enabled(rt, &remove));
        assert_eq!(rt.state.form.get(field), value);
        assert!(!enabled(rt, &format!("apply-{field}")));
        scroll(rt, &remove);
        click(rt, &remove);
        wait_until(rt, |rt| rt.find(&remove).is_none());
        assert_eq!(rt.state.form.get(field), "");
    }
    scroll(rt, "list-bans");
    assert!(rt.find("empty-bans").is_none());
    click(rt, "list-bans");
    assert!(rt.find("empty-bans").is_some());
    assert_eq!(rt.state.screen, Screen::Modes(room));
}

fn check_selection_hover(rt: &mut Runtime<Window>, key: &str) {
    let (x, y) = rt.find(key).unwrap();
    rt.pointer_move(x, y);
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    let row = rt
        .elements()
        .into_iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some(key))
        .unwrap();
    assert_eq!(row.fill, sidebar_colors().active);
    assert_eq!(
        row.effective_fill,
        Some(row.fill),
        "keep {key} selected on hover"
    );
}

fn inspect_topics(rt: &mut Runtime<Window>, web: &Value) {
    let lounge = rt.state.chat.active.unwrap();
    let network = rt.state.chat.network().unwrap().id;
    for name in ["lounge", "server"] {
        if name == "server" {
            click(rt, &format!("network-{network}"));
            wait_for(rt, |s| {
                s.chat.sidebar.topic.as_ref().is_some_and(|t| t.motd)
            });
            check_selection_hover(rt, &format!("network-{network}"));
        }
        let expected = &web[name];
        click(rt, "topic-line");
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        let find = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap()
        };
        for (key, field) in [
            ("topic-line", "line"),
            ("topic-title", "title"),
            ("topic-full", "text"),
        ] {
            assert_eq!(
                find(key).text.as_deref(),
                expected[field].as_str(),
                "{name} {field}"
            );
        }
        let credit = find("topic-credit").text.as_deref().unwrap();
        let (source, time) = credit.rsplit_once(" at ").unwrap();
        assert_eq!(
            source,
            expected["credit"]
                .as_str()
                .unwrap()
                .rsplit_once(" at ")
                .unwrap()
                .0
        );
        assert!(chrono::NaiveTime::parse_from_str(time, "%H:%M").is_ok());
        let height = find("topic-full").text_style.as_ref().unwrap().line_height;
        assert!((height - expected["lineHeight"].as_f64().unwrap() as f32).abs() < 0.1);
        let topic = rt.state.chat.sidebar.topic.as_ref().unwrap();
        let bold: Vec<_> = topic
            .pieces
            .iter()
            .filter(|p| p.look.as_ref().is_some_and(|look| look.bold))
            .map(|p| &p.text)
            .collect();
        assert_eq!(json!(bold), expected["bold"]);
        let links: Vec<_> = topic.links.iter().map(|link| link.url().unwrap()).collect();
        assert_eq!(json!(links), expected["links"]);
        for link in links {
            rt.find_by_role("link", link).expect("topic link");
        }
        compare_dialog(rt, expected, "dialog");
        if let Some(label) = expected["edit"].as_str() {
            rt.find_by_role("button", label).unwrap();
            click(rt, "topic-settings");
            wait_until(rt, |rt| rt.find("moderated").is_some());
            assert_eq!(rt.state.screen, Screen::Modes(lounge));
            click(rt, "close");
        } else {
            assert!(rt.find("topic-settings").is_none());
            rt.key(Key::Escape.into());
            wait_until(rt, |rt| {
                rt.elements()
                    .iter()
                    .any(|e| e.key.as_deref() == Some("topic-line") && e.focused)
            });
            for (command, answer) in [
                ("/motd irc.example", "Welcome to Simnet"),
                ("/xTest  Target :private example", "XTEST: Unknown command"),
            ] {
                replace_input(rt, "composer", command);
                rt.key(Key::Enter.into());
                wait_for(rt, |s| {
                    s.draft.text.is_empty() && s.chat.lines.iter().any(|m| m.text.contains(answer))
                });
            }
            assert!(
                !rt.state
                    .chat
                    .lines
                    .iter()
                    .any(|m| m.text.contains("private example"))
            );
            rt.key(Key::Up.into());
            assert!(rt.state.draft.text.is_empty());
        }
    }
    click(rt, &format!("room-{lounge}"));
    wait_for(rt, |s| s.chat.active == Some(lounge));
}

fn compare_settings(rt: &mut Runtime<Window>, web: &Value, width: f32) {
    rt.settle_all();
    rt.frame(0.016);
    let elements = rt.elements();
    let find = |key: &str| {
        elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap_or_else(|| panic!("missing {key} at {width}"))
    };
    compare_boxes(rt, &elements, &web["boxes"], width);
    assert_eq!(find("panel-title").text.as_deref(), web["title"].as_str());
    for item in items(&web["nav"]) {
        let title = string(&item["name"]);
        let option = find(&format!("section-{title}"));
        assert_eq!(option.item_selected, item["current"] == true);
        let text = find(&format!("summary-{title}")).text.as_deref().unwrap();
        if title == "Notifications" {
            assert_eq!(
                text.split('.').next(),
                string(&item["summary"]).split('.').next()
            );
            assert!(text.ends_with("Off on this device."));
        } else {
            assert_eq!(text, string(&item["summary"]));
        }
    }
    let cards: Vec<_> = elements
        .iter()
        .filter(|e| {
            !e.exiting
                && e.key
                    .as_deref()
                    .is_some_and(|key| key.starts_with("network-card-"))
        })
        .collect();
    assert_eq!(cards.len(), items(&web["networks"]).len());
    if !cards.is_empty() {
        let list = named_control(&elements, "network-list", "list", &web["networkList"]);
        let count = elements
            .iter()
            .filter(|e| !e.exiting && e.path.starts_with(&list.path) && e.role == "listitem")
            .count();
        assert_eq!(count, cards.len());
    }
    for (i, (card, expected)) in cards.iter().zip(items(&web["networks"])).enumerate() {
        assert_eq!(card.role, "article");
        assert_eq!(
            card.label.as_deref(),
            Some(expected["label"].as_str().unwrap())
        );
        let network = &rt.state.chat.networks[i];
        let id = network.id;
        assert_eq!(
            find(&format!("network-name-{id}")).text.as_deref(),
            expected["name"].as_str()
        );
        // Simnet temporarily holds the preferred nick at startup.
        let status = string(&expected["status"]);
        let (connected, nick) = status.rsplit_once(" as ").unwrap();
        assert!(matches!(nick, "silt" | "silt_0"));
        assert_eq!(
            find(&format!("connection-{id}")).text.as_deref().unwrap(),
            format!("{connected} as {}", network.nick)
        );
        let actions: Vec<_> = elements
            .iter()
            .filter(|e| !e.exiting && e.path.starts_with(&card.path) && e.role == "button")
            .map(|e| &e.label)
            .collect();
        assert_eq!(json!(actions), expected["actions"]);
    }
    let controls = web["controls"].as_array().expect("settings measurements");
    let mounted = elements
        .iter()
        .filter(|e| {
            !e.exiting
                && e.role == "group"
                && e.key
                    .as_deref()
                    .is_some_and(|key| key.starts_with("setting-"))
        })
        .count();
    assert_eq!(controls.len(), mounted, "settings controls at {width}");
    for (i, control) in controls.iter().enumerate() {
        let group = find(&format!("setting-{i}"));
        assert_eq!(group.label.as_deref(), control["title"].as_str());
        assert_eq!(
            find(&format!("setting-title-{i}")).text.as_deref(),
            control["title"].as_str()
        );
        if let Some(hint) = control["hint"].as_str() {
            assert_eq!(
                find(&format!("setting-hint-{i}")).text.as_deref(),
                Some(hint)
            );
        }
        let choices: Vec<_> = elements
            .iter()
            .filter(|e| !e.exiting && e.path.starts_with(&group.path) && e.role == "radio")
            .map(|e| json!({"label":e.label,"selected":e.item_selected}))
            .collect();
        assert_eq!(json!(choices), control["choices"]);
    }
}

fn inspect_account(rt: &mut Runtime<Window>, web: &Value) {
    let elements = rt.elements();
    let find = |key: &str| {
        elements
            .iter()
            .find(|el| !el.exiting && el.key.as_deref() == Some(key))
            .unwrap()
    };
    let fields = items(&web["fields"]);
    assert_eq!(fields.len(), 3);
    for (i, field) in fields.iter().enumerate() {
        assert_eq!(
            find(&format!("password-label-{i}")).text.as_deref(),
            field["label"].as_str()
        );
        if let Some(hint) = field["hint"].as_str() {
            assert_eq!(
                find(&format!("password-hint-{i}")).text.as_deref(),
                Some(hint)
            );
        }
    }
    assert_eq!(
        find("save-password").label.as_deref(),
        web["change"].as_str()
    );
    assert_eq!(find("logout").label.as_deref(), web["logout"].as_str());
    let enter = |rt: &mut Runtime<Window>| {
        rt.key(Key::Enter.into());
        rt.frame(0.016);
    };
    click(rt, "password-input-0");
    enter(rt);
    assert!(rt.find("password-feedback").is_some());
    let sample = &web["sample"];
    for (i, value) in ["demo current", string(&sample[0]), string(&sample[1])]
        .iter()
        .enumerate()
    {
        let key = format!("password-input-{i}");
        if i > 0 {
            rt.key(Key::Tab.into());
            rt.frame(0.016);
        }
        rt.paste(value.to_string());
        rt.frame(0.016);
        assert!(
            rt.elements()
                .iter()
                .any(|el| el.key.as_ref() == Some(&key) && el.focused && el.text.is_none()),
            "Expected a focused, masked {key}"
        );
    }
    enter(rt);
    assert!(
        rt.elements()
            .iter()
            .any(|el| !el.exiting && el.key.as_deref() == Some("save-password") && !el.disabled),
        "Rejected input must leave Save enabled"
    );
    assert!(
        rt.elements()
            .iter()
            .any(|el| el.key.as_deref() == Some("password-feedback")
                && el.role == "alert"
                && el.text.as_deref() == web["refusal"].as_str())
    );
}

fn wait_for_editor(rt: &mut Runtime<Window>) {
    wait_until(rt, |rt| {
        rt.elements()
            .iter()
            .any(|e| !e.exiting && e.key.as_deref() == Some("ping-input") && !e.disabled)
    });
}

fn inspect_pings(rt: &mut Runtime<Window>) {
    let words = |rt: &Runtime<Window>| {
        rt.elements()
            .into_iter()
            .filter(|e| {
                !e.exiting
                    && e.key
                        .as_deref()
                        .is_some_and(|k| k.starts_with("ping-text-"))
            })
            .filter_map(|e| e.text)
            .collect::<Vec<_>>()
    };
    wait_for_editor(rt);
    rt.set_viewport((390., 800.), 1.);
    rt.frame(0.016);
    click(rt, "ping-input");
    rt.key(Key::Text("W".repeat(64)).into());
    rt.frame(0.016);
    click(rt, "ping-add");
    rt.settle_all();
    rt.frame(0.016);
    click(rt, "ping-remove-0");
    assert!(words(rt).is_empty());
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    for (enabled, action) in [
        (true, "Stop notifying this device"),
        (false, "Notify me on this device"),
    ] {
        click(rt, "notifications");
        assert_eq!(rt.state.settings["notifications"], enabled);
        assert!(rt.elements().iter().any(
            |e| e.key.as_deref() == Some("notifications") && e.label.as_deref() == Some(action)
        ));
    }
    click(rt, "ping-input");
    rt.key(Key::Text("docker".into()).into());
    rt.frame(0.016);
    wait_until(rt, |rt| rt.find("ping-hit-0").is_some());
    assert!(words(rt).is_empty());
    assert!(rt.elements().iter().any(|e| {
        e.key.as_deref() == Some("ping-summary")
            && e.text
                .as_deref()
                .is_some_and(|s| s.contains("“docker” would have pinged you"))
    }));
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert_eq!(words(rt), ["docker"]);
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.key.as_deref() == Some("ping-input") && e.focused)
    );
    assert_eq!(rt.state.form.get("ping-input"), "");
    rt.key(Key::Text("ratio,".into()).into());
    rt.frame(0.016);
    assert_eq!(words(rt), ["docker", "ratio"]);
    rt.paste("seed box\nhnr");
    rt.frame(0.016);
    let list = ["docker", "ratio", "seed box", "hnr"];
    assert_eq!(words(rt), list);
    click(rt, "ping-remove-1");
    assert_eq!(words(rt), ["docker", "seed box", "hnr"]);
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.key.as_deref() == Some("ping-input") && e.focused)
    );
    click(rt, "ping-undo");
    assert_eq!(words(rt), list);
    click(rt, "close");
    click(rt, "settings");
    click(rt, "section-Notifications");
    wait_for_editor(rt);
    assert_eq!(words(rt), list);
    for i in (1..4).rev() {
        click(rt, &format!("ping-remove-{i}"));
    }
    wait_until(rt, |rt| rt.find("ping-hit-0").is_some());
    let room = rt.state.chat.active.unwrap();
    click(rt, "ping-hit-0");
    assert_eq!(rt.state.screen, Screen::None);
    wait_for(rt, |s| {
        s.chat
            .lines
            .iter()
            .any(|m| Some(m.id) == s.chat.flash && m.text.to_lowercase().contains("docker"))
    });
    if rt.state.chat.active != Some(room) {
        click(rt, &format!("room-{room}"));
        wait_for(rt, |s| s.chat.active == Some(room) && !s.chat.loading);
    }
    rt.update(|s, tx| s.latest(tx));
    wait_for(rt, |s| !s.chat.has_newer && !s.chat.loading);
}

fn edit_click(rt: &mut Runtime<Window>, key: &str) {
    rt.update(|_, tx| tx.scroll_into_view(key.to_owned()));
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    click(rt, key);
}

fn assert_ping_text_is_level(rt: &mut Runtime<Window>, field: [f32; 4], button: [f32; 4]) {
    let (w, h, pixels) = rt
        .capture_subtree_pixels("ping-form")
        .unwrap()
        .to_rgba()
        .unwrap();
    let form = image::RgbaImage::from_raw(w, h, pixels).unwrap();
    let center = |[x, _, width, _]: [f32; 4]| {
        let from = (x - field[0]) as u32 + 6;
        let background = form[(from, h / 2)];
        let mut rows = (6..h - 6).filter(|&y| {
            (from..from + width as u32 - 12).any(|x| {
                let pixel = form[(x, y)];
                (0..3).any(|i| pixel[i].abs_diff(background[i]) > 32)
            })
        });
        let top = rows.next().unwrap();
        (top + rows.next_back().unwrap()) as f32 / 2.
    };
    let (text, label) = (center(field), center(button));
    assert!(
        (text - label).abs() <= 2.5,
        "word field text center {text}, Add center {label}"
    );
}

fn compare_tracker_field(rt: &mut Runtime<Window>, web: &Value, state: &str, width: f32) {
    let png: Vec<u8> = serde_json::from_value(web[state].clone()).unwrap();
    let browser = image::load_from_memory(&png).unwrap().into_rgba8();
    let (w, h, pixels) = rt
        .capture_subtree_pixels("tracker-field")
        .unwrap()
        .to_rgba()
        .unwrap();
    let native = image::RgbaImage::from_raw(w, h, pixels).unwrap();
    assert_eq!(browser.dimensions(), native.dimensions());
    let bounds =
        |key: &str| -> [f32; 4] { serde_json::from_value(web["boxes"][key].clone()).unwrap() };
    let [x, _, input_width, _] = bounds("filter");
    let left = (x - bounds("tracker-field")[0]).round() as u32;
    let right = left + input_width.round() as u32;
    let channel_delta = |a: image::Rgba<u8>, b: image::Rgba<u8>| {
        a.0.into_iter()
            .zip(b.0)
            .map(|(a, b)| a.abs_diff(b))
            .max()
            .unwrap()
    };
    let text_center = |client: &str, field: &image::RgbaImage| {
        for y in [0, h - 1] {
            let border = field[(h / 2, y)];
            assert!(
                border[3] > 0
                    && channel_delta(border, field[(h / 2, 2)]) > 3
                    && (left..right).all(|x| channel_delta(field[(x, y)], border) <= 3),
                "{width}px {client} tracker {state} has a missing or broken border at row {y}"
            );
        }
        let background = field[(right - 1, h / 2)];
        let mut rows = (1..h - 1).filter(|&y| {
            let ink = |&x: &u32| {
                let pixel = field[(x, y)];
                pixel[3] > 48 && channel_delta(pixel, background) > 48
            };
            (left..right).filter(ink).count() >= 3
        });
        let top = rows.next().expect("missing tracker text");
        let bottom = rows.next_back().expect("clipped tracker text");
        (top + bottom + 1) as f32 / 2.
    };
    let expected = text_center("Chromium", &browser);
    let actual = text_center("Rune", &native);
    assert!(
        (actual - expected).abs() <= 2.,
        "{width}px tracker {state} text center: Rune {actual}, Chromium {expected}"
    );
}

fn inspect_picker(rt: &mut Runtime<Window>, web: &Value, width: f32) {
    rt.settle_all();
    rt.frame(0.016);
    let elements = rt.elements();
    let find = |key: &str| {
        elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap_or_else(|| panic!("missing {key} at {width}"))
    };
    compare_boxes(rt, &elements, &web["boxes"], width);
    assert!(find("filter").focused);
    assert_eq!(
        json!([
            find("panel-title").text,
            find("tracker-label").text,
            rt.state.tracker_picker().placeholder,
            find("tracker-hint").text,
            find("custom").label,
            find("custom").description,
            find("soju").label,
            find("soju").description,
        ]),
        web["texts"]
    );
    assert!(rt.find("presets").is_none());
    let press = |rt: &mut Runtime<Window>, key: Key| {
        rt.key(key.into());
        rt.frame(0.016);
    };
    let selected = |rt: &Runtime<Window>, i: usize| {
        assert!(
            rt.elements().iter().any(|e| !e.exiting
                && e.key.as_ref() == Some(&format!("preset-{i}"))
                && e.item_selected),
            "expected selection {i} at {width}"
        );
    };
    press(rt, Key::Tab);
    assert_focused(rt, "custom");
    compare_tracker_field(rt, web, "placeholder", width);
    click(rt, "reveal");
    assert!(rt.find("presets").is_some());
    click(rt, "reveal");
    assert!(rt.find("presets").is_none());
    press(rt, Key::Down);
    compare_boxes(rt, &rt.elements(), &web["boxes"], width);
    compare_boxes(rt, &rt.elements(), &web["overlay"], width);
    selected(rt, 1);
    press(rt, Key::Up);
    rt.settle_all();
    rt.frame(0.016);
    selected(rt, web["count"].as_u64().unwrap() as usize);
    press(rt, Key::Down);
    rt.settle_all();
    rt.frame(0.016);
    selected(rt, 1);
    let (x, y) = rt.find("preset-2").unwrap();
    rt.pointer_move(x, y);
    rt.frame(0.016);
    selected(rt, 2);
    let choice = rt.state.form.data["presets"][1]["id"].clone();
    if width >= 640. {
        click(rt, "preset-2");
    } else {
        press(rt, Key::Enter);
    }
    assert_eq!(rt.state.screen, Screen::Setup);
    assert_eq!(rt.state.form.setup.as_ref().unwrap().preset["id"], choice);
    click(rt, "back");
    settled(rt);
    press(rt, Key::Text("absent-0000".into()));
    compare_tracker_field(rt, web, "query", width);
    assert!(rt.find("preset-1").is_none());
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.key.as_deref() == Some("tracker-empty")
                && e.text.as_deref() == web["empty"].as_str())
    );
    press(rt, Key::Escape);
    assert_eq!(rt.state.screen, Screen::Add);
    assert!(rt.find("presets").is_none());
    click(rt, "filter");
    assert!(rt.find("presets").is_some());
    press(rt, Key::Tab);
    assert!(rt.find("presets").is_none());
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.key.as_deref() == Some("custom") && e.focused)
    );
    press(rt, Key::Enter);
    assert_eq!(rt.state.screen, Screen::Setup);
    assert!(rt.find("field-nick").is_some());
    inspect_setup(rt, web, width);
    rt.update(|s, tx| {
        s.show(Screen::Add, tx);
        let ticket = s.form.busy.unwrap().0;
        s.respond(ticket, Err("offline".into()), tx);
    });
    rt.frame(0.016);
    assert!(rt.find("filter").is_none());
    click(rt, "tracker-retry");
    settled(rt);
    assert!(rt.find("filter").is_some());
    assert!(rt.find("presets").is_none());
}

fn compare_setup(rt: &mut Runtime<Window>, web: &Value, width: f32) {
    use blabbrr_core::SetupControl;
    rt.update(|_, tx| tx.scroll_to_instant("drawer", 0., 0.));
    rt.settle_all();
    rt.frame(0.016);
    let elements = rt.elements();
    let find = |key: &str| {
        elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap_or_else(|| panic!("missing {key} at {width}"))
    };
    let mut boxes = web["boxes"].clone();
    let coords = boxes.as_object_mut().unwrap();
    let panel = rt.state.setup_panel().unwrap();
    assert_eq!(find("panel-title").text.as_deref(), web["title"].as_str());
    assert_eq!(find("setup-hint").text.as_deref(), web["hint"].as_str());
    assert_eq!(find("create").label.as_deref(), web["action"].as_str());
    let mut inputs = Vec::new();
    for control in panel
        .main
        .into_iter()
        .chain(panel.more.into_iter().filter(|_| rt.state.form.on("more")))
    {
        match control {
            SetupControl::Input(input) => inputs.push(input),
            SetupControl::Invite {
                inputs: parts, key, ..
            } => {
                assert_eq!(
                    find(&format!("command-{key}")).text.as_deref(),
                    web["preview"].as_str()
                );
                inputs.extend(parts);
            }
            SetupControl::Check { key, .. } => {
                find(key.name());
            }
        }
    }
    assert_eq!(inputs.len(), items(&web["fields"]).len());
    for (i, input) in inputs.iter().enumerate() {
        let key = &input.key;
        let label = format!("setup-label-{key}");
        assert_eq!(
            json!([
                find(&label).text,
                input.placeholder,
                input.required,
                input.secret,
                rt.state.form.get(key),
                input.hint.as_deref().unwrap_or_default()
            ]),
            web["fields"][i]
        );
        assert_eq!(rt.find(&format!("show-{key}")).is_some(), input.secret);
        let bounds = coords.remove(&format!("setup-input-{i}")).unwrap();
        coords.insert(key.clone(), bounds);
        let bounds = coords.remove(&format!("setup-label-{i}")).unwrap();
        coords.insert(label, bounds);
    }
    compare_boxes(rt, &elements, &boxes, width);
}

fn replace_input(rt: &mut Runtime<Window>, key: &str, value: &str) {
    edit_click(rt, key);
    rt.key(KeyEvent {
        key: Key::Command('a'),
        mods: rune::Mods {
            cmd: true,
            ..Default::default()
        },
    });
    rt.key(Key::Text(value.into()).into());
    rt.frame(0.016);
}

fn clear_composer(rt: &mut Runtime<Window>) {
    replace_input(rt, "composer", "");
    rt.key(Key::Backspace.into());
    rt.frame(0.016);
    assert!(rt.state.draft.text.is_empty());
}

fn compare_soju(rt: &mut Runtime<Window>, expected: &Value, width: f32) {
    use blabbrr_core::{SojuBody, SojuField, SojuPicker};
    rt.settle_all();
    rt.frame(0.016);
    let elements = rt.elements();
    let find = |key: &str| {
        elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap_or_else(|| panic!("missing {key} at {width}"))
    };
    assert_eq!(
        find("panel-title").text.as_deref(),
        expected["title"].as_str()
    );
    let hint = elements
        .iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some("soju-hint"));
    assert_eq!(
        hint.and_then(|e| e.text.as_deref()),
        expected["hint"].as_str()
    );
    let action = match rt.state.soju_panel().unwrap().body {
        SojuBody::Login { fields, .. } => {
            let mut i = 0;
            for field in fields {
                let SojuField::Input(input) = field else {
                    continue;
                };
                let want = &expected["fields"][i];
                assert_eq!(
                    find(&format!("setup-label-{}", input.key)).text.as_deref(),
                    want["label"].as_str()
                );
                assert_eq!(input.placeholder, want["placeholder"]);
                assert_eq!(input.secret, want["secret"]);
                assert_eq!(input.hint.as_deref(), want["hint"].as_str());
                i += 1;
            }
            assert_eq!(i, items(&expected["fields"]).len());
            "discover"
        }
        SojuBody::Progress { .. } => panic!("the progress has its own comparison"),
        SojuBody::Picker(picker) => {
            let SojuPicker {
                rows,
                list,
                history,
                ..
            } = *picker;
            let history = history.unwrap();
            assert_eq!(json!([history.label, history.hint]), expected["history"]);
            assert_eq!(find("soju-history").role, "checkbox");
            assert!(history.checked && ticked(rt, "soju-history"));
            assert_eq!(find("soju-list").label.as_deref(), Some(list.as_str()));
            assert_eq!(rows.len(), items(&expected["rows"]).len());
            for (row, want) in rows.iter().zip(items(&expected["rows"])) {
                let key = &row.key;
                let option = find(key);
                assert_eq!(option.role, "checkbox");
                assert_eq!(option.label.as_deref(), want["name"].as_str());
                assert_eq!(row.checked, want["checked"]);
                assert_eq!(ticked(rt, key), row.checked);
                let shown = [&row.detail, &row.status, &row.note];
                assert_eq!(
                    json!(
                        shown
                            .iter()
                            .filter(|text| !text.is_empty())
                            .collect::<Vec<_>>()
                    ),
                    want["detail"]
                );
                assert_eq!(
                    find(&format!("detail-{key}")).text.as_deref(),
                    want["detail"][0].as_str()
                );
            }
            "import"
        }
    };
    assert_eq!(find(action).label.as_deref(), expected["action"].as_str());
    assert_eq!(find(action).disabled, expected["disabled"]);
    compare_boxes(rt, &elements, &expected["boxes"], width);
}

fn inspect_soju(rt: &mut Runtime<Window>, web: &Value, width: f32) {
    compare_soju(rt, &web["login"], width);
    assert!(rt.state.form.on("tls"));
    click(rt, "discover");
    assert!(rt.state.form.busy.is_none());
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.focused && e.key.as_deref() == Some("address"))
    );
    click(rt, "tls");
    let port = env::var("BLABBRR__SIM_PORT")
        .unwrap()
        .parse::<u16>()
        .unwrap();
    let address = format!("127.0.0.1:{port}");
    replace_input(rt, "address", &address);
    replace_input(rt, "username", "silt");
    if let Some(error) = web["login"]["error"].as_str() {
        replace_input(rt, "password", "wrong horse");
        rt.key(Key::Enter.into());
        wait_for(rt, |s| !s.form.error.is_empty());
        assert_eq!(rt.state.form.error, error);
        assert!(rt.find("soju-error").is_some());
        replace_input(rt, "username", "sil");
        replace_input(rt, "username", "silt");
        assert_eq!(rt.state.form.get("password"), "wrong horse");
        replace_input(rt, "address", &format!("localhost:{port}"));
        assert_eq!(rt.state.form.get("password"), "");
        replace_input(rt, "address", &address);
    }
    replace_input(rt, "password", "correct horse");
    assert!(!rt.state.form.fields["password"].is_revealed());
    click(rt, "show-password");
    assert!(rt.state.form.fields["password"].is_revealed());
    click(rt, "discover");
    settled(rt);
    compare_soju(rt, &web["picker"], width);
    click(rt, "soju-0-pick");
    click(rt, "another-login");
    assert_eq!(rt.state.form.get("address"), address);
    assert_eq!(rt.state.form.get("username"), "silt");
    assert!(!rt.state.form.on("tls"));
    assert_eq!(rt.state.form.get("password"), "");
    assert!(!rt.state.form.fields.contains_key("soju-0-pick"));
}

fn inspect_setup(rt: &mut Runtime<Window>, web: &Value, width: f32) {
    assert!(rt.find("field-auth.account").is_none());
    compare_setup(rt, &web["custom"], width);
    click(rt, "more");
    compare_setup(rt, &web["more"], width);
    click(rt, "back");
    settled(rt);
    rt.key(Key::Text("Redacted".into()).into());
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::Setup);
    compare_setup(rt, &web["preset"], width);
    replace_input(rt, "field-nick", "silt");
    assert_eq!(rt.state.form.get("token-USERNAME"), "silt");
    replace_input(rt, "token-USERNAME", "other");
    replace_input(rt, "field-nick", "renamed");
    assert_eq!(rt.state.form.get("token-USERNAME"), "other");
    replace_input(rt, "token-IRCKEY", "example-key");
    assert!(rt.state.form.fields["token-IRCKEY"].is_secure());
    assert!(rt.find("address").is_none());
    edit_click(rt, "more");
    assert!(rt.find("address").is_some());
    assert!(rt.find("command-announce_invite").is_none());
    edit_click(rt, "joinAnnounce");
    let previews = |rt: &Runtime<Window>| {
        let elements = rt.elements();
        assert_eq!(
            elements
                .iter()
                .filter(|e| e.key.as_deref() == Some("token-IRCKEY"))
                .count(),
            1
        );
        for (i, name) in ["invite_command", "announce_invite"].iter().enumerate() {
            let key = format!("command-{name}");
            let command = elements
                .iter()
                .find(|e| e.key.as_ref() == Some(&key))
                .unwrap();
            assert_eq!(command.text.as_deref(), web["previews"][i].as_str());
        }
    };
    previews(rt);
    edit_click(rt, "start-whole-invite_command");
    assert_eq!(rt.state.form.get("whole-invite_command"), web["command"]);
    edit_click(rt, "parts-whole-invite_command");
    previews(rt);
}

fn inspect_removal(rt: &mut Runtime<Window>, web: &Value, width: f32) {
    use networks::Removal;
    let buttons = ["cancel", "disconnect-instead", "confirm"];
    let compare = |rt: &mut Runtime<Window>, state: &str| {
        rt.settle_all();
        rt.frame(0.016);
        let expected = &web[state];
        let elements = rt.elements();
        let find = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap_or_else(|| panic!("missing {key} in {state} at {width}"))
        };
        assert_eq!(find("remove-network").role, "alertdialog");
        assert_eq!(
            find("alert-title").text.as_deref(),
            expected["title"].as_str()
        );
        assert_eq!(
            find("alert-warning").text.as_deref(),
            expected["warning"].as_str()
        );
        assert_eq!(
            elements
                .iter()
                .find(|e| !e.exiting
                    && e.role == "alert"
                    && e.key.as_deref() == Some("alert-error"))
                .and_then(|e| e.text.as_deref()),
            expected["error"].as_str()
        );
        for (i, key) in buttons.iter().enumerate() {
            let button = find(key);
            assert_eq!(
                button.label.as_deref(),
                expected["buttons"][i]["label"].as_str()
            );
            assert_eq!(button.disabled, expected["buttons"][i]["disabled"]);
        }
        compare_boxes(rt, &elements, &expected["boxes"], width);
    };
    compare(rt, "asking");
    rt.pointer_down(2., 2.);
    rt.pointer_up(2., 2.);
    rt.frame(0.016);
    for key in buttons {
        assert!(
            rt.elements()
                .iter()
                .any(|e| !e.exiting && e.key.as_deref() == Some(key) && e.focused),
            "expected focus on {key} at {width}"
        );
        rt.key(Key::Tab.into());
        rt.frame(0.016);
    }
    for (action, name) in [
        (Removal::Disconnect, "disconnect"),
        (Removal::Remove, "remove"),
    ] {
        rt.update(|s, _| {
            s.ticket += 1;
            s.form.error.clear();
            s.form.busy = Some((s.ticket, Completion::Removal(action)));
        });
        compare(rt, name);
        rt.update(|s, tx| s.respond(s.form.busy.unwrap().0, Err("Network changed".into()), tx));
        compare(rt, "failed");
    }
}

fn inspect_editor(rt: &mut Runtime<Window>, web: &Value, width: f32) {
    rt.settle_all();
    rt.frame(0.016);
    let elements = rt.elements();
    let find = |key: &str| {
        elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap_or_else(|| panic!("missing {key} at {width}"))
    };
    let mut boxes = web["boxes"].clone();
    let coords = boxes.as_object_mut().unwrap();
    let Screen::Network(id) = rt.state.screen else {
        panic!("network editor")
    };
    let panel = rt.state.network_editor(id).unwrap().form.unwrap();
    let mut i = 0;
    for field in panel.fields {
        use blabbrr_core::NetworkField;
        let (key, placeholder, required, secret) = match field {
            NetworkField::Text {
                key,
                placeholder,
                required,
                ..
            } => (key, placeholder.unwrap_or_default(), required, false),
            NetworkField::Secret {
                key, placeholder, ..
            } => (key, placeholder, false, true),
            _ => continue,
        };
        let expected = &web["fields"][i];
        assert_eq!(
            find(&format!("edit-label-{i}")).text.as_deref(),
            expected["label"].as_str()
        );
        assert_eq!(expected["placeholder"], placeholder);
        assert_eq!(expected["required"], required);
        assert_eq!(expected["secret"], secret);
        if secret {
            assert!(find(&key).text.is_none());
            assert!(rt.find(&format!("show-{key}")).is_none());
            if let Some(toggle) = coords.remove(&format!("edit-toggle-{i}")) {
                coords.insert(format!("clear-{key}"), toggle);
            } else {
                assert!(rt.find(&format!("clear-{key}")).is_none());
            }
        }
        let rect = coords.remove(&format!("edit-input-{i}")).unwrap();
        coords.insert(key, rect);
        i += 1;
    }
    assert_eq!(i, items(&web["fields"]).len());
    assert_eq!(find("panel-title").text.as_deref(), web["title"].as_str());
    assert_eq!(find("tls").label.as_deref(), web["tls"].as_str());
    assert_eq!(web["inviteMasked"], false);
    assert!(
        elements
            .iter()
            .any(|e| !e.exiting && e.text.as_deref() == web["inviteHint"].as_str())
    );
    assert_eq!(find("invite-0").text.as_deref(), web["invite"].as_str());
    assert!(
        web["invite"]
            .as_str()
            .unwrap()
            .contains("${secret:irc_key}")
    );
    compare_boxes(rt, &elements, &boxes, width);
    let action = |rt: &Runtime<Window>, key: &str| {
        assert!(
            rt.elements().iter().any(|e| !e.exiting
                && e.key.as_deref() == Some("save-network")
                && e.label.as_deref() == web[key].as_str()),
            "expected {}",
            web[key]
        )
    };
    action(rt, "save");
    edit_click(rt, "accountPassword");
    rt.paste("fixture");
    rt.frame(0.016);
    action(rt, "reconnect");
    assert!(rt.state.form.fields["accountPassword"].is_secure());
    assert_ne!(
        rt.state.form.fields["accountPassword"].display().0,
        "fixture"
    );
    click(rt, "show-accountPassword");
    assert_eq!(
        rt.state.form.fields["accountPassword"].display().0,
        "fixture"
    );
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.key.as_deref() == Some("accountPassword") && e.text.is_none())
    );
    click(rt, "clear-accountPassword");
    assert!(rt.state.form.get("accountPassword").is_empty());
    assert!(rt.find("show-accountPassword").is_none());
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.key.as_deref() == Some("accountPassword") && e.disabled)
    );
    action(rt, "reconnect");
    click(rt, "clear-accountPassword");
    action(rt, "save");
    edit_click(rt, "website");
    rt.paste("irc.example.invalid");
    rt.frame(0.016);
    action(rt, "save");
    edit_click(rt, "add-invite");
    edit_click(rt, "invite-1");
    rt.paste("bot join ${secret:pid}");
    rt.frame(0.016);
    let secure = |rt: &Runtime<Window>, key: &str| {
        rt.elements()
            .iter()
            .any(|e| !e.exiting && e.key.as_deref() == Some(key) && e.text.is_none())
    };
    assert!(secure(rt, "secret-pid"));
    let named = rt.state.network_editor(id).unwrap().form.unwrap().fields;
    assert!(named.iter().any(|field| matches!(
        field,
        blabbrr_core::NetworkField::Secret { key, label, toggle: None, .. }
            if key == "secret-pid" && label == "Passkey (PID)"
    )));
    assert_eq!(web["named"]["masked"], true);
    assert_eq!(web["named"]["placeholder"], "");
    rt.update(|s, _| s.form.set("invite-1", "bot join a|b"));
    rt.frame(0.016);
    assert!(rt.find("secret-pid").is_none());
    assert!(secure(rt, "invite-1"));
    action(rt, "reconnect");
    rt.update(|s, _| s.form.set("invite-1", "/msg OperServ login"));
    rt.frame(0.016);
    click(rt, "save-network");
    assert!(rt.elements().iter().any(|e| !e.exiting
        && e.key.as_deref() == Some("edit-error")
        && e.text.as_deref() == web["inviteError"].as_str()));
    edit_click(rt, "remove-invite-1");
    action(rt, "save");
    edit_click(rt, "connectEnabled");
    edit_click(rt, "add-command");
    edit_click(rt, "command-0");
    rt.paste("/sajoin #staff");
    rt.frame(0.016);
    click(rt, "save-network");
    assert_eq!(rt.state.form.error, web["connectError"]);
    edit_click(rt, "add-command");
    edit_click(rt, "command-1");
    rt.paste("/oper alex ${secret:oper_password}");
    rt.frame(0.016);
    if width < 640. {
        edit_click(rt, "options-command-1");
    }
    edit_click(rt, "up-command-1");
    edit_click(rt, "saveOperator");
    edit_click(rt, "connect-oper_password");
    rt.paste("discard-on-close");
    rt.frame(0.016);
    let expected = &web["connect"];
    assert_eq!(rt.state.form.command_keys, [1, 0]);
    assert_eq!(rt.state.form.get("command-1"), expected["first"]);
    assert_eq!(rt.state.form.get("command-0"), expected["last"]);
    assert_eq!(secure(rt, "connect-oper_password"), expected["masked"]);
    assert_eq!(
        rt.state.network_editor(id).unwrap().form.unwrap().action,
        expected["action"]
    );
}

fn inspect_closing(rt: &mut Runtime<Window>, width: f32) {
    let place = if cfg!(target_os = "macos") {
        "menu bar"
    } else {
        "tray"
    };
    let keep = format!("Keep in the {place}");
    let kept = format!(
        "Keep blabbrr running in the {place} after its window closes. Click the icon to open it again."
    );
    let missing = format!("No {place} is showing the icon, so closing the window quits blabbrr.");
    let check = |rt: &mut Runtime<Window>, on: bool, hint: &str| {
        rt.frame(0.016);
        let elements = rt.elements();
        let find = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap_or_else(|| panic!("missing {key} at {width}"))
        };
        let group = find("tray");
        assert_eq!(group.role, "group");
        assert_eq!(group.label.as_deref(), Some("Closing the window"));
        assert_eq!(find("tray-title").text.as_deref(), group.label.as_deref());
        assert_eq!(find("tray-hint").text.as_deref(), Some(hint));
        assert_eq!(group.description.as_deref(), Some(hint));
        let choices: Vec<_> = elements
            .iter()
            .filter(|e| !e.exiting && e.path.starts_with(&group.path) && e.role == "radio")
            .map(|e| (e.label.clone().unwrap(), e.item_selected))
            .collect();
        assert_eq!(
            choices,
            [("Quit blabbrr".to_owned(), !on), (keep.clone(), on)],
            "closing choices at {width}"
        );
        assert_eq!(rt.state.settings["tray"] == true, on);
    };
    rt.update(|_, tx| tx.scroll_to_bottom_instant("drawer"));
    check(rt, false, &kept);
    click(rt, "tray-true");
    check(rt, true, &kept);
    rt.update(|s, _| s.tray_host(false));
    check(rt, true, &missing);
    click(rt, "tray-false");
    check(rt, false, &kept);
}

fn inspect_titlebar_choice(rt: &mut Runtime<Window>, width: f32) {
    if !titlebar::offered() {
        assert!(
            rt.find("title-bar").is_none(),
            "offered a title bar at {width}"
        );
        return;
    }
    let later = "blabbrr’s title bar has Back, Forward and Jump to. A change takes effect the next time blabbrr starts.";
    let restart = "Restart blabbrr to change the title bar.";
    let check = |rt: &mut Runtime<Window>, on: bool, hint: &str| {
        rt.frame(0.016);
        let elements = rt.elements();
        let find = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap_or_else(|| panic!("missing {key} at {width}"))
        };
        let group = find("title-bar");
        assert_eq!(group.role, "group");
        assert_eq!(group.label.as_deref(), Some("Title bar"));
        assert_eq!(
            find("title-bar-title").text.as_deref(),
            group.label.as_deref()
        );
        assert_eq!(find("title-bar-hint").text.as_deref(), Some(hint));
        assert_eq!(group.description.as_deref(), Some(hint));
        assert!(
            group.rect[1] > find("tray").rect[1],
            "above Closing the window"
        );
        let choices: Vec<_> = elements
            .iter()
            .filter(|e| !e.exiting && e.path.starts_with(&group.path) && e.role == "radio")
            .map(|e| (e.label.clone().unwrap(), e.item_selected))
            .collect();
        assert_eq!(
            choices,
            [("System".to_owned(), !on), ("blabbrr".to_owned(), on)],
            "title bar choices at {width}"
        );
        assert_eq!(rt.state.settings["titlebar"] == true, on);
    };
    rt.update(|_, tx| tx.scroll_to_bottom_instant("drawer"));
    check(rt, false, later);
    click(rt, "title-bar-true");
    check(rt, true, restart);
    assert!(
        rt.find("titlebar").is_none(),
        "the open window changed frames"
    );
    rt.state.own_titlebar = true;
    rt.update(|s, _| s.version += 1);
    check(rt, true, later);
    click(rt, "title-bar-false");
    check(rt, false, restart);
    rt.state.own_titlebar = false;
    rt.update(|s, _| s.version += 1);
    check(rt, false, later);
}

fn inspect_settings(rt: &mut Runtime<Window>, measured: &Value) {
    for view in at_widths(measured, &[1280, 640, 639, 390]) {
        let width = view["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 800.), 1.);
        rt.key(Key::Command(',').into());
        rt.frame(0.016);
        let small = !view["index"].is_null();
        if small {
            compare_settings(rt, &view["index"], width);
        }
        for (title, name) in [
            ("Chat", "chat"),
            ("Appearance", "looks"),
            ("Interface", "display"),
            ("Notifications", "notifications"),
            ("Networks", "networks"),
            ("Uploads", "uploads"),
            ("Account", "account"),
        ] {
            let key = format!("section-{title}");
            if small || title != "Chat" {
                click(rt, &key);
            }
            if small {
                assert!(
                    rt.elements()
                        .iter()
                        .any(|e| e.key.as_deref() == Some("sections") && e.focused)
                );
            }
            if title == "Notifications" {
                wait_for_editor(rt);
            }
            compare_settings(rt, &view[name], width);
            if title == "Chat" {
                compare_dividers(rt, &view[name]);
                if width == 1280. {
                    let current = |rt: &Runtime<Window>| {
                        rt.elements()
                            .into_iter()
                            .find(|e| e.key.as_deref() == Some("section-Chat"))
                            .unwrap()
                            .effective_fill
                            .unwrap()
                    };
                    rt.pointer_move(1., 1.);
                    rt.frame(0.016);
                    rt.settle_all();
                    compare_ink(current(rt), &view[name]["current"], "selected section");
                    let (x, y) = rt.find("section-Chat").unwrap();
                    rt.pointer_move(x, y);
                    rt.frame(0.016);
                    rt.settle_all();
                    compare_ink(
                        current(rt),
                        &view[name]["hover"],
                        "selected section under pointer",
                    );
                    rt.pointer_move(1., 1.);
                    rt.frame(0.016);
                }
                compare_controls(
                    rt,
                    &[
                        "statusMessages-grouped",
                        "statusMessages-each",
                        "statusMessages-hidden",
                        "statusMessages-margin",
                    ],
                    &view[name]["buttons"],
                );
            }
            if title == "Notifications" {
                let alerts = &view[name]["alerts"];
                let elements = rt.elements();
                let get = |key: &str| {
                    elements
                        .iter()
                        .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                        .unwrap()
                };
                assert_eq!(get("ping-input").label.as_deref(), alerts["input"].as_str());
                assert_eq!(get("ping-add").label.as_deref(), alerts["add"].as_str());
                assert!(get("ping-add").disabled);
                assert_eq!(
                    get("ping-nick-0").help.as_deref(),
                    alerts["always"].as_str()
                );
                assert_eq!(
                    get("ping-self-0").text.as_deref(),
                    Some(rt.state.chat.networks[0].nick.as_str())
                );
                let quiet = get("quiet-mode").rect;
                let form = get("ping-form").rect;
                assert_eq!([quiet[0], quiet[2]], [form[0], form[2]]);
                assert_ping_text_is_level(rt, get("ping-input").rect, get("ping-add").rect);
                click(rt, "ping-input");
                rt.key(Key::Text("a".into()).into());
                rt.frame(0.016);
                rt.key(Key::Enter.into());
                rt.frame(0.016);
                assert_eq!(rt.state.form.get("ping-input"), "a");
                assert!(
                    rt.elements()
                        .iter()
                        .any(|e| e.key.as_deref() == Some("ping-error")
                            && e.role == "alert"
                            && e.text.as_deref() == alerts["refusal"].as_str())
                );
            }
            if title == "Chat" && width == 1280. {
                let modes = ["grouped", "each", "hidden", "margin"];
                assert_eq!(
                    items(&view["examples"]).len(),
                    modes.len(),
                    "status examples"
                );
                rt.update(|_, tx| tx.focus("statusMessages-grouped", true));
                rt.frame(0.016);
                rt.key(Key::Right.into());
                rt.frame(0.016);
                assert!(
                    rt.elements()
                        .iter()
                        .any(|e| e.key.as_deref() == Some("statusMessages-each") && e.focused)
                );
                assert_eq!(rt.state.chat.preferences["statusMessages"], "grouped");
                for (mode, expected) in modes.into_iter().zip(items(&view["examples"])) {
                    click(rt, &format!("statusMessages-{mode}"));
                    settled(rt);
                    let lines: Vec<_> = rt
                        .elements()
                        .into_iter()
                        .filter(|e| {
                            !e.exiting
                                && e.key
                                    .as_deref()
                                    .is_some_and(|key| key.starts_with("example-"))
                        })
                        .map(|e| e.text)
                        .collect();
                    assert_eq!(json!(lines), *expected);
                }
                click(rt, "statusMessages-grouped");
                settled(rt);
            }
            if title == "Account" {
                inspect_account(rt, &view[name]["profile"]);
            }
            if title == "Networks" {
                let id = rt.state.chat.networks[0].id;
                for (button, screen) in [
                    (format!("network-button-{id}-0"), Screen::Network(id)),
                    ("network-button-add".to_owned(), Screen::Add),
                    (format!("network-button-{id}-2"), Screen::Remove(id)),
                ] {
                    click(rt, &button);
                    assert_eq!(rt.state.screen, screen);
                    settled(rt);
                    if screen == Screen::Network(id) {
                        inspect_editor(rt, &view[name]["editor"], width);
                        click(rt, "close");
                        settled(rt);
                        click(rt, &button);
                        settled(rt);
                        assert!(!rt.state.form.on("connectEnabled"));
                        assert!(rt.state.form.command_keys.is_empty());
                        assert!(rt.state.form.get("connect-oper_password").is_empty());
                    }
                    if screen == Screen::Remove(id) {
                        inspect_removal(rt, &view[name]["removal"], width);
                        click(rt, "cancel");
                    } else {
                        if screen == Screen::Add {
                            inspect_picker(rt, &view[name]["picker"], width);
                            click(rt, "soju");
                            assert_eq!(rt.state.screen, Screen::Soju);
                            inspect_soju(rt, &view[name]["picker"]["soju"], width);
                            click(rt, "back");
                            settled(rt);
                        }
                        rt.key(Key::Escape.into());
                        rt.frame(0.016);
                    }
                    assert_eq!(rt.state.screen, Screen::Settings);
                    assert_eq!(rt.state.form.section(), Some(layout::Section::Networks));
                    compare_settings(rt, &view[name], width);
                }
            }
            if !small && title == "Appearance" {
                let nav = rt.find("section-Chat");
                let last = rt.find("setting-options-2").unwrap();
                rt.update(|_, tx| tx.scroll_to_bottom_instant("drawer"));
                rt.frame(0.016);
                assert_eq!(rt.find("section-Chat"), nav);
                assert!(rt.find("setting-options-2").unwrap().1 < last.1);
            }
            if title == "Interface" {
                inspect_closing(rt, width);
                inspect_titlebar_choice(rt, width);
            }
            if small {
                click(rt, "sections");
                assert!(
                    rt.elements()
                        .iter()
                        .any(|e| e.key.as_ref() == Some(&key) && e.focused)
                );
            }
        }
        rt.key(Key::Escape.into());
        rt.frame(0.016);
    }
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
}

fn inspect_appearance(rt: &mut Runtime<Window>, measured: &Value) {
    let saved = rt.state.look.clone();
    let border = |rt: &Runtime<Window>| {
        rt.elements()
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some("composer-border"))
            .unwrap()
            .fill
            .to_oklab()
    };
    let query = |rt: &mut Runtime<Window>, text: &str| {
        rt.key(KeyEvent {
            key: Key::Command('a'),
            mods: rune::Mods {
                cmd: true,
                ..Default::default()
            },
        });
        rt.key(Key::Text(text.into()).into());
        rt.frame(0.016);
    };
    let ids = |rt: &Runtime<Window>, prefix: &str| {
        json!(
            rt.elements()
                .iter()
                .filter(|e| !e.exiting)
                .filter_map(|e| e.key.as_deref()?.strip_prefix(prefix))
                .collect::<Vec<_>>()
        )
    };
    assert_eq!(items(measured).len(), 2);
    for (width, web) in [1280., 720.].into_iter().zip(items(measured)) {
        rt.state.look["theme"] = json!("meridian");
        rt.state.look["light"] = json!(false);
        rt.state.version += 1;
        rt.set_viewport((width, 800.), 1.);
        rt.update(|s, tx| s.show(Screen::Themes, tx));
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        compare_boxes(rt, &elements, &web["boxes"], width);
        let kept = border(rt);
        let find = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap()
        };
        let field = find("filter");
        assert!(field.focused);
        assert_eq!(field.label.as_deref(), web["placeholder"].as_str());
        let [x, y, w, h] = field.rect;
        let [left, top, width, height] = find("appearance-search").rect;
        assert!(w > 120. && h >= 24.);
        assert!(x >= left && y >= top && x + w <= left + width + 1. && y + h <= top + height + 1.);
        for name in ["title", "intro"] {
            assert_eq!(
                find(&format!("appearance-{name}")).text.as_deref(),
                web[name].as_str()
            );
        }
        compare_radios(
            &elements,
            "appearance-modes",
            &web["modes"],
            &web["selected"],
        );
        assert_eq!(ids(rt, "theme-"), web["ids"]);
        let selected = find(&format!("theme-{}", string(&web["chosen"])));
        assert!(selected.item_selected);
        assert_eq!(
            find(&format!("swatch-{}", string(&web["chosen"]))).clips,
            web["swatchClipped"]
        );
        let [_, top, _, height] = find("drawer").rect;
        let [_, y, _, row] = selected.rect;
        assert!(
            y >= top && y + row <= top + height + 0.01,
            "{width}px: saved theme is offscreen"
        );
        compare_dividers(rt, web);
        compare_controls(rt, &["system", "light", "dark"], &web["buttons"]);
        assert!(elements.iter().any(|e|e.path.starts_with(&selected.path)&&e.label.as_deref()==Some("In use")));
        let footer = find("appearance-footer");
        let keys: Vec<_> = elements
            .iter()
            .filter(|e| !e.exiting && e.path.starts_with(&footer.path))
            .filter_map(|e| e.text.as_deref())
            .filter(|t| {
                layout::APPEARANCE_KEYS
                    .iter()
                    .any(|(keys, _)| keys.contains(t))
            })
            .collect();
        assert_eq!(json!(keys), web["keys"]);
        query(rt, "zzzxxyy");
        assert!(
            rt.elements()
                .iter()
                .any(|e| e.text.as_deref() == web["empty"].as_str())
        );
        query(rt, "ka");
        assert_eq!(ids(rt, "theme-"), web["matches"]);
        rt.key(Key::Down.into());
        rt.frame(0.016);
        assert!(rt.state.form.picker.preview.is_none());
        rt.frame(0.125);
        assert_eq!(rt.state.form.picker.preview, web["matches"][1].as_str());
        let (x, y) = rt.find("theme-hackerman").unwrap();
        rt.pointer_move(x, y);
        rt.frame(0.016);
        assert!(
            rt.elements()
                .iter()
                .any(|e| e.key.as_deref() == Some("theme-hackerman") && e.item_selected),
            "pointer at {x} {y}, drawer {:?}",
            rt.find("drawer")
        );
        rt.frame(0.125);
        assert_eq!(rt.state.form.picker.preview, Some("hackerman"));
        rt.pointer_move(1., 1.);
        query(rt, "napster");
        rt.frame(0.125);
        assert!(
            rt.elements()
                .iter()
                .any(|e| e.key.as_deref() == Some("dark") && e.disabled)
        );
        query(rt, "catppuccin");
        rt.frame(0.125);
        compare_radios(
            &rt.elements(),
            "appearance-accents",
            &web["accentGroup"],
            &web["activeAccent"],
        );
        assert_eq!(ids(rt, "variation-"), web["accents"]);
        assert_ne!(border(rt), kept, "the chat should use the preview colours");
        for (key, name) in [("theme-catppuccin", "row"), ("swatch-catppuccin", "swatch")] {
            let rect = &web[name];
            compare_boxes(
                rt,
                &rt.elements(),
                &json!({(key):[rect["x"],rect["y"],rect["width"],rect["height"]]}),
                width,
            );
        }
        assert_eq!(rt.state.look["theme"], web["chosen"]);
        rt.key(Key::Escape.into());
        rt.frame(0.125);
        assert_eq!(rt.state.screen, Screen::None);
        assert_eq!(rt.state.look["theme"], web["chosen"]);
        assert_eq!(border(rt), kept, "Escape restores the chat colours");
        assert!(rt.state.form.picker.preview.is_none());
    }
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    click(rt, "appearance");
    query(rt, "catppuccin");
    rt.frame(0.125);
    click(rt, "variation-peach");
    assert_eq!(rt.state.look["theme"], "catppuccin");
    assert_eq!(rt.state.look["variations"]["catppuccin"], "peach");
    click(rt, "filter");
    query(rt, "ka");
    rt.key(Key::Enter.into());
    rt.frame(0.125);
    assert_eq!(rt.state.screen, Screen::None);
    assert_eq!(rt.state.look["theme"], measured[0]["matches"][0]);
    put_on(rt, saved);
    rt.frame(0.016);
}

fn compare_jump(rt: &Runtime<Window>, web: &Value) {
    let elements = rt.elements();
    let field = elements
        .iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some("filter"))
        .unwrap();
    assert_eq!(field.description.as_deref(), web["placeholder"].as_str());
    assert!(field.focused);
    let groups: Vec<_> = elements
        .iter()
        .filter(|e| {
            !e.exiting
                && e.key
                    .as_deref()
                    .is_some_and(|k| k.starts_with("jump-group-"))
        })
        .map(|e| &e.text)
        .collect();
    assert_eq!(json!(groups), web["groups"]);
    let rows: Vec<_> = elements
        .iter()
        .filter(|e| !e.exiting && e.role == "option")
        .collect();
    let room_count = rows
        .iter()
        .take_while(|row| row.key.as_deref().is_some_and(|k| k.starts_with("goto-")))
        .count();
    let (rooms, commands) = rows.split_at(room_count);
    if rt.state.form.get("filter").is_empty() {
        let mut expected: Vec<_> = rt
            .state
            .chat
            .channels
            .iter()
            .filter(|c| !c.closed && Some(c.id) != rt.state.chat.active)
            .collect();
        expected.sort_by_key(|c| {
            std::cmp::Reverse((!c.muted && c.mentions > 0, !c.muted && c.unread > 0))
        });
        let keys: Vec<_> = expected.iter().map(|c| format!("goto-{}", c.id)).collect();
        assert_eq!(
            rooms
                .iter()
                .map(|e| e.key.as_deref().unwrap())
                .collect::<Vec<_>>(),
            keys
        );
    } else {
        assert_eq!(
            json!(rooms.iter().map(|e| &e.label).collect::<Vec<_>>()),
            web["rooms"]
        );
    }
    assert_eq!(
        json!(commands.iter().map(|e| &e.label).collect::<Vec<_>>()),
        web["names"]
    );
    let active = rows.iter().find(|row| row.item_selected).unwrap();
    assert_eq!(
        active.key.as_deref(),
        Some(rt.state.form.jump_choice.as_str())
    );
    let mut boxes = web["boxes"].clone();
    let map = boxes.as_object_mut().unwrap();
    for (from, to) in [
        ("jump-group", "jump-group-0"),
        ("jump-item", rows[0].key.as_deref().unwrap()),
        ("jump-icon", "jump-icon-0"),
    ] {
        if let Some(rect) = map.remove(from) {
            map.insert(to.to_string(), rect);
        }
    }
    if let Some(rect) = map.remove("jump-mark") {
        let mark = elements
            .iter()
            .filter(|e| !e.exiting)
            .filter_map(|e| e.key.as_deref())
            .find(|k| k.starts_with("jump-mark-"))
            .expect("Jump to shows a network mark like the browser");
        map.insert(mark.to_string(), rect);
    }
    compare_boxes(rt, &elements, &boxes, 1040.);
}

fn inspect_jump(rt: &mut Runtime<Window>, web: &Value) {
    compare_jump(rt, &web["initial"]);
    compare_dividers(rt, &web["initial"]);
    click(rt, "filter");
    rt.key(Key::Text("tracker".into()).into());
    rt.frame(0.016);
    let filtered = &web["filtered"];
    compare_jump(rt, filtered);
    let selected = |rt: &Runtime<Window>, i: usize| {
        let elements = rt.elements();
        let active = elements
            .iter()
            .find(|e| !e.exiting && e.role == "option" && e.item_selected)
            .unwrap();
        assert_eq!(active.label.as_deref(), filtered["names"][i].as_str());
    };
    rt.key(Key::Up.into());
    rt.frame(0.016);
    selected(rt, filtered["names"].as_array().unwrap().len() - 1);
    rt.key(Key::Down.into());
    rt.frame(0.016);
    selected(rt, 0);
    let (x, y) = rt.find("network").unwrap();
    rt.pointer_move(x, y);
    rt.frame(0.016);
    selected(rt, 1);
    rt.key(Key::Down.into());
    rt.frame(0.016);
    selected(rt, 2);
    rt.pointer_move(1., 1.);
    for (query, state) in [
        (web["room"]["rooms"][0].as_str().unwrap(), "room"),
        ("zzzxxyz", "single"),
        ("tracker", "filtered"),
    ] {
        rt.key(KeyEvent {
            key: Key::Command('a'),
            mods: rune::Mods {
                cmd: true,
                ..Default::default()
            },
        });
        rt.key(Key::Text(query.into()).into());
        rt.frame(0.016);
        compare_jump(rt, &web[state]);
    }
}

fn compare_search(rt: &Runtime<Window>, web: &Value) {
    let elements = rt.elements();
    let find = |key: &str| {
        elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
    };
    let field = find("filter").unwrap();
    assert_eq!(field.description.as_deref(), web["placeholder"].as_str());
    assert!(field.focused);
    compare_radios(&elements, "search-places", &web["scope"], &web["selected"]);
    let tabs = ["scope", "everywhere", "mention-scope"]
        .map(|key| find(key).unwrap().label.as_deref().unwrap());
    assert_eq!(json!(tabs), web["tabs"]);
    let tips: Vec<_> = elements
        .iter()
        .filter(|e| !e.exiting && e.key.as_deref().is_some_and(|key| key.starts_with("tip-")))
        .map(|e| &e.label)
        .collect();
    assert_eq!(json!(tips), web["tips"]);
    let footer = find("search-keys").unwrap();
    let keys: Vec<_> = elements
        .iter()
        .filter(|e| !e.exiting && e.path.starts_with(&footer.path))
        .filter_map(|e| e.text.as_deref())
        .filter(|t| layout::SEARCH_KEYS.iter().any(|(keys, _)| keys.contains(t)))
        .collect();
    assert_eq!(json!(keys), web["keys"]);
    assert_eq!(
        find("search-message").and_then(|e| e.text.as_deref()),
        web["message"].as_str()
    );
    assert_eq!(
        find("search-action").and_then(|e| e.label.as_deref()),
        web["button"].as_str()
    );
    assert_eq!(
        find("more").and_then(|e| e.label.as_deref()),
        web["more"].as_str()
    );
    let filters: Vec<_> = find("search-chips")
        .into_iter()
        .flat_map(|chips| {
            elements
                .iter()
                .filter(move |e| !e.exiting && e.path.starts_with(&chips.path))
                .filter_map(|e| e.text.as_deref())
        })
        .collect();
    assert_eq!(json!(filters), web["filters"]);
    let first = rt.state.form.data["hits"][0]["id"]
        .as_u64()
        .unwrap_or_default();
    if let Some(expected) = web["firstHit"].as_str() {
        assert_eq!(
            find(&format!("hit-time-{first}")).unwrap().text.as_deref(),
            web["time"].as_str()
        );
        let day = elements
            .iter()
            .find(|e| {
                !e.exiting
                    && e.key
                        .as_deref()
                        .is_some_and(|s| s.starts_with("search-day-"))
            })
            .unwrap();
        assert_eq!(day.label.as_deref(), web["day"].as_str());
        assert_eq!(
            first.to_string(),
            expected,
            "Compare the same search result"
        );
    }
    assert_eq!(
        find(&format!("hit-place-{first}")).is_some(),
        web["showPlace"] == true
    );
    let mut boxes = web["boxes"].clone();
    let map = boxes.as_object_mut().unwrap();
    for (from, to) in [
        ("search-input", "filter".to_owned()),
        ("search-results", "drawer".to_owned()),
        ("search-filter", "tip-from:zeph".to_owned()),
        ("hit-day-label", "hit-day-0".to_owned()),
        ("hit-meta", format!("hit-meta-{first}")),
        ("hit-text", format!("hit-text-{first}")),
        ("hit-mark", format!("hit-mark-{first}")),
    ] {
        if let Some(rect) = map.remove(from) {
            map.insert(to, rect);
        }
    }
    compare_boxes(rt, &elements, &boxes, 1280.);
}

fn platform_family(name: &Value) -> &str {
    match string(name) {
        ".SF NS" => "System Font",
        family => family,
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs captures each accent in the theme catalog"]
fn accent_choices() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    rt.state.look["variations"] = json!([]);
    wait_until(&mut rt, |rt| rt.find("appearance").is_some());
    click(&mut rt, "appearance");
    assert!(!items(&web).is_empty());
    let mut cases = items(&web).iter();
    for theme in theme::catalog() {
        let variants = items(&theme["variations"]);
        if variants.is_empty() {
            continue;
        }
        let id = string(&theme["id"]);
        replace_input(&mut rt, "filter", id);
        rt.frame(0.125);
        rt.settle_all();
        rt.frame(0.016);
        let saved = rt.state.look.clone();
        click(
            &mut rt,
            &format!("variation-{}", string(&variants[0]["id"])),
        );
        assert_eq!(
            rt.state.look, saved,
            "Pressing the current accent must leave the preview unsaved"
        );
        for mode in ["dark", "light"]
            .into_iter()
            .filter(|mode| theme["swatch"].get(mode).is_some())
        {
            let case = cases.next().expect("Missing theme measurement");
            assert_eq!(case["id"], id);
            assert_eq!(case["mode"], mode);
            if theme["scheme"] == "both" {
                click(&mut rt, mode);
            }
            let samples = items(&case["samples"]);
            assert_eq!(samples.len(), variants.len());
            for step in 1..=variants.len() {
                let index = step % variants.len();
                let sample = &samples[index];
                assert_eq!(sample["id"], variants[index]["id"]);
                let key = format!("variation-{}", string(&sample["id"]));
                click(&mut rt, &key);
                rt.pointer_move(0., 0.);
                rt.settle_all();
                rt.frame(0.016);
                assert_eq!(rt.state.look["theme"], id);
                assert_eq!(rt.state.look["variations"][id], sample["id"]);
                compare_radios(
                    &rt.elements(),
                    "appearance-accents",
                    &case["label"],
                    &sample["id"],
                );
                compare_accent_strip(&mut rt, &key, index == 0, sample, &case["controls"]);
            }
        }
    }
    assert!(cases.next().is_none());
}

fn compare_accent_strip(
    rt: &mut Runtime<Window>,
    key: &str,
    first: bool,
    web: &Value,
    controls: &Value,
) {
    let elements = rt.elements();
    let details = elements
        .iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some("appearance-details"))
        .unwrap();
    let selected = elements
        .iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some(key))
        .unwrap();
    assert!(selected.item_selected);
    let [x, y, w, h] = selected.rect;
    assert_eq!([w, h], [28., 28.]);
    assert!(details.clips, "Clip the first accent at the scroll edge");
    let left = (x - details.rect[0]).round() as usize;
    let top = (y - details.rect[1]).round() as usize;
    if first {
        assert_eq!(left, 2);
    }
    assert_eq!(top, 4);
    let (width, _, pixels) = rt
        .capture_subtree_pixels("appearance-details")
        .unwrap()
        .to_rgba()
        .unwrap();
    let expected: Vec<u8> = serde_json::from_value(web["pixels"].clone()).unwrap();
    assert_eq!(expected.len(), 2 * 36 * 4);
    for (i, browser) in expected.as_chunks::<4>().0.iter().enumerate() {
        let (x, y) = if i < 36 {
            if first && i < 2 {
                continue;
            }
            (left + i - 4, top + 14)
        } else {
            (left + 14, i - 36)
        };
        let start = 4 * (y * width as usize + x);
        let native = &pixels[start..start + 4];
        assert!(
            native.iter().zip(browser).all(|(a, b)| a.abs_diff(*b) <= 3),
            "{key} accent pixel {i}: Rune {native:?}, browser {browser:?}"
        );
    }
    let accents: Vec<_> = elements
        .iter()
        .filter(|e| {
            !e.exiting
                && e.key
                    .as_deref()
                    .is_some_and(|k| k.starts_with("variation-"))
        })
        .collect();
    assert!(!accents.is_empty());
    assert_eq!(accents.len(), items(controls).len());
    for (control, style) in accents.iter().zip(items(controls)) {
        compare_ink(control.fill, &style["fill"], "accent");
        let radii: [f32; 4] = serde_json::from_value(style["corners"].clone()).unwrap();
        assert!(
            rt.instances().iter().any(|p| p
                .rect
                .iter()
                .zip(control.rect)
                .all(|(a, b)| (a - b).abs() <= 0.55)
                && p.radii.iter().zip(radii).all(|(a, b)| (a - b).abs() < 0.01)),
            "Accent corners {radii:?} at {:?}",
            control.rect
        );
    }
}

fn preview_fonts(rt: &mut Runtime<Window>, web: &Value) {
    let sample = |rt: &mut Runtime<Window>, id: &str, state: &str| {
        replace_input(rt, "filter", id);
        rt.frame(0.125);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        let expected = &web[state];
        let area = &expected["bounds"];
        compare_boxes(
            rt,
            &elements,
            &json!({"drawer": [area["x"], area["y"], area["width"], area["height"]]}),
            1280.,
        );
        let panel = elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some("panel-frame"))
            .unwrap();
        let texts = elements.iter().filter(|e| {
            !e.exiting
                && e.path.starts_with(&panel.path)
                && e.text.as_ref().is_some_and(|t| !t.is_empty())
        });
        assert!(texts.clone().any(|e| e.text.as_deref() == Some(id)));
        for e in texts {
            let face = e.text_style.as_ref().unwrap().family.as_deref().unwrap();
            assert_eq!(
                face,
                platform_family(&expected["picker"]),
                "{state} {:?}",
                e.text
            );
        }
        let line = elements
            .iter()
            .find(|e| !e.exiting && e.text.as_deref() == Some("Line 84"))
            .unwrap();
        let face = line.text_style.as_ref().unwrap().family.as_deref().unwrap();
        assert_eq!(
            face,
            platform_family(&expected["chat"]),
            "chat during {state}"
        );
    };
    put_on(rt, json!({"theme": "the-matrix", "light": false}));
    rt.frame(0.016);
    click(rt, "appearance");
    sample(rt, "the-matrix", "start");
    sample(rt, "perpetuity", "perpetuity");
    sample(rt, "catppuccin", "cat");
    click(rt, "variation-peach");
    sample(rt, "catppuccin", "accent");
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    click(rt, "appearance");
    sample(rt, "catppuccin", "reopened");
    sample(rt, "the-matrix", "back");
    sample(rt, "meridian", "shared");
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::None);
    assert_eq!(rt.state.look["theme"], "meridian");
}

fn compare_fonts(rt: &mut Runtime<Window>, fonts: &Value) {
    let before = rt.state.look.clone();
    for web in theme_samples(fonts, false) {
        let id = string(&web["id"]);
        rt.state.look["theme"] = json!(id);
        rt.state.look["light"] = json!(web["mode"] == "light");
        rt.state.version += 1;
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        let visible = elements.iter().filter(|e| !e.exiting);
        let body = visible
            .clone()
            .find(|e| e.key.as_deref() == Some("search-message"))
            .unwrap();
        let mono = visible
            .clone()
            .find(|e| e.text.as_deref() == Some(layout::TIPS[0].0))
            .unwrap();
        let heading = visible
            .clone()
            .find(|e| e.key.as_deref() == Some("details"))
            .unwrap();
        let brand = visible
            .clone()
            .find(|e| e.key.as_deref() == Some("brand"))
            .unwrap();
        for (slot, text) in [
            ("body", body),
            ("mono", mono),
            ("heading", heading),
            ("brand", brand),
        ] {
            let face = text.text_style.as_ref().unwrap().family.as_deref().unwrap();
            let expected = platform_family(&web[slot]);
            assert_eq!(face, expected, "{id} {} {slot}", web["mode"]);
        }
    }
    put_on(rt, before);
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
}

fn inspect_search(rt: &mut Runtime<Window>, web: &Value) {
    let ready = |rt: &mut Runtime<Window>| {
        wait_for(rt, |s| s.form.busy.is_none() && s.form.deferred.is_none());
        rt.settle_all();
        rt.frame(0.016);
    };
    let replace = |rt: &mut Runtime<Window>, query: &str| {
        rt.key(KeyEvent {
            key: Key::Command('a'),
            mods: rune::Mods {
                cmd: true,
                ..Default::default()
            },
        });
        rt.key(Key::Text(query.into()).into());
    };
    let cutoff = string(&web["cutoff"]);
    rt.key(Key::Command('f').into());
    ready(rt);
    compare_fonts(rt, &web["fonts"]);
    compare_search(rt, &web["initial"]);
    compare_dividers(rt, &web["initial"]);
    compare_controls(
        rt,
        &["scope", "everywhere", "mention-scope", "tab-hint"],
        &web["initial"]["controls"],
    );
    let elements = rt.elements();
    let focus = elements
        .iter()
        .find(|e| e.key.as_deref() == Some("search-focus"))
        .unwrap();
    assert_eq!(focus.fill, blue());
    assert_eq!(
        focus.rect[3],
        web["initial"]["focusHeight"].as_f64().unwrap() as f32
    );
    rt.key(Key::Tab.into());
    rt.frame(0.016);
    rt.key(Key::Text(cutoff.into()).into());
    ready(rt);
    compare_search(rt, &web["mentions"]);
    rt.key(Key::Tab.into());
    rt.frame(0.016);
    replace(rt, "zzzznomatchx9876543");
    ready(rt);
    compare_search(rt, &web["empty"]);
    click(rt, "search-action");
    ready(rt);
    compare_search(rt, &web["global"]);
    assert_focused(rt, "filter");
    replace(rt, "Ωζ");
    ready(rt);
    rt.update(|s, _| s.form.data["next"] = 1000.into());
    rt.frame(0.016);
    compare_search(rt, &web["partial"]);
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    ready(rt);
    assert!(rt.state.form.data["next"].is_null());
    compare_search(rt, &web["global"]);
    assert_focused(rt, "filter");
    replace(rt, &format!("docker {cutoff}"));
    ready(rt);
    compare_search(rt, &web["hits"]);
    rt.key(Key::Down.into());
    rt.frame(0.016);
    let id = rt.state.form.data["hits"][1]["id"].as_u64().unwrap();
    let key = format!("hit-{id}");
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.key.as_ref() == Some(&key) && e.item_selected)
    );
    rt.key(KeyEvent {
        key: Key::Tab,
        mods: rune::Mods {
            shift: true,
            ..Default::default()
        },
    });
    ready(rt);
    compare_search(rt, &web["local"]);
    let count = items(&rt.state.form.data["hits"]).len();
    rt.update(|_, tx| tx.scroll_into_view("more"));
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    click(rt, "more");
    wait_for(rt, |s| items(&s.form.data["hits"]).len() > count);
    click(rt, "filter");
    replace(rt, "hardlinks");
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert_eq!(
        rt.state.screen,
        Screen::Search,
        "Enter must not open a result of the previous query"
    );
    assert_eq!(rt.state.form.get("filter"), "hardlinks");
    rt.update(|s, tx| {
        s.search(false);
        let ticket = s.form.busy.unwrap().0;
        s.respond(ticket, Err("unavailable".into()), tx);
    });
    ready(rt);
    compare_search(rt, &web["failure"]);
    click(rt, "search-action");
    ready(rt);
    assert!(rt.state.form.error.is_empty() && !items(&rt.state.form.data["hits"]).is_empty());
    assert_focused(rt, "filter");
    rt.key(Key::Tab.into());
    rt.frame(0.016);
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::None);
}

fn compare_composer(rt: &mut Runtime<Window>, expected: &Value) {
    let width = expected["width"].as_f64().unwrap() as f32;
    rt.set_viewport((width, 800.), 1.);
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    let elements = rt.elements();
    let find = |key: &str| {
        elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap_or_else(|| panic!("{width}: missing {key}"))
    };
    let mut boxes = expected["boxes"].clone();
    if expected["count"].is_number() {
        boxes["composer-scroll"] = boxes.as_object_mut().unwrap().remove("composer").unwrap();
    }
    compare_boxes(rt, &elements, &boxes, width);
    assert_eq!(
        find("composer").label.as_deref(),
        expected["label"].as_str()
    );
    assert_eq!(find("send").label.as_deref(), expected["action"].as_str());
    assert_eq!(find("send").disabled, expected["disabled"]);
    let panel = rt
        .state
        .chat
        .composer(
            &rt.state.draft.text,
            rt.state
                .reply
                .as_ref()
                .map(|target| (target, rt.state.prefix.as_str())),
        )
        .unwrap();
    let blabbrr_core::ComposerBody::Write { placeholder, .. } = panel.body else {
        panic!("expected a writable channel")
    };
    assert_eq!(placeholder, expected["placeholder"]);
    for (i, choice) in items(&expected["choices"]).iter().enumerate() {
        let option = find(&format!("quote-option-{i}"));
        assert_eq!(option.role, "radio");
        assert_eq!(option.label.as_deref(), choice[0].as_str());
        assert_eq!(option.help.as_deref(), choice[1].as_str());
        assert_eq!(option.item_selected, choice[2]);
        assert_eq!(
            option.fill,
            if option.item_selected {
                selection()
            } else {
                Color::TRANSPARENT
            }
        );
    }
}

fn inspect_composer(rt: &mut Runtime<Window>, web: &Value) {
    compare_composer(rt, &web["blank"]);
    click(rt, "composer");
    choose_reply(rt, Key::Up);
    rt.key(Key::Text("a reply".into()).into());
    wait_for(rt, |s| s.reply.is_some() && s.plan_id.is_none());
    assert!(!rt.state.prefix.is_empty());
    for view in at_widths(&web["views"], &[1280, 604, 603, 390]) {
        compare_composer(rt, view);
    }
    for (i, name) in [QuoteMode::Never, QuoteMode::Always, QuoteMode::Auto]
        .into_iter()
        .enumerate()
    {
        let mut expected = web["views"][3].clone();
        expected["choices"] = web["modes"][i].clone();
        let selected = items(&expected["choices"])
            .iter()
            .position(|c| c[2] == true)
            .unwrap();
        click(rt, &format!("quote-option-{selected}"));
        wait_for(rt, |s| s.plan_id.is_none());
        assert_eq!(rt.state.quote, name);
        compare_composer(rt, &expected);
    }
    click(rt, "cancel-reply");
    assert!(rt.state.reply.is_none());
    assert_eq!(rt.state.draft.text, "a reply");
    for view in measured_cases(&web["lines"], &[2, 4, 8], |v| v["count"].as_u64().unwrap()) {
        let count = view["count"].as_u64().unwrap() as usize;
        rt.state.draft.replace_text(vec!["line"; count].join("\n"));
        compare_composer(rt, view);
    }
    rt.state.draft.clear();
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
}

fn inspect_pending(rt: &mut Runtime<Window>, web: &Value) {
    use blabbrr_core::Delivery;
    let failed = |s: &Window| {
        s.chat
            .pending
            .first()
            .is_some_and(|p| matches!(p.delivery, Delivery::Failed { .. }))
    };
    click(rt, "composer");
    choose_reply(rt, Key::Up);
    rt.key(Key::Text("/me".into()).into());
    wait_for(rt, |s| s.reply.is_some() && s.plan_id.is_none());
    click(rt, "quote-option-2");
    let target = rt.state.reply.clone();
    click(rt, "send");
    wait_for(rt, failed);
    let tag = rt.state.chat.pending[0].tag.clone();
    assert_eq!(rt.state.chat.pending[0].reply, target);
    for view in at_widths(web, &[1440, 1280, 720, 390]) {
        let width = view["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 800.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        let find = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap_or_else(|| panic!("{width}: missing {key}"))
        };
        let mut boxes = json!({});
        for (key, b) in view["boxes"].as_object().unwrap() {
            boxes[format!("{key}-{tag}")] = b.clone();
        }
        compare_boxes(rt, &elements, &boxes, width);
        assert_eq!(rt.scroll_at_bottom("timeline"), Some(true));
        assert_eq!(
            find(&format!("pending-nick-{tag}")).text.as_deref(),
            view["nick"].as_str()
        );
        let note = find(&format!("pending-note-{tag}"));
        assert_eq!(note.role, "alert");
        assert_eq!(note.text.as_deref(), view["note"].as_str());
        for (i, action) in items(&view["actions"]).iter().enumerate() {
            let button = find(&format!("pending-action-{i}-{tag}"));
            assert_eq!(button.role, "button");
            assert_eq!(button.text.as_deref(), action.as_str());
        }
    }
    rt.key(Key::PageUp.into());
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    assert!(rt.state.away);
    let key = format!("pending-note-{tag}");
    assert!(
        rt.find(&key)
            .is_none_or(|(_, y)| y > rt.state.timeline_top + rt.state.timeline_height)
    );
    click(rt, "jump");
    wait_until(rt, |rt| rt.scroll_at_bottom("timeline") == Some(true));
    rt.click(&format!("pending-action-0-{tag}"));
    assert!(matches!(
        rt.state.chat.pending[0].delivery,
        Delivery::Sending { .. }
    ));
    wait_for(rt, failed);
    assert_eq!(rt.state.chat.pending[0].tag, tag);
    click(rt, &format!("pending-action-1-{tag}"));
    wait_for(rt, |s| s.plan_id.is_none());
    assert!(rt.state.chat.pending.is_empty());
    assert_eq!(rt.state.reply, target);
    assert_eq!(rt.state.quote, QuoteMode::Never);
    assert_eq!(rt.state.draft.text, "/me");
    click(rt, "send");
    wait_for(rt, failed);
    let tag = rt.state.chat.pending[0].tag.clone();
    click(rt, &format!("pending-action-2-{tag}"));
    assert!(rt.state.chat.pending.is_empty());
    assert!(rt.state.draft.text.is_empty());
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
}

fn inspect_suggestions(rt: &mut Runtime<Window>, web: &Value) {
    let cases = [(1280, 800), (720, 590), (390, 800)]
        .map(|(w, h)| ["@", "🦀 @pperc", "@nobodyhereever"].map(|draft| json!([w, h, draft])));
    for view in measured_cases(web, cases.as_flattened(), |v| {
        json!([v["width"], v["height"], v["draft"]])
    }) {
        let width = view["width"].as_f64().unwrap() as f32;
        let height = view["height"].as_f64().unwrap() as f32;
        rt.set_viewport((width, height), 1.);
        rt.frame(0.016);
        let draft = string(&view["draft"]);
        replace_input(rt, "composer", draft);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        let find = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap_or_else(|| panic!("{width}: missing {key} for {draft}"))
        };
        let boxes = view["boxes"].clone();
        compare_boxes(rt, &elements, &boxes, width);
        let panel = rt.state.suggestions().unwrap();
        assert_eq!(panel.note.as_deref(), view["note"].as_str());
        assert_eq!(find("composer").role, "combobox");
        assert_eq!(find("composer").expanded, view["expanded"].as_bool());
        if let Some(note) = view["note"].as_str() {
            assert_eq!(find("suggestions-message").text.as_deref(), Some(note));
            assert_eq!(find("suggestions-message").role, "status");
            rt.key(Key::Escape.into());
            rt.frame(0.016);
            assert!(rt.state.suggestions().is_none());
            replace_input(rt, "composer", "reset");
        } else {
            assert_eq!(find("suggestions-list").role, "listbox");
            assert_eq!(
                find("suggestions-list").label.as_deref(),
                view["label"].as_str()
            );
            assert_eq!(find("complete-0").role, "option");
            assert_eq!(find("complete-0").fill, selection());
            assert!(find("complete-0").item_selected);
            if draft == "@" {
                assert!(panel.options.len() > 10);
                let activity = view["activity"].as_str().expect("a recent speaker");
                assert!(elements.iter().any(|e| {
                    !e.exiting
                        && e.key
                            .as_ref()
                            .is_some_and(|key| key.starts_with("mention-active-"))
                        && e.text.as_deref() == Some(activity)
                }));
            } else {
                assert_eq!(panel.options.len(), 1);
                assert_eq!(
                    find("mention-nick-0").text.as_deref(),
                    view["nick"].as_str()
                );
                assert_eq!(
                    find("mention-mark-0").text.as_deref(),
                    view["role"].as_str()
                );
                assert_eq!(
                    panel.options[0].highlight.as_ref().unwrap().text,
                    view["match"]
                );
            }
        }
    }
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    replace_input(rt, "composer", "@");
    rt.settle_all();
    rt.frame(0.016);
    let last = rt.state.suggestions().unwrap().options.len() - 1;
    rt.key(Key::Up.into());
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    assert_eq!(rt.state.suggestions().unwrap().active, Some(last));
    assert!(
        rt.find(&format!("complete-{last}")).unwrap().1
            < rt.state.timeline_top + rt.state.timeline_height
    );
    rt.key(Key::Down.into());
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    assert_eq!(rt.state.suggestions().unwrap().active, Some(0));
    let (x, y) = rt.find("complete-2").unwrap();
    rt.pointer_move(x, y);
    rt.frame(0.016);
    assert_eq!(rt.state.suggestions().unwrap().active, Some(2));
    rt.key(Key::Escape.into());
    rt.key(Key::Text("c".into()).into());
    rt.frame(0.016);
    assert!(rt.state.suggestions().is_none());
    rt.key(Key::Backspace.into());
    rt.key(Key::Backspace.into());
    rt.frame(0.016);
    for key in [Key::Tab, Key::Enter] {
        replace_input(rt, "composer", "@copper");
        rt.key(key.into());
        rt.frame(0.016);
        assert_eq!(rt.state.draft.text, "CopperComet: ");
    }
    replace_input(rt, "composer", "🦀 @pperc");
    rt.settle_all();
    rt.frame(0.016);
    click(rt, "complete-0");
    assert_eq!(rt.state.draft.text, "🦀 CopperComet ");
    assert!(rt.state.draft.focused);
    assert!(rt.state.suggestions().is_none());
    rt.state.draft.clear();
    rt.frame(0.016);
}

fn check_contrast(ink: Color, fill: Color, name: &str) {
    let (a, b) = (ink.luminance(), fill.luminance());
    let ratio = (a.max(b) + 0.05) / (a.min(b) + 0.05);
    assert!(ratio >= 4.5, "Low contrast in {name}, {ratio:.2} to 1");
}

fn compare_ink(native: Color, web: &Value, name: &str) {
    let lab: [f32; 4] = serde_json::from_value(web.clone()).unwrap();
    let expected = Color::from_oklab(lab).to_oklab();
    let actual = native.to_oklab();
    assert!(
        actual
            .iter()
            .zip(expected)
            .all(|(a, b)| (a - b).abs() < 0.002),
        "{name}: Rune {actual:?}, Chromium {expected:?}"
    );
}

fn compare_irc(
    message: &Message,
    row: &blabbrr_core::Row,
    sample: &Value,
    size: f32,
    settings: &Value,
) {
    let mut prefs = settings.clone();
    for mode in ["light", "dark"] {
        prefs["light"] = json!(mode == "light");
        theme::use_theme(&prefs, true, None);
        let ink = conversation::body_ink(message, row.quote);
        let line = conversation::inline(&row.pieces, &row.links, row.inline_author(), size, ink);
        assert_eq!(line.body, sample["text"]);
        let runs: Vec<_> = row
            .pieces
            .iter()
            .zip(&line.spans[line.spans.len() - row.pieces.len()..])
            .filter(|(piece, _)| piece.look.is_some())
            .collect();
        let styles = items(&sample[mode]);
        assert_eq!(runs.len(), styles.len());
        assert!(styles.len() >= 6);
        for ((piece, span), style) in runs.into_iter().zip(styles) {
            assert_eq!(piece.text, style["text"]);
            let glyph = span.color.unwrap_or(ink);
            compare_ink(glyph, &style["color"], &piece.text);
            assert_eq!(span.mono, style["mono"], "Monospace {}", piece.text);
            assert_eq!(span.italic, style["italic"], "Italic {}", piece.text);
            assert_eq!(
                span.weight.unwrap_or(400.),
                style["weight"].as_f64().unwrap() as f32,
                "Weight {}",
                piece.text
            );
            compare_ink(
                span.bg.unwrap_or(Color::TRANSPARENT),
                &style["bg"],
                &piece.text,
            );
            assert!(
                (span.size.unwrap_or(size) - style["size"].as_f64().unwrap() as f32).abs() < 0.01
            );
            let strike = line
                .strikes
                .iter()
                .find(|&&(from, to, _)| from == span.start as usize && to == span.end as usize)
                .map(|&(_, _, color)| color.unwrap_or(glyph));
            let underline = line
                .links
                .iter()
                .map(|anchor| anchor.line(TextStyle::new(size, 400.), false))
                .find(|line| {
                    line.range().start <= span.start as usize
                        && line.range().end >= span.end as usize
                })
                .and_then(|line| line.decoration_color())
                .or(span.underline);
            for (name, decoration) in [("underline", underline), ("strike", strike)] {
                assert_eq!(
                    decoration.is_some(),
                    !style[name].is_null(),
                    "{name} {}",
                    piece.text
                );
                if let Some(color) = decoration {
                    compare_ink(color, &style[name], &format!("{name} {}", piece.text));
                }
            }
        }
    }
    theme::use_theme(settings, true, None);
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies styled messages"]
fn styled_lines() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1440., 900.));
    wait_until(&mut rt, |rt| {
        rt.find("msg-84").is_some() && !rt.state.chat.roster.members().is_empty()
    });
    for view in at_widths(&web, &[1440, 1140]) {
        let width = view["width"].as_f64().unwrap() as f32;
        let mode = if width == 1440. { "dark" } else { "light" };
        rt.state.look["theme"] = json!("meridian");
        rt.state.look["light"] = json!(mode == "light");
        rt.state.version += 1;
        rt.set_viewport((width, 900.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let samples = items(&view["samples"]);
        assert_eq!(samples.len(), 3);
        let s = &rt.state;
        let elements = rt.elements();
        for (id, sample) in (82..=84).zip(samples) {
            assert_eq!(sample["id"], id);
            let row = s
                .chat
                .rows
                .iter()
                .find(|r| s.chat.lines[r.first].id == id)
                .unwrap();
            assert!(
                row.pieces
                    .iter()
                    .any(|p| p.nick.is_some() && p.text == "ash")
            );
            let key = format!("text-{id}");
            let text = elements
                .iter()
                .find(|e| !e.exiting && e.key.as_ref() == Some(&key))
                .unwrap();
            assert_eq!(text.text.as_deref(), sample["text"].as_str());
            let [left, top, w, h] = text.rect;
            let offset = sample["text"].as_str().unwrap().find("ash").unwrap() + 1;
            let x = (1..w as usize)
                .map(|dx| left + dx as f32)
                .find(|&x| rt.text_offset_at(&key, x, top + h / 2.) == Some(offset))
                .unwrap();
            let name = items(&sample[mode])
                .iter()
                .find(|p| p["text"] == "ash")
                .unwrap();
            let ink = Color::from_oklab(serde_json::from_value(name["underline"].clone()).unwrap())
                .premul_srgb(1.);
            let lines = rt
                .instances()
                .iter()
                .filter(|p| {
                    let [l, t, width, height] = p.rect;
                    l < x
                        && l + width > x
                        && top <= t
                        && t < top + h
                        && height <= 2.
                        && p.fill.iter().zip(ink).all(|(a, b)| (a - b).abs() < 0.003)
                })
                .count();
            assert_eq!(lines, 2, "Painted decorations for {id} in {mode}");
            compare_irc(
                &s.chat.lines[row.first],
                row,
                sample,
                TranscriptLine::new(s, width < 1280., row.lead).size,
                &s.look,
            );
        }
    }
}

fn inspect_transcript(rt: &mut Runtime<Window>, views: &Value) {
    let quote = views[0]["samples"][1]["id"].as_u64().unwrap();
    rt.update(|s, tx| s.jump(s.chat.active.unwrap(), quote, tx));
    wait_for(rt, |s| s.chat.flash == Some(quote));
    for view in at_widths(views, &[1280, 390]) {
        let width = view["width"].as_f64().unwrap() as f32;
        let compact = width < 1280.;
        rt.set_viewport((width, 800.), 1.);
        rt.frame(0.016);
        rt.update(|_, tx| tx.scroll_key_to(format!("msg-{quote}"), 240.));
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        let find = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap_or_else(|| panic!("missing {key} at {width}px"))
        };
        for sample in items(&view["samples"]) {
            let id = sample["id"].as_u64().unwrap();
            let origin = find(&format!("line-{id}")).rect;
            let text = find(&format!("text-{id}"));
            assert_eq!(text.text.as_deref(), sample["text"].as_str());
            compare_ink(
                text.text_color.unwrap(),
                &sample["color"],
                sample["text"].as_str().unwrap(),
            );
            if let Some(links) = sample["links"].as_array() {
                let actual: Vec<_> = elements
                    .iter()
                    .filter(|e| {
                        e.role == "link" && e.path.starts_with(&format!("{}#link-", text.path))
                    })
                    .collect();
                assert_eq!(actual.len(), links.len());
                for (link, expected) in actual.iter().zip(links) {
                    assert_eq!(link.label.as_deref(), expected.as_str());
                    let [x, y, w, h] = link.rect;
                    let (x, y) = (x + w / 2., y + h / 2.);
                    rt.pointer_move(x, y);
                    rt.frame(0.016);
                    rt.button_down(x, y, rune::PointerButton::Middle);
                    rt.button_up(x, y, rune::PointerButton::Middle);
                    rt.frame(0.016);
                    assert_eq!(
                        json!(rt.take_url_requests()),
                        json!([expected]),
                        "styled link target"
                    );
                }
                let s = &rt.state;
                let row = s
                    .chat
                    .rows
                    .iter()
                    .find(|r| s.chat.lines[r.first].id == id)
                    .unwrap();
                compare_irc(
                    &s.chat.lines[row.first],
                    row,
                    sample,
                    TranscriptLine::new(s, compact, row.lead).size,
                    &s.look,
                );
                continue;
            }
            let mut boxes = json!({});
            for (key, field) in [("text", "box"), ("quote", "rule")] {
                if sample[field].is_null() {
                    continue;
                }
                let mut b: [f32; 4] = serde_json::from_value(sample[field].clone()).unwrap();
                b[0] += origin[0];
                b[1] += origin[1];
                boxes[format!("{key}-{id}")] = json!(b);
            }
            compare_boxes(rt, &elements, &boxes, width);
            if sample["rule"].is_array() {
                compare_ink(
                    find(&format!("quote-{id}")).fill,
                    &sample["ruleColor"],
                    "quote rule",
                );
            }
        }
    }
    rt.set_viewport((1280., 800.), 1.);
    rt.update(|s, tx| s.latest(tx));
    wait_for(rt, |s| !s.chat.loading && !s.chat.has_newer && !s.away);
}

fn sweep_message_actions(rt: &mut Runtime<Window>) {
    let owners = |rt: &Runtime<Window>| {
        rt.elements()
            .into_iter()
            .filter(|e| !e.exiting && e.opacity > 0.)
            .filter_map(|e| e.key?.strip_prefix("message-actions-")?.parse::<u64>().ok())
            .collect::<Vec<_>>()
    };
    let top = rt.state.timeline_top;
    let bottom = top + rt.state.timeline_height;
    let points: Vec<_> = rt
        .state
        .chat
        .lines
        .iter()
        .filter_map(|m| {
            let (x, y) = rt.find(&format!("body-{}", m.id))?;
            (y > top && y < bottom && rt.find(&format!("message-actions-{}", m.id)).is_some())
                .then_some((x, y))
        })
        .take(6)
        .collect();
    let mut visited = std::collections::HashSet::new();
    for (x, y) in points {
        rt.pointer_move(x, y);
        rt.frame(0.016);
        rt.frame(0.016);
        let visible = owners(rt);
        assert!(visible.len() <= 1, "multiple action bars: {visible:?}");
        if let [id] = visible.as_slice() {
            assert!(
                rt.contains(&format!("line-{id}"), x, y),
                "actions on the wrong message: {id}"
            );
            visited.insert(*id);
        }
    }
    assert!(visited.len() >= 3);
    let (x, y) = rt.find("composer").unwrap();
    rt.pointer_move(x, y);
    rt.frame(0.016);
    assert!(owners(rt).is_empty());
}

fn inspect_message_actions(rt: &mut Runtime<Window>, web: &Value) {
    let send = |rt: &mut Runtime<Window>, text: &str| {
        let previous = rt.state.chat.lines.last().unwrap().id;
        replace_input(rt, "composer", text);
        rt.key(Key::Enter.into());
        let matches = |m: &Message| m.id > previous && m.mine && m.text.ends_with(text);
        wait_for(rt, |s| {
            s.chat.pending.is_empty() && s.chat.lines.iter().any(&matches)
        });
        rt.state
            .chat
            .lines
            .iter()
            .rev()
            .find(|m| matches(m))
            .unwrap()
            .id
    };
    let original = send(rt, "A short original");
    click(rt, &format!("fast-reply-{original}"));
    wait_for(rt, |s| s.reply.is_some() && s.plan_id.is_none());
    click(rt, "quote-option-1");
    wait_for(rt, |s| s.plan_id.is_none());
    assert_eq!(rt.state.quote, QuoteMode::Always);
    let id = send(rt, "Checking message actions");
    let raw = rt
        .state
        .chat
        .lines
        .iter()
        .find(|m| m.id == id)
        .unwrap()
        .text
        .clone();
    let reply = format!("reply-context-{id}");
    let copy = format!("copy-{id}");
    let views = web["views"].as_array().unwrap();
    assert_eq!(views.len(), 3);
    for view in views {
        let width = view["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 800.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let (x, y) = rt.find(&format!("body-{id}")).unwrap();
        rt.pointer_move(x, y);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        let find = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap_or_else(|| panic!("missing {key} at {width}px"))
        };
        let origin = find(&format!("line-{id}")).rect;
        let mut boxes = json!({});
        for (key, bounds) in [
            ("message-actions", &view["actions"]),
            ("reply-context", &view["reply"]),
            ("text", &view["text"]),
            ("fast-reply", &view["buttons"][0]["box"]),
            ("copy", &view["buttons"][1]["box"]),
        ] {
            let mut b: [f32; 4] = serde_json::from_value(bounds.clone()).unwrap();
            b[0] += origin[0];
            b[1] += origin[1];
            boxes[format!("{key}-{id}")] = json!(b);
        }
        compare_boxes(rt, &elements, &boxes, width);
        assert_eq!(find(&reply).role, "button");
        assert_eq!(find(&reply).help.as_deref(), view["help"].as_str());
        for (i, key) in ["fast-reply", "copy"].iter().enumerate() {
            let button = find(&format!("{key}-{id}"));
            assert_eq!(button.role, "button");
            assert_eq!(
                button.label.as_deref(),
                view["buttons"][i]["label"].as_str()
            );
            assert_eq!(button.help.as_deref(), view["buttons"][i]["title"].as_str());
        }
    }
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    let hint = |rt: &Runtime<Window>| {
        rt.elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_ref() == Some(&copy))
            .unwrap()
            .help
            .unwrap()
    };
    for result in [Ok(()), Err(rune::CopyError::Failed("denied".into()))] {
        click(rt, &copy);
        let write = rt.take_copy_request().expect("copy the raw reply");
        assert_eq!(write.content().text(), raw);
        assert_eq!(hint(rt), "Copy text");
        let accepted = result.is_ok();
        assert!(rt.complete_copy(write.id().unwrap(), result));
        rt.frame(0.016);
        assert_eq!(hint(rt), if accepted { "Copied" } else { "Copy text" });
        for _ in 0..16 {
            rt.frame(0.1);
        }
        assert_eq!(hint(rt), "Copy text");
    }
    rt.key(Key::PageUp.into());
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    assert!(rt.state.away);
    sweep_message_actions(rt);
    rt.update(|s, tx| s.latest(tx));
    rt.frame(0.016);
    click(rt, &reply);
    wait_for(rt, |s| s.chat.flash == Some(original));
    if rt.find("jump").is_some() {
        click(rt, "jump")
    }
    inspect_transcript(rt, &web["transcript"]);
}

fn inspect_network_groups(rt: &mut Runtime<Window>, web: &Value) {
    let id = rt.state.chat.network().unwrap().id;
    let active = format!("room-{}", rt.state.chat.active.unwrap());
    let name = format!("network-{id}");
    let fold = format!("fold-{id}");
    named_control(&rt.elements(), "sidebar", "navigation", &web["label"]);
    let option = |rt: &mut Runtime<Window>, mode: &str| {
        click(rt, "settings");
        click(rt, "section-Interface");
        click(rt, &format!("networkClick-{mode}"));
        settled(rt);
        wait_for(rt, |s| s.chat.preferences["networkClick"] == mode);
        click(rt, "close");
    };
    for (key, expected) in [(&fold, &web["separate"]), (&name, &web["combined"])] {
        if key == &name {
            option(rt, "fold");
            assert!(rt.find(&fold).is_none());
            assert!(rt.find(&format!("server-{id}")).is_none());
            assert!(rt.find(&format!("join-{id}")).is_none());
        }
        assert_eq!(items(expected).len(), 3);
        for (i, state) in items(expected).iter().enumerate() {
            if i > 0 {
                click(rt, key);
            }
            let elements = rt.elements();
            let button = elements
                .iter()
                .find(|e| !e.exiting && e.key.as_ref() == Some(key))
                .unwrap();
            assert_eq!(button.expanded, state.as_bool(), "expanded state of {key}");
            assert!(rt.find(&active).is_some());
        }
    }
    option(rt, "messages");
    assert!(rt.find(&fold).is_some());
}

fn inspect_muted(rt: &mut Runtime<Window>, web: &Value) {
    let states = items(&web["states"]);
    assert_eq!(states.len(), 3);
    for (i, state) in states.iter().enumerate() {
        if i > 0 {
            click(rt, "muted-networks");
        }
        let elements = rt.elements();
        let region = named_control(&elements, "muted-group", "region", &web["group"]);
        let button = named_control(&elements, "muted-networks", "button", &state["label"]);
        assert!(button.path.starts_with(&region.path));
        assert_eq!(button.expanded, state["expanded"].as_bool());
        let active = format!("room-{}", rt.state.chat.active.unwrap());
        assert!(elements.iter().any(|e| !e.exiting
            && e.key.as_ref() == Some(&active)
            && e.path.starts_with(&region.path)));
    }
}

fn compare_private_rooms(rt: &mut Runtime<Window>, web: &Value, query: u64) {
    let settings = rt.state.look.clone();
    rt.state.look["theme"] = json!("meridian");
    rt.state.look["light"] = json!(false);
    let sizes: Vec<_> = (0..layout::SIZES.len() as u64).collect();
    for sample in measured_cases(web, &sizes, |v| v["size"].as_u64().unwrap()) {
        rt.state.look["size"] = sample["size"].clone();
        rt.state.version += 1;
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        let room = elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(&format!("room-{query}")))
            .unwrap();
        let name = elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(&format!("room-{query}-name")))
            .unwrap();
        assert_eq!(name.text, room.label);
        compare_ink(name.text_color.unwrap(), &sample["ink"], "active DM");
        let key = String::from("directClosed");
        let section = elements
            .iter()
            .find(|e| !e.exiting && e.key.as_ref() == Some(&key))
            .unwrap();
        let heading = elements
            .iter()
            .find(|e| !e.exiting && e.path.starts_with(&section.path) && e.text.is_some())
            .unwrap();
        assert_eq!(heading.text.as_deref(), sample["label"]["text"].as_str());
        for (item, field) in [(heading, "inset"), (name, "indent")] {
            let indent = sample[field].as_f64().unwrap() as f32;
            let actual = item.rect[0] - room.rect[0];
            assert!(
                (actual - indent).abs() < 1.,
                "{:?} inset: Rune {actual}, Chromium {indent}",
                item.text
            );
        }
        assert!(
            (section.rect[1] + section.rect[3] - room.rect[1]).abs() < 1.,
            "Direct messages should sit directly above its first conversation"
        );
        let top = sample["label"]["top"].as_f64().unwrap() as f32;
        assert!((heading.rect[1] - section.rect[1] - top).abs() < 1.);
        compare_controls(rt, &[&key], &sample["style"]);
    }
    rt.state.look = settings;
    rt.state.version += 1;
    rt.frame(0.016);
}

fn inspect_client(rt: &mut Runtime<Window>) {
    let web = compare_layout(rt);
    let dialogs = &web["dialogs"];
    choose_size(rt, layout::DEFAULT_SIZE);
    compare_colors(rt, &web["colors"]);
    let rosters = &web["rosters"];
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    let lounge = rt.state.chat.active.unwrap();
    inspect_composer(rt, &web["compose"]);
    inspect_pending(rt, &web["pending"]);
    inspect_suggestions(rt, &web["suggestions"]);
    inspect_message_actions(rt, &web["messageActions"]);
    inspect_network_groups(rt, &web["networks"]["groups"]);
    inspect_settings(rt, &web["settingsViews"]);
    inspect_appearance(rt, &web["appearance"]);
    inspect_search(rt, &web["search"]);
    inspect_conversations(rt, &web["conversations"]);
    inspect_topics(rt, &web["conversations"]["topics"]);
    let announce = rt
        .state
        .chat
        .channels
        .iter()
        .find(|room| room.name == "#announce")
        .unwrap()
        .id;
    click(rt, &format!("room-{announce}"));
    wait_for(rt, |s| {
        s.chat.active == Some(announce) && matches!(s.chat.roster.state, RosterState::Ready { .. })
    });
    rt.settle_all();
    rt.frame(0.016);
    compare_boxes(rt, &rt.elements(), &rosters["small"], 1280.);
    click(rt, &format!("room-{lounge}"));
    wait_for(rt, |s| {
        s.chat.active == Some(lounge)
            && matches!(s.chat.roster.state, RosterState::Ready { .. })
            && !s.chat.loading
    });
    rt.set_viewport((720., 760.), 1.);
    rt.frame(0.016);
    assert!(rt.find("sidebar").is_none());
    assert!(rt.find("people-panel").is_none());
    let (id, author_y, body_y) = rt
        .state
        .chat
        .lines
        .iter()
        .find_map(|m| {
            let (_, author) = rt.find(&format!("author-{}", m.id))?;
            let (_, body) = rt.find(&format!("body-{}", m.id))?;
            (author > 135. && body < 570.).then_some((m.id, author, body))
        })
        .expect("a visible message with a sender");
    assert!(
        author_y + 10. < body_y,
        "the compact transcript stacks the sender above the message"
    );
    click(rt, &format!("copy-{id}"));
    let copy = rt.take_copy_request().expect("copy a single message");
    assert_eq!(
        copy.content().text(),
        rt.state
            .chat
            .lines
            .iter()
            .find(|m| m.id == id)
            .unwrap()
            .text
    );
    click(rt, "members");
    compare_boxes(rt, &rt.elements(), &rosters["narrow"], 720.);
    click(rt, "close-people");
    click(rt, "channels");
    assert!(rt.find("channels-panel").is_some());
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    rt.set_viewport((1040., 760.), 1.);
    rt.frame(0.016);
    assert!(rt.find("sidebar").is_some());
    assert!(rt.find("people-panel").is_none());
    rt.key(Key::Command('k').into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::Jump);
    compare_dialog(rt, dialogs, "palette");
    inspect_jump(rt, &dialogs["jump"]);
    assert!(rt.find("add").is_some());
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    settled(rt);
    assert_eq!(rt.state.screen, Screen::Add);
    compare_dialog(rt, dialogs, "setup");
    assert!(rt.find("preset-1").is_none());
    click(rt, "reveal");
    assert!(rt.find("preset-1").is_some());
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::Add);
    assert!(rt.find("preset-1").is_none());
    click(rt, "custom");
    assert_eq!(rt.state.screen, Screen::Setup);
    assert!(rt.find("field-nick").is_some());
    click(rt, "close");
    click(rt, "members");
    wait_for(rt, |s| !s.chat.roster.members().is_empty());
    let member = "member-CopperComet";
    compare_boxes(rt, &rt.elements(), &rosters["sheet"], 1040.);
    let total_y = rt.find("people-total").unwrap().1;
    rt.update(|_, tx| tx.scroll_to_bottom_instant("people"));
    rt.frame(0.016);
    assert!(rt.find(member).is_none_or(|(_, y)| y < total_y));
    assert_eq!(rt.find("people-total").unwrap().1, total_y);
    click(rt, "people-filter");
    rt.key(Key::Text("copper".into()).into());
    rt.frame(0.016);
    let total = rt
        .elements()
        .into_iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some("people-total"))
        .unwrap();
    let count = rt.state.chat.roster.members().len();
    assert_eq!(total.text, Some(format!("1 of {count} people")));
    click(rt, member);
    assert_eq!(rt.state.screen, Screen::None);
    assert_eq!(rt.state.draft.text, "CopperComet: ");
    assert_focused(rt, "composer");
    rt.key(Key::Text("hey 🦀    ".into()).into());
    rt.frame(0.016);
    click(rt, "members");
    let (x, y) = rt.find(member).expect("member actions");
    rt.secondary_down(x, y);
    rt.secondary_up(x, y);
    rt.frame(0.016);
    assert!(matches!(rt.state.screen, Screen::Members { .. }));
    assert!(rt.find("moderate-CopperComet-trigger").is_none());
    assert!(rt.find("move-ban").is_none());
    click(rt, "mention");
    assert_eq!(rt.state.draft.text, "CopperComet: hey 🦀 CopperComet ");
    inspect_moderation(rt, rosters);
    assert_eq!(rt.state.draft.text, "CopperComet: hey 🦀 CopperComet ");
    rt.update(|s, _| s.draft.replace_text_recorded(String::new()));
    rt.frame(0.016);
    rt.key(Key::Command('f').into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::Search);
    compare_dialog(rt, dialogs, "search");
    assert_eq!(
        rt.state
            .chat
            .search_plan("", rt.state.form.get("place"), 0)
            .place,
        "everywhere"
    );
    rt.key(Key::Tab.into());
    rt.frame(0.016);
    assert_eq!(rt.state.form.get("place"), "mentions");
    click(rt, "scope");
    click(rt, "close");
    rt.key(Key::Command('f').into());
    rt.frame(0.016);
    assert_eq!(rt.state.form.get("place"), "here");
    click(rt, "filter");
    rt.key(Key::Text("docker".into()).into());
    rt.frame(0.016);
    wait_for(rt, |s| s.form.data["hits"].is_array());
    settled(rt);
    let hit = &rt.state.form.data["hits"][0];
    let id = hit["id"].as_u64().expect("demo search result");
    let room = hit["buffer"].as_u64().unwrap();
    click(rt, &format!("hit-{id}"));
    wait_for(rt, |s| {
        s.chat.active == Some(room) && s.chat.lines.iter().any(|m| m.id == id)
    });
    assert_eq!(rt.state.chat.flash, Some(id));
    let (_, y) = rt
        .find(&format!("msg-{id}"))
        .expect("search lands on a mounted row");
    assert!((65.0..680.0).contains(&y), "result off screen {y}");
    let (x, y) = rt.find(&format!("body-{id}")).unwrap();
    rt.secondary_down(x, y);
    rt.secondary_up(x, y);
    rt.frame(0.016);
    click(rt, "reply");
    wait_for(rt, |s| s.plan_id.is_none());
    assert_eq!(rt.state.reply.as_ref().map(|r| r.to), Some(id));
    click(rt, "quote-option-1");
    assert_eq!(rt.state.quote, QuoteMode::Always);
    let other = rt
        .state
        .chat
        .channels
        .iter()
        .find(|c| c.kind == "channel" && c.id != room)
        .unwrap()
        .id;
    click(rt, &format!("room-{other}"));
    assert!(rt.state.reply.is_none());
    click(rt, &format!("room-{room}"));
    assert_eq!(rt.state.reply.as_ref().map(|r| r.to), Some(id));
    assert_eq!(rt.state.quote, QuoteMode::Always);
    click(rt, "cancel-reply");
    if rt.find("jump").is_some() {
        click(rt, "jump")
    }
    wait_for(rt, |s| !s.chat.loading && !s.chat.has_newer);
    click(rt, "details");
    click(rt, "modes");
    inspect_modes(rt, room);
    click(rt, "close");
    let network = rt.state.chat.network().unwrap().id;
    let [x, y, width, height] = rt
        .elements()
        .into_iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some(&format!("network-row-{network}")))
        .unwrap()
        .rect;
    let control = |rt: &Runtime<Window>, key: &str| {
        rt.elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap()
    };
    for fraction in [0.05, 0.17, 0.35, 0.7, 0.94] {
        let point = (x + fraction * width, y + height / 2.);
        rt.pointer_move(point.0, point.1);
        rt.frame(0.016);
        let grip = control(rt, &format!("network-grip-{network}"));
        let expected = &web["networks"]["grip"];
        assert_eq!(Some(f64::from(grip.opacity)), expected["opacity"].as_f64());
        assert!((grip.rect[2] - expected["width"].as_f64().unwrap() as f32).abs() < 1.);
        assert!(
            (grip.rect[0] + grip.rect[2] - x).abs() < 1.,
            "grip in sidebar gutter"
        );
        rt.secondary_down(point.0, point.1);
        rt.secondary_up(point.0, point.1);
        rt.frame(0.016);
        let menu: Vec<_> = rt
            .elements()
            .into_iter()
            .filter(|e| {
                !e.exiting
                    && e.key.as_deref().is_some_and(|k| {
                        k.starts_with("network-action-") && k != "network-action-Read"
                    })
            })
            .map(|e| e.label)
            .collect();
        assert_eq!(
            json!(menu),
            web["networks"]["actions"],
            "right click at {fraction} of the server row"
        );
        rt.key(Key::Escape.into());
        rt.settle_all();
        rt.frame(0.016);
        assert!(rt.find("network-action-Edit").is_none());
    }
    let trigger = format!("manage-{network}-trigger");
    click(rt, &trigger);
    let (x, y) = rt.find("network-action-Edit").unwrap();
    rt.pointer_move(x, y);
    rt.frame(0.016);
    assert_eq!(
        Some(f64::from(control(rt, &trigger).opacity)),
        web["networks"]["openOpacity"].as_f64()
    );
    let [left, top, _, h] = control(rt, &trigger).rect;
    let [mx, my, _, _] = control(rt, &format!("manage-{network}-menu")).rect;
    for (key, actual) in [("left", mx - left), ("gap", my - top - h)] {
        let expected = web["networks"][key].as_f64().unwrap() as f32;
        assert!(
            (actual - expected).abs() <= 1.,
            "server menu {key}: {actual}, web {expected}"
        );
    }
    click(rt, "network-action-Edit");
    settled(rt);
    assert!(rt.state.form.get("address").starts_with("127.0.0.1"));
    click(rt, "close");
    click(rt, "details");
    click(rt, "mute");
    settled(rt);
    wait_for(rt, |s| s.chat.channel().unwrap().muted);
    click(rt, "details");
    click(rt, "mute");
    settled(rt);
    wait_for(rt, |s| !s.chat.channel().unwrap().muted);
    click(rt, &format!("manage-{network}-trigger"));
    click(rt, "network-action-Mute");
    settled(rt);
    wait_for(rt, |s| s.chat.network().unwrap().muted);
    inspect_muted(rt, &web["networks"]["groups"]);
    room_menu(rt, room);
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.key.as_deref() == Some("room-action-Unmute")
                && e.label.as_deref() == Some("Unmute Simnet"))
    );
    click(rt, "room-action-Unmute");
    settled(rt);
    assert!(
        !rt.state.chat.network().unwrap().muted,
        "unmute the network from its room"
    );
    wait_for(rt, |s| !s.chat.channel().unwrap().muted);
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    let help = rt
        .state
        .chat
        .channels
        .iter()
        .find(|c| c.name == "#help")
        .unwrap()
        .id;
    click(rt, &format!("room-{help}"));
    wait_for(rt, |s| s.chat.active == Some(help) && !s.chat.loading);
    previews(rt, &web["previews"]);
    click(rt, &format!("room-{room}"));
    wait_for(rt, |s| s.chat.active == Some(room) && !s.chat.loading);
    rt.set_viewport((1040., 760.), 1.);
    rt.frame(0.016);
    click(rt, "settings");
    compare_dialog(rt, dialogs, "settings");
    click(rt, "section-Interface");
    click(rt, "close");
    click(rt, "appearance");
    click(rt, "light");
    assert_eq!(rt.state.look["light"], true);
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    click(rt, "settings");
    click(rt, "statusMessages-each");
    settled(rt);
    assert_eq!(rt.state.chat.preferences["statusMessages"], "each");
    click(rt, "close");
    click(rt, "settings");
    click(rt, "section-Notifications");
    inspect_pings(rt);
    click(rt, "channels");
    assert!(rt.find("add-network").is_none());
    assert!(rt.find("people-filter").is_some());
    click(rt, "close-people");
    assert!(rt.find("people-filter").is_none());
    assert_focused(rt, "members");
    click(rt, "channels");
    click(rt, "composer");
    rt.key(Key::Text("/query CopperComet Hello from Rune".into()).into());
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    wait_for(rt, |s| {
        s.chat.channel().is_some_and(|c| c.kind == "query")
            && s.chat.lines.iter().any(|m| m.text == "Hello from Rune")
    });
    let query = rt.state.chat.active.unwrap();
    compare_private_rooms(rt, &web["privateRooms"], query);
    check_selection_hover(rt, &format!("room-{query}"));
    assert_eq!(room_menu(rt, query), web["conversations"]["query"]);
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert!(rt.state.overlay.is_none());
    assert_eq!(rt.state.chat.active, Some(query));
    room_menu(rt, announce);
    click(rt, "room-action-Leave");
    wait_for(rt, |s| {
        !s.chat
            .channels
            .iter()
            .any(|c| c.id == announce && !c.closed)
    });
    assert_eq!(rt.state.chat.active, Some(query));
    click(rt, "settings");
    click(rt, "section-Account");
    let current = env::var("BLABBRR__DEMO_PASSWORD").unwrap();
    let password = format!("{current} changed");
    for (i, value) in [&current, &password, &password].iter().enumerate() {
        click(rt, &format!("password-input-{i}"));
        rt.paste(value.to_string());
        rt.frame(0.016);
    }
    let button = rt.find("save-password");
    click(rt, "save-password");
    wait_until(rt, |rt| {
        rt.elements()
            .iter()
            .any(|el| el.key.as_deref() == Some("success-toast") && el.role == "status")
    });
    assert_eq!(rt.state.form.section(), Some(layout::Section::Account));
    assert_eq!(
        rt.find("save-password"),
        button,
        "Success should not move the form"
    );
    assert!(
        rt.elements()
            .iter()
            .any(|el| el.key.as_deref() == Some("success-message")
                && el.text.as_deref()
                    == Some("Password changed. Every other device is signed out."))
    );
    rt.frame(4.1);
    assert!(rt.find("success-toast").is_none());
    click(rt, "save-password");
    assert!(rt.find("password-feedback").is_some());
    assert!(
        rt.elements()
            .iter()
            .any(|el| el.key.as_deref() == Some("password-input-0") && el.focused)
    );
    click(rt, "logout");
    wait_for(rt, |s| s.chat.auth == Auth::Locked);
    assert!(rt.state.chat.lines.is_empty());
    assert!(rt.state.drafts.is_empty());
    click(rt, "password");
    rt.paste(password.clone());
    rt.frame(0.016);
    assert!(rt.state.form.get("password") == password);
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert!(
        rt.state.submitting() || rt.state.chat.auth == Auth::Open,
        "Return must submit the sign-in form"
    );
    wait_for(rt, |s| {
        s.chat.link == Link::Live && !s.chat.lines.is_empty()
    });
    assert!(rt.state.form.get("password").is_empty());
    reorder_networks(rt);
    import_soju(rt, &web["soju"]);
}

fn reorder_networks(rt: &mut Runtime<Window>) {
    let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let first = rt.state.chat.networks[0].id;
    let address = listener.local_addr().unwrap().to_string();
    rt.update(|s, tx| s.show(Screen::Add, tx));
    settled(rt);
    click(rt, "custom");
    click(rt, "create");
    assert!(!rt.state.form.error.is_empty());
    click(rt, "address");
    rt.key(Key::Text(address).into());
    rt.frame(0.016);
    click(rt, "tls");
    click(rt, "field-nick");
    rt.key(Key::Text("order".into()).into());
    rt.frame(0.016);
    click(rt, "create");
    settled(rt);
    wait_for(rt, |s| s.chat.networks.len() == 2);
    let second = rt.state.chat.networks[1].id;
    let from = format!("network-{second}");
    let to = format!("network-{first}");
    let (x, y) = rt.find(&from).expect("second network");
    let (dx, dy) = rt.find(&to).expect("first network");
    let active = rt.state.chat.active;
    let lift = |rt: &mut Runtime<Window>| {
        rt.pointer_down(x, y);
        rt.pointer_move(x, y - layout::DRAGSLACKPX + 1.);
        rt.frame(0.016);
        assert!((rt.find(&from).unwrap().1 - y).abs() < 1.);
        rt.pointer_move(x, y - layout::DRAGSLACKPX - 1.);
        rt.frame(0.016);
        assert!(
            rt.find(&from).unwrap().1 < y - 1.,
            "lift after the web drag threshold"
        );
        rt.pointer_move(dx, dy);
        for _ in 0..15 {
            rt.frame(0.016);
        }
        let lifted = rt.find(&from).unwrap().1;
        let shifted = rt.find(&to).unwrap().1;
        assert!(
            (lifted - dy).abs() < 2.,
            "server should follow the pointer at {dy}, got {lifted}"
        );
        assert!(
            shifted > dy + 10.,
            "neighbor should slide out of the way before release, got {shifted} at {dy}"
        );
        assert_eq!(
            rt.state.chat.networks[0].id, first,
            "only preview while held"
        );
    };
    lift(rt);
    rt.key(Key::Escape.into());
    rt.pointer_up(dx, dy);
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    assert_eq!(
        rt.state.chat.networks[0].id, first,
        "Escape cancels the drag"
    );
    assert!((rt.find(&to).unwrap().1 - dy).abs() < 2.);
    lift(rt);
    rt.pointer_up(dx, dy);
    rt.frame(0.016);
    assert_eq!(rt.state.chat.networks[0].id, second, "drop moves a network");
    assert_eq!(
        rt.state.chat.active, active,
        "dragging must not open the server"
    );
    rt.update(move |_, tx| tx.focus(from, true));
    rt.frame(0.016);
    rt.key(KeyEvent {
        key: Key::Down,
        mods: rune::Mods {
            alt: true,
            ..Default::default()
        },
    });
    rt.frame(0.016);
    assert_eq!(
        rt.state.chat.networks[0].id, first,
        "Alt+Down restores the order"
    );
    rt.settle_all();
    rt.frame(0.016);
    let (x, y) = rt.find(&format!("network-{second}")).unwrap();
    rt.secondary_down(x, y);
    rt.secondary_up(x, y);
    rt.frame(0.016);
    assert!(rt.find("network-action-Down").is_none());
    click(rt, "network-action-Up");
    assert_eq!(rt.state.chat.networks[0].id, second);
    assert_eq!(rt.state.chat.active, active);
    rt.settle_all();
    rt.frame(0.016);
    let options = format!("manage-{second}-trigger");
    let (x, y) = rt.find(&options).unwrap();
    rt.pointer_move(x, y);
    rt.frame(0.016);
    click(rt, &options);
    assert!(rt.find("network-action-Up").is_none());
    click(rt, "network-action-Down");
    assert_eq!(rt.state.chat.networks[0].id, first);
    assert_eq!(rt.state.chat.active, active);
    rt.settle_all();
    rt.frame(0.016);
    let server = rt
        .state
        .chat
        .sidebar
        .section(first)
        .unwrap()
        .server
        .unwrap();
    let (x, y) = rt.find(&to).unwrap();
    let near = y + layout::DRAGSLACKPX - 1.;
    rt.pointer_down(x, y);
    rt.pointer_move(x, near);
    rt.pointer_up(x, near);
    rt.frame(0.016);
    assert_eq!(
        rt.state.chat.active,
        Some(server),
        "a small movement is still a click"
    );
    click(rt, &options);
    click(rt, "network-action-Remove");
    assert_eq!(rt.state.screen, Screen::Remove(second));
    click(rt, "disconnect-instead");
    settled(rt);
    wait_for(rt, |s| {
        s.chat
            .networks
            .iter()
            .any(|n| n.id == second && n.phase == "stopped")
    });
    click(rt, &options);
    assert!(rt.find("network-action-Connect").is_some());
    click(rt, "network-action-Remove");
    assert!(rt.find("disconnect-instead").is_none());
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::None);
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.key.as_ref() == Some(&options) && e.focused)
    );
    assert_eq!(rt.state.chat.networks.len(), 2);
    click(rt, "settings");
    click(rt, "section-Networks");
    let power = format!("network-button-{second}-1");
    for stopped in [false, true] {
        click(rt, &power);
        wait_for(rt, |s| {
            s.form.switching.is_empty()
                && s.chat
                    .networks
                    .iter()
                    .any(|n| n.id == second && n.controls.stopped == stopped)
        });
        assert_eq!(rt.state.screen, Screen::Settings);
        assert_eq!(rt.state.form.section(), Some(layout::Section::Networks));
        let label = if stopped { "Connect" } else { "Disconnect" };
        assert!(rt.elements().iter().any(|e| e.key.as_ref() == Some(&power)
            && e.label.as_deref() == Some(label)
            && !e.disabled));
    }
    edit_spare_network(rt, second);
    click(rt, &format!("network-button-{second}-2"));
    click(rt, "confirm");
    settled(rt);
    wait_for(rt, |s| s.chat.networks.len() == 1);
    assert_eq!(rt.state.screen, Screen::Settings);
    assert_eq!(rt.state.form.section(), Some(layout::Section::Networks));
    click(rt, "close");
    assert_eq!(rt.state.screen, Screen::None);
}

fn edit_spare_network(rt: &mut Runtime<Window>, id: u64) {
    rt.update(|s, tx| {
        s.show(Screen::Network(id), tx);
        let ticket = s.form.busy.unwrap().0;
        s.respond(ticket, Err("offline".into()), tx);
    });
    rt.frame(0.016);
    assert!(rt.find("save-network").is_none());
    click(rt, "edit-retry");
    settled(rt);
    assert!(rt.find("save-network").is_some());
    click(rt, "close");
    let open = |rt: &mut Runtime<Window>| {
        click(rt, &format!("network-button-{id}-0"));
        settled(rt);
    };
    let save = |rt: &mut Runtime<Window>| {
        click(rt, "save-network");
        settled(rt);
        assert_eq!(rt.state.form.section(), Some(layout::Section::Networks));
    };
    open(rt);
    edit_click(rt, "serverPassword");
    rt.paste("temporary");
    rt.frame(0.016);
    edit_click(rt, "add-invite");
    edit_click(rt, "invite-0");
    rt.paste("bot");
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    wait_for(rt, |s| s.form.busy.is_none());
    assert!(rt.state.form.error.contains("invite command"));
    assert_eq!(rt.state.form.get("invite-0"), "bot");
    rt.paste(" join a|b");
    rt.frame(0.016);
    save(rt);
    open(rt);
    assert_eq!(rt.state.form.get("invite-0"), "");
    assert_eq!(rt.state.form.data["invites"][0]["state"], "saved");
    assert!(!rt.state.form.data.to_string().contains("a|b"));
    assert!(rt.find("invite-1").is_none());
    edit_click(rt, "add-invite");
    edit_click(rt, "invite-1");
    rt.paste("bot enter ${secret:irc_key}");
    rt.frame(0.016);
    click(rt, "save-network");
    rt.frame(0.016);
    assert!(rt.state.form.error.contains("IRC key"));
    edit_click(rt, "secret-irc_key");
    rt.paste("disposable-irc-key");
    rt.frame(0.016);
    assert!(rt.state.form.fields["secret-irc_key"].is_secure());
    save(rt);
    open(rt);
    assert_eq!(rt.state.form.get("invite-1"), "bot enter ${secret:irc_key}");
    assert_eq!(rt.state.form.get("secret-irc_key"), "");
    assert_eq!(rt.state.form.data["inviteSecrets"][0]["state"], "saved");
    assert!(!rt.state.form.data.to_string().contains("disposable"));
    assert!(rt.find("clear-secret-irc_key").is_some());
    edit_click(rt, "clear-secret-irc_key");
    save(rt);
    open(rt);
    assert_eq!(rt.state.form.data["inviteSecrets"][0]["state"], "none");
    assert_eq!(rt.state.form.data["invites"][0]["state"], "saved");
    edit_click(rt, "remove-invite-1");
    assert_eq!(rt.state.form.get("serverPassword"), "");
    assert!(rt.find("clear-serverPassword").is_some());
    edit_click(rt, "remove-invite-0");
    save(rt);
    open(rt);
    assert!(rt.find("invite-0").is_none());
    edit_click(rt, "serverPassword");
    rt.paste("discard me");
    rt.frame(0.016);
    edit_click(rt, "clear-serverPassword");
    save(rt);
    open(rt);
    assert_eq!(rt.state.form.data["hasServerPassword"], false);
    edit_click(rt, "connectEnabled");
    for (i, text) in [
        "/msg Gate login ${secret:key}",
        "/oper alex ${secret:oper_password}",
        "/mode +R",
    ]
    .iter()
    .enumerate()
    {
        edit_click(rt, "add-command");
        edit_click(rt, &format!("command-{i}"));
        rt.paste(*text);
        rt.frame(0.016);
    }
    edit_click(rt, "down-command-0");
    edit_click(rt, "saveOperator");
    for field in ["connect-oper_password", "connect-key"] {
        edit_click(rt, field);
        rt.paste("disposable-value");
        rt.frame(0.016);
        assert!(rt.state.form.fields[field].is_secure());
    }
    save(rt);
    open(rt);
    assert_eq!(
        rt.state.form.get("command-0"),
        "/oper alex ${secret:oper_password}"
    );
    assert_eq!(rt.state.form.data["onConnect"]["operator"], "saved");
    assert_eq!(rt.state.form.data["onConnect"]["secrets"]["key"], "saved");
    assert!(!rt.state.form.data.to_string().contains("disposable"));
    edit_click(rt, "account");
    rt.paste("alice/one");
    rt.frame(0.016);
    click(rt, "save-network");
    rt.frame(0.016);
    assert!(rt.state.form.error.contains("Confirm the server"));
    edit_click(rt, "confirmDestination");
    assert!(rt.state.form.on("confirmDestination"));
    edit_click(rt, "account");
    rt.paste("two");
    rt.frame(0.016);
    assert!(!rt.state.form.on("confirmDestination"));
    edit_click(rt, "confirmDestination");
    edit_click(rt, "serverPassword");
    rt.paste("alice/three:disposable");
    rt.frame(0.016);
    assert!(!rt.state.form.on("confirmDestination"));
    click(rt, "close");
    settled(rt);
    open(rt);
    edit_click(rt, "clear-connect-oper_password");
    assert!(!rt.state.form.on("saveOperator"));
    edit_click(rt, "clear-connect-oper_password");
    assert!(rt.state.form.on("saveOperator"));
    edit_click(rt, "connectEnabled");
    edit_click(rt, "saveOperator");
    edit_click(rt, "remove-command-1");
    save(rt);
    open(rt);
    assert_eq!(rt.state.form.data["onConnect"]["operator"], "none");
    assert_eq!(rt.state.form.data["onConnect"]["enabled"], false);
    assert_eq!(rt.state.form.data["onConnect"]["secrets"], json!({}));
    click(rt, "close");
}

fn ticked(rt: &Runtime<Window>, key: &str) -> bool {
    let tree = rt.accessibility_tree();
    let (_, node) = tree
        .nodes
        .iter()
        .find(|(_, node)| node.author_id() == Some(key))
        .unwrap();
    node.toggled() == Some(rune::accesskit::Toggled::True)
}

fn discover_soju(rt: &mut Runtime<Window>) {
    click(rt, "add-network");
    settled(rt);
    click(rt, "soju");
    if rt.state.form.data["progress"].is_boolean() {
        click(rt, "another-login");
        assert_eq!(rt.state.form.get("password"), "");
    }
    if rt.state.form.on("tls") {
        click(rt, "tls");
    }
    let port = env::var("BLABBRR__SIM_PORT")
        .unwrap()
        .parse::<u16>()
        .unwrap();
    for (key, value) in [
        ("address", format!("127.0.0.1:{port}")),
        ("username", "silt".into()),
        ("password", "correct horse".into()),
    ] {
        replace_input(rt, key, &value);
    }
    click(rt, "discover");
    settled(rt);
    assert!(rt.find("password").is_none());
}

fn import_soju(rt: &mut Runtime<Window>, web: &Value) {
    discover_soju(rt);
    assert_eq!(items(web).len(), 3);
    for (step, key) in [None, Some("soju-0-pick"), Some("soju-1-pick")]
        .into_iter()
        .enumerate()
    {
        if let Some(key) = key {
            click(rt, key);
        }
        let button = rt
            .elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some("import"))
            .unwrap();
        assert_eq!(button.label.as_deref(), web[step]["label"].as_str());
        assert_eq!(button.disabled, web[step]["disabled"]);
    }
    click(rt, "soju-1-pick");
    click(rt, "soju-history");
    assert!(!rt.state.form.on("soju-history"));
    click(rt, "import");
    settled(rt);
    assert_eq!(rt.state.screen, Screen::None);
    wait_for(rt, |s| {
        s.chat
            .networks
            .iter()
            .any(|n| n.name == "Lantern" && n.phase == "ready")
    });
    assert!(!rt.state.chat.networks.iter().any(|n| n.name == "Harbor"));
    discover_soju(rt);
    let elements = rt.elements();
    assert!(
        elements
            .iter()
            .any(|e| e.key.as_deref() == Some("soju-1-pick") && e.disabled)
    );
    assert!(!ticked(rt, "soju-1-pick"));
    assert!(
        elements
            .iter()
            .any(|e| e.label.as_deref() == Some("Import 1 network"))
    );
    bring_old_messages(rt);
    discover_soju(rt);
    click(rt, "another-login");
    assert!(rt.find("password").is_some());
    click(rt, "close");
}

fn bring_old_messages(rt: &mut Runtime<Window>) {
    let lantern = |s: &Window| {
        s.chat
            .networks
            .iter()
            .find(|n| n.name == "Lantern")
            .unwrap()
            .id
    };
    let network = lantern(&rt.state);
    let detail = |rt: &Runtime<Window>| {
        rt.elements()
            .into_iter()
            .find(|e| e.key.as_deref() == Some(&*format!("job-detail-{network}")))
            .and_then(|e| e.text)
    };
    assert!(
        !rt.state
            .chat
            .channels
            .iter()
            .any(|b| b.network == network && b.name == "wren")
    );
    click(rt, &format!("old-messages-{network}"));
    settled(rt);
    assert!(detail(rt).is_some());
    click(rt, "close-progress");
    assert_eq!(rt.state.screen, Screen::None);
    wait_for(rt, |s| {
        s.chat
            .channels
            .iter()
            .any(|b| b.network == network && b.name == "wren" && !b.closed && b.unread == 0)
            && matches!(
                s.chat.soju_progress().map(|panel| panel.body),
                Some(blabbrr_core::SojuBody::Progress { starts: false, .. })
            )
    });
}

fn inspect_preview_menu(rt: &mut Runtime<Window>, id: u64, expected: &Value) {
    let trigger = format!("preview-{id}-0-trigger");
    let card = format!("card-{id}-0");
    let popup = format!("preview-{id}-0-menu");
    let find = |rt: &Runtime<Window>, key: &str| {
        rt.elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap_or_else(|| panic!("missing {key}"))
    };
    let actions = |rt: &Runtime<Window>| {
        assert_eq!(rt.state.screen, Screen::None);
        assert_eq!(find(rt, &popup).role, "menu");
        let labels: Vec<_> = rt
            .elements()
            .into_iter()
            .filter(|e| !e.exiting && e.role == "menuitem")
            .map(|e| e.label)
            .collect();
        assert_eq!(json!(labels), expected["actions"]);
    };
    let press = |rt: &mut Runtime<Window>, key: Key| {
        rt.key(key.into());
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
    };
    let close = |rt: &mut Runtime<Window>| {
        press(rt, Key::Escape);
        assert!(rt.find(&popup).is_none() && rt.state.overlay.is_none());
        assert!(rt.find(&card).is_some());
    };
    let check = |name: &str, got: f32, want: &Value| {
        assert!(
            (got - want.as_f64().unwrap() as f32).abs() <= 1.1,
            "{name} in {card}: Rune {got}, Chromium {want}"
        )
    };
    rt.pointer_move(2., 2.);
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    let button = find(rt, &trigger);
    assert_eq!(button.role, "button");
    assert!(button.focusable && !button.disabled);
    assert_eq!(button.label.as_deref(), expected["label"].as_str());
    assert_eq!(button.opacity, 0.);
    let [left, top, width, _] = find(rt, &card).rect;
    let [x, y, w, h] = button.rect;
    for (got, want) in [left + width - x - w, y - top, w, h]
        .into_iter()
        .zip(items(&expected["trigger"]))
    {
        check("button", got, want);
    }
    rt.pointer_move(left + 10., top + 10.);
    rt.frame(0.016);
    assert_eq!(find(rt, &trigger).opacity, 1.);
    rt.pointer_move(2., 2.);
    rt.update(|_, tx| tx.focus(&trigger, true));
    rt.frame(0.016);
    assert_eq!(find(rt, &trigger).opacity, 1.);
    press(rt, Key::Enter);
    actions(rt);
    assert_eq!(find(rt, &trigger).opacity, 1.);
    let [x, y, w, h] = find(rt, &trigger).rect;
    let [px, py, pw, ph] = find(rt, &popup).rect;
    check("right alignment", x + w - px - pw, &expected["right"]);
    check("gap", py - y - h, &expected["gap"]);
    check("menu height", ph, &expected["height"]);
    let first = find(rt, "preview-action-Site");
    assert!(first.focused);
    check("row height", first.rect[3], &expected["itemHeight"]);
    let children: Vec<_> = rt
        .elements()
        .into_iter()
        .filter(|e| !e.exiting && e.path.starts_with(&first.path))
        .collect();
    let icon = children
        .iter()
        .find(|e| e.key.as_deref() == Some("icon"))
        .expect("menu icon");
    check("icon", icon.rect[2], &expected["icon"]);
    let label = children
        .iter()
        .find(|e| e.text == first.label)
        .expect("menu text");
    check(
        "label",
        label.text_style.as_ref().unwrap().size,
        &expected["size"],
    );
    press(rt, Key::Down);
    assert!(find(rt, "preview-action-Room").focused);
    close(rt);
    assert!(find(rt, &trigger).focused);
    press(rt, Key::Down);
    actions(rt);
    close(rt);
    let (x, y) = rt.find(&card).unwrap();
    rt.secondary_down(x, y);
    rt.secondary_up(x, y);
    rt.frame(0.016);
    actions(rt);
    close(rt);
    assert!(find(rt, &card).focused);
}

fn inspect_viewer(rt: &mut Runtime<Window>, id: u64, expected: &Value) {
    let card = format!("card-{id}-0");
    let find = |rt: &Runtime<Window>, key: &str| {
        rt.elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap_or_else(|| panic!("missing {key}"))
    };
    let near = |name: &str, got: &[f32], want: &Value| {
        let want = items(want);
        assert_eq!(got.len(), want.len(), "{name}");
        for (got_one, want_one) in got.iter().zip(want) {
            assert!(
                (got_one - want_one.as_f64().unwrap() as f32).abs() <= 1.1,
                "{name}: Rune {got:?}, Chromium {want:?}"
            );
        }
    };
    let settle = |rt: &mut Runtime<Window>| {
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
    };
    let press = |rt: &mut Runtime<Window>, key: Key| {
        rt.key(key.into());
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
    };
    let tools = |rt: &Runtime<Window>| {
        let bar = find(rt, "image-viewer-tools");
        let labels: Vec<_> = rt
            .elements()
            .into_iter()
            .filter(|e| !e.exiting && e.role == "button" && e.path.starts_with(&bar.path))
            .map(|e| e.label)
            .collect();
        json!(labels)
    };
    let picture = |rt: &Runtime<Window>| find(rt, "image-viewer-picture").rect;
    click(rt, &card);
    settle(rt);
    let dialog = find(rt, "image-preview");
    assert_eq!(dialog.role, "dialog");
    assert!(dialog.focused, "the viewer takes focus as it opens");
    assert_eq!(dialog.label.as_deref(), expected["label"].as_str());
    assert_eq!(tools(rt), expected["tools"]);
    near("fitted picture", &picture(rt), &expected["fit"]);
    let [x, y, w, h] = find(rt, "image-viewer-tools").rect;
    let [left, _, width, _] = dialog.rect;
    near(
        "toolbar",
        &[left + width - x - w, y, w, h],
        &expected["toolbar"],
    );
    near(
        "button",
        &find(rt, "viewer-Zoom").rect[2..],
        &expected["button"],
    );
    click(rt, "viewer-Zoom");
    settle(rt);
    near("zoomed picture", &picture(rt), &expected["zoomed"]);
    assert_eq!(tools(rt), expected["zoomedTools"]);
    click(rt, "viewer-Fit");
    settle(rt);
    near("fitted again", &picture(rt), &expected["fit"]);
    click(rt, &format!("{}-trigger", viewer::MENU));
    settle(rt);
    let actions: Vec<_> = rt
        .elements()
        .into_iter()
        .filter(|e| !e.exiting && e.role == "menuitem")
        .map(|e| e.label)
        .collect();
    assert_eq!(json!(actions), expected["actions"]);
    rt.update(|_, tx| tx.focus("viewer-action-Details", true));
    press(rt, Key::Right);
    for line in items(&expected["details"]) {
        assert!(
            rt.elements()
                .iter()
                .any(|e| !e.exiting && e.text.as_deref() == line.as_str()),
            "View details shows {line}"
        );
    }
    while rt.state.overlay.is_some() {
        press(rt, Key::Escape);
    }
    assert!(
        rt.state.viewer.is_some(),
        "closing the menu leaves the viewer open"
    );
    press(rt, Key::Escape);
    assert!(rt.state.viewer.is_none() && rt.find("image-preview").is_none());
    assert!(find(rt, &card).focused, "focus goes back to the card");
}

fn previews(rt: &mut Runtime<Window>, cards: &Value) {
    let demo = items(cards);
    assert_eq!(demo.len(), 3);
    assert!(!rt.state.chat.channel().unwrap().previews_shown);
    click(rt, "settings");
    click(rt, "section-Chat");
    click(rt, "linkPreviews-true");
    settled(rt);
    click(rt, "close");
    wait_for(rt, |s| s.chat.channel().unwrap().previews_shown);
    for web in demo {
        let link = web["link"].as_str().unwrap();
        click(rt, "composer");
        rt.key(Key::Text(link.into()).into());
        rt.key(Key::Enter.into());
        wait_for(rt, |s| {
            s.chat.pending.is_empty() && s.chat.lines.iter().any(|m| m.text == link)
        });
        let id = rt
            .state
            .chat
            .lines
            .iter()
            .rev()
            .find(|m| m.text == link)
            .unwrap()
            .id;
        let key = format!("card-{id}-0");
        let image = format!("card-image-{id}-0");
        let title = format!("card-title-{id}-0");
        wait_until(rt, |rt| {
            rt.find(&key).is_some() && (web["image"].is_null() || rt.find(&image).is_some())
        });
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        let find = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap_or_else(|| panic!("missing {key} for {link}"))
        };
        let rect = find(&key).rect;
        let width = web["width"].as_f64().unwrap() as f32;
        let height = web["height"].as_f64().unwrap() as f32;
        assert!(
            (rect[3] - height).abs() <= 1.1,
            "{link} is {} high, web {height}",
            rect[3]
        );
        if web["look"] != "words" {
            assert!(
                (rect[2] - width).abs() <= 1.1,
                "{link} is {} wide, web {width}",
                rect[2]
            );
        }
        if let Some(text) = web["title"].as_str() {
            assert_eq!(find(&title).text.as_deref(), Some(text));
        }
        if let Some(expected) = web["image"].as_array() {
            let picture = find(&image).rect;
            for (got, want) in picture[2..].iter().zip(expected) {
                assert!(
                    (got - want.as_f64().unwrap() as f32).abs() <= 1.1,
                    "{link}: Rune image {picture:?}, web {expected:?}"
                );
            }
            if web["look"] == "picture" {
                assert_eq!(picture, rect);
            }
            if web["look"] == "wide" {
                assert!(find(&title).rect[1] >= picture[1] + picture[3]);
            }
        }
        inspect_preview_menu(rt, id, &web["menu"]);
        if web["viewer"].is_object() {
            inspect_viewer(rt, id, &web["viewer"]);
        }
        if web["look"] == "wide" {
            let notices = items(&web["notices"]);
            assert_eq!(notices.len(), 2);
            for (index, expected) in notices.iter().enumerate() {
                if index == 0 {
                    click(rt, &format!("preview-{id}-0-trigger"));
                    click(rt, "preview-action-Site");
                } else {
                    let (x, y) = rt.find(&key).unwrap();
                    rt.secondary_down(x, y);
                    rt.secondary_up(x, y);
                    rt.frame(0.016);
                    click(rt, "preview-action-Room");
                }
                assert_eq!(rt.state.screen, Screen::None);
                assert!(rt.state.overlay.is_none());
                wait_until(rt, |rt| rt.find(&key).is_none());
                compare_notice(rt, "preview", expected);
                click(rt, "undo-preview");
                assert!(rt.find("undo-preview").is_none());
                wait_until(rt, |rt| rt.find(&image).is_some());
                rt.settle_all();
                rt.frame(0.016);
                assert!(
                    rt.elements()
                        .iter()
                        .any(|e| e.key.as_deref() == Some("composer") && e.focused)
                );
            }
        }
    }
    click(rt, "settings");
    click(rt, "section-Chat");
    click(rt, "linkPreviews-false");
    settled(rt);
    click(rt, "close");
    wait_for(rt, |s| !s.chat.channel().unwrap().previews_shown);
    assert!(
        !rt.elements()
            .iter()
            .any(|e| !e.exiting && e.key.as_deref().is_some_and(|k| k.starts_with("card-")))
    );
}

#[test]
fn window_focus_during_sign_in() {
    let mut rt = app().headless_runtime((1280., 800.), Env::new(true, 1.));
    rt.frame(0.016);
    assert_eq!(rt.state.chat.auth, Auth::Server);
    assert!(
        !rt.state.focused,
        "cannot assume focus before the first window event"
    );
    rt.window_focus(true);
    assert!(rt.state.focused, "sign in never gained focus");
    rt.window_focus(false);
    assert!(!rt.state.focused, "background window still attending");
    rt.window_focus(true);
    assert!(rt.state.focused, "focus lost on returning to sign in");
}

fn closed_gate() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_for(&mut rt, |s| s.chat.auth == Auth::Locked);
    let hint = rt
        .elements()
        .into_iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some("gate-hint"))
        .and_then(|e| e.text);
    assert_eq!(hint.as_deref(), web["hint"].as_str());
    for key in [
        "username",
        "password",
        "again",
        "login",
        "retry-provider",
        "gate-oidc",
        "sign-in-oidc",
    ] {
        assert!(rt.find(key).is_none(), "unexpected {key}");
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies a passwordless account after provider removal"]
fn passwordless_account() {
    closed_gate();
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies an OpenID Connect session and a discovery outage"]
fn provider_account() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_for(&mut rt, |s| s.chat.synced);
    let text = |rt: &Runtime<Window>, key: &str| {
        rt.elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .and_then(|e| e.text)
    };
    click(&mut rt, "settings");
    click(&mut rt, "section-Account");
    assert_eq!(
        text(&rt, "setting-hint-0").as_deref(),
        web["method"].as_str()
    );
    assert!(rt.find("save-password").is_none());
    edit_click(&mut rt, "logout");
    wait_until(&mut rt, |rt| rt.find("retry-provider").is_some());
    assert_eq!(text(&rt, "gate-oidc").as_deref(), web["status"].as_str());
    let views = web["views"].as_array().unwrap();
    assert_eq!(views.len(), 5);
    for view in views {
        let width = view["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 800.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        compare_boxes(&rt, &rt.elements(), &view["boxes"], width);
    }
    click(&mut rt, "retry-provider");
    wait_until(&mut rt, |rt| rt.find("retry-provider").is_none());
    assert!(rt.find("sign-in-oidc").is_some());
    assert!(rt.take_url_requests().is_empty());
    assert!(rt.find("remember").is_some());
    click(&mut rt, "sign-in-oidc");
    assert_eq!(rt.take_url_requests().len(), 1);
    click(&mut rt, "cancel-oidc");
    assert!(rt.find("sign-in-oidc").is_some());
    assert!(rt.find("password").is_none() && rt.find("login").is_none());
}

#[test]
#[ignore = "make rune-check starts an empty local server"]
fn account_with_the_demo() {
    let web: Value = serde_json::from_str(
        &std::fs::read_to_string(env::var("BLABBRR__WEB_LAYOUT").unwrap()).unwrap(),
    )
    .unwrap();
    let server = env::var("BLABBRR__URL").unwrap();
    assert!(server.starts_with("http://127.0.0.1:"));
    let mut rt = focused_window((1280., 800.));
    rt.state.settings = json!({});
    put_on(&mut rt, json!({"theme":"meridian", "light":false}));
    rt.frame(0.016);
    assert!(rt.find("password").is_none());
    for key in ['k', 'f', ','] {
        rt.key(Key::Command(key).into());
        rt.frame(0.016);
        assert_eq!(rt.state.screen, Screen::None);
    }
    replace_input(&mut rt, "server", "invalid");
    click(&mut rt, "login");
    assert!(!rt.state.form.error.is_empty());
    assert_eq!(rt.state.chat.auth, Auth::Server);
    replace_input(&mut rt, "server", &server);
    rt.key(Key::Enter.into());
    wait_for(&mut rt, |s| s.chat.auth == Auth::Setup);
    inspect_gate(&mut rt, &web["setup"], true);
    wait_for(&mut rt, |s| s.chat.synced);
    assert!(rt.state.form.get("again").is_empty());

    let mut other = focused_window((1280., 800.));
    other.frame(0.016);
    replace_input(&mut other, "server", &server);
    other.key(Key::Enter.into());
    wait_for(&mut other, |s| s.chat.auth == Auth::Locked);
    replace_input(&mut other, "username", "demo");
    replace_input(&mut other, "password", "abcdefgh");
    other.key(Key::Enter.into());
    wait_for(&mut other, |s| s.chat.synced && !s.chat.lines.is_empty());

    click(&mut rt, "settings");
    click(&mut rt, "section-Account");
    edit_click(&mut rt, "logout");
    wait_for(&mut rt, |s| s.chat.auth == Auth::Locked);
    replace_input(&mut other, "composer", "Still here after sign-out");
    other.key(Key::Enter.into());
    wait_for(&mut other, |s| {
        s.chat.pending.is_empty()
            && s.chat
                .lines
                .iter()
                .any(|m| m.text == "Still here after sign-out")
    });
    click(&mut rt, "change-server");
    assert!(rt.find("password").is_none());
    assert!(rt.state.form.get("username").is_empty());
    click(&mut rt, "login");
    wait_for(&mut rt, |s| s.chat.auth == Auth::Locked);
    inspect_gate(&mut rt, &web["login"], false);
    wait_for(&mut rt, |s| s.chat.synced);
    assert!(rt.state.form.get("password").is_empty());
    assert_eq!(rt.state.settings["remember"], false);
}

fn inspect_gate(rt: &mut Runtime<Window>, web: &Value, setup: bool) {
    let views = web["views"].as_array().unwrap();
    assert_eq!(views.len(), 3);
    for view in views {
        let width = view["width"].as_f64().unwrap() as f32;
        let height = view["height"].as_f64().unwrap() as f32;
        rt.set_viewport((width, height), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        let find = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap_or_else(|| panic!("missing {key} at {width}"))
        };
        compare_boxes(rt, &elements, &view["boxes"], width);
        assert_eq!(find("brand").text.as_deref(), view["brand"].as_str());
        let bunny = find("bunny").rect;
        assert!(bunny[2] > 0. && bunny[2] == bunny[3]);
        assert!(bunny[0] + bunny[2] <= find("brand").rect[0]);
        assert_eq!(find("gate-title").text.as_deref(), view["title"].as_str());
        assert_eq!(find("login").label.as_deref(), view["action"].as_str());
        assert!(find("username").focused);
        for field in items(&view["fields"]) {
            let name = field["key"].as_str().unwrap();
            assert_eq!(
                find(&format!("{name}-label")).text.as_deref(),
                field["label"].as_str()
            );
            if let Some(note) = field["note"].as_str() {
                assert_eq!(find(&format!("{name}-hint")).text.as_deref(), Some(note));
            }
        }
        if setup {
            assert!(rt.find("remember").is_none());
            assert_eq!(find("gate-hint").text.as_deref(), view["hint"].as_str());
        } else {
            assert!(rt.find("again").is_none());
            assert_eq!(find("remember").label.as_deref(), view["remember"].as_str());
            assert_eq!(rt.state.form.on("remember"), view["checked"] == "true");
        }
    }
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    let reject = |rt: &mut Runtime<Window>, i: usize| {
        click(rt, "login");
        let error = &web["errors"][i];
        assert!(!rt.state.submitting());
        assert_eq!(rt.state.form.error, error["reason"].as_str().unwrap());
        assert!(
            rt.elements()
                .iter()
                .any(|e| e.focused && e.key.as_deref() == error["field"].as_str())
        );
    };
    reject(rt, 0);
    replace_input(rt, "username", "demo");
    reject(rt, 1);
    if setup {
        replace_input(rt, "password", &"🦀".repeat(7));
        reject(rt, 2);
        replace_input(rt, "password", "abcdefgh");
        reject(rt, 3);
        replace_input(rt, "again", "12345678");
        reject(rt, 4);
        replace_input(rt, "again", "abcdefgh");
    } else {
        click(rt, "remember");
        assert!(!rt.state.form.on("remember"));
        replace_input(rt, "password", "refused");
        click(rt, "login");
        wait_for(rt, |s| !s.submitting() && !s.form.error.is_empty());
        assert_eq!(rt.state.chat.auth, Auth::Locked);
        assert!(rt.state.form.error.contains("wrong username or password"));
        assert_eq!(rt.state.form.get("username"), "demo");
        replace_input(rt, "password", "abcdefgh");
    }
    for field in items(&views[0]["fields"]) {
        let key = field["key"].as_str().unwrap();
        assert_eq!(rt.state.form.fields[key].is_secure(), field["secret"]);
    }
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert!(rt.state.submitting());
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.key.as_deref() == Some("login")
                && e.disabled
                && e.label.as_deref() == web["busy"].as_str())
    );
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies first visit, grouped, missing and hidden read positions"]
fn unread_landings() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    for case in measured_cases(&web, &[0, 23, 30, 35, 50, 0], |v| v["at"].as_u64().unwrap()) {
        let mut rt = focused_window((1280., 560.));
        let at = case["at"].as_u64();
        wait_for(&mut rt, |s| {
            s.chat.jumps.unread.as_ref().map(|jump| jump.id) == at
        });
        rt.settle_all();
        rt.frame(0.016);
        click(&mut rt, "jump-unread");
        wait_for(&mut rt, |s| s.seen_divider == at);
        rt.settle_all();
        rt.frame(0.016);
        assert!(rt.find("jump-unread").is_none());
        let marker = case["marker"].as_u64().unwrap();
        let key = format!("unread-{marker}");
        let bar = rt
            .elements()
            .into_iter()
            .find(|e| e.key.as_ref() == Some(&key) && !e.exiting)
            .unwrap();
        let top = rt.state.timeline_top;
        assert!(
            bar.rect[1] >= top && bar.rect[1] + bar.rect[3] <= top + rt.state.timeline_height,
            "Unread marker outside viewport {case}"
        );
        let expected = case["offset"].as_f64().unwrap() as f32;
        let actual = bar.rect[1] - top;
        assert!(
            (expected - actual).abs() < 1.1,
            "Unread marker {actual}, browser {case}"
        );
        let row = case["row"].as_str().unwrap();
        let id = row[1..].parse::<u64>().unwrap();
        assert_eq!(rt.state.chat.flash, Some(id), "Unread jump missed {row}");
        assert_eq!(
            rt.state.flash.is_some(),
            row.starts_with('m'),
            "Unexpected animation for {row}"
        );
        if at == Some(30) {
            rt.update(|_, tx| tx.scroll_key_to("msg-31", -3.));
            rt.frame(0.016);
            wait_for(&mut rt, |s| s.anchors.get(&3).is_some_and(|a| a.0 == 31));
            click(&mut rt, "room-4");
            wait_for(&mut rt, |s| s.chat.active == Some(4) && !s.chat.loading);
            click(&mut rt, "room-3");
            rt.settle_all();
            rt.frame(0.016);
            let (saved, offset) = rt
                .state
                .anchors
                .get(&3)
                .expect("Reopening lost the merged activity row");
            assert_eq!(*saved, 29, "Reopening lost the merged activity row");
            assert!((*offset - case["restored"].as_f64().unwrap() as f32).abs() < 1.1);
        }
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies a fixed history and the browser measurements"]
fn activity_with_history() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let history = || {
        let mut rt = app().headless_runtime((1280., 800.), Env::new(true, 1.));
        wait_for(&mut rt, |s| s.chat.lines.len() == 84);
        let room = rt.state.chat.channel().unwrap();
        assert_eq!(room.read_up_to, 2, "background startup marked history read");
        let newest = room.newest;
        rt.window_focus(true);
        assert_eq!(rt.state.chat.channel().unwrap().read_up_to, newest);
        rt.settle_all();
        rt.frame(0.016);
        rt
    };
    let element = |rt: &Runtime<Window>, key: &str| {
        rt.elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap_or_else(|| {
                panic!(
                    "missing {key}, away {}, seen {:?}, jumps {:?}, {} lines",
                    rt.state.away,
                    rt.state.seen_divider,
                    rt.state.chat.jumps.unread.as_ref().map(|j| j.id),
                    rt.state.chat.lines.len()
                )
            })
    };
    let pill = |rt: &Runtime<Window>, key: &str, expected: &Value| {
        let button = element(rt, key);
        compare_shadows(rt, key, &expected["shadows"]);
        let [x, y, w, h] = button.rect;
        let [left, top, width, height] = element(rt, "timeline").rect;
        assert_eq!(button.label.as_deref(), expected["label"].as_str());
        assert_eq!(button.role, "button");
        assert!(button.focusable);
        for (name, actual) in [
            ("right", left + width - x - w),
            (
                "edge",
                if key == "jump" {
                    top + height - y - h
                } else {
                    y - top
                },
            ),
            ("height", h),
        ] {
            let want = expected[name].as_f64().unwrap() as f32;
            assert!(
                (actual - want).abs() <= 1.1,
                "{key} {name}: {actual} in Rune, {want} on web"
            );
        }
    };
    let mut rt = history();
    pill(&rt, "jump-unread", &web["unread"]);
    click(&mut rt, "jump-unread");
    wait_for(&mut rt, |s| s.chat.flash == Some(2) && s.away);
    rt.settle_all();
    rt.frame(0.016);
    assert!(rt.find("jump-unread").is_none());
    assert_eq!(
        rt.state.seen_divider,
        Some(2),
        "Jump erased the unread marker"
    );
    pill(&rt, "jump", &web["latest"]);
    for view in at_widths(&web["views"], &[1280, 390]) {
        let width = view["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 800.), 1.);
        rt.frame(0.016);
        rt.update(|_, tx| tx.focus("group-3", true));
        rt.frame(0.016);
        let group = element(&rt, "group-3");
        assert_eq!(group.expanded, Some(false));
        assert_eq!(group.label.as_deref(), view["summary"]["text"].as_str());
        assert!(rt.find("activity-4").is_none());
        rt.key(Key::Enter.into());
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        assert_eq!(element(&rt, "group-3").expanded, Some(true));
        let origin = element(&rt, "timeline").rect;
        assert_eq!(
            element(&rt, "day-label-9").text.as_deref(),
            view["today"].as_str()
        );
        for time in measured_cases(
            &view["times"],
            &["7", "8", "9", "5"].map(Value::from),
            |time| time["id"].clone(),
        ) {
            let id = time["id"].as_str().unwrap();
            let kind = if id == "5" { "activity" } else { "message" };
            let key = format!("{kind}-time-{id}");
            if time["display"] == "none" {
                assert!(rt.find(&key).is_none(), "hidden timestamp {key}");
                continue;
            }
            let stamp = element(&rt, &key);
            assert_eq!(
                stamp.text.as_deref(),
                time["text"].as_str(),
                "clock for {key}"
            );
            assert_eq!(
                stamp.help.as_deref(),
                time["title"].as_str(),
                "full timestamp for {key}"
            );
        }
        let day = element(&rt, "day-label-3");
        assert_eq!(day.text.as_deref(), view["day"]["text"].as_str());
        assert!((day.rect[0] + day.rect[2] / 2. - origin[0] - origin[2] / 2.).abs() < 1.);
        for key in ["day-start-3", "day-end-3"] {
            let rule = element(&rt, key);
            assert!(rule.rect[2] > 0. && rule.rect[3] == 1.);
            assert_eq!(rule.fill, edge());
        }
        let mut boxes = json!({});
        for (key, sample) in [
            ("group-3", &view["summary"]),
            ("activity-3", &view["lines"][0]),
            ("activity-4", &view["lines"][1]),
            ("activity-5", &view["event"]),
            ("activity-6", &view["single"]),
            ("activity-time-5", &view["time"]),
        ] {
            if sample["display"] == "none" {
                assert!(rt.find(key).is_none());
                continue;
            }
            let mut rect: [f32; 4] = serde_json::from_value(sample["box"].clone()).unwrap();
            rect[0] += origin[0];
            rect[1] += day.rect[1];
            boxes[key] = json!(rect);
            if key != "group-3" {
                let node = element(&rt, key);
                assert_eq!(node.text.as_deref(), sample["text"].as_str());
                let style = node.text_style.unwrap();
                assert_eq!(style.size, sample["size"].as_f64().unwrap() as f32);
                assert_eq!(style.weight, sample["weight"].as_f64().unwrap() as f32);
            }
        }
        compare_boxes(&rt, &rt.elements(), &boxes, width);
        if view["time"]["visibility"] == "hidden" {
            assert_eq!(element(&rt, "activity-time-5").opacity, 0.);
            let (x, y) = rt.find("activity-5").unwrap();
            rt.pointer_move(x, y);
            rt.frame(0.016);
            rt.settle_all();
            rt.frame(0.016);
            assert_eq!(element(&rt, "activity-time-5").opacity, 1.);
        }
        rt.key(Key::Text(" ".into()).into());
        rt.frame(0.016);
        assert_eq!(element(&rt, "group-3").expanded, Some(false));
    }
    click(&mut rt, "jump");
    wait_for(&mut rt, |s| !s.away);
    assert!(rt.find("jump-unread").is_none());

    let mut rt = history();
    rt.update(|_, tx| tx.scroll_to_instant("timeline", 0., 0.));
    wait_for(&mut rt, |s| s.seen_divider == Some(2));
    rt.frame(0.016);
    let day = element(&rt, "day-3").rect;
    let marker = element(&rt, "unread-3").rect;
    let label = element(&rt, "unread-label-3");
    let rule = element(&rt, "unread-start-3");
    assert!(rule.rect[2] > 0. && rule.rect[3] == 1.);
    assert_eq!(rule.fill, blue());
    let inset =
        marker[0] + marker[2] - label.rect[0] - label.rect[2] - layout::GUTTER * rt.state.rem();
    assert!((inset - web["marker"]["right"].as_f64().unwrap() as f32).abs() < 1.1);
    assert_eq!(label.text.as_deref(), web["marker"]["text"].as_str());
    for (name, actual) in [("gap", marker[1] - day[1] - day[3]), ("height", marker[3])] {
        let want = web["marker"][name].as_f64().unwrap() as f32;
        assert!(
            (actual - want).abs() <= 1.1,
            "unread {name}: {actual} in Rune, {want} on web"
        );
    }
    assert!(rt.find("jump-unread").is_none());
}

#[track_caller]
fn line_offset(rt: &Runtime<Window>, id: u64) -> f32 {
    let key = format!("line-{id}");
    rt.elements()
        .into_iter()
        .find(|e| !e.exiting && e.key.as_ref() == Some(&key))
        .unwrap_or_else(|| panic!("Missing visible line {id}"))
        .rect[1]
        - rt.state.timeline_top
}

#[test]
#[ignore = "web/e2e/activity.mjs switches conversations at the history notice"]
fn return_to_start() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_for(&mut rt, |s| s.chat.lines.len() == 84);
    for case in measured_cases(&web, &[0, 20], |v| v["inset"].as_u64().unwrap()) {
        let top = case["inset"].as_f64().unwrap() as f32;
        rt.update(|_, tx| tx.scroll_to_instant("timeline", 0., top));
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let before = line_offset(&rt, 1);
        assert!((before - case["before"].as_f64().unwrap() as f32).abs() <= 1.1);
        assert!(rt.state.away);
        click(&mut rt, "room-4");
        wait_for(&mut rt, |s| s.chat.active == Some(4) && !s.chat.loading);
        click(&mut rt, "room-3");
        rt.settle_all();
        rt.frame(0.016);
        let after = line_offset(&rt, 1);
        assert!((after - case["after"].as_f64().unwrap() as f32).abs() <= 1.1);
        assert!(
            (after - before).abs() <= 1.,
            "First line moved from {before} to {after}, Chromium {case}"
        );
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies highlight frames"]
fn message_highlights() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("reply-context-84").is_some());
    rt.state.look["theme"] = json!("darcula");
    rt.state.look["light"] = json!(false);
    rt.state.version += 1;
    rt.frame(0.016);
    rt.settle_all();
    rt.state.chat.advance_clock(0);
    let advance = |rt: &mut Runtime<Window>, ms: u64| {
        rt.state.chat.advance_clock(ms);
        rt.update(|s, tx| s.receive(Event::Input(json!({"op":"tick"}).into()), tx));
        rt.frame(ms as f64 / 1000.);
    };
    for case in measured_cases(&web["results"], &[79, 80], |v| v["id"].as_u64().unwrap()) {
        let id = case["id"].as_u64().unwrap();
        let key = format!("line-{id}");
        let reply = format!("reply-context-{}", id + 4);
        let check = |rt: &Runtime<Window>, sample: &Value, label: &str| {
            let elements = rt.elements();
            let row = elements
                .iter()
                .find(|e| !e.exiting && e.key.as_ref() == Some(&key))
                .unwrap();
            let [x, y, w, h] = row.rect;
            let mark = format!("mark-{id}");
            let stripe = elements
                .iter()
                .find(|e| !e.exiting && e.key.as_ref() == Some(&mark));
            assert_eq!(
                stripe.is_some(),
                !sample["stripe"].is_null(),
                "Stripe {label} {id}"
            );
            if let Some(stripe) = stripe {
                let width = sample["stripe"]["width"].as_f64().unwrap() as f32;
                assert_eq!(stripe.rect, [x, y, width, h], "Stripe bounds {label} {id}");
                compare_ink(stripe.fill, &sample["stripe"]["ink"], "Stripe ink");
            }
            let fill = Color::from_oklab(serde_json::from_value(sample["fill"].clone()).unwrap())
                .premul_srgb(1.);
            let painted = rt
                .instances()
                .iter()
                .filter(|p| {
                    p.rect
                        .iter()
                        .zip([x, y, w, h])
                        .all(|(a, b)| (a - b).abs() < 1.)
                })
                .map(|p| p.fill)
                .collect::<Vec<_>>();
            let actual = match painted.as_slice() {
                [] => [0.; 4],
                [only] => *only,
                _ => panic!("Overlapping row fills {id} {painted:?}"),
            };
            assert!(
                actual.iter().zip(fill).all(|(a, b)| (a - b).abs() < 0.004),
                "Row fill {label} {id} {actual:?}, expected {fill:?}"
            );
        };
        rt.pointer_move(0., 0.);
        rt.frame(0.016);
        check(&rt, &case["idle"], "idle");
        let (x, y) = rt.find(&key).unwrap();
        rt.pointer_move(x, y);
        rt.frame(0.016);
        check(&rt, &case["hover"], "hover");
        rt.click(&reply);
        rt.frame(0.);
        let mut elapsed = 0;
        check(&rt, &case["start"], "start");
        for frame in measured_cases(&case["frames"], &[100, 450, 900, 1500], |v| {
            v["time"].as_u64().unwrap()
        }) {
            let time = frame["time"].as_u64().unwrap();
            advance(&mut rt, time - elapsed);
            elapsed = time;
            if time >= 450 {
                assert_eq!(
                    rt.next_wake(),
                    Some(Duration::ZERO),
                    "Flash stopped requesting frames"
                );
            }
            check(&rt, frame, &format!("at {time}ms"));
        }
        rt.pointer_move(x, y);
        rt.frame(0.001);
        check(&rt, &case["over"], "during hover");
        rt.update(|_, tx| tx.focus(&reply, true));
        rt.frame(0.016);
        rt.key(Key::Enter.into());
        rt.frame(0.);
        check(&rt, &case["start"], "repeated");
        advance(&mut rt, 1500);
        check(&rt, &case["over"], "stationary hover");
        rt.pointer_move(0., 0.);
        advance(&mut rt, layout::FLASHMS as u64 - 1500);
        assert_eq!(rt.state.chat.flash, None, "Repeated jump never expired");
        rt.frame(0.016);
        check(&rt, &case["idle"], "expired");
    }
    let hover = |rt: &mut Runtime<Window>, key: &str, sample: &Value| {
        let (x, y) = rt.find(key).unwrap();
        rt.pointer_move(x, y);
        rt.frame(0.016);
        let row = rt
            .elements()
            .into_iter()
            .find(|e| e.key.as_deref() == Some(key))
            .unwrap();
        compare_ink(row.effective_fill.expect(key), sample, key);
    };
    hover(&mut rt, "line-78", &web["event"]);
    replace_input(&mut rt, "composer", "pending message");
    click(&mut rt, "send");
    wait_for(&mut rt, |s| {
        s.chat
            .pending
            .first()
            .is_some_and(|p| matches!(p.delivery, blabbrr_core::Delivery::Failed { .. }))
    });
    rt.settle_all();
    rt.frame(0.016);
    let tag = &rt.state.chat.pending[0].tag;
    let key = format!("pending-row-{tag}");
    hover(&mut rt, &key, &web["pending"]);
}

#[test]
#[ignore = "web/e2e/activity.mjs sends a live line after each reply jump"]
fn follow_replies() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_for(&mut rt, |s| s.chat.lines.len() == 84);
    for case in measured_cases(&web, &[84, 83], |v| v["id"].as_u64().unwrap()) {
        let id = case["id"].as_u64().unwrap();
        click(&mut rt, &format!("reply-context-{id}"));
        rt.settle_all();
        rt.frame(0.016);
        let target = case["target"].as_u64().unwrap();
        assert_eq!(rt.state.chat.flash, Some(target));
        let before = line_offset(&rt, target);
        assert_eq!(
            rt.state.chat.following, case["bottom"],
            "Following after reply {id}"
        );
        if id == 84 {
            rt.window_focus(false);
        }
        advance_fixture();
        wait_for(&mut rt, |s| {
            s.chat.lines.last().map(|m| m.id) == case["next"].as_u64()
        });
        if id == 84 {
            assert_eq!(
                rt.state.chat.channel().unwrap().read_up_to,
                84,
                "marked a background message read"
            );
            rt.set_live_visible(false);
            rt.window_focus(true);
            assert_eq!(
                rt.state.chat.channel().unwrap().read_up_to,
                84,
                "hidden chat marked read"
            );
            rt.set_live_visible(true);
            assert_eq!(rt.state.chat.channel().unwrap().read_up_to, 85);
        }
        rt.settle_all();
        rt.frame(0.016);
        assert_eq!(
            rt.scroll_at_bottom("timeline"),
            case["bottom"].as_bool(),
            "After reply {id}"
        );
        assert_eq!(!rt.state.away, case["bottom"], "Following after reply {id}");
        let pills: Vec<_> = rt
            .elements()
            .into_iter()
            .filter(|e| !e.exiting && e.key.as_deref() == Some("jump"))
            .map(|e| e.label.unwrap())
            .collect();
        assert_eq!(json!(pills), case["pill"]);
        let after = line_offset(&rt, target);
        let movement = (case["after"].as_f64().unwrap() - case["before"].as_f64().unwrap()) as f32;
        assert!(
            (after - before - movement).abs() <= 1.1,
            "Reply {id} moved {before} to {after}, web {case}"
        );
    }
    click(&mut rt, "jump");
    assert_eq!(
        rt.state.chat.flash, None,
        "Latest retained a reply highlight"
    );
    rt.state.settings[tray::SETTING] = json!(true);
    rt.state.tray.host = Some(true);
    assert_eq!(
        rt.request_close(),
        rune::CloseResponse::Defer,
        "closing quit instead of hiding behind the tray icon"
    );
    rt.state.tray.host = Some(false);
    assert_eq!(rt.request_close(), rune::CloseResponse::Close);
}

#[test]
#[ignore = "web/e2e/activity.mjs holds and then rejects the earlier page"]
fn jump_while_paging() {
    let views: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_for(&mut rt, |s| s.chat.lines.len() == 100);
    for view in measured_cases(&views, &[(22, 1280), (24, 390), (26, 1280)], |view| {
        (
            view["id"].as_u64().unwrap(),
            view["width"].as_u64().unwrap(),
        )
    }) {
        let id = view["id"].as_u64().unwrap();
        let expected = view["offset"].as_f64().unwrap() as f32;
        rt.set_viewport((view["width"].as_f64().unwrap() as f32, 800.), 1.);
        rt.frame(0.016);
        rt.update(|_, tx| tx.scroll_key_to("history-before", 0.));
        rt.frame(0.016);
        rt.settle_all();
        if id == 22 {
            wait_for(&mut rt, |s| s.chat.loading);
        } else if id == 24 {
            advance_fixture();
            wait_until(&mut rt, |rt| rt.find("retry-before").is_some());
        }
        let reply = format!("reply-context-{id}");
        rt.update(|_, tx| tx.scroll_into_view(&reply));
        rt.frame(0.016);
        rt.settle_all();
        click(&mut rt, &reply);
        rt.settle_all();
        rt.frame(0.016);
        let actual = line_offset(&rt, id - 6);
        assert!(
            (actual - expected).abs() <= 2.,
            "Reply {id} landed at {actual} instead of {expected}"
        );
        assert!(rt.find(&format!("mark-{}", id - 6)).is_some());
    }
}

fn cross_busy_channel(keys: bool, head: u64) {
    let latest = format!("msg-{head}");
    let mut rt = focused_window((1920., 990.));
    wait_until(&mut rt, |rt| rt.find(&latest).is_some());
    for older in [true, false] {
        let reached = |rt: &Runtime<Window>| {
            if !older {
                return rt.find(&latest).is_some() && rt.scroll_at_bottom("timeline") == Some(true);
            }
            let top = rt.state.timeline_top;
            rt.state
                .chat
                .lines
                .iter()
                .take_while(|line| line.id <= 200)
                .any(|line| {
                    let id = line.id;
                    rt.find(&format!("msg-{id}"))
                        .is_some_and(|(_, y)| y >= top && y < top + rt.state.timeline_height)
                })
        };
        for i in 0..80 {
            if keys {
                rt.key(if older { Key::PageUp } else { Key::PageDown }.into());
            } else {
                let dy = if older { 470. } else { -470. };
                rt.wheel_event(rune::WheelEvent::new(0., dy).at(820., 500.));
            }
            rt.frame(1. / 60.);
            rt.frame(if i % 6 == 5 { 0.24 } else { 1. / 60. });
            wait_for(&mut rt, |s| !s.chat.loading);
            if reached(&rt) {
                break;
            }
        }
        assert!(
            reached(&rt),
            "Blocked paging through activity, older={older}, rows={}, first={}",
            rt.state.chat.rows.len(),
            rt.state.chat.lines[0].id
        );
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies messages after hidden joins"]
fn read_before_joins() {
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("reply-context-1200").is_some());
    click(&mut rt, "reply-context-1200");
    wait_for(&mut rt, |s| {
        !s.chat.loading && s.chat.lines.iter().any(|line| line.id == 456)
    });
    rt.settle_all();
    rt.frame(0.016);
    let top = rt.state.timeline_top;
    assert!(
        rt.find("msg-5")
            .is_some_and(|(_, y)| y >= top && y < top + rt.state.timeline_height),
        "The message being read left the screen while later messages loaded"
    );
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies hidden activity between messages"]
fn sparse_history() {
    cross_busy_channel(false, 5000);
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies grouped activity between messages"]
fn grouped_history() {
    cross_busy_channel(true, 9000);
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies a window with no visible messages"]
fn empty_history() {
    cross_busy_channel(false, 8802);
}

#[test]
#[ignore = "web/e2e/activity.mjs holds a full page of hidden joins until the placeholder appears"]
fn past_hidden_joins() {
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("placeholder-0").is_some());
    advance_fixture();
    wait_until(&mut rt, |rt| rt.find("msg-1").is_some());
}

#[test]
#[ignore = "web/e2e/activity.mjs holds the message above a reply"]
fn paging_from_history_notice() {
    check_quoted_page("history-before");
}

#[test]
#[ignore = "web/e2e/activity.mjs holds the message above a reply"]
fn paging_from_reply() {
    check_quoted_page("msg-4");
}

fn check_quoted_page(anchor: &'static str) {
    let mut rt = focused_window((1040., 760.));
    wait_for(&mut rt, |s| s.chat.lines.len() == 100);
    rt.settle_all();
    rt.frame(0.016);
    rt.update(|_, tx| tx.scroll_key_to(anchor, -18.));
    wait_until(&mut rt, |rt| {
        rt.state.chat.loading && rt.find("reply-context-4").is_some()
    });
    rt.settle_all();
    rt.frame(0.016);
    let y = rt.find("msg-9").unwrap().1;
    assert!(y > rt.state.timeline_top && y < rt.state.timeline_top + rt.state.timeline_height);
    advance_fixture();
    wait_for(&mut rt, |s| s.chat.lines.len() == 103);
    assert!(rt.find("reply-context-4").is_none());
    let after = rt.find("msg-9").unwrap().1;
    assert!(
        (after - y).abs() <= 1.,
        "paging a reply moved the next messages from {y} to {after}"
    );
}

fn compare_network_menu_style(rt: &mut Runtime<Window>, style: &Value) {
    let (x, y) = rt.find("network-action-Collapse").unwrap();
    rt.pointer_move(x, y);
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    let elements = rt.elements();
    let node = |key: &str| {
        elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap()
    };
    let menu = node("manage-2-menu");
    let row = node("network-action-Collapse");
    let read = node("network-action-Read");
    let icon = elements
        .iter()
        .find(|e| e.path.starts_with(&read.path) && e.key.as_deref() == Some("icon"))
        .unwrap();
    for (key, value) in [
        ("height", menu.rect[3]),
        ("radius", menu.radius),
        ("rowRadius", row.radius),
    ] {
        let expected = style[key].as_f64().unwrap() as f32;
        assert!(
            (value - expected).abs() < 0.1,
            "menu {key}: Rune {value}, web {expected}"
        );
    }
    let divider = elements
        .iter()
        .find(|e| {
            e.path.starts_with(&menu.path) && e.key.as_deref().is_some_and(|k| k.starts_with("sep"))
        })
        .unwrap();
    compare_ink(divider.fill, &style["divider"], "menu divider");
    compare_ink(icon.text_color.unwrap(), &style["icon"], "menu icon");
    let expected = Color::from_oklab(serde_json::from_value(style["highlight"].clone()).unwrap())
        .premul_srgb(1.);
    assert!(
        rt.instances().iter().any(
            |p| p.rect.iter().zip(row.rect).all(|(a, b)| (a - b).abs() < 1.)
                && p.fill
                    .iter()
                    .zip(expected)
                    .all(|(a, b)| (a - b).abs() < 0.002)
        ),
        "menu highlight {expected:?}"
    );
}

#[test]
#[ignore = "web/e2e/activity.mjs compares reordering from network header controls"]
fn order_headers() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| {
        rt.find("fold-2").is_some() && !rt.state.chat.lines.is_empty()
    });
    let active = rt.state.chat.active;
    assert_eq!(items(&web).len(), 6);
    let gesture = |rt: &mut Runtime<Window>, dx: f32, dy: f32, lift: bool| {
        rt.settle_all();
        rt.frame(0.016);
        let (x, y) = rt.find("fold-1").unwrap();
        rt.pointer_move(x, y);
        rt.pointer_down(x, y);
        rt.pointer_move(x + dx, y + dy);
        rt.frame(0.016);
        assert_eq!(
            rt.state.following_sort.is_active() || rt.state.quiet_sort.is_active(),
            lift,
            "drag threshold at {dx},{dy}"
        );
        rt.pointer_up(x + dx, y + dy);
        rt.frame(0.016);
    };
    gesture(&mut rt, layout::DRAGSLACKPX, 0., false);
    assert!(rt.state.folded.contains(&1), "click at threshold");
    click(&mut rt, "fold-1");
    gesture(&mut rt, 3., 3., true);
    assert!(!rt.state.folded.contains(&1), "diagonal drag release");
    rt.update(|_, tx| tx.focus("manage-1-trigger", true));
    rt.frame(0.016);
    rt.key(KeyEvent {
        key: Key::Down,
        mods: rune::Mods {
            alt: true,
            ..Default::default()
        },
    });
    rt.frame(0.016);
    assert!(
        matches!(
            rt.state.overlay,
            Some(menus::Overlay::Network { id: 1, .. })
        ),
        "options menu"
    );
    assert_eq!(
        rt.state.chat.networks[0].id, 1,
        "options open without reordering"
    );
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    rt.update(|_, tx| tx.focus("fold-1", true));
    rt.frame(0.016);
    rt.key(KeyEvent {
        key: Key::Down,
        mods: rune::Mods {
            alt: true,
            shift: true,
            ..Default::default()
        },
    });
    rt.frame(0.016);
    assert_eq!(
        rt.state.chat.networks[0].id, 1,
        "Alt+Shift should not reorder"
    );
    assert_eq!(rt.state.chat.channel().unwrap().name, "spruce");
    click(&mut rt, &format!("room-{}", active.unwrap()));
    for (i, (control, key)) in [
        ("fold", Some(Key::Down)),
        ("network", Some(Key::Up)),
        ("network", None),
        ("fold", None),
        ("fold", Some(Key::Down)),
        ("fold", None),
    ]
    .into_iter()
    .enumerate()
    {
        if i == 4 {
            check_drag_scroll(&mut rt);
            advance_fixture();
            wait_until(&mut rt, |rt| rt.find("muted-networks").is_some());
            assert!(rt.find("fold-2").is_none());
            gesture(&mut rt, 0., 150., true);
            assert_eq!(rt.state.chat.networks[0].id, 1, "drag onto hidden network");
        }
        if i == 5 {
            click(&mut rt, "muted-networks");
        }
        let sort = |s: &Window| {
            if i >= 4 {
                s.quiet_sort.clone()
            } else {
                s.following_sort.clone()
            }
        };
        rt.settle_all();
        rt.frame(0.016);
        let from = format!("{control}-1");
        if let Some(key) = key {
            let position = if key == Key::Down { 2 } else { 1 };
            rt.update(|_, tx| tx.focus(from.clone(), true));
            rt.frame(0.016);
            rt.key(KeyEvent {
                key,
                mods: rune::Mods {
                    alt: true,
                    ..Default::default()
                },
            });
            rt.frame(0.016);
            assert_focused(&rt, &from);
            let announcement = format!("Moved North to position {position} of 2");
            assert!(
                rt.accessibility_tree().nodes.iter().any(|(_, node)| {
                    node.live() == Some(rune::accesskit::Live::Polite)
                        && node
                            .label()
                            .is_some_and(|text| text.trim_end_matches('\u{200b}') == announcement)
                }),
                "expected a polite announcement: {announcement}"
            );
        } else {
            let (x, y) = rt.find(&from).unwrap();
            let (_, dy) = rt.find(&format!("{control}-2")).unwrap();
            rt.pointer_move(x, y);
            rt.pointer_down(x, y);
            for step in 1..layout::DRAGSLACKPX as usize {
                rt.pointer_move(x + step as f32, y);
                rt.frame(0.016);
                assert_eq!(
                    sort(&rt.state).dragging_id(),
                    None,
                    "lift inside the slack from {control}"
                );
            }
            rt.pointer_move(x + layout::DRAGSLACKPX + 2., y);
            rt.frame(0.016);
            assert_eq!(
                sort(&rt.state).dragging_id(),
                Some("1"),
                "slow sideways start from {control}"
            );
            for step in 1..=12 {
                rt.pointer_move(x, y + (dy - y) * step as f32 / 12.);
                rt.frame(0.016);
                if step == 3 || step == 9 {
                    let shifted = step == 9;
                    assert_eq!(
                        sort(&rt.state).target().unwrap().index,
                        usize::from(shifted == (dy > y)),
                        "target crossing from {control}"
                    );
                }
            }
            assert_eq!(
                sort(&rt.state).dragging_id(),
                Some("1"),
                "lift from {control}"
            );
            rt.pointer_up(x, dy);
            rt.frame(0.016);
        }
        let order: Vec<_> = rt
            .state
            .chat
            .networks
            .iter()
            .map(|n| n.name.as_str())
            .collect();
        assert_eq!(
            json!(order),
            web[i],
            "network order at step {i} from {control}"
        );
        assert_eq!(rt.state.chat.active, active);
        assert!(!rt.state.folded.contains(&1));
        wait_for(&mut rt, |s| s.chat.networks[0].revision == i as u64 + 2);
    }
}

fn check_drag_scroll(rt: &mut Runtime<Window>) {
    let active = rt.state.chat.active;
    rt.settle_all();
    rt.update(|_, tx| tx.focus("fold-1", true));
    rt.frame(0.016);
    rt.key(Key::Text(" ".into()).into());
    rt.frame(0.016);
    assert!(rt.state.folded.contains(&1));
    click(rt, "fold-1");
    assert!(!rt.state.folded.contains(&1));
    rt.set_viewport((1280., 280.), 1.);
    rt.settle_all();
    rt.frame(0.016);
    let (x, y) = rt.find("network-1").unwrap();
    let rect = rt
        .elements()
        .into_iter()
        .find(|e| e.key.as_deref() == Some("rooms"))
        .unwrap()
        .rect;
    let edge = rect[1] + rect[3] - 2.;
    rt.pointer_move(x, y);
    rt.pointer_down(x, y);
    rt.pointer_move(x, edge);
    for _ in 0..25 {
        rt.frame(0.016);
    }
    assert!(
        rt.scroll_at_bottom("rooms") == Some(true),
        "stationary edge scroll {rect:?} y {y} edge {edge}"
    );
    assert!(
        (rt.find("network-1").unwrap().1 - edge).abs() < 2.,
        "lift tracks pointer"
    );
    rt.key(Key::Escape.into());
    rt.pointer_up(x, edge);
    rt.frame(0.016);
    assert_eq!(rt.state.chat.networks[0].id, 1, "cancel after scrolling");
    assert_eq!(rt.state.chat.active, active);
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies two networks and captures their menus"]
fn sidebar_read_network() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("network-2").is_some());
    rt.state.look["theme"] = json!("darcula");
    rt.state.version += 1;
    let open = |rt: &mut Runtime<Window>| {
        rt.settle_all();
        rt.frame(0.016);
        let (x, y) = rt.find("network-2").unwrap();
        rt.pointer_move(x, y);
        rt.secondary_down(x, y);
        rt.secondary_up(x, y);
        rt.frame(0.016);
        menu_labels(rt, "network-action-")
    };
    rt.pointer_move(900., 650.);
    for key in ["room-5", "network-2", "fold-2"] {
        rt.update(|_, tx| tx.focus(key, true));
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        assert_focused(&rt, key);
        if key == "network-2" {
            let elements = rt.elements();
            for (name, field) in [("network-grip-2", "grip"), ("manage-2-trigger", "options")] {
                let el = elements
                    .iter()
                    .find(|el| el.key.as_deref() == Some(name))
                    .unwrap();
                assert_eq!(
                    Some(f64::from(el.opacity)),
                    web["focused"][field].as_f64(),
                    "{name}"
                );
            }
        }
        keyboard_menu(&mut rt);
        if key == "room-5" {
            assert_eq!(menu_labels(&rt, "room-action-"), web["roomActions"]);
        } else {
            assert_eq!(menu_labels(&rt, "network-action-"), web["before"]);
        }
        rt.key(Key::Escape.into());
        rt.frame(0.016);
        assert_focused(&rt, key);
    }
    click(&mut rt, "fold-1");
    click(&mut rt, "fold-2");
    assert!(rt.find("room-3").unwrap().1 < rt.find("room-4").unwrap().1);
    assert!(rt.find("room-5").is_some());
    assert!(rt.find("room-6").is_none());
    click(&mut rt, "fold-1");
    click(&mut rt, "fold-2");
    assert_eq!(open(&mut rt), web["before"]);
    compare_network_menu_style(&mut rt, &web["style"]);
    click(&mut rt, "network-action-Read");
    wait_for(&mut rt, |s| s.chat.networks[0].revision == 3);
    assert_eq!(rt.state.chat.active, Some(3));
    assert_eq!(rt.state.chat.sidebar.section(1).unwrap().unread, vec![4]);
    assert!(rt.state.chat.sidebar.section(2).unwrap().unread.is_empty());
    assert_eq!(open(&mut rt), web["after"]);
    click(&mut rt, "network-action-Collapse");
    assert_eq!(open(&mut rt), web["folded"]);
    assert!(rt.find("room-5").is_none());
    click(&mut rt, "network-action-Expand");
    assert_eq!(open(&mut rt), web["after"]);
    assert!(rt.find("room-5").is_some());
    let changes = ["Disconnect", "Connect", "Mute", "Unmute"];
    assert_eq!(items(&web["changes"]).len(), changes.len());
    for (i, action) in changes.iter().enumerate() {
        click(&mut rt, &format!("network-action-{action}"));
        wait_for(&mut rt, |s| {
            s.chat.networks.iter().any(|n| {
                n.id == 2
                    && n.revision == i as u64 + 2
                    && n.controls.stopped == (i == 0)
                    && n.muted == (i == 2)
            }) && s
                .chat
                .channels
                .iter()
                .any(|c| c.id == 5 && c.muted == (i == 2))
        });
        assert_eq!(rt.state.chat.active, Some(3));
        let muted = |id| {
            rt.state
                .chat
                .channels
                .iter()
                .find(|c| c.id == id)
                .unwrap()
                .muted
        };
        assert_eq!(muted(5), web["changes"][i]["muted"]);
        assert!(
            muted(6),
            "elm should stay individually muted after {action}"
        );
        assert_eq!(open(&mut rt), web["changes"][i]["actions"]);
    }
    click(&mut rt, "network-action-Server");
    wait_for(&mut rt, |s| {
        s.chat.active == Some(7) && s.chat.lines.iter().any(|m| m.text == "Welcome to South")
    });
    assert_eq!(rt.state.chat.channel().unwrap().name, "South");
    open(&mut rt);
    advance_fixture();
    wait_for(&mut rt, |s| s.chat.sidebar.section(2).is_none());
    assert!(
        rt.state.overlay.is_none(),
        "server menu outlived its network"
    );
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies relay messages and captures the web menu"]
fn change_relay_on_author() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("author-84").is_some());
    assert_eq!(items(&web).len(), 2);
    let open_menu = |rt: &mut Runtime<Window>| {
        rt.settle_all();
        rt.frame(0.016);
        let (x, y) = rt.find("author-84").unwrap();
        rt.pointer_move(x, y);
        rt.secondary_down(x, y);
        rt.secondary_up(x, y);
        rt.frame(0.016);
        assert_eq!(rt.state.screen, Screen::None, "a relay opens its own menu");
        assert!(rt.find("relay-action").is_some());
    };
    for (i, expected) in items(&web).iter().enumerate() {
        click(&mut rt, "author-84");
        assert_eq!(
            rt.state.screen,
            Screen::None,
            "Author clicks must leave chat open"
        );
        assert!(rt.state.overlay.is_none());
        let (x, y) = rt.find("body-84").unwrap();
        rt.secondary_down(x, y);
        rt.secondary_up(x, y);
        rt.frame(0.016);
        let elements = rt.elements();
        let body = elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some("drawer-top"))
            .unwrap();
        let labels: Vec<_> = elements
            .iter()
            .filter(|e| !e.exiting && e.role == "button" && e.path.starts_with(&body.path))
            .map(|e| e.label.as_deref().unwrap())
            .collect();
        assert_eq!(json!(labels), expected["actions"], "Message actions differ");
        rt.key(Key::Escape.into());
        rt.frame(0.016);
        open_menu(&mut rt);
        assert_eq!(rt.find("message-nick").is_some(), i == 0);
        assert_eq!(rt.find("search-nick").is_some(), i == 0);
        assert_eq!(rt.find("whois-nick").is_some(), i == 0);
        assert_eq!(rt.find("ignore-nick").is_some(), i == 0);
        let elements = rt.elements();
        let action = elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some("relay-action"))
            .unwrap();
        assert_eq!(action.label.as_deref(), expected["label"].as_str());
        let icon = elements
            .iter()
            .find(|e| e.path.starts_with(&action.path) && e.key.as_deref() == Some("icon"))
            .unwrap();
        assert!((action.rect[3] - expected["height"].as_f64().unwrap() as f32).abs() <= 1.);
        assert!((icon.rect[2] - expected["icon"].as_f64().unwrap() as f32).abs() <= 1.);
        click(&mut rt, "relay-action");
        wait_for(&mut rt, |s| {
            s.chat
                .lines
                .last()
                .is_some_and(|m| m.via.is_some() == (i == 0))
                && s.form.busy.is_none()
        });
        assert!(rt.state.overlay.is_none());
        let last = rt.state.chat.lines.last().unwrap();
        assert_eq!(last.nick, if i == 0 { "ivy" } else { "Bridge" });
        assert_eq!(last.text, if i == 0 { "hello" } else { "[ivy] hello" });
    }
    open_menu(&mut rt);
    advance_fixture();
    wait_for(&mut rt, |s| {
        s.chat.lines.last().is_some_and(|m| m.via.is_some())
    });
    assert!(
        rt.state.overlay.is_none(),
        "a revised sender invalidates the open menu"
    );
}

fn advance_fixture() {
    use std::io::{Read, Write};
    let port = env::var("BLABBRR__DEMO_PORT")
        .unwrap()
        .parse::<u16>()
        .unwrap();
    let mut socket = std::net::TcpStream::connect(("127.0.0.1", port)).unwrap();
    socket
        .set_read_timeout(Some(Duration::from_secs(5)))
        .unwrap();
    socket.write_all(b"POST /advance HTTP/1.1\r\nHost: 127.0.0.1\r\nContent-Length: 0\r\nConnection: close\r\n\r\n").unwrap();
    let mut reply = String::new();
    socket.read_to_string(&mut reply).unwrap();
    assert!(reply.starts_with("HTTP/1.1 204"));
}

#[test]
#[ignore = "web/e2e/activity.mjs controls the history replies and captures Chromium"]
fn history_retries() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    let compare = |rt: &mut Runtime<Window>, state: &str| {
        let views = if state == "ready" {
            let expected = [390, 1280]
                .into_iter()
                .flat_map(|width| (0..layout::SIZES.len() as u64).map(move |size| (width, size)))
                .collect::<Vec<_>>();
            measured_cases(&web[state], &expected, |v| {
                (v["width"].as_u64().unwrap(), v["size"].as_u64().unwrap())
            })
        } else {
            at_widths(&web[state], &[390, 1280])
        };
        for view in views {
            let width = view["width"].as_f64().unwrap() as f32;
            rt.state.look["size"] = view["size"].clone();
            rt.state.version += 1;
            rt.set_viewport((width, 800.), 1.);
            rt.frame(0.016);
            rt.settle_all();
            rt.frame(0.016);
            let elements = rt.elements();
            let find = |key: &str| {
                elements
                    .iter()
                    .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                    .unwrap_or_else(|| panic!("{state} missing {key}"))
            };
            let [left, top, _, height] = find("timeline").rect;
            let mut boxes = view["boxes"].clone();
            for rect in boxes.as_object_mut().unwrap().values_mut() {
                let [x, y, w, h]: [f32; 4] = serde_json::from_value(rect.clone()).unwrap();
                *rect = json!([x + left, y + top + height, w, h]);
            }
            if state == "ready" && width == 390. {
                let offset = find("message-time-101").rect[1] - find("author-101").rect[1];
                let expected = view["timestampOffset"].as_f64().unwrap() as f32;
                assert!(
                    (offset - expected).abs() < 0.1,
                    "timestamp offset {offset} vs {expected} at size {}",
                    view["size"]
                );
            }
            compare_boxes(rt, &elements, &boxes, width);
            for (key, label) in view["labels"].as_object().unwrap() {
                let node = find(key);
                assert_eq!(node.text.as_deref(), label.as_str(), "{state} {key}");
                if let Some(side) = key.strip_prefix("retry-") {
                    assert_eq!(node.role, "button");
                    assert!(node.focusable);
                    assert_eq!(find(&format!("history-{side}")).role, "alert");
                }
            }
            for key in [
                "history-empty",
                "history-after",
                "retry-after",
                "retry-before",
                "placeholder-0",
            ] {
                assert_eq!(
                    rt.find(key).is_some(),
                    view["labels"].get(key).is_some() || boxes.get(key).is_some(),
                    "{state} {key}"
                );
            }
        }
    };
    wait_until(&mut rt, |rt| rt.find("placeholder-0").is_some());
    compare(&mut rt, "loading");
    advance_fixture();
    wait_until(&mut rt, |rt| rt.find("retry-before").is_some());
    compare(&mut rt, "failed");
    rt.update(|_, tx| tx.focus("retry-before", true));
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    wait_until(&mut rt, |rt| rt.find("history-empty").is_some());
    compare(&mut rt, "empty");
    click(&mut rt, "room-4");
    wait_until(&mut rt, |rt| rt.find("history-after-text").is_some());
    compare(&mut rt, "paging");
    advance_fixture();
    wait_until(&mut rt, |rt| {
        rt.find("retry-before").is_some() && rt.find("retry-after").is_some()
    });
    compare(&mut rt, "errors");
    let alert = blabbrr_core::Notification {
        buffer: 4,
        message: 104,
        title: "maple".into(),
        body: "hello".into(),
    };
    assert!(rt.state.chat.has_newer);
    assert!(!rt.state.away);
    assert!(
        rt.state.needs_alert(&alert),
        "missing new page suppressed an alert"
    );
    click(&mut rt, "retry-after");
    wait_for(&mut rt, |s| s.chat.lines.len() == 3);
    assert_eq!(
        rt.state.chat.lines.iter().map(|m| m.id).collect::<Vec<_>>(),
        [101, 102, 103]
    );
    assert!(
        !rt.state.needs_alert(&alert),
        "alert while reading live chat"
    );
    rt.set_live_visible(false);
    assert!(rt.state.needs_alert(&alert), "alert missing while hidden");
    rt.set_live_visible(true);
    rt.window_focus(false);
    assert!(rt.state.needs_alert(&alert), "alert missing in background");
    rt.window_focus(true);
    compare(&mut rt, "ready");
}

#[track_caller]
fn check_warning_anchor(rt: &Runtime<Window>, web: &Value) {
    let reading = web["reading"].as_f64().unwrap() as f32;
    let y = line_offset(rt, 36);
    assert!(
        (y - reading).abs() <= 1.,
        "Line 36 at {y}, expected {reading}"
    );
}

fn compare_stage(rt: &mut Runtime<Window>, web: &Value, name: &str) {
    let views = items(&web[name]);
    assert_eq!(views.len(), 2);
    for view in views {
        let width = view["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 800.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        compare_boxes(rt, &elements, &view["boxes"], width);
        let find = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap_or_else(|| panic!("{name} missing {key}"))
        };
        for (key, expected) in view["labels"].as_object().unwrap() {
            let node = find(key);
            assert_eq!(
                node.text
                    .as_ref()
                    .or(node.label.as_ref())
                    .map(String::as_str),
                expected.as_str(),
                "{name} {key}"
            );
            if matches!(key.as_str(), "find" | "pings" | "welcome-add") {
                assert_eq!(node.role, "button");
                assert!(node.focusable && !node.disabled);
            }
        }
        for (key, style) in view["styles"].as_object().unwrap() {
            let node = find(key);
            if let Some(fill) = style.get("fill") {
                compare_ink(node.fill, fill, key);
            } else {
                compare_ink(node.text_color.unwrap(), &style["ink"], key);
                let font = node.text_style.as_ref().unwrap();
                assert!(
                    (font.size - style["size"].as_f64().unwrap() as f32).abs() < 0.01,
                    "{key}"
                );
                assert_eq!(
                    font.weight,
                    style["weight"].as_f64().unwrap() as f32,
                    "{key}"
                );
            }
        }
        if matches!(name, "waiting" | "blank") {
            assert_eq!(find("stage-blank").busy, name == "waiting");
        }
        if matches!(name, "waiting" | "offline") {
            assert_eq!(find("connection-status").role, "status");
            assert_eq!(find("banner-text").text, find("connection-status").label);
        }
        if name == "offline" {
            check_warning_anchor(rt, web);
        }
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs controls first sync and measures the welcome screen"]
fn empty_stage() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("stage-blank").is_some());
    assert!(rt.find("connection-status").is_none());
    wait_until(&mut rt, |rt| rt.find("connection-status").is_some());
    compare_stage(&mut rt, &web, "waiting");
    advance_fixture();
    wait_until(&mut rt, |rt| rt.find("welcome-add").is_some());
    compare_stage(&mut rt, &web, "intro");
    rt.update(|_, tx| tx.focus("welcome-add", true));
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    wait_until(&mut rt, |rt| {
        rt.state.screen == Screen::Add && rt.find("filter").is_some()
    });
    rt.key(Key::Escape.into());
    wait_for(&mut rt, |s| s.screen == Screen::None);
    for (key, scope) in [("find", "everywhere"), ("pings", "mentions")] {
        rt.update(|_, tx| tx.focus(key, true));
        rt.frame(0.016);
        rt.key(Key::Enter.into());
        rt.frame(0.016);
        assert_eq!(rt.state.screen, Screen::Search);
        assert_eq!(
            rt.state
                .chat
                .search_plan("", rt.state.form.get("place"), 0)
                .place,
            scope
        );
        assert!(rt.find("scope").is_none());
        assert!(rt.find("everywhere").is_some() && rt.find("mention-scope").is_some());
        rt.key(Key::Escape.into());
        wait_for(&mut rt, |s| s.screen == Screen::None);
    }
    advance_fixture();
    wait_until(&mut rt, |rt| rt.find("stage-blank").is_some());
    compare_stage(&mut rt, &web, "blank");
}

#[test]
#[ignore = "web/e2e/activity.mjs drops and resumes the event stream"]
fn connection_warning() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    assert_eq!(rt.state.chat.auth, Auth::Checking);
    assert!(rt.set_network_status(rune::NetworkStatus::OFFLINE));
    assert!(
        rt.state.chat.problem.is_empty(),
        "path change before start: {}",
        rt.state.chat.problem
    );
    assert!(rt.set_network_status(rune::NetworkStatus::UNKNOWN));
    wait_for(&mut rt, |s| s.chat.lines.len() == 84);
    rt.update(|s, _| s.draft.replace_text("still writing"));
    rt.update(|_, tx| tx.scroll_key_to("msg-36", -2.));
    rt.frame(0.016);
    check_warning_anchor(&rt, &web);
    assert!(rt.find("connection-status").is_none());
    advance_fixture();
    wait_until(&mut rt, |rt| rt.find("connection-status").is_some());
    rt.frame(0.016);
    check_warning_anchor(&rt, &web);
    compare_stage(&mut rt, &web, "offline");
    assert!(rt.find("timeline").is_some() && rt.find("compose-area").is_some());
    assert_eq!(rt.state.chat.lines.len(), 84);
    assert_eq!(rt.state.draft.text, "still writing");
    advance_fixture();
    wait_until(&mut rt, |rt| {
        rt.state.chat.link == Link::Live && rt.find("connection-status").is_none()
    });
    rt.frame(0.016);
    check_warning_anchor(&rt, &web);
    assert_eq!(rt.state.draft.text, "still writing");
    rt.set_live_visible(false);
    rt.set_live_visible(true);
    assert_eq!(
        rt.state.chat.link,
        Link::Live,
        "fresh stream stays connected on show"
    );
    assert!(rt.set_network_status(rune::NetworkStatus::OFFLINE));
    assert_eq!(
        rt.state.chat.link,
        Link::Reconnecting,
        "path change must wake the stream"
    );
    assert!(rt.set_network_status(rune::NetworkStatus::UNKNOWN));
    wait_for(&mut rt, |s| s.chat.link == Link::Live);
    assert_eq!(rt.state.draft.text, "still writing");
}

#[test]
#[ignore = "web/e2e/activity.mjs resets history before acknowledging a retry"]
fn confirmed_send() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_for(&mut rt, |s| s.chat.lines.len() == 84);
    replace_input(&mut rt, "composer", "send once");
    rt.key(Key::Enter.into());
    wait_for(&mut rt, |s| {
        s.chat
            .pending
            .first()
            .is_some_and(|p| matches!(p.delivery, blabbrr_core::Delivery::Waiting { .. }))
    });
    assert!(rt.state.draft.text.is_empty());
    let tag = rt.state.chat.pending[0].tag.clone();
    let elements = rt.elements();
    let key = format!("pending-note-{tag}");
    let note = elements
        .iter()
        .find(|e| e.key.as_ref() == Some(&key))
        .unwrap();
    assert_eq!(note.role, "status");
    assert_eq!(note.text.as_deref(), web["note"].as_str());
    assert!(rt.find(&format!("pending-action-0-{tag}")).is_none());
    advance_fixture();
    wait_for(&mut rt, |s| {
        s.chat.lines.last().is_some_and(|line| line.id == 85)
    });
    assert!(
        rt.state.chat.pending.is_empty(),
        "history still shows the pending send"
    );
    assert_eq!(
        rt.state
            .chat
            .lines
            .iter()
            .filter(|line| line.text == "send once")
            .count(),
        1
    );
    assert!(rt.find(&format!("pending-row-{tag}")).is_none());
    assert!(rt.find("msg-85").is_some());
    advance_fixture();
}

fn compare_notice(rt: &Runtime<Window>, kind: &str, web: &Value) {
    let elements = rt.elements();
    let find = |key: &str| {
        elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap_or_else(|| panic!("missing {key}"))
    };
    let card = format!("{kind}-toast");
    let title = format!("{kind}-message");
    let mut boxes = json!({&card: web["box"], &title: web["title"]});
    if !web["action"].is_null() {
        let button = find("undo-preview");
        assert_eq!(button.label.as_deref(), web["action"]["label"].as_str());
        assert!(button.focusable && !button.disabled && button.role == "button");
        boxes["undo-preview"] = web["action"]["box"].clone();
    }
    compare_boxes(rt, &elements, &boxes, web["width"].as_f64().unwrap() as f32);
    let toast = find(&card);
    let text = find(&title);
    assert_eq!(toast.role, "status");
    assert_eq!(toast.label.as_deref(), web["message"].as_str());
    assert_eq!(text.text, toast.label);
    let font = text.text_style.as_ref().unwrap();
    assert_eq!(font.size, web["size"].as_f64().unwrap() as f32);
    assert_eq!(font.weight, web["weight"].as_f64().unwrap() as f32);
    compare_ink(toast.fill, &web["fill"], &card);
    compare_ink(text.text_color.unwrap(), &web["ink"], &title);
}

#[test]
#[ignore = "web/e2e/activity.mjs refuses to mute a conversation"]
fn session_notice() {
    let views: Vec<Value> = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_for(&mut rt, |s| s.chat.lines.len() == 84);
    rt.update(|s, _| s.draft.replace_text("still writing"));
    rt.frame(0.016);
    let composer = rt.find("compose-area").unwrap();
    let fail = |rt: &mut Runtime<Window>| {
        room_menu(rt, 3);
        click(rt, "room-action-Mute");
        wait_until(rt, |rt| rt.find("session-toast").is_some());
    };
    fail(&mut rt);
    assert_eq!(rt.find("compose-area"), Some(composer));
    for view in &views {
        rt.set_viewport((view["width"].as_f64().unwrap() as f32, 800.), 1.);
        rt.frame(0.016);
        compare_notice(&rt, "session", view);
    }
    rt.frame(5.6);
    let (x, y) = rt
        .find("session-toast")
        .expect("session warning lasts six seconds");
    rt.pointer_move(x, y);
    rt.frame(0.016);
    rt.frame(2.);
    assert!(rt.find("session-toast").is_some(), "hover pauses expiry");
    rt.pointer_move(2., 2.);
    rt.frame(0.016);
    rt.frame(0.5);
    assert!(rt.find("session-toast").is_none());
    assert!(rt.state.chat.session_notice.is_none());
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    fail(&mut rt);
    let (x, y) = rt.find("session-toast").unwrap();
    rt.pointer_move(x, y);
    rt.pointer_down(x, y);
    rt.pointer_move(x, y - 50.);
    rt.pointer_up(x, y - 50.);
    rt.frame(0.016);
    assert!(
        rt.find("session-toast").is_none(),
        "swipe up dismisses a repeated warning"
    );
    assert!(rt.state.chat.session_notice.is_none());
    assert_eq!(rt.state.draft.text, "still writing");
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies site and chat choices and the browser measurements"]
fn preview_exceptions() {
    let web: Vec<Value> = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_for(&mut rt, |s| {
        s.chat.channels.iter().any(|c| c.name == "maple")
    });
    click(&mut rt, "settings");
    click(&mut rt, "section-Chat");
    rt.settle_all();
    rt.frame(0.016);
    let elements = rt.elements();
    let group = elements
        .iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some("setting-1"))
        .expect("link preview setting");
    let active = || {
        elements
            .iter()
            .filter(|e| !e.exiting && e.path.starts_with(&group.path))
    };
    let regions: Vec<_> = active().filter(|e| e.role == "region").collect();
    assert_eq!(regions.len(), web.len(), "preview exception groups");
    let mut above = active()
        .find(|e| e.key.as_deref() == Some("linkPreviews-true"))
        .unwrap()
        .rect;
    let mut actions = vec![];
    for (section, expected) in regions.into_iter().zip(&web) {
        assert_eq!(section.label.as_deref(), expected["title"].as_str());
        let contents = || active().filter(|e| e.path.starts_with(&section.path));
        let title = contents().find(|e| e.text == section.label).unwrap().rect;
        let gap = title[1] - above[1] - above[3];
        assert!(
            (gap - expected["gap"].as_f64().unwrap() as f32).abs() <= 1.,
            "heading gap {gap} above {:?}",
            section.label
        );
        let chips: Vec<_> = contents().filter(|e| e.role == "listitem").collect();
        let entries = items(&expected["entries"]);
        assert_eq!(chips.len(), entries.len());
        for (chip, entry) in chips.into_iter().zip(entries) {
            let children = || active().filter(|e| e.path.starts_with(&chip.path));
            let name = children()
                .find(|e| e.text.as_deref() == entry["name"].as_str())
                .unwrap();
            assert_eq!(name.help.as_deref(), entry["network"].as_str());
            assert_eq!(
                name.text_style.as_ref().unwrap().size,
                entry["size"].as_f64().unwrap() as f32
            );
            assert_eq!(chip.rect[3], entry["height"].as_f64().unwrap() as f32);
            let button = children().find(|e| e.role == "button").unwrap();
            assert_eq!(button.label.as_deref(), entry["remove"].as_str());
            assert_eq!(button.help.as_deref(), entry["help"].as_str());
            assert!(button.focusable && !button.disabled);
            assert_eq!(button.rect[2], entry["button"].as_f64().unwrap() as f32);
            if let Some(description) = entry["description"].as_str() {
                let label = format!("{}{description}", entry["name"].as_str().unwrap());
                assert_eq!(chip.label.as_deref(), Some(label.as_str()));
                let icon = children().find(|e| {
                    e.rect[0] < name.rect[0] && e.rect[2] == entry["icon"].as_f64().unwrap() as f32
                });
                assert!(icon.is_some(), "missing choice icon for {label}");
            }
            actions.push(button.key.clone().unwrap());
            above = chip.rect;
        }
    }
    for key in actions {
        edit_click(&mut rt, &key);
        settled(&mut rt);
        wait_until(&mut rt, |rt| rt.find(&key).is_none());
    }
    assert!(
        !rt.elements()
            .iter()
            .any(|e| !e.exiting && e.path.starts_with(&group.path) && e.role == "region")
    );
}

#[test]
#[ignore = "web/e2e/activity.mjs exercises all preference choices"]
fn change_preferences() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_for(&mut rt, |s| s.chat.lines.len() == 84);
    let mut expected = Vec::new();
    for control in &rt.state.chat.controls {
        let mut choices: Vec<_> = control.choices.iter().collect();
        choices.sort_by_key(|item| item.id == control.selected);
        for item in choices {
            expected.push(json!({
                "key": control.key, "section": control.section, "id": item.id,
                "label": item.label, "change": item.change,
            }));
        }
    }
    assert!(!expected.is_empty());
    assert_eq!(web, json!(expected), "preference inventory");
    click(&mut rt, "settings");
    for edit in expected {
        let section: layout::Section = serde_json::from_value(edit["section"].clone()).unwrap();
        click(&mut rt, &format!("section-{section:?}"));
        let key = string(&edit["key"]);
        let button = format!("{key}-{}", string(&edit["id"]));
        let revision = rt.state.chat.preferences["revision"].as_u64().unwrap();
        edit_click(&mut rt, &button);
        wait_for(&mut rt, |s| s.chat.preferences["revision"] == revision + 1);
        assert_eq!(
            rt.state.chat.preferences[key], edit["change"][key],
            "{key} saved"
        );
        assert!(
            rt.elements().iter().any(|e| !e.exiting
                && e.key.as_deref() == Some(&button)
                && e.item_selected
                && e.label.as_deref() == edit["label"].as_str()),
            "{button} selected"
        );
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs reads the margin and extends a group with earlier history"]
fn margin_bar() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    let read = |rt: &mut Runtime<Window>, expected: &Value| {
        wait_until(rt, |rt| {
            let lines: Vec<_> = rt
                .elements()
                .into_iter()
                .filter(|e| {
                    !e.exiting
                        && e.key
                            .as_deref()
                            .is_some_and(|key| key.starts_with("margin-text-"))
                })
                .map(|e| e.text)
                .collect();
            json!(lines) == *expected
        });
    };
    wait_for(&mut rt, |s| s.chat.lines.len() == 5);
    rt.update(|_, tx| tx.focus("margin-bar", true));
    read(&mut rt, &web["newest"]);
    rt.key(Key::Up.into());
    read(&mut rt, &web["older"]);
    advance_fixture();
    wait_for(&mut rt, |s| s.chat.lines.len() == 8);
    read(&mut rt, &web["extended"]);
    rt.key(Key::Down.into());
    rt.frame(0.016);
    let words: Vec<_> = rt
        .elements()
        .into_iter()
        .filter(|e| {
            e.key
                .as_deref()
                .is_some_and(|key| key.starts_with("margin-text-"))
        })
        .collect();
    assert_eq!(words.len(), 1, "the old words leave at once");
    assert_eq!(words[0].opacity, 1.);
    read(&mut rt, &web["newest"]);
    rt.key(Key::Escape.into());
    read(&mut rt, &json!([]));
    let marks = |rt: &Runtime<Window>| {
        let mark = rt
            .elements()
            .into_iter()
            .filter(|e| {
                e.key.as_deref().is_some_and(|key| {
                    key.strip_prefix("margin-")
                        .is_some_and(|id| id.parse::<u64>().is_ok())
                })
            })
            .max_by(|a, b| a.rect[1].total_cmp(&b.rect[1]))
            .unwrap();
        let [x, y, w, h] = mark.rect;
        (x + w - 6., y + h / 2.)
    };
    let looks = |rt: &Runtime<Window>| {
        let held = rt.state.chat.rows.iter().find_map(|row| {
            let id = rt.state.chat.lines[row.first].id;
            rt.state.margin.holds(id).then(|| format!("margin-{id}"))
        });
        let elements = rt.elements();
        let opacity = |wanted: &dyn Fn(&str) -> bool| {
            let mut found: Vec<_> = elements
                .iter()
                .filter(|e| !e.exiting && e.key.as_deref().is_some_and(wanted))
                .map(|e| (e.opacity * 100.).round() / 100.)
                .collect();
            found.sort_by(f32::total_cmp);
            found.dedup();
            found
        };
        let marks = |key: &str| {
            key.strip_prefix("margin-")
                .is_some_and(|id| id.parse::<u64>().is_ok())
        };
        let footer = elements
            .iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some("margin-keys"));
        let keys: Vec<_> = elements
            .iter()
            .filter(|e| footer.is_some_and(|footer| e.path.starts_with(&footer.path)))
            .filter_map(|e| e.text.as_deref())
            .filter(|text| {
                layout::MARGIN_KEYS
                    .iter()
                    .any(|(keys, _)| keys.contains(text))
            })
            .collect();
        (
            opacity(&|key| key.starts_with("line-")),
            opacity(&|key| marks(key) && held.as_deref() != Some(key)),
            opacity(&|key| held.as_deref() == Some(key)),
            json!(keys),
        )
    };
    let (x, y) = marks(&rt);
    let press = |rt: &mut Runtime<Window>, (x, y): (f32, f32)| {
        rt.pointer_move(x, y);
        rt.pointer_down(x, y);
        rt.pointer_up(x, y);
        rt.frame(0.016);
    };
    rt.pointer_move(x, y);
    read(&mut rt, &web["newest"]);
    rt.frame(0.016);
    let quiet = layout::MSGMARGINQUIET;
    let expect = |keys: &Value| (vec![quiet], vec![quiet], vec![1.], keys.clone());
    assert_eq!(looks(&rt), expect(&web["hovered"]["keys"]));
    let popup = rt
        .elements()
        .into_iter()
        .find(|e| e.key.as_deref() == Some("margin-callout"))
        .unwrap()
        .rect;
    let inside = (popup[0] + popup[2] / 2., popup[1] + popup[3] / 2.);
    let gap = (popup[0] + popup[2] + 6., 200.);
    for (x, y) in [gap, inside, gap, inside] {
        rt.pointer_move(x, y);
        rt.frame(0.016);
        read(&mut rt, &web["newest"]);
        assert_eq!(looks(&rt), expect(&web["hovered"]["keys"]));
    }
    rt.pointer_move(600., 200.);
    read(&mut rt, &json!([]));
    rt.frame(0.016);
    assert_eq!(looks(&rt).0, [1.]);
    rt.pointer_move(gap.0, gap.1);
    rt.frame(0.016);
    read(&mut rt, &json!([]));
    press(&mut rt, (x, y));
    assert_eq!(looks(&rt), expect(&web["clicked"]["keys"]));
    press(&mut rt, inside);
    read(&mut rt, &web["newest"]);
    rt.pointer_move(600., 200.);
    read(&mut rt, &web["newest"]);
    rt.key(Key::Up.into());
    read(&mut rt, &web["extended"]);
    rt.pointer_move(x, y);
    read(&mut rt, &web["extended"]);
    press(&mut rt, (x, y));
    read(&mut rt, &web["newest"]);
    press(&mut rt, (x, y));
    read(&mut rt, &json!([]));
    press(&mut rt, (x, y));
    read(&mut rt, &web["newest"]);
    press(&mut rt, (600., 200.));
    read(&mut rt, &json!([]));
    rt.pointer_down(600., 200.);
    rt.pointer_move(x, y);
    read(&mut rt, &json!([]));
    rt.pointer_up(x, y);
    rt.pointer_move(600., 200.);
    rt.set_viewport((1280., 260.), 1.);
    let wait = |rt: &mut Runtime<Window>| {
        for _ in 0..30 {
            rt.frame(0.05);
        }
    };
    wait(&mut rt);
    let part = |rt: &Runtime<Window>, key: &str| {
        rt.elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap()
    };
    let list = part(&rt, "timeline").rect;
    let right = list[0] + list[2];
    let lane = right - layout::MSGMARGINSLIM - layout::MSGSCROLLTHUMB / 2.;
    rt.pointer_move(lane, list[1] + list[3] - 20.);
    wait(&mut rt);
    assert_eq!(part(&rt, "scroll-bar").opacity, 0.);
    rt.pointer_move(600., list[1] + 40.);
    rt.wheel_event(rune::WheelEvent::new(0., 20.).at(600., list[1] + 40.));
    for _ in 0..8 {
        rt.frame(0.05);
    }
    assert_eq!(part(&rt, "scroll-bar").opacity, 1.);
    let thumb = part(&rt, "thumb").rect;
    assert_eq!(thumb[2], layout::MSGSCROLLTHUMB);
    assert_eq!(right - thumb[0] - thumb[2], layout::MSGMARGINSLIM);
    let row = rt
        .elements()
        .into_iter()
        .find(|e| e.key.as_deref().is_some_and(|key| key.starts_with("line-")))
        .unwrap()
        .rect;
    assert_eq!(right - row[0] - row[2], margin::ROOM);
    wait(&mut rt);
    assert_eq!(part(&rt, "scroll-bar").opacity, 0.);
}

#[test]
#[ignore = "web/e2e/activity.mjs rejects a preference and accepts the next edit"]
fn failed_preference() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_for(&mut rt, |s| s.chat.lines.len() == 84);
    click(&mut rt, "settings");
    click(&mut rt, "section-Chat");
    click(&mut rt, "statusMessages-each");
    let feedback = |rt: &Runtime<Window>| {
        rt.elements()
            .into_iter()
            .filter(|e| !e.exiting && e.text.as_deref() == web["message"].as_str())
            .collect::<Vec<_>>()
    };
    wait_until(&mut rt, |rt| !feedback(rt).is_empty());
    rt.frame(0.016);
    let shown = feedback(&rt);
    assert_eq!(shown.len(), 1, "one alert for a failed save");
    let alert = &shown[0];
    assert_eq!(alert.role, "alert");
    assert_eq!(
        alert.text_style.as_ref().unwrap().size,
        web["size"].as_f64().unwrap() as f32
    );
    let last_chat_setting = rt
        .state
        .chat
        .controls
        .iter()
        .filter(|control| control.section == layout::Section::Chat)
        .count()
        - 1;
    let key = format!("setting-{last_chat_setting}");
    let last = rt
        .elements()
        .into_iter()
        .find(|e| !e.exiting && e.key.as_deref() == Some(key.as_str()))
        .unwrap()
        .rect;
    let gap = alert.rect[1] + alert.inset[1] - last[1] - last[3];
    assert!(
        (gap - web["gap"].as_f64().unwrap() as f32).abs() <= 1.,
        "alert gap {gap}"
    );
    click(&mut rt, "section-Account");
    assert!(feedback(&rt).is_empty());
    click(&mut rt, "section-Interface");
    assert_eq!(feedback(&rt).len(), 1);
    click(&mut rt, "section-Chat");
    click(&mut rt, "statusMessages-hidden");
    wait_for(&mut rt, |s| s.chat.preferences["revision"] == 2);
    assert!(feedback(&rt).is_empty());
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies a channel and both side panels"]
fn moving_panels() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let viewport = (
        web["width"].as_f64().unwrap() as f32,
        web["height"].as_f64().unwrap() as f32,
    );
    let mut rt = focused_window(viewport);
    wait_until(&mut rt, |rt| {
        rt.find("msg-84").is_some() && rt.find("member-ash").is_some()
    });
    rt.settle_all();
    rt.frame(0.016);
    let rows = [
        "line-83",
        "line-84",
        "room-4",
        "member-ash",
        "member-birch",
        "member-fir",
    ];
    let fills = |rt: &Runtime<Window>| {
        let elements = rt.elements();
        rows.map(|key| {
            elements
                .iter()
                .find(|e| e.key.as_deref() == Some(key))
                .unwrap()
                .effective_fill
        })
    };
    let idle = fills(&rt);
    for key in rows.into_iter().chain(["composer"]) {
        let (x, y) = rt.find(key).unwrap();
        rt.pointer_move(x, y);
        rt.frame(0.008);
        for (i, color) in fills(&rt).iter().enumerate() {
            assert_eq!(
                *color != idle[i],
                rows[i] == key,
                "hovering {key} must only light that row, checking {}",
                rows[i]
            );
        }
    }
    for (anchor, bottom) in [("msg-84", true), ("msg-36", false)] {
        if !bottom {
            rt.update(|_, tx| tx.scroll_key_to(anchor, -2.));
            rt.frame(0.016);
            rt.settle_all();
            rt.frame(0.016);
        }
        let y = rt.find(anchor).unwrap().1;
        for (key, compact) in [
            ("members", false),
            ("members", true),
            ("channels", false),
            ("channels", true),
        ] {
            if key == "members" {
                let elements = rt.elements();
                let button = elements
                    .iter()
                    .find(|e| e.key.as_deref() == Some(key))
                    .unwrap();
                assert_eq!(
                    button.label.as_deref(),
                    web["labels"][usize::from(compact)].as_str()
                );
            }
            rt.click(key);
            for frame in 0..24 {
                rt.frame(0.016);
                let after = rt.find(anchor).expect("reading position stays on screen").1;
                assert!(
                    (after - y).abs() <= 1.,
                    "{key} moved {anchor} from {y} to {after} at frame {frame}"
                );
                assert_eq!(rt.scroll_at_bottom("timeline"), Some(bottom));
            }
            let id = if bottom { 84 } else { 36 };
            assert!(rt.find(&format!("line-{id}")).is_some());
            assert_eq!(
                rt.find(&format!("line-{id}/compact-line")).is_some(),
                compact
            );
        }
    }
    let cases: Value =
        serde_json::from_str(include_str!("../../../web/e2e/panel-cases.json")).unwrap();
    for state in measured_cases(&web["states"], items(&cases["resizes"]), |v| {
        v["step"].clone()
    }) {
        let step = &state["step"];
        let width = step["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, viewport.1), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        assert_eq!(rt.state.screen, Screen::None, "stale panel at {width}");
        assert_eq!(
            rt.find("sidebar").is_some(),
            step["channels"],
            "channel dock at {width}"
        );
        assert_eq!(
            rt.find("people-panel").is_some(),
            step["people"],
            "people dock at {width}"
        );
        rt.key(Key::Command('k').into());
        rt.frame(0.016);
        assert_eq!(rt.state.screen, Screen::Jump);
        let commands = rt
            .elements()
            .into_iter()
            .filter(|e| {
                !e.exiting
                    && e.role == "option"
                    && matches!(e.key.as_deref(), Some("channels" | "people"))
            })
            .map(|e| e.label)
            .collect::<Vec<_>>();
        assert_eq!(json!(commands), state["commands"], "Jump to at {width}");
        rt.key(Key::Command('k').into());
        rt.frame(0.016);
        assert_eq!(rt.state.screen, Screen::None);
        if let Some(key) = step["click"].as_str() {
            click(&mut rt, key);
            if key == "members" && step["people"] == false {
                assert!(matches!(rt.state.screen, Screen::Members { .. }));
            }
            if key == "channels" && step["channels"] == false && state["commands"] == json!([]) {
                assert_eq!(rt.state.screen, Screen::Channels);
            }
            if width < layout::WIDE * 16. {
                let side = match key {
                    "channels" => "channels-panel",
                    "members" => "people-panel",
                    _ => panic!("Unknown panel control {key}"),
                };
                for panel in ["conversation", side] {
                    assert!(
                        state["boxes"][panel].is_array(),
                        "Missing {panel} at {width}"
                    );
                }
                rt.settle_all();
                rt.frame(0.016);
                compare_boxes(&rt, &rt.elements(), &state["boxes"], width);
            }
            if step["dismiss"] == true {
                let tap = state["tap"].as_f64().unwrap();
                let y = viewport.1 / 2.;
                rt.pointer_down(tap as f32, y);
                rt.pointer_up(tap as f32, y);
                rt.frame(0.016);
                assert_eq!(rt.state.screen, Screen::None);
                let (center, _) = rt.find("conversation").unwrap();
                assert!((center - width / 2.).abs() < 1.);
            }
        }
    }
    let mut time = 10.;
    rt.set_viewport((390., viewport.1), 1.);
    rt.frame(0.016);
    for gesture in measured_cases(&web["gestures"], items(&cases["gestures"]), Value::clone) {
        rt.frame(0.3);
        time += 0.3;
        for dx in gesture["deltas"].as_array().unwrap() {
            time += 0.01;
            rt.wheel_event(
                rune::WheelEvent::new(
                    -dx.as_f64().unwrap() as f32,
                    -gesture["dy"].as_f64().unwrap_or_default() as f32,
                )
                .mods(rune::Mods {
                    ctrl: gesture["ctrl"] == true,
                    ..Default::default()
                })
                .at(gesture["x"].as_f64().unwrap_or(190.) as f32, 400.)
                .time(Some(time)),
            );
            rt.frame(0.01);
        }
        let shown = match rt.state.screen {
            Screen::None => "chat",
            Screen::Channels => "start",
            Screen::Members { .. } => "end",
            other => panic!("unexpected panel {other:?}"),
        };
        assert_eq!(shown, gesture["pane"], "after {gesture}");
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs changes channel permissions while editing a topic"]
fn editing_topic() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| {
        rt.find("room-3").is_some() && rt.find("msg-84").is_some()
    });
    room_menu(&mut rt, 3);
    click(&mut rt, "room-action-Settings");
    wait_until(&mut rt, |rt| rt.find("moderated").is_some());
    let measure = |rt: &mut Runtime<Window>, state: &str| {
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let height = rt
            .elements()
            .iter()
            .find(|e| e.key.as_deref() == Some("topic-scroll"))
            .expect("topic grows with the text")
            .rect[3];
        let expected = web[state].as_f64().unwrap() as f32;
        assert!(
            (height - expected).abs() <= 1.,
            "{state} topic height {height}, web {expected}"
        );
    };
    measure(&mut rt, "empty");
    click(&mut rt, "topic");
    rt.paste(web["paste"].as_str().unwrap());
    rt.frame(0.016);
    assert_eq!(rt.state.form.get("topic"), web["draft"].as_str().unwrap());
    measure(&mut rt, "full");
    for locked in [true, false] {
        rt.window_focus(false);
        rt.frame(0.016);
        rt.window_focus(true);
        wait_until(&mut rt, |rt| (rt.find("apply-topic").is_none()) == locked);
        assert_eq!(
            rt.elements()
                .iter()
                .find(|e| e.key.as_deref() == Some("check-moderated"))
                .unwrap()
                .text
                .as_deref()
                == Some("✓"),
            locked
        );
        if locked {
            replace_input(&mut rt, "topic", "must stay read only");
        }
        assert_eq!(rt.state.form.get("topic"), web["draft"].as_str().unwrap());
    }
    replace_input(&mut rt, "limit", "0");
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    replace_input(&mut rt, "key", "sample");
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.role == "alert" && e.text.as_deref() == web["error"].as_str())
    );
    replace_input(&mut rt, "limit", "25");
    assert!(rt.find("mode-error").is_none());
    let expanded = |rt: &Runtime<Window>| {
        rt.elements()
            .iter()
            .find(|e| e.key.as_deref() == Some("list-bans"))
            .unwrap()
            .expanded
    };
    let before = expanded(&rt);
    edit_click(&mut rt, "list-bans");
    assert_eq!(json!([before, expanded(&rt)]), web["expanded"]);
}

fn picker_event(chord: &str) -> KeyEvent {
    let (modifier, key) = chord.split_once('+').unwrap_or(("", chord));
    let mods = rune::Mods {
        ctrl: modifier == "Control",
        logo: modifier == "Meta",
        alt: modifier == "Alt",
        cmd: modifier
            == if cfg!(target_os = "macos") {
                "Meta"
            } else {
                "Control"
            },
        ..Default::default()
    };
    let key = match key {
        "Home" => Key::Home,
        "End" => Key::End,
        "ArrowDown" => Key::Down,
        "ArrowUp" => Key::Up,
        "n" | "j" | "p" if mods.cmd => Key::Command(key.chars().next().unwrap()),
        "n" | "j" | "p" => Key::Text(key.to_owned()),
        _ => panic!("Unknown picker key {chord}"),
    };
    KeyEvent { key, mods }
}

#[track_caller]
fn check_selection_lands(rt: &mut Runtime<Window>, select: impl FnOnce(&mut Runtime<Window>)) {
    let options = |rt: &Runtime<Window>| {
        rt.elements()
            .into_iter()
            .filter(|e| !e.exiting && e.role == "option")
            .map(|e| (e.key, e.item_selected, e.effective_fill))
            .collect::<Vec<_>>()
    };
    rt.settle_all();
    rt.frame(0.016);
    select(rt);
    rt.frame(0.008);
    let shown = options(rt);
    assert_eq!(shown.iter().filter(|(_, selected, _)| *selected).count(), 1);
    rt.settle_all();
    rt.frame(0.016);
    assert_eq!(
        shown,
        options(rt),
        "the highlight must reach its row in one frame"
    );
}

#[track_caller]
fn sweep_options(rt: &mut Runtime<Window>) {
    rt.settle_all();
    rt.frame(0.016);
    let elements = rt.elements();
    let [_, top, _, height] = elements
        .iter()
        .find(|e| !e.exiting && e.role == "listbox")
        .unwrap()
        .rect;
    let rows = elements
        .into_iter()
        .filter(|e| !e.exiting && e.role == "option")
        .filter(|e| e.rect[1] >= top && e.rect[1] + e.rect[3] <= top + height)
        .take(3)
        .collect::<Vec<_>>();
    assert_eq!(rows.len(), 3, "{:?} needs rows to sweep", rt.state.screen);
    for row in rows.iter().chain(rows.iter().rev().skip(1)) {
        let [x, y, w, h] = row.rect;
        check_selection_lands(rt, |rt| {
            rt.pointer_move(x + w / 2., y + h / 2.);
        });
        assert!(
            rt.elements()
                .iter()
                .any(|e| !e.exiting && e.key == row.key && e.item_selected),
            "hovering {:?} must select it",
            row.key
        );
    }
}

fn compare_picker_keys(rt: &mut Runtime<Window>, steps: &Value) {
    let expected: Vec<Value> =
        serde_json::from_str(include_str!("../../../web/e2e/picker-keys.json")).unwrap();
    for step in measured_cases(steps, &expected, |v| v["key"].clone()) {
        let chord = string(&step["key"]);
        check_selection_lands(rt, |rt| {
            rt.key(picker_event(chord));
        });
        assert_focused(rt, "filter");
        let elements = rt.elements();
        let list = elements
            .iter()
            .find(|e| !e.exiting && e.role == "listbox")
            .unwrap();
        let options = elements
            .iter()
            .filter(|e| !e.exiting && e.role == "option" && e.path.starts_with(&list.path));
        let mut active = options.enumerate().filter(|(_, e)| e.item_selected);
        let (index, selected) = active.next().expect("selected option");
        assert!(active.next().is_none(), "multiple selections after {chord}");
        assert_eq!(
            json!(index),
            step["index"],
            "{:?} after {chord}",
            rt.state.screen
        );
        let [_, top, _, height] = list.rect;
        let [_, y, _, row] = selected.rect;
        assert!(
            y >= top - 1. && y + row <= top + height + 1.,
            "{:?} after {chord}: {:?} outside {:?}",
            rt.state.screen,
            selected.rect,
            list.rect
        );
    }
}

fn assert_jump_text_is_level(rt: &mut Runtime<Window>, width: f32) {
    let elements = rt.elements();
    let left = ["filter", "jump-head"]
        .map(|key| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap()
                .rect[0]
        })
        .into_iter()
        .reduce(|field, head| field - head)
        .unwrap();
    let (w, h, pixels) = rt
        .capture_subtree_pixels("jump-head")
        .unwrap()
        .to_rgba()
        .unwrap();
    let head = image::RgbaImage::from_raw(w, h, pixels).unwrap();
    let center = |from: u32, to: u32| {
        let background = head[(from, h - 3)];
        let mut rows = (1..h - 2).filter(|&y| {
            (from..to).any(|x| {
                let pixel = head[(x, y)];
                (0..3).any(|i| pixel[i].abs_diff(background[i]) > 48)
            })
        });
        let top = rows.next().unwrap();
        (top + rows.next_back().unwrap()) as f32 / 2.
    };
    let icon = center(2, left as u32 - 2);
    let text = center(left as u32 + 3, w - 2);
    assert!(
        (text - icon).abs() <= 2.,
        "{width}px Jump to text center {text}, icon center {icon}"
    );
}

#[test]
#[ignore = "web/e2e/activity.mjs resizes Jump to across both dock thresholds"]
fn resizing_jump() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    assert_eq!(items(&web).len(), 10);
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("msg-84").is_some());
    rt.key(Key::Command('k').into());
    rt.frame(0.016);
    for step in items(&web) {
        let width = step["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 800.), 1.);
        rt.frame(0.016);
        for key in items(&step["keys"]) {
            rt.key(picker_event(string(key)));
            rt.frame(0.016);
        }
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        assert_focused(&rt, "filter");
        assert_jump_text_is_level(&mut rt, width);
        let elements = rt.elements();
        let mut selected = elements
            .iter()
            .filter(|e| !e.exiting && e.role == "option" && e.item_selected);
        let row = selected.next().unwrap();
        assert!(selected.next().is_none());
        assert_eq!(json!(row.key), step["key"], "selection at {width}");
        let [_, top, _, height] = elements
            .iter()
            .find(|e| !e.exiting && e.role == "listbox")
            .unwrap()
            .rect;
        let [_, y, _, h] = row.rect;
        assert!(
            y >= top - 1. && y + h <= top + height + 1.,
            "hidden selection at {width}"
        );
    }
    rt.update(|_, tx| tx.scroll_to_instant("drawer", 0., 24.));
    rt.frame(0.016);
    let first = rt.find("goto-4").unwrap();
    for key in ["search", "goto-4"] {
        let [x, y, w, h] = rt
            .elements()
            .iter()
            .find(|e| !e.exiting && e.role == "option" && e.key.as_deref() == Some(key))
            .unwrap()
            .rect;
        rt.pointer_move(x + w / 2., y + h / 2.);
        rt.frame(0.016);
        assert_eq!(rt.state.form.jump_choice, key);
    }
    assert_eq!(
        rt.find("goto-4").unwrap(),
        first,
        "Hover moved the first choice"
    );
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert_eq!(rt.state.chat.active, Some(4));
    assert_eq!(rt.state.screen, Screen::None);
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies picker navigation and Return outside the filters"]
fn dialog_keys() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("msg-84").is_some());
    let activate = |rt: &mut Runtime<Window>, key: &'static str| {
        rt.update(|_, tx| tx.focus(key, true));
        rt.frame(0.016);
        assert_focused(rt, key);
        rt.key(Key::Enter.into());
        rt.frame(0.016);
    };
    replace_input(&mut rt, "composer", "/");
    sweep_options(&mut rt);
    for key in [Key::Down, Key::Up] {
        check_selection_lands(&mut rt, |rt| {
            rt.key(key.into());
        });
    }
    rt.key(Key::Escape.into());
    replace_input(&mut rt, "composer", "");
    click(&mut rt, "find");
    let scope = rt.state.form.get("place").to_owned();
    rt.update(|_, tx| tx.focus("close", true));
    rt.frame(0.016);
    assert_focused(&rt, "close");
    rt.key(Key::Tab.into());
    rt.frame(0.016);
    assert_eq!(
        rt.state.form.get("place"),
        scope,
        "Tab outside the filter changed the search scope"
    );
    activate(&mut rt, "close");
    assert_eq!(rt.state.screen, Screen::None, "Return must close Search");
    preview_fonts(&mut rt, &web["fonts"]);
    click(&mut rt, "appearance");
    let saved = rt.state.look["theme"].clone();
    compare_picker_keys(&mut rt, &web["themes"]);
    rt.key(Key::Home.into());
    sweep_options(&mut rt);
    assert_eq!(items(&web["modes"]).len(), 2);
    for (key, label) in ["light", "dark"].into_iter().zip(items(&web["modes"])) {
        activate(&mut rt, key);
        assert_eq!(
            rt.state.screen,
            Screen::Themes,
            "Return on a scheme must leave the picker open"
        );
        assert_eq!(rt.state.look["theme"], saved);
        assert_eq!(rt.state.look["light"], key == "light");
        assert!(
            rt.elements()
                .iter()
                .any(|e| e.key.as_deref() == Some(key) && e.label.as_deref() == label.as_str())
        );
    }
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::None);
    rt.key(Key::Command('k').into());
    rt.frame(0.016);
    compare_picker_keys(&mut rt, &web["jump"]);
    rt.key(Key::Home.into());
    sweep_options(&mut rt);
    let notifications = |rt: &mut Runtime<Window>| {
        replace_input(rt, "filter", "notifications");
        rt.key(Key::Enter.into());
        rt.frame(0.016);
        wait_for_editor(rt);
    };
    notifications(&mut rt);
    replace_input(&mut rt, "ping-input", "coffee");
    assert_eq!(rt.state.form.get("ping-input"), web["pingDraft"]);
    let add_disabled = |rt: &Runtime<Window>| {
        rt.elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some("ping-add"))
            .unwrap()
            .disabled
    };
    assert!(!add_disabled(&rt));
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    rt.key(Key::Command('k').into());
    rt.frame(0.016);
    notifications(&mut rt);
    assert_eq!(rt.state.form.get("ping-input"), "");
    assert!(
        add_disabled(&rt),
        "Reopening Notifications kept an old draft"
    );
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    click(&mut rt, "add-network");
    settled(&mut rt);
    for key in [Key::End.into(), Key::Home.into(), picker_event("Control+n")] {
        rt.key(key);
        rt.frame(0.016);
        assert!(rt.find("presets").is_none());
    }
    rt.key(picker_event("Meta+ArrowDown"));
    rt.frame(0.016);
    compare_picker_keys(&mut rt, &web["trackers"]);
    rt.key(Key::Home.into());
    sweep_options(&mut rt);
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies delayed command responses"]
fn draft_commands() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("msg-84").is_some());
    let start = |rt: &mut Runtime<Window>, text: &str| {
        replace_input(rt, "composer", text);
        rt.key(Key::Enter.into());
        rt.frame(0.016);
        assert!(rt.state.chat.running);
    };
    start(&mut rt, "/join #coffee");
    click(&mut rt, "room-4");
    replace_input(&mut rt, "composer", "another conversation");
    assert!(!rt.state.chat.running);
    click(&mut rt, "room-3");
    assert!(rt.state.chat.running);
    replace_input(&mut rt, "composer", "next message");
    advance_fixture();
    wait_for(&mut rt, |s| !s.chat.running);
    assert_eq!(rt.state.draft.text, web["draft"]);
    start(&mut rt, "/join #coffee");
    rt.update(|s, tx| s.start_reply(84, tx));
    rt.frame(0.016);
    assert!(rt.find("reply-bar").is_some());
    advance_fixture();
    wait_for(&mut rt, |s| !s.chat.running);
    assert_eq!(rt.state.reply.as_ref().unwrap().snippet, web["reply"]);
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    replace_input(&mut rt, "composer", "/join #locked");
    click(&mut rt, "send");
    assert_focused(&rt, "composer");
    advance_fixture();
    wait_until(&mut rt, |rt| rt.find("composer-error").is_some());
    click(&mut rt, "room-4");
    assert_eq!(rt.state.draft.text, "another conversation");
    assert!(rt.find("composer-error").is_none());
    click(&mut rt, "room-3");
    assert_eq!(
        rt.state
            .chat
            .composer(&rt.state.draft.text, None)
            .unwrap()
            .error
            .as_deref(),
        web["refusal"].as_str()
    );
    replace_input(&mut rt, "composer", "new draft");
    assert!(rt.find("composer-error").is_none());
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies all channel roles"]
fn role_marks() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1440., 1100.));
    wait_until(&mut rt, |rt| {
        rt.find("msg-84").is_some() && rt.find("member-pine").is_some()
    });
    let cases = [(1440, false), (1440, true), (1140, false), (1140, true)];
    for view in measured_cases(&web, &cases, |v| {
        (v["width"].as_u64().unwrap(), v["scheme"] == "light")
    }) {
        rt.state.look["theme"] = json!("meridian");
        rt.state.look["light"] = json!(view["scheme"] == "light");
        rt.state.version += 1;
        let width = view["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 1100.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        let find = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
        };
        compare_ink(
            find("activity-72").unwrap().text_color.unwrap(),
            &view["join"],
            "join",
        );
        compare_ink(
            find("text-71").unwrap().text_color.unwrap(),
            &view["notice"],
            "notice",
        );
        for row in measured_cases(&view["rows"], &[73, 74, 75, 76, 77, 78], |row| {
            row["id"].as_u64().unwrap()
        }) {
            let nick = row["nick"].as_str().unwrap();
            let id = row["id"].as_u64().unwrap();
            let name = find(&format!("author-{id}")).unwrap();
            assert_eq!(name.text.as_deref(), Some(nick));
            compare_ink(name.text_color.unwrap(), &row["name"], nick);
            if let Some(relay) = row["relay"].as_object() {
                let via = find(&format!("via-{id}"));
                let mark = find(&format!("via-mark-{id}"));
                if let Some(expected) = relay["mark"].as_object() {
                    assert!(via.is_none());
                    let number = |field: &str| expected[field].as_f64().unwrap() as f32;
                    let mark = mark.unwrap();
                    assert_eq!(mark.label.as_deref(), relay["text"].as_str());
                    let [left, top, width, height] = mark.rect;
                    let row_top = find(&format!("line-{id}")).unwrap().rect[1];
                    for (field, actual, expected) in [
                        ("width", width, number("size") + number("gap")),
                        ("end", left + width, name.rect[0]),
                        ("middle", top + height / 2. - row_top, number("middle")),
                    ] {
                        assert!(
                            (actual - expected).abs() <= 1.,
                            "relay mark {field}: {actual} vs {expected}"
                        );
                    }
                    rt.pointer_move(left + 3., top + height / 2.);
                    rt.frame(0.016);
                    rt.frame(1.);
                    assert_eq!(
                        rt.help_tooltip().map(|(title, _)| title),
                        expected["title"].as_str()
                    );
                } else {
                    assert!(mark.is_none());
                    let via = via.unwrap();
                    assert_eq!(via.text.as_deref(), relay["text"].as_str());
                    compare_ink(via.text_color.unwrap(), &relay["ink"], "relay");
                    let gap = via.rect[0] - name.rect[0] - name.rect[2];
                    assert!(
                        (gap - relay["gap"].as_f64().unwrap() as f32).abs() <= 1.,
                        "via gap {gap}"
                    );
                }
            }
            let action_id = id + 6;
            if width == 1140. {
                for (line, field) in [(id, "messageTop"), (action_id, "actionTop")] {
                    let top = find(&format!("body-{line}")).unwrap().rect[1]
                        - find(&format!("line-{line}")).unwrap().rect[1];
                    let expected = row[field].as_f64().unwrap() as f32;
                    assert!(
                        (top - expected).abs() < 0.1,
                        "{field} {line}: {top} vs {expected}"
                    );
                }
            }
            let action = find(&format!("text-{action_id}")).unwrap();
            let symbol = row["action"]["symbol"].as_str().unwrap_or("");
            let prefix = format!("{symbol}{nick} ");
            assert_eq!(
                action.text.as_deref().unwrap(),
                format!("{prefix}Line {action_id}")
            );
            compare_ink(action.text_color.unwrap(), &row["body"], "action");
            compare_ink(
                find(&format!("text-{id}")).unwrap().text_color.unwrap(),
                &row["message"],
                "message",
            );
            let chat = &rt.state.chat;
            let item = chat
                .rows
                .iter()
                .find(|r| chat.lines[r.first].id == action_id)
                .unwrap();
            let size = action.text_style.as_ref().unwrap().size;
            let line = conversation::inline(
                &item.pieces,
                &item.links,
                item.inline_author(),
                size,
                action.text_color.unwrap(),
            );
            let author = &line.spans[usize::from(!symbol.is_empty())];
            assert_eq!(author.weight, Some(700.));
            assert!(!author.italic);
            compare_ink(
                author.color.unwrap_or(action.text_color.unwrap()),
                &row["inline"],
                nick,
            );
            let body = line.spans.last().unwrap();
            assert!(body.italic);
            compare_ink(
                body.color.unwrap_or(action.text_color.unwrap()),
                &row["body"],
                "action text",
            );
            if !symbol.is_empty() {
                let [x, y, _, height] = action.rect;
                rt.pointer_move(x + 3., y + height / 2.);
                rt.frame(0.016);
                rt.frame(1.);
                assert_eq!(
                    rt.help_tooltip().map(|(title, _)| title),
                    row["action"]["title"].as_str()
                );
                let span = &line.spans[0];
                assert_eq!(span.start, 0);
                assert_eq!(span.end as usize, symbol.len());
                assert_eq!(
                    span.weight.unwrap(),
                    row["action"]["weight"].as_f64().unwrap() as f32
                );
                compare_ink(span.color.unwrap(), &row["action"]["ink"], nick);
            }
            for (key, expected) in [
                (format!("author-role-{id}"), &row["author"]),
                (format!("member-role-{nick}"), &row["member"]),
            ] {
                if expected.is_null() {
                    assert!(find(&key).is_none());
                    continue;
                }
                let mark = find(&key).unwrap_or_else(|| panic!("missing {key}"));
                assert_eq!(mark.text.as_deref(), expected["symbol"].as_str());
                assert_eq!(mark.help.as_deref(), expected["title"].as_str());
                assert_eq!(
                    mark.text_style.as_ref().unwrap().weight,
                    expected["weight"].as_f64().unwrap() as f32
                );
                compare_ink(mark.text_color.unwrap(), &expected["ink"], &key);
            }
        }
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies member actions and drafts"]
fn mention_focus() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1440., 800.));
    wait_until(&mut rt, |rt| rt.find("member-fir").is_some());
    let cases = [1440, 1040, 720].map(|width| [(width, false), (width, true)]);
    for case in measured_cases(&web["results"], cases.as_flattened(), |v| {
        (v["width"].as_u64().unwrap(), v["menu"].as_bool().unwrap())
    }) {
        let width = case["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 800.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        replace_input(&mut rt, "composer", "hello 🦀   ");
        if rt.find("member-fir").is_none() {
            click(&mut rt, "members");
            rt.settle_all();
            rt.frame(0.016);
        }
        if case["menu"] == true {
            rt.update(|_, tx| tx.focus("member-fir", true));
            rt.frame(0.016);
            keyboard_menu(&mut rt);
            click(&mut rt, "mention");
        } else {
            click(&mut rt, "member-fir");
        }
        rt.settle_all();
        rt.frame(0.016);
        assert_focused(&rt, "composer");
        rt.key(Key::Text("ok".into()).into());
        rt.frame(0.016);
        assert_eq!(rt.state.draft.text, case["draft"]);
    }
    for case in at_widths(&web["resized"], &[1040, 720]) {
        let width = case["width"].as_u64().unwrap();
        replace_input(&mut rt, "composer", "a🦀bc");
        rt.key(Key::Left.into());
        if width == 1040 {
            rt.key(KeyEvent {
                key: Key::Left,
                mods: rune::Mods {
                    shift: true,
                    ..Default::default()
                },
            });
        }
        rt.set_viewport((width as f32, 800.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        assert_focused(&rt, "composer");
        rt.key(Key::Text("X".into()).into());
        rt.frame(0.016);
        assert_eq!(rt.state.draft.text, case["draft"]);
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies read and unread mentions"]
fn read_mentions() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("msg-84").is_some());
    click(&mut rt, "pings");
    wait_until(&mut rt, |rt| rt.find("hit-unread-103").is_some());
    assert!(rt.find("hit-unread-101").is_none());
    assert!(rt.find("search-count").is_some());
    for width in [320., 390., 423., 424., 639., 640., 673., 674., 1280.] {
        rt.set_viewport((width, 800.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        let rect = |key| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap()
                .rect
        };
        let [x, y, w, h] = rect("mention-scope");
        let [left, top, button, height] = rect("mark-mentions");
        assert!((y + h / 2. - top - height / 2.).abs() < 1., "{width}");
        assert!(
            x + w <= left && left + button <= width,
            "{width}: tab {x} + {w}, button {left} + {button}"
        );
        let [time, _, time_width, _] = rect("hit-time-103");
        let [badge, _, size, _] = rect("hit-unread-103");
        let [row, _, row_width, row_height] = rect("hit-103");
        assert!(
            time + time_width <= badge && badge + size <= row + row_width,
            "{width}"
        );
        assert_eq!(row_height, rect("hit-101")[3]);
        assert_eq!(rect("hit-stripe-103")[2], layout::MSGMARKWIDTH);
    }
    compare_controls(&rt, &["hit-unread-103"], &web["badge"]);
    for (key, state) in [("hit-103", "selected"), ("hit-101", "waiting")] {
        let (x, y) = rt.find(key).unwrap();
        rt.pointer_move(x, y);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let hit = rt
            .elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some("hit-103"))
            .unwrap();
        compare_ink(hit.fill, &web[state], state);
    }
    assert!(rt.find("hit-stripe-101").is_none());
    click(&mut rt, "mark-mentions");
    wait_until(&mut rt, |rt| rt.find("hit-unread-103").is_none());
    assert!(rt.find("hit-stripe-103").is_none());
    assert!(rt.find("mark-mentions").is_none());
    assert!(rt.find("search-count").is_none());
    assert!(rt.find("hit-103").is_some() && rt.find("hit-101").is_some());
    assert!(
        rt.state
            .chat
            .channels
            .iter()
            .any(|c| c.id == 4 && c.unread == 1 && c.mentions == 0)
    );
    assert_focused(&rt, "filter");
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies two unread mentions among unread chat"]
fn open_mention() {
    let mut rt = focused_window((1280., 500.));
    let counts = |rt: &Runtime<Window>| {
        rt.state
            .chat
            .channels
            .iter()
            .find(|room| room.id == 4)
            .map(|room| (room.unread, room.mentions))
    };
    wait_until(&mut rt, |rt| rt.find("msg-84").is_some());
    assert_eq!(counts(&rt), Some((79, 2)));
    click(&mut rt, "pings");
    wait_until(&mut rt, |rt| rt.find("hit-unread-250").is_some());
    click(&mut rt, "hit-250");
    wait_until(&mut rt, |rt| counts(rt) == Some((78, 1)));
    click(&mut rt, "pings");
    wait_until(&mut rt, |rt| rt.find("hit-unread-210").is_some());
    assert!(rt.find("hit-unread-250").is_none());
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    wait_until(&mut rt, |rt| rt.state.screen == Screen::None);
    let above_a_short_row = |rt: &Runtime<Window>| {
        let top = rt.state.timeline_top;
        let bottom = top + rt.state.timeline_height;
        let elements = rt.elements();
        let edges = |key| {
            let row = elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))?;
            Some((row.rect[1], row.rect[1] + row.rect[3]))
        };
        matches!((edges("msg-210"), edges("msg-211")), (Some((start, end)), Some((_, next)))
            if start < top - 5. && end > (top + bottom) / 2. + 5. && next < bottom - 5.)
    };
    for _ in 0..400 {
        if above_a_short_row(&rt) {
            break;
        }
        rt.wheel_event(rune::WheelEvent::new(0., 20.).at(820., 250.));
        rt.frame(0.016);
    }
    assert!(above_a_short_row(&rt));
    wait_until(&mut rt, |rt| counts(rt) == Some((77, 0)));
}

#[test]
#[ignore = "web/e2e/activity.mjs holds search replies during history cleanup"]
fn search_cleanup() {
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("msg-84").is_some());
    click(&mut rt, "pings");
    wait_until(&mut rt, |rt| rt.find("hit-84").is_some());
    click(&mut rt, "more");
    wait_until(&mut rt, |rt| rt.find("hit-82").is_some());
    sweep_options(&mut rt);
    click(&mut rt, "filter");
    check_selection_lands(&mut rt, |rt| {
        rt.key(Key::Down.into());
    });
    #[track_caller]
    fn selected(rt: &Runtime<Window>) {
        assert!(
            rt.elements()
                .iter()
                .any(|e| !e.exiting && e.key.as_deref() == Some("hit-83") && e.item_selected)
        );
    }
    fn refresh(rt: &mut Runtime<Window>, version: u64) {
        advance_fixture();
        wait_for(rt, |s| {
            s.chat
                .channels
                .iter()
                .any(|room| room.history_version == 2 * version)
        });
        assert!(rt.state.form.busy.is_none());
        rt.frame(f64::from(layout::SEARCHREFRESHMS) / 1000.);
        if version == 10 {
            wait_for(rt, |s| s.form.refresh_at.is_some() && s.form.busy.is_none());
            rt.frame(f64::from(layout::SEARCHREFRESHMS) / 1000.);
        }
        wait_for(rt, |s| {
            s.chat
                .channels
                .iter()
                .any(|room| room.id == 4 && room.mentions == version)
        });
        assert!(rt.state.form.busy.is_some());
    }
    selected(&rt);
    refresh(&mut rt, 10);
    selected(&rt);
    rt.key(Key::Down.into());
    rt.key(Key::Down.into());
    rt.key(Key::Up.into());
    rt.frame(0.016);
    selected(&rt);
    advance_fixture();
    wait_for(&mut rt, |s| s.form.busy.is_none());
    selected(&rt);
    assert!(rt.find("hit-84").is_some() && rt.find("hit-82").is_some());

    refresh(&mut rt, 20);
    rt.key(Key::Up.into());
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::Search);
    click(&mut rt, "hit-84");
    assert_eq!(rt.state.screen, Screen::Search);
    click(&mut rt, "filter");
    rt.key(Key::Down.into());
    rt.frame(0.016);
    selected(&rt);
    advance_fixture();
    wait_for(&mut rt, |s| s.form.busy.is_none());
    assert!(rt.find("hit-84").is_none() && rt.find("hit-82").is_some());
    selected(&rt);

    refresh(&mut rt, 30);
    let old = rt.state.form.busy.unwrap().0;
    let page = rt.state.form.data.clone();
    let (x, y) = rt.find("hit-82").unwrap();
    rt.key(Key::Text("81".into()).into());
    rt.pointer_move(x, y);
    wait_until(&mut rt, |rt| rt.find("hit-81").is_some());
    assert_eq!(rt.state.form.selected, 0);
    advance_fixture();
    rt.update(|s, tx| s.respond(old, Ok(page), tx));
    rt.frame(0.016);
    assert!(rt.find("hit-81").is_some() && rt.find("hit-83").is_none());
    refresh(&mut rt, 40);
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::None);
    advance_fixture();
}

#[test]
#[ignore = "web/e2e/activity.mjs checks typing after search edits"]
fn search_edits() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("msg-84").is_some());
    let finish = |rt: &mut Runtime<Window>, expected: &Value| {
        assert_focused(rt, "filter");
        rt.key(Key::Text("owl".into()).into());
        rt.frame(0.016);
        assert_eq!(rt.state.form.get("filter"), expected);
        rt.key(Key::Escape.into());
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
    };
    let tips: Vec<_> = layout::TIPS.iter().map(|tip| json!(tip.0)).collect();
    let edits = measured_cases(&web["edits"], &tips, |edit| edit["example"].clone());
    for (index, edit) in edits.iter().enumerate() {
        click(&mut rt, "find");
        let prefix = edit["prefix"].as_str().unwrap();
        if !prefix.is_empty() {
            replace_input(&mut rt, "filter", prefix);
        }
        let tip = format!("tip-{}", string(&edit["example"]));
        if index % 2 == 0 {
            click(&mut rt, &tip);
        } else {
            rt.update(|_, tx| tx.focus(tip, true));
            rt.frame(0.016);
            rt.key(Key::Enter.into());
            rt.frame(0.016);
        }
        finish(&mut rt, &edit["text"]);
    }
    click(&mut rt, "find");
    click(&mut rt, "scope");
    finish(&mut rt, &web["scoped"]);
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies quote and moderation choices"]
fn choice_keys() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1440., 800.));
    wait_until(&mut rt, |rt| {
        rt.find("msg-84").is_some() && rt.find("moderate-ash-trigger").is_some()
    });
    let back = |rt: &mut Runtime<Window>, key: &str| {
        rt.key(KeyEvent {
            key: Key::Tab,
            mods: rune::Mods {
                shift: true,
                ..Default::default()
            },
        });
        rt.frame(0.016);
        assert_focused(rt, key);
    };
    let choose_next = |rt: &mut Runtime<Window>, first: &str, next: &str| {
        back(rt, first);
        rt.key(Key::Right.into());
        rt.frame(0.016);
        assert_focused(rt, next);
        let checked = |rt: &Runtime<Window>, key: &str| {
            rt.elements()
                .iter()
                .any(|e| e.key.as_deref() == Some(key) && e.item_selected)
        };
        assert!(checked(rt, first));
        rt.key(Key::Text(" ".into()).into());
        rt.frame(0.016);
        assert!(checked(rt, next));
    };
    let type_more = |rt: &mut Runtime<Window>, text: &str| {
        assert_focused(rt, "composer");
        rt.key(Key::Text(text.into()).into());
        rt.frame(0.016);
    };
    clear_composer(&mut rt);
    choose_reply(&mut rt, Key::Up);
    rt.key(Key::Text("draft".into()).into());
    rt.frame(0.016);
    compare_controls(
        &rt,
        &["quote-option-0", "quote-option-1", "quote-option-2"],
        &web["quotes"],
    );
    back(&mut rt, "cancel-reply");
    choose_next(&mut rt, "quote-option-0", "quote-option-1");
    type_more(&mut rt, " quote");
    click(&mut rt, "quote-option-2");
    type_more(&mut rt, " name");
    click(&mut rt, "cancel-reply");
    type_more(&mut rt, " cancel");
    assert_eq!(rt.state.draft.text, web["draft"]);
    click(&mut rt, "moderate-ash-trigger");
    click(&mut rt, "move-ban");
    assert_focused(&rt, "reason");
    compare_controls(&rt, &["reach-nick", "reach-host"], &web["scope"]);
    choose_next(&mut rt, "reach-nick", "reach-host");
    assert!(rt.elements().iter().any(
        |e| e.key.as_deref() == Some("move-mask") && e.text.as_deref() == web["mask"].as_str()
    ));
    replace_input(&mut rt, "reason", "a reason 🦀");
    for view in at_widths(&web["views"], &[1280, 640, 639, 390, 320]) {
        let width = view["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 800.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        compare_boxes(&rt, &elements, &view["boxes"], width);
        assert_eq!(rt.state.form.get("reason"), "a reason 🦀");
        assert!(
            elements
                .iter()
                .any(|e| e.key.as_deref() == Some("move-mask")
                    && e.text.as_deref() == web["mask"].as_str())
        );
    }
    rt.set_viewport((390., 280.), 1.);
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    let bounds = &web["bounds"];
    compare_boxes(
        &rt,
        &rt.elements(),
        &json!({"moderate":[bounds["x"],bounds["y"],bounds["width"],bounds["height"]]}),
        390.,
    );
    for key in ["reason", "kick-too", "cancel-move"] {
        if key != "reason" {
            rt.key(Key::Tab.into());
            rt.frame(0.016);
            rt.settle_all();
            rt.frame(0.016);
        }
        assert_focused(&rt, key);
        let rect = rt.elements().into_iter().find(|e| e.focused).unwrap().rect;
        assert!(
            rect[1] >= 16. && rect[1] + rect[3] <= 264.,
            "{key} outside dialog: {rect:?}"
        );
    }
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert!(rt.state.overlay.is_none());
    for case in measured_cases(
        &web["resizes"],
        &[(900, 390), (390, 1280), (900, 1280)],
        |case| (case["from"].as_u64().unwrap(), case["to"].as_u64().unwrap()),
    ) {
        rt.set_viewport((case["from"].as_f64().unwrap() as f32, 800.), 1.);
        rt.frame(0.016);
        click(&mut rt, "members");
        rt.settle_all();
        rt.frame(0.016);
        click(&mut rt, "moderate-ash-trigger");
        click(&mut rt, "move-ban");
        click(&mut rt, "reach-host");
        replace_input(&mut rt, "reason", "keep my reason");
        rt.set_viewport((case["to"].as_f64().unwrap() as f32, 800.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        assert!(
            rt.find("moderate").is_some(),
            "Resizing dismissed the confirmation: {case}"
        );
        assert_eq!(rt.state.form.get("reason"), case["reason"]);
        assert!(rt.elements().iter().any(|e| !e.exiting
            && e.key.as_deref() == Some("move-mask")
            && e.text.as_deref() == web["mask"].as_str()));
        assert_focused(&rt, "reason");
        click(&mut rt, "cancel-move");
        assert!(rt.state.overlay.is_none());
        rt.settle_all();
        rt.frame(0.016);
        if case["from"] == 900 && case["to"] == 1280 {
            assert_focused(&rt, "members");
        }
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies a reply and a searchable roster"]
fn reply_keys() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1440., 800.));
    wait_until(&mut rt, |rt| {
        rt.find("msg-84").is_some() && rt.find("people-filter").is_some()
    });
    clear_composer(&mut rt);
    choose_reply(&mut rt, Key::Up);
    rt.key(Key::Text("keep this draft".into()).into());
    rt.frame(0.016);
    assert!(rt.find("reply-bar").is_some());
    replace_input(&mut rt, "people-filter", "guest");
    assert_focused(&rt, "people-filter");
    choose_reply(&mut rt, Key::Down);
    assert!(rt.state.reply.is_some());
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert!(
        rt.state.reply.is_some(),
        "Escape in the member list cancelled a reply"
    );
    assert_eq!(rt.state.people_filter.text, "guest");
    rt.update(|_, tx| tx.focus("quote-option-0", true));
    rt.frame(0.016);
    assert_focused(&rt, "quote-option-0");
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert_eq!(rt.state.reply.as_ref().unwrap().snippet, web["target"]);
    replace_input(&mut rt, "composer", "keep this draft @gu");
    assert!(rt.state.suggestions().is_some());
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert!(rt.state.suggestions().is_none());
    assert!(rt.state.reply.is_some());
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert!(rt.state.reply.is_none());
    assert_eq!(rt.state.draft.text, web["draft"]);
    clear_composer(&mut rt);
    choose_reply(&mut rt, Key::Up);
    assert!(rt.state.reply.is_some());
    choose_reply(&mut rt, Key::Down);
    assert!(rt.state.reply.is_none());
    replace_input(&mut rt, "composer", "gue");
    let completions = web["completions"]
        .as_array()
        .expect("Missing nickname completions");
    assert_eq!(completions.len(), 2, "Must cycle to the next nickname");
    for expected in completions {
        rt.key(Key::Tab.into());
        rt.frame(0.016);
        assert_eq!(rt.state.draft.text, *expected);
    }
}

fn compare_shadows(rt: &Runtime<Window>, key: &str, web: &Value) {
    let pose = rt
        .presented_pose(key)
        .unwrap_or_else(|| panic!("Missing {key}"));
    let layers = web.as_array().expect("measured shadows");
    assert_eq!(pose.shadows().len(), layers.len(), "{key} shadow count");
    for (actual, expected) in pose.shadows().iter().rev().zip(layers) {
        let lengths: [f32; 4] = serde_json::from_value(expected["lengths"].clone()).unwrap();
        assert_eq!(
            actual.inset,
            expected["inset"].as_bool().unwrap(),
            "{key} inset"
        );
        let values = [actual.x, actual.y, actual.blur, actual.spread];
        assert!(
            values
                .iter()
                .zip(lengths)
                .all(|(a, b)| (a - b).abs() < 0.01),
            "{key} shadow {values:?} expected {lengths:?}"
        );
        compare_ink(actual.color, &expected["ink"], key);
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs measures chat shadows across themes"]
fn chat_shadows() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| {
        rt.find("msg-84").is_some() && rt.state.chat.roster.members().len() == 3
    });
    replace_input(&mut rt, "composer", "@");
    wait_until(&mut rt, |rt| rt.find("complete-2").is_some());
    for sample in theme_samples(&web, false) {
        rt.state.look["size"] = sample["size"].clone();
        rt.state.look["theme"] = sample["id"].clone();
        rt.state.look["light"] = json!(sample["mode"] == "light");
        rt.state.version += 1;
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let (x, y) = rt.find("line-75").unwrap();
        rt.pointer_move(x, y);
        rt.frame(0.016);
        rt.frame(layout::ACTIONFADEMS as f64 / 1000.);
        assert!(
            rt.elements()
                .iter()
                .any(|e| e.key.as_deref() == Some("message-actions-75") && e.opacity > 0.99)
        );
        compare_shadows(&rt, "message-actions-75", &sample["actions"]);
        compare_shadows(&rt, "suggestions", &sample["popup"]);
        compare_shadows(&rt, "jump-unread", &sample["pill"]);
        let els = rt.elements();
        let find = |key| {
            els.iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap()
        };
        let send = find("send");
        assert!(!send.disabled);
        let icon = els
            .iter()
            .find(|e| !e.exiting && e.path.starts_with(&send.path) && e.text_color.is_some())
            .unwrap();
        let ink = icon.text_color.unwrap();
        compare_ink(send.fill, &sample["send"]["fill"], "Send");
        compare_ink(ink, &sample["send"]["ink"], "Send icon");
        check_contrast(
            ink,
            send.fill,
            &format!("Send {} {}", sample["id"], sample["mode"]),
        );
        let pill = find("jump-unread");
        let radius = sample["radius"].as_f64().unwrap() as f32;
        assert!(
            (pill.radius - radius).abs() < 0.01,
            "pill radius Rune {} Chromium {radius}",
            pill.radius
        );
        if sample["id"] == "napster" {
            let (width, height, pixels) = rt
                .capture_subtree_pixels("suggestions")
                .unwrap()
                .to_rgba()
                .unwrap();
            let expected: [u8; 24] = serde_json::from_value(sample["edges"].clone()).unwrap();
            let start = 4 * (height as usize / 2) * width as usize;
            let end = start + 4 * width as usize;
            let edges = [&pixels[start..start + 12], &pixels[end - 12..end]].concat();
            assert!(
                edges.iter().zip(expected).all(|(a, b)| a.abs_diff(b) <= 3),
                "inset edges Rune {edges:?}, Chromium {expected:?}"
            );
        }
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs measures chat controls"]
fn chat_controls() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    for view in measured_cases(&web, &["meridian".to_owned(), "darcula".to_owned()], |v| {
        v["theme"].as_str().unwrap().to_owned()
    }) {
        let mut rt = focused_window((1280., 800.));
        wait_until(&mut rt, |rt| {
            rt.find("msg-84").is_some() && rt.state.chat.roster.members().len() == 3
        });
        rt.state.look["theme"] = view["theme"].clone();
        rt.state.look["light"] = json!(false);
        rt.state.version += 1;
        rt.frame(0.016);
        rt.settle_all();
        let control = |rt: &Runtime<Window>, key: &str| {
            rt.elements()
                .into_iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap_or_else(|| panic!("Missing {key}"))
        };
        let surface = |rt: &Runtime<Window>, key: &str, style: &Value| {
            let node = control(rt, key);
            let radii: [f32; 4] = serde_json::from_value(style["corners"].clone()).unwrap();
            assert_eq!([node.radius; 4], radii, "{key} corners");
            assert_eq!(
                node.border_color.is_some(),
                !style["border"].is_null(),
                "{key} border"
            );
            if let Some(border) = node.border_color {
                compare_ink(border, &style["border"], key);
                compare_outline(rt, key, node.rect, style);
            }
            compare_ink(
                node.effective_fill.unwrap_or(Color::TRANSPARENT),
                &style["fill"],
                key,
            );
        };
        let (x, y) = rt.find("line-84").unwrap();
        assert_eq!(items(&view["buttons"]).len(), 3);
        for (key, button) in ["fast-reply-84", "copy-84", "more-84"]
            .into_iter()
            .zip(items(&view["buttons"]))
        {
            rt.pointer_move(x, y);
            rt.frame(0.016);
            rt.settle_all();
            rt.frame(0.016);
            surface(&rt, "message-actions-84", &view["surface"]);
            let (left, top) = rt.find(key).unwrap();
            const EASE_OUT_HALF: f32 = 0.6846;
            let half = layout::ACTIONFADEMS as f64 / 2000.;
            let scale = button["scale"].as_f64().unwrap() as f32;
            for state in ["normal", "hover", "press"] {
                if state == "hover" {
                    rt.pointer_move(left, top);
                    rt.frame(half);
                    let amount = control(&rt, key).hover;
                    assert!(
                        (amount - EASE_OUT_HALF).abs() < 0.01,
                        "{key} hover halfway {amount}"
                    );
                    let ink = |state: &str| {
                        Color::from_oklab(
                            serde_json::from_value(button[state]["ink"].clone()).unwrap(),
                        )
                    };
                    let halfway = ink("normal").mix(ink("hover"), EASE_OUT_HALF);
                    compare_ink(
                        control(&rt, &format!("{key}-icon")).text_color.unwrap(),
                        &json!(halfway.to_oklab()),
                        &format!("{key} icon halfway"),
                    );
                    rt.frame(half);
                }
                if state == "press" {
                    rt.pointer_down(left, top);
                    rt.frame(0.001);
                    let node = control(&rt, key);
                    assert_eq!(node.press, 1., "{key} instant press");
                    assert!(
                        (node.scale - scale).abs() < 0.001,
                        "{key} scale {}",
                        node.scale
                    );
                }
                surface(&rt, key, &button[state]);
                let icon = control(&rt, &format!("{key}-icon"));
                compare_ink(
                    icon.text_color.unwrap(),
                    &button[state]["ink"],
                    &format!("{key} {state} icon"),
                );
            }
            rt.pointer_move(x, y);
            rt.pointer_up(x, y);
            rt.frame(half);
            let node = control(&rt, key);
            assert!(
                (node.press - (1. - EASE_OUT_HALF)).abs() < 0.01,
                "{key} release halfway {}",
                node.press
            );
            let expected = scale + (1. - scale) * EASE_OUT_HALF;
            assert!(
                (node.scale - expected).abs() < 0.001,
                "{key} release scale {}",
                node.scale
            );
            rt.frame(half);
            surface(&rt, key, &button["normal"]);
        }
        replace_input(&mut rt, "composer", "@");
        wait_until(&mut rt, |rt| rt.find("complete-2").is_some());
        rt.settle_all();
        rt.frame(0.016);
        surface(&rt, "suggestions", &view["popup"]);
        surface(&rt, "complete-0", &view["selected"]);
        surface(&rt, "complete-1", &view["other"]);
        compare_ink(
            control(&rt, "mention-nick-0").text_color.unwrap(),
            &view["nick"]["ink"],
            "Mention nickname",
        );
        replace_input(&mut rt, "composer", "🦀 @irc");
        rt.settle_all();
        rt.frame(0.016);
        let key = "mention-nick-0";
        let name = control(&rt, key);
        assert_eq!(name.text.as_deref(), Some("birch"));
        let [left, top, width, height] = name.rect;
        let ink = name.text_color.unwrap().premul_srgb(1.);
        let line = rt
            .instances()
            .iter()
            .find(|p| {
                let [x, y, w, h] = p.rect;
                x >= left
                    && x < left + width
                    && y >= top
                    && y < top + height
                    && w > 4.
                    && h <= 4.
                    && p.fill.iter().zip(ink).all(|(a, b)| (a - b).abs() < 0.003)
            })
            .expect("painted mention match");
        let [x, y, w, h] = line.rect;
        let mark = &view["underline"];
        compare_ink(name.text_color.unwrap(), &mark["ink"], "Mention match");
        assert_eq!(
            h as f64,
            mark["thickness"].as_f64().unwrap(),
            "mention underline thickness {:?}, label {:?}, browser {mark}",
            line.rect,
            name.rect
        );
        let offset = y - top - height / 2.;
        assert!(
            (offset - mark["offset"].as_f64().unwrap() as f32).abs() <= 1.,
            "mention offset {offset}, browser {mark}"
        );
        assert_eq!(rt.text_offset_at(key, x, top + height / 2.), Some(1));
        assert_eq!(rt.text_offset_at(key, x + w, top + height / 2.), Some(4));
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs delays and reorders clipboard results"]
fn copy_feedback() {
    let web: Vec<String> = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("copy-84").is_some());
    let mut labels = vec![];
    let start = |rt: &mut Runtime<Window>| {
        click(rt, "copy-84");
        let write = rt.take_copy_request().expect("copy requested");
        assert_eq!(write.content().text(), "Line 84");
        write.id().unwrap()
    };
    let finish = |rt: &mut Runtime<Window>, id, accepted: bool| {
        let result = if accepted {
            Ok(())
        } else {
            Err(rune::CopyError::Failed("denied".into()))
        };
        assert!(rt.complete_copy(id, result));
        rt.frame(0.016);
    };
    let wait = |rt: &mut Runtime<Window>| {
        for _ in 0..8 {
            rt.frame(0.1);
        }
    };
    let mut check = |rt: &Runtime<Window>| {
        labels.push(
            rt.elements()
                .into_iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some("copy-84"))
                .unwrap()
                .help
                .unwrap(),
        );
    };
    let first = start(&mut rt);
    check(&rt);
    finish(&mut rt, first, true);
    check(&rt);
    wait(&mut rt);
    let second = start(&mut rt);
    finish(&mut rt, second, true);
    wait(&mut rt);
    check(&rt);
    wait(&mut rt);
    check(&rt);
    for accepted in [false, true] {
        let older = start(&mut rt);
        let newer = start(&mut rt);
        finish(&mut rt, newer, accepted);
        finish(&mut rt, older, !accepted);
        check(&rt);
    }
    let failed = start(&mut rt);
    finish(&mut rt, failed, false);
    check(&rt);
    assert_eq!(labels, web, "clipboard confirmation order");
}

fn text_point(rt: &Runtime<Window>, key: &str, offset: usize) -> (f32, f32) {
    let elements = rt.elements();
    let element = elements
        .iter()
        .find(|e| e.key.as_deref() == Some(key))
        .unwrap();
    let [left, top, width, height] = element.rect;
    let line = element.text_style.as_ref().unwrap().line_height;
    assert!(line > 0.);
    let mut y = top + line.min(height) / 2.;
    while y < top + height {
        if let Some(x) = (1..width as usize)
            .map(|delta| left + delta as f32)
            .find(|&x| rt.text_offset_at(key, x, y) == Some(offset))
        {
            return (x, y);
        }
        y += line;
    }
    panic!("No point for offset {offset} in {key}")
}

fn copy_selected(rt: &mut Runtime<Window>) -> String {
    rt.key(KeyEvent {
        key: Key::Command('c'),
        mods: rune::Mods {
            cmd: true,
            ..Default::default()
        },
    });
    rt.frame(0.016);
    let write = rt.take_copy_request().unwrap();
    write.content().text().to_owned()
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies selected chat lines"]
fn copy_selection() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1440., 900.));
    wait_until(&mut rt, |rt| rt.find("msg-84").is_some());
    for case in at_widths(&web, &[1440, 1140]) {
        let width = case["width"].as_f64().unwrap() as f32;
        rt.state.look["theme"] = json!("meridian");
        rt.state.look["light"] = json!(case["scheme"] == "light");
        rt.state.version += 1;
        rt.set_viewport((width, 900.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let ink =
            Color::from_oklab(serde_json::from_value(case["ink"].clone()).unwrap()).premul_srgb(1.);
        let selected = |rt: &Runtime<Window>, x: f32, y: f32| {
            rt.instances().iter().any(|p| {
                let [left, top, w, h] = p.rect;
                left <= x
                    && left + w > x
                    && top <= y
                    && top + h > y
                    && p.fill.iter().zip(ink).all(|(a, b)| (a - b).abs() < 0.003)
            })
        };
        replace_input(&mut rt, "composer", "Draft selection");
        rt.key(KeyEvent {
            key: Key::Command('a'),
            mods: rune::Mods {
                cmd: true,
                ..Default::default()
            },
        });
        rt.frame(0.016);
        let (start, end) = rt.state.draft.range();
        assert_eq!(
            &rt.state.draft.text[start..end],
            case["draft"],
            "Selected draft"
        );
        let [left, top, _, height] = rt
            .elements()
            .into_iter()
            .find(|e| e.key.as_deref() == Some("composer"))
            .unwrap()
            .rect;
        assert!(
            selected(&rt, left + 32., top + height / 2.),
            "Composer selection paint {width}"
        );
        replace_input(&mut rt, "composer", "");
        for (name, first, start, last, end, backwards) in [
            ("selection", "text-79", 0, "text-84", 7, false),
            ("partial", "text-79", 2, "text-84", 4, true),
            ("single", "text-79", 2, "text-79", 4, false),
            ("author", "author-80", 1, "author-80", 3, false),
        ] {
            let point = |key, offset| text_point(&rt, key, offset);
            let from = point(first, start);
            let to = point(last, end);
            let inside = point(first, start + 1);
            let original = point(first, 0);
            let author = point("author-80", 1);
            let (down, up) = if backwards { (to, from) } else { (from, to) };
            rt.pointer_down(down.0, down.1);
            rt.pointer_move(up.0, up.1);
            rt.pointer_up(up.0, up.1);
            rt.frame(0.016);
            assert_eq!(rt.selection().unwrap().backward(), backwards);
            assert!(
                selected(&rt, inside.0, inside.1),
                "Selection paint {name} {width}"
            );
            if start != 0 {
                let (x, y) = original;
                assert!(
                    !selected(&rt, x + 2., y),
                    "Selection crossed its start at {width}"
                );
            }
            if last == "text-84" {
                let (x, y) = author;
                assert!(selected(&rt, x, y), "Author selection paint {width}");
            }
            assert_eq!(copy_selected(&mut rt), case[name], "{name} at {width}");
        }
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs changes device permission while subscribed"]
fn device_permission() {
    use blabbrr_core::{DeviceState, Notification};
    use rune_notify::Permission;
    use std::cell::Cell;
    use std::sync::mpsc::{Sender, channel};

    struct FakeDevice {
        requests: Sender<(bool, alerts::Answer)>,
        posted: Sender<u64>,
        silenced: Sender<bool>,
    }
    impl alerts::Device for FakeDevice {
        fn permission(&self, ask: bool, answer: alerts::Answer) {
            self.requests.send((ask, answer)).unwrap();
        }
        fn post(&self, session: &str, silent: bool, alert: Notification) {
            assert_eq!(session, "saved login");
            self.posted.send(alert.message).unwrap();
            self.silenced.send(silent).unwrap();
        }
    }
    let (requests, incoming) = channel();
    let (posted, delivered) = channel();
    let (silenced, sounds) = channel();
    let receive = |rt: &mut Runtime<Window>| {
        let received = Cell::new(None);
        wait_for(rt, |_| {
            received.set(delivered.try_recv().ok());
            received.get().is_some()
        });
        received.get()
    };
    let muted = Cell::new(false);
    let next = |ask| {
        let (asked, response) = incoming.try_recv().expect("missing permission query");
        assert_eq!(asked, ask);
        response
    };
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    rt.state.settings["server"] = json!(rt.state.form.get("server"));
    rt.state.settings["username"] = json!("fox");
    rt.state.settings["remember"] = json!(true);
    rt.state.settings["background"] = json!(true);
    let restored = "saved login";
    rt.state.settings["notificationSession"] = json!(restored);
    rt.update(|s, _| {
        assert!(!s.chat.synced);
        s.open_notification(restored, 3, 10);
        s.open_notification(restored, 3, 33);
    });
    wait_for(&mut rt, |s| {
        s.chat.synced && !s.chat.lines.is_empty() && !s.chat.loading
    });
    assert_eq!(rt.state.chat.flash, Some(33), "last tap before startup");
    let visible = |rt: &Runtime<Window>, target: &str| {
        let els = rt.elements();
        let rect = |key| {
            els.iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap()
                .rect
        };
        let [_, y, _, h] = rect(target);
        let [_, top, _, height] = rect("timeline");
        assert!(
            y >= top && y + h <= top + height,
            "{target} at {y} in {top} + {height}"
        );
    };
    visible(&rt, "line-33");
    assert_eq!(rt.state.chat.channel().unwrap().read_up_to, 2);
    click(&mut rt, "room-4");
    replace_input(&mut rt, "composer", "keep this");
    click(&mut rt, "settings");
    for (session, room) in [("expired login", 3), (restored, 999)] {
        rt.update(|s, _| s.open_notification(session, room, 42));
        wait_for(&mut rt, |s| s.alerts.opening.is_none());
        assert_eq!(rt.state.screen, Screen::Settings);
        assert_eq!(rt.state.chat.active, Some(4));
    }
    rt.update(|s, _| s.open_notification(restored, 3, 42));
    wait_until(&mut rt, |rt| rt.find("line-42").is_some());
    assert_eq!(rt.state.screen, Screen::None);
    assert_eq!(rt.state.chat.active, Some(3));
    assert_eq!(rt.state.chat.flash, Some(42));
    visible(&rt, "line-42");
    assert_eq!(
        rt.state.chat.channel().unwrap().read_up_to,
        2,
        "opening an alert marked newer lines read"
    );
    assert_eq!(rt.state.drafts[&4].0.text, "keep this");
    for (line, result) in [
        (43, "The password change was refused"),
        (44, "Password changed. Every other device is signed out."),
    ] {
        click(&mut rt, "settings");
        click(&mut rt, "section-Account");
        assert!(rt.find("logout").is_some());
        assert!(rt.find("quit").is_none());
        replace_input(&mut rt, "password-input-0", "fixture current");
        replace_input(&mut rt, "password-input-1", "fixture replacement");
        replace_input(&mut rt, "password-input-2", "fixture replacement");
        click(&mut rt, "save-password");
        rt.update(|s, _| s.open_notification(restored, 3, line));
        wait_for(&mut rt, |s| s.chat.flash == Some(line));
        assert_eq!(rt.state.screen, Screen::None);
        advance_fixture();
        wait_until(&mut rt, |rt| {
            rt.elements()
                .iter()
                .any(|el| el.text.as_deref() == Some(result))
        });
    }
    rt.state.device = Some(Box::new(FakeDevice {
        requests,
        posted,
        silenced,
    }));
    click(&mut rt, "settings");
    let initial = next(false);
    rt.frame(5.1);
    next(false)(Permission::NotDetermined);
    rt.frame(0.016);
    initial(Permission::Denied);
    click(&mut rt, "section-Notifications");
    let compare = |rt: &mut Runtime<Window>, name: &str| {
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let els = rt.elements();
        let actions: Vec<_> = els
            .iter()
            .filter(|el| !el.exiting && el.key.as_deref() == Some("notifications"))
            .map(|el| (el.label.as_deref().unwrap(), el.disabled))
            .collect();
        assert_eq!(
            json!(actions),
            web[name]["actions"],
            "device control while {name}"
        );
        let hint = els
            .iter()
            .find(|el| !el.exiting && el.key.as_deref() == Some("device-hint"))
            .unwrap()
            .text
            .as_deref()
            .unwrap();
        if name == "blocked" {
            assert!(hint.contains("blocked"));
        } else {
            assert_eq!(hint, web[name]["hint"].as_str().unwrap());
        }
        let get = |key: &str| {
            els.iter()
                .find(|el| !el.exiting && el.key.as_deref() == Some(key))
                .unwrap_or_else(|| panic!("missing {key} while {name}"))
        };
        let mute = get("silent");
        assert_eq!(mute.role, "checkbox");
        assert_eq!(mute.label.as_deref(), Some("Mute notification sounds"));
        let help = "Notifications still appear on this device, without a sound.";
        assert_eq!(mute.description.as_deref(), Some(help));
        assert_eq!(get("silent-hint").text.as_deref(), Some(help));
        assert_eq!(mute.disabled, name != "on", "mute sounds while {name}");
        assert_eq!(
            mute.opacity,
            if name == "on" { 1. } else { 0.5 },
            "mute sounds while {name}"
        );
        assert_eq!(
            get("mark-silent").fill == blue(),
            muted.get(),
            "mute sounds ticked while {name}"
        );
        assert_eq!(rt.state.settings["silent"] == true, muted.get());
        assert!(rt.find("background").is_none());
        assert!(rt.find("tray").is_none());
    };
    compare(&mut rt, "off");
    click(&mut rt, "silent");
    compare(&mut rt, "off");
    click(&mut rt, "notifications");
    let grant = next(true);
    compare(&mut rt, "pending");
    rt.frame(5.1);
    next(false)(Permission::Unavailable);
    compare(&mut rt, "pending");
    rt.window_focus(false);
    rt.window_focus(true);
    let before_grant = next(false);
    grant(Permission::Allowed);
    compare(&mut rt, "on");
    before_grant(Permission::NotDetermined);
    compare(&mut rt, "on");
    click(&mut rt, "silent");
    muted.set(true);
    compare(&mut rt, "on");
    rt.key(KeyEvent {
        key: Key::Tab,
        mods: rune::Mods {
            shift: true,
            ..Default::default()
        },
    });
    rt.frame(0.016);
    assert_focused(&rt, "notifications");
    rt.key(Key::Tab.into());
    rt.frame(0.016);
    assert_focused(&rt, "silent");
    for ticked in [false, true] {
        rt.key(Key::Text(" ".into()).into());
        muted.set(ticked);
        compare(&mut rt, "on");
    }
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert_eq!(rt.state.screen, Screen::None);
    click(&mut rt, "settings");
    next(false)(Permission::Allowed);
    click(&mut rt, "section-Notifications");
    compare(&mut rt, "on");
    click(&mut rt, "notifications");
    click(&mut rt, "notifications");
    let grant = next(true);
    rt.window_focus(false);
    rt.window_focus(true);
    let revoked = next(false);
    grant(Permission::Allowed);
    compare(&mut rt, "on");
    revoked(Permission::Denied);
    compare(&mut rt, "blocked");
    assert_eq!(rt.state.settings["notifications"], true);
    let notify = |rt: &mut Runtime<Window>, message| {
        rt.update(|s, tx| {
            s.notify(
                Notification {
                    title: "maple".into(),
                    body: "hello".into(),
                    buffer: 3,
                    message,
                },
                tx,
            )
        });
    };
    rt.window_focus(false);
    notify(&mut rt, 85);
    notify(&mut rt, 87);
    notify(&mut rt, 86);
    assert!(delivered.try_recv().is_err());
    next(false)(Permission::Provisional);
    compare(&mut rt, "on");
    assert_eq!(
        receive(&mut rt),
        Some(87),
        "only the latest waiting message should be delivered"
    );
    assert_eq!(
        sounds.try_recv().ok(),
        Some(true),
        "muted alert had a sound"
    );
    assert!(delivered.try_recv().is_err());
    notify(&mut rt, 88);
    next(false)(Permission::Unavailable);
    rt.frame(0.016);
    assert!(rt.find("notifications").is_none());
    assert!(delivered.try_recv().is_err());
    rt.window_focus(true);
    next(false)(Permission::Allowed);
    compare(&mut rt, "on");
    assert!(delivered.try_recv().is_err());
    notify(&mut rt, 89);
    let interrupted = next(false);
    click(&mut rt, "notifications");
    compare(&mut rt, "off");
    click(&mut rt, "notifications");
    next(true)(Permission::Allowed);
    compare(&mut rt, "on");
    interrupted(Permission::Allowed);
    compare(&mut rt, "on");
    assert!(
        delivered.try_recv().is_err(),
        "posted after switching notifications off"
    );
    click(&mut rt, "silent");
    muted.set(false);
    compare(&mut rt, "on");
    notify(&mut rt, 90);
    let withheld = next(false);
    rt.frame(5.1);
    next(false)(Permission::Allowed);
    rt.frame(0.016);
    assert_eq!(
        receive(&mut rt),
        Some(90),
        "stalled permission read blocked delivery"
    );
    assert_eq!(sounds.try_recv().ok(), Some(false), "alert lost its sound");
    withheld(Permission::Denied);
    compare(&mut rt, "on");
    notify(&mut rt, 91);
    let slow = next(false);
    rt.frame(5.1);
    let retry = next(false);
    slow(Permission::Allowed);
    rt.frame(0.016);
    assert_eq!(receive(&mut rt), Some(91), "slow permission read starved");
    retry(Permission::Denied);
    compare(&mut rt, "on");

    notify(&mut rt, 92);
    let stalled = next(false);
    rt.frame(29.);
    for (asked, _) in incoming.try_iter() {
        assert!(!asked);
    }
    notify(&mut rt, 93);
    rt.frame(1.1);
    next(false)(Permission::Allowed);
    rt.frame(0.016);
    assert_eq!(
        receive(&mut rt),
        Some(93),
        "fresh alert expired with an earlier one"
    );
    stalled(Permission::Denied);
    compare(&mut rt, "on");

    notify(&mut rt, 94);
    rt.frame(31.);
    for (asked, response) in incoming.try_iter() {
        assert!(!asked);
        response(Permission::Allowed);
    }
    rt.frame(0.016);
    assert!(
        delivered.try_recv().is_err(),
        "an expired alert was delivered"
    );

    notify(&mut rt, 95);
    let pending = next(false);
    rt.state.chat.preferences["doNotDisturbUntil"] = json!(-1);
    pending(Permission::Allowed);
    rt.frame(0.016);
    assert!(
        delivered.try_recv().is_err(),
        "posted during Do Not Disturb"
    );
    rt.state.chat.preferences["doNotDisturbUntil"] = json!(0);
    notify(&mut rt, 96);
    let unread = next(false);
    rt.state
        .chat
        .channels
        .iter_mut()
        .find(|channel| channel.id == 3)
        .unwrap()
        .muted = true;
    unread(Permission::Allowed);
    rt.frame(0.016);
    assert!(
        delivered.try_recv().is_err(),
        "posted after muting the room"
    );
    rt.state
        .chat
        .channels
        .iter_mut()
        .find(|room| room.id == 3)
        .unwrap()
        .muted = false;
    notify(&mut rt, 97);
    let expired = next(false);
    advance_fixture();
    expired(Permission::Allowed);
    rt.frame(0.016);
    assert!(
        delivered.try_recv().is_err(),
        "posted before checking the expired session"
    );
    rt.update(|s, _| s.open_notification(restored, 3, 42));
    wait_for(&mut rt, |s| {
        s.alerts.opening.is_none() && s.alerts.delivery.is_none()
    });
    assert_eq!(rt.state.screen, Screen::Settings, "a late tap opened chat");
    assert!(delivered.try_recv().is_err(), "posted after access ended");
    click(&mut rt, "notifications");
    click(&mut rt, "notifications");
    let late = next(true);
    rt.frame(5.1);
    next(false)(Permission::Denied);
    compare(&mut rt, "blocked");
    late(Permission::Allowed);
    compare(&mut rt, "blocked");
    assert_eq!(rt.state.settings["notifications"], false);
    click(&mut rt, "section-Chat");
    assert!(rt.state.form.error.is_empty());
    rt.state.refresh_permission();
    next(false)(Permission::NotDetermined);
    click(&mut rt, "section-Notifications");
    click(&mut rt, "notifications");
    let abandoned = next(true);
    rt.frame(31.);
    assert_eq!(
        rt.state.device_state(),
        DeviceState::Off,
        "permission prompt never settled"
    );
    for (asked, answer) in incoming.try_iter() {
        assert!(!asked);
        answer(Permission::NotDetermined);
    }
    rt.window_focus(false);
    rt.window_focus(true);
    next(false)(Permission::NotDetermined);
    compare(&mut rt, "off");
    abandoned(Permission::Allowed);
    compare(&mut rt, "on");
    click(&mut rt, "notifications");
    click(&mut rt, "notifications");
    let _lost = next(true);
    rt.frame(31.);
    for (asked, _) in incoming.try_iter() {
        assert!(!asked);
    }
    rt.window_focus(false);
    rt.window_focus(true);
    next(false)(Permission::Unavailable);
    rt.frame(0.016);
    assert_eq!(
        rt.state.device_state(),
        DeviceState::Unavailable,
        "inactive provider after prompt timeout"
    );
    rt.state.sign_out();
    let stale = next(false);
    assert!(rt.state.settings["notificationSession"].is_null());
    rt.state.sign_out();
    let current = next(false);
    rt.update(|s, _| s.open_notification(restored, 3, 42));
    stale(Permission::Allowed);
    rt.frame(0.016);
    assert_eq!(
        rt.state.device_state(),
        DeviceState::Checking,
        "stale permission crossed sessions"
    );
    current(Permission::Denied);
    rt.frame(0.016);
    assert_eq!(rt.state.device_state(), DeviceState::Blocked);
    wait_for(&mut rt, |s| {
        s.chat.synced && !s.chat.lines.is_empty() && !s.chat.loading
    });
    assert_ne!(rt.state.settings["notificationSession"], restored);
    assert!(rt.state.chat.flash.is_none(), "tap crossed sign-out");
    rt.window_focus(false);
    rt.state.settings["notifications"] = json!(true);
    rt.state.settings["silent"] = json!(true);
    notify(&mut rt, 98);
    let queued = next(false);
    rt.state.session_expired();
    queued(Permission::Allowed);
    rt.frame(0.016);
    assert!(delivered.try_recv().is_err(), "posted after expiry");
    assert_eq!(rt.state.settings["notifications"], true);
    assert_eq!(rt.state.settings["silent"], true);
    assert!(rt.state.settings["notificationSession"].is_null());
}

fn visit_room(rt: &mut Runtime<Window>, id: u64) {
    click(rt, &format!("room-{id}"));
    wait_for(rt, |s| s.chat.active == Some(id) && !s.chat.loading);
}

fn sign_in_again(rt: &mut Runtime<Window>, refused: bool) {
    wait_for(rt, |s| s.chat.auth == Auth::Locked && !s.submitting());
    assert!(rt.state.draft.text.is_empty() && rt.state.reply.is_none());
    replace_input(rt, "username", "fox");
    replace_input(rt, "password", "local fixture");
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    if refused {
        wait_for(rt, |s| !s.submitting() && !s.form.error.is_empty());
    } else {
        wait_for(rt, |s| s.chat.synced && s.chat.auth == Auth::Open);
        if rt.state.asking() {
            rt.frame(0.016);
            click(rt, "appearance-keep");
        }
        wait_until(rt, |rt| rt.find("composer").is_some());
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs expires sign-in with a waiting message"]
fn recover_pending() {
    use blabbrr_core::Delivery;
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_for(&mut rt, |s| s.chat.lines.len() == 84);
    visit_room(&mut rt, 4);
    replace_input(&mut rt, "composer", "try this later");
    rt.key(Key::Enter.into());
    wait_for(&mut rt, |s| {
        s.chat
            .pending
            .first()
            .is_some_and(|p| matches!(p.delivery, Delivery::Waiting { .. }))
    });
    let tag = rt.state.chat.pending[0].tag.clone();
    visit_room(&mut rt, 3);
    advance_fixture();
    sign_in_again(&mut rt, true);
    let server = format!("{}/", string(&rt.state.settings["server"]));
    click(&mut rt, "change-server");
    replace_input(&mut rt, "server", &server);
    click(&mut rt, "login");
    sign_in_again(&mut rt, false);
    assert!(rt.state.chat.pending.is_empty());
    visit_room(&mut rt, 4);
    let pending = rt
        .state
        .chat
        .pending
        .first()
        .expect("lost pending message after sign-in");
    assert_eq!(pending.tag, tag);
    assert_eq!(pending.text, "try this later");
    let key = format!("pending-note-{tag}");
    let elements = rt.elements();
    let note = elements
        .iter()
        .find(|e| e.key.as_ref() == Some(&key))
        .unwrap();
    assert_eq!(note.text.as_deref(), web["note"].as_str());
    advance_fixture();
    click(&mut rt, &format!("pending-action-0-{tag}"));
    wait_for(&mut rt, |s| {
        s.chat.pending.first().is_some_and(|p| matches!(&p.delivery, Delivery::Failed { note, .. } if note == "Not sent: Retry declined"))
    });
    advance_fixture();
    sign_in_again(&mut rt, false);
    visit_room(&mut rt, 4);
    assert!(rt.state.chat.pending.is_empty(), "send crossed accounts");
    for logout in [true, false] {
        replace_input(&mut rt, "composer", "clear this send");
        rt.key(Key::Enter.into());
        wait_for(&mut rt, |s| {
            s.chat
                .pending
                .first()
                .is_some_and(|p| matches!(p.delivery, Delivery::Failed { .. }))
        });
        if logout {
            click(&mut rt, "settings");
            click(&mut rt, "section-Account");
            click(&mut rt, "logout");
        } else {
            advance_fixture();
            wait_for(&mut rt, |s| s.chat.auth == Auth::Locked);
            click(&mut rt, "change-server");
            replace_input(&mut rt, "server", &format!("{server}other"));
            click(&mut rt, "login");
        }
        sign_in_again(&mut rt, false);
        visit_room(&mut rt, 4);
        assert!(
            rt.state.chat.pending.is_empty(),
            "retained send after logout={logout}"
        );
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs expires two sessions with unsent drafts"]
fn recover_drafts() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_for(&mut rt, |s| s.chat.lines.len() == 84);
    visit_room(&mut rt, 4);
    replace_input(&mut rt, "composer", "parked in spruce");
    visit_room(&mut rt, 3);
    replace_input(&mut rt, "composer", "unfinished reply");
    rt.update(|s, tx| s.start_reply(84, tx));
    rt.frame(0.016);
    click(&mut rt, "quote-option-1");
    advance_fixture();
    sign_in_again(&mut rt, true);
    sign_in_again(&mut rt, false);
    assert_eq!(
        rt.state.draft.text, web["draft"],
        "lost active draft after expiry"
    );
    let reply = rt.state.reply.as_ref().expect("lost reply after expiry");
    assert_eq!(reply.to, 84);
    assert_eq!(reply.snippet, web["target"]);
    assert_eq!(rt.state.quote, QuoteMode::Always);
    visit_room(&mut rt, 4);
    assert_eq!(
        rt.state.draft.text, web["parked"],
        "lost parked draft after expiry"
    );
    visit_room(&mut rt, 3);
    advance_fixture();
    sign_in_again(&mut rt, false);
    assert!(
        rt.state.draft.text.is_empty() && rt.state.reply.is_none(),
        "draft crossed accounts"
    );
    visit_room(&mut rt, 4);
    assert!(
        rt.state.draft.text.is_empty(),
        "parked draft crossed accounts"
    );
    replace_input(&mut rt, "composer", "discard on sign out");
    click(&mut rt, "settings");
    click(&mut rt, "section-Account");
    click(&mut rt, "logout");
    sign_in_again(&mut rt, false);
    visit_room(&mut rt, 4);
    assert!(
        rt.state.draft.text.is_empty(),
        "draft survived explicit logout"
    );
    replace_input(&mut rt, "composer", "same account only");
    let server = string(&rt.state.settings["server"]).to_owned();
    for (address, expected) in [
        (&server, "same account only"),
        (&format!("{server}/other"), ""),
    ] {
        advance_fixture();
        wait_for(&mut rt, |s| s.chat.auth == Auth::Locked);
        click(&mut rt, "change-server");
        replace_input(&mut rt, "server", &format!("{server}/empty"));
        click(&mut rt, "login");
        wait_for(&mut rt, |s| s.chat.auth == Auth::Setup);
        click(&mut rt, "change-server");
        replace_input(&mut rt, "server", address);
        click(&mut rt, "login");
        sign_in_again(&mut rt, false);
        visit_room(&mut rt, 4);
        assert_eq!(
            rt.state.draft.text, expected,
            "draft after choosing a server"
        );
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs compares reply previews and explanations"]
fn reply_styles() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("reply-context-84").is_some());
    rt.update(|s, tx| s.start_reply(84, tx));
    wait_for(&mut rt, |s| s.plan_id.is_none() && !s.prefix.is_empty());
    for theme in measured_cases(&web, &["meridian".to_owned(), "darcula".to_owned()], |v| {
        v["theme"].as_str().unwrap().to_owned()
    }) {
        rt.state.look["theme"] = theme["theme"].clone();
        rt.state.version += 1;
        for view in at_widths(&theme["views"], &[320, 1280]) {
            let width = view["width"].as_f64().unwrap() as f32;
            rt.set_viewport((width, 800.), 1.);
            edit_click(&mut rt, "composer");
            assert_focused(&rt, "composer");
            rt.pointer_move(0., 0.);
            for state in ["normal", "hover", "press"] {
                if state == "press" {
                    wait_until(&mut rt, |rt| {
                        rt.elements().iter().any(|e| {
                            e.key.as_deref() == Some("reply-context-84") && e.press >= 0.999
                        })
                    });
                }
                rt.frame(0.016);
                rt.settle_all();
                rt.frame(0.016);
                let elements = rt.elements();
                let control = |key: &str| {
                    elements
                        .iter()
                        .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                        .unwrap_or_else(|| panic!("missing {key}"))
                };
                let inline = "reply-context-84";
                compare_ink(
                    control(inline).effective_fill.unwrap(),
                    &view[state]["fill"],
                    state,
                );
                if state == "normal" {
                    let [left, top, ..] = control("compose-area").rect;
                    let [x, y, _, h] = control("composer-scroll").rect;
                    let (stride, _, pixels) = rt
                        .capture_subtree_pixels("compose-area")
                        .unwrap()
                        .to_rgba()
                        .unwrap();
                    let start = 4
                        * (((y + h / 2. - top).round() as usize) * stride as usize
                            + (x - left).round() as usize
                            - 3);
                    let expected: [u8; 8] = serde_json::from_value(view["focus"].clone()).unwrap();
                    assert_eq!(&pixels[start..start + 4], &[0; 4]);
                    let actual = &pixels[start + 4..start + 8];
                    assert!(
                        actual
                            .iter()
                            .zip(&expected[4..])
                            .all(|(a, b)| a.abs_diff(*b) <= 3),
                        "Composer ring at {width}, Rune {actual:?}, Chromium {expected:?}"
                    );
                    for (key, style) in [("composer", "editor"), ("send", "send")] {
                        let corners: [f32; 4] =
                            serde_json::from_value(view[style]["corners"].clone()).unwrap();
                        assert_eq!([control(key).radius; 4], corners, "{key} at {width}");
                    }
                    for (key, nick, snippet) in [
                        (inline, "reply-nick", "reply-snippet"),
                        ("reply-main", "reply-bar-nick", "reply-bar-snippet"),
                    ] {
                        let [x, _, w, _] = control(key).rect;
                        let [left, _, name, _] = control(nick).rect;
                        let [start, _, text, _] = control(snippet).rect;
                        assert_eq!(text > 0., width > 320., "{key} snippet width at {width}");
                        assert!(
                            x >= 0.
                                && x + w <= width + 1.
                                && left >= x
                                && name > 0.
                                && left + name <= start + 1.
                                && start + text <= x + w + 1.,
                            "{key} overflow at {width}: {x}+{w}, {left}+{name}, {start}+{text}"
                        );
                        assert!(
                            control(nick).truncate && control(snippet).truncate,
                            "{key} ellipsis"
                        );
                    }
                    let [main, _, content, _] = control("reply-main").rect;
                    let [cancel, _, button, _] = control("cancel-reply").rect;
                    let [panel, _, bar, _] = control("reply-bar").rect;
                    let next = if width == 320. {
                        cancel
                    } else {
                        control("quote-options").rect[0]
                    };
                    assert!(main + content <= next, "Reply target overlaps controls");
                    assert!(
                        button > 0. && cancel + button <= panel + bar && panel + bar <= width,
                        "Reply cancel clipped"
                    );
                    for (key, style) in [(inline, "normal"), ("reply-bar", "surface")] {
                        let node = control(key);
                        compare_ink(node.fill, &view[style]["fill"], key);
                        let radii: [f32; 4] =
                            serde_json::from_value(view[style]["corners"].clone()).unwrap();
                        assert!(
                            rt.instances().iter().any(|p| p
                                .rect
                                .iter()
                                .zip(node.rect)
                                .all(|(a, b)| (a - b).abs() <= 1.)
                                && p.radii == radii),
                            "{key} corners {radii:?}"
                        );
                    }
                    let plan = control("reply-plan");
                    assert_eq!(plan.text.as_deref(), view["plan"].as_str());
                    assert_eq!(items(&view["composer"]).len(), 3);
                    let prefix = Color::from_oklab(
                        serde_json::from_value(view["composer"][2]["ink"].clone()).unwrap(),
                    )
                    .premul_srgb(1.);
                    let [x, y, w, h] = plan.rect;
                    assert!(
                        rt.instances().iter().any(|p| {
                            let [left, top, width, height] = p.rect;
                            (x..x + w).contains(&(left + width / 2.))
                                && (y..y + h).contains(&(top + height / 2.))
                                && p.fill
                                    .iter()
                                    .zip(prefix)
                                    .all(|(a, b)| (a - b).abs() < 0.002)
                        }),
                        "reply prefix ink {prefix:?} at {:?}",
                        plan.rect
                    );
                    for (i, key) in ["reply-bar-snippet", "reply-plan"].iter().enumerate() {
                        compare_ink(
                            control(key).text_color.unwrap(),
                            &view["composer"][i]["ink"],
                            key,
                        );
                    }
                }
                if state != "press" {
                    let children = items(
                        &view[if state == "normal" {
                            "resting"
                        } else {
                            "hovering"
                        }],
                    );
                    assert_eq!(children.len(), 3);
                    for (key, style) in ["reply-arrow", "reply-nick", "reply-snippet"]
                        .into_iter()
                        .zip(children)
                    {
                        compare_ink(control(key).text_color.unwrap(), &style["ink"], key);
                    }
                }
                let (x, y) = rt.find(inline).unwrap();
                match state {
                    "normal" => rt.pointer_move(x, y),
                    "hover" => rt.pointer_down(x, y),
                    _ => {
                        rt.pointer_move(0., 0.);
                        rt.pointer_up(0., 0.);
                    }
                }
            }
        }
    }
    rt.update(|s, tx| s.start_reply(83, tx));
    wait_for(&mut rt, |s| s.plan_id.is_none());
    assert!(
        rt.elements()
            .iter()
            .any(|e| e.key.as_deref() == Some("reply-plan") && e.text.as_deref() == Some(""))
    );
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies a message with an unknown audience"]
fn blocked_replies() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("msg-84").is_some());
    let node = |rt: &Runtime<Window>, key: &str| {
        rt.elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
    };
    replace_input(&mut rt, "composer", "a new message");
    let (x, y) = rt.find("body-83").unwrap();
    rt.pointer_move(x, y);
    rt.frame(0.016);
    click(&mut rt, "fast-reply-83");
    assert_focused(&rt, "composer");
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    click(&mut rt, "room-4");
    assert!(node(&rt, "reply-bar").is_none());
    click(&mut rt, "room-3");
    for view in at_widths(&web["views"], &[1280, 320]) {
        let width = view["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 800.), 1.);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        let blocked = node(&rt, "reply-blocked").unwrap();
        assert_eq!(blocked.text.as_deref(), web["reason"].as_str());
        assert_eq!(blocked.role, "alert");
        assert!(blocked.rect[0] >= 0. && blocked.rect[0] + blocked.rect[2] <= width);
        for (key, height) in [("reply-blocked", "blocked"), ("reply-bar", "bar")] {
            let actual = node(&rt, key).unwrap().rect[3];
            let expected = view[height].as_f64().unwrap() as f32;
            assert!(
                (actual - expected).abs() <= 2.,
                "{key} height at {width}, Rune {actual}, Chromium {expected}"
            );
        }
        assert!(node(&rt, "quote-options").is_none());
        assert!(node(&rt, "send").unwrap().disabled);
    }
    rt.set_viewport((1280., 800.), 1.);
    rt.frame(0.016);
    click(&mut rt, "composer");
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    assert!(node(&rt, "reply-bar").is_none());
    assert_eq!(rt.state.draft.text, "a new message");
    rt.key(Key::Enter.into());
    wait_until(&mut rt, |rt| rt.find("msg-85").is_some());
    for (key, id) in [
        (Key::Up, 84),
        (Key::Up, 83),
        (Key::Up, 82),
        (Key::Down, 83),
        (Key::Down, 84),
    ] {
        choose_reply(&mut rt, key);
        assert_eq!(rt.state.reply.as_ref().map(|r| r.to), Some(id));
        assert_eq!(node(&rt, "reply-blocked").is_some(), id == 83);
        replace_input(&mut rt, "composer", "an ordinary reply");
        assert_eq!(node(&rt, "send").unwrap().disabled, id == 83);
        clear_composer(&mut rt);
    }
    replace_input(&mut rt, "composer", "an ordinary reply");
    rt.key(Key::Enter.into());
    wait_until(&mut rt, |rt| rt.find("msg-86").is_some());
}

#[test]
#[ignore = "web/e2e/activity.mjs measures the theme swatches in both schemes"]
fn swatch_styles() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("appearance").is_some());
    click(&mut rt, "appearance");
    for case in measured_cases(&web, &[json!([1280, "light"]), json!([720, "dark"])], |v| {
        json!([v["width"], v["mode"]])
    }) {
        let width = case["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 800.), 1.);
        rt.frame(0.016);
        click(&mut rt, case["mode"].as_str().unwrap());
        rt.settle_all();
        rt.frame(0.016);
        let elements = rt.elements();
        let node = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap_or_else(|| panic!("missing {key}"))
        };
        let ids: Vec<_> = theme::catalog().iter().map(|t| t["id"].clone()).collect();
        for sample in measured_cases(&case["colors"], &ids, |v| v["id"].clone()) {
            let id = sample["id"].as_str().unwrap();
            let swatch = node(&format!("swatch-{id}"));
            let part = |key: &str| {
                elements
                    .iter()
                    .find(|e| {
                        !e.exiting
                            && e.path.starts_with(&swatch.path)
                            && e.key.as_deref() == Some(key)
                    })
                    .unwrap_or_else(|| panic!("missing {key} in {id}"))
            };
            compare_ink(swatch.fill, &sample["background"], id);
            compare_ink(
                part("swatch-label").text_color.unwrap(),
                &sample["foreground"],
                id,
            );
            compare_ink(part("swatch-sidebar").fill, &sample["sidebar"], id);
            compare_ink(part("swatch-dot").fill, &sample["primary"], id);
        }
        let icon = elements
            .iter()
            .find(|e| !e.exiting && e.label.as_deref() == Some(layout::THEME_INUSE))
            .unwrap();
        compare_ink(icon.text_color.unwrap(), &case["icon"], "In use");
        let sheet = node("panel-frame");
        let corners: [f32; 4] = serde_json::from_value(case["corners"].clone()).unwrap();
        assert!(
            rt.instances().iter().any(|p| p
                .rect
                .iter()
                .zip(sheet.rect)
                .all(|(a, b)| (a - b).abs() <= 1.)
                && p.radii == corners),
            "Appearance corners at {width}: {corners:?}"
        );
    }
}

#[test]
#[ignore = "web/e2e/activity.mjs follows channel references on two networks"]
fn channel_links() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("card-82-0").is_some());
    rt.settle_all();
    rt.frame(0.016);
    let labels: Vec<_> = rt
        .elements()
        .into_iter()
        .filter(|e| e.role == "link" && e.path.contains("#link-"))
        .map(|e| e.label)
        .collect();
    assert_eq!(json!(labels), web["labels"]);
    let [x, y, w, h] = rt.find_by_role("link", "#support").unwrap().rect;
    let (cx, cy) = (x + w / 2., y + h / 2.);
    for state in ["rest", "hover"] {
        if state == "hover" {
            rt.pointer_move(cx, cy);
            rt.frame(0.016);
        }
        let fill = Color::from_oklab(serde_json::from_value(web[state]["fill"].clone()).unwrap())
            .premul_srgb(1.);
        assert!(
            rt.instances().iter().any(|paint| {
                let [l, t, width, height] = paint.rect;
                l < cx
                    && l + width > cx
                    && t < cy
                    && t + height > cy
                    && paint
                        .fill
                        .iter()
                        .zip(fill)
                        .all(|(a, b)| (a - b).abs() < 0.003)
            }),
            "channel background at {state}"
        );
    }
    replace_input(&mut rt, "composer", "still writing");
    let (x, y) = text_point(&rt, "text-83", 5);
    let (end, _) = text_point(&rt, "text-83", 11);
    rt.pointer_down(x, y);
    for step in 1..=6 {
        rt.pointer_move(x + (end - x) * step as f32 / 6., y);
        rt.frame(0.016);
    }
    rt.pointer_up(end, y);
    rt.frame(0.016);
    assert!(
        rt.selection().is_some(),
        "drag inside #support selects text"
    );
    assert_eq!(copy_selected(&mut rt), web["copied"]);
    rt.update(|_, tx| tx.focus("text-83", true));
    rt.frame(0.016);
    rt.key(Key::Tab.into());
    rt.frame(0.016);
    assert!(rt.find_by_role("link", "#locked").unwrap().focus_visible);
    rt.key(Key::Enter.into());
    wait_until(&mut rt, |rt| rt.find("session-toast").is_some());
    assert_eq!(rt.state.chat.session_notice.as_deref(), Some("Invite only"));
    let [x, y, w, h] = rt.find_by_role("link", "#COFFEE").unwrap().rect;
    rt.pointer_down(x + w / 2., y + h / 2.);
    rt.pointer_up(x + w / 2., y + h / 2.);
    wait_for(&mut rt, |s| s.chat.active == Some(4) && !s.chat.loading);
    visit_room(&mut rt, 3);
    assert_eq!(rt.state.draft.text, "still writing");
    rt.update(|_, tx| tx.focus("text-83", true));
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    wait_for(&mut rt, |s| s.chat.active == Some(7));
    assert!(rt.take_url_requests().is_empty());
}

#[test]
#[ignore = "web/e2e/activity.mjs compares several previews in one message"]
fn message_previews() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 980.));
    let cards = |rt: &Runtime<Window>| {
        rt.elements()
            .into_iter()
            .filter(|e| {
                !e.exiting
                    && e.role == "link"
                    && e.key.as_deref().is_some_and(|k| k.starts_with("card-84-"))
            })
            .collect::<Vec<_>>()
    };
    let links = |rt: &Runtime<Window>| {
        cards(rt)
            .into_iter()
            .map(|e| e.label.unwrap())
            .collect::<Vec<_>>()
    };
    let expected: Vec<String> = serde_json::from_value(web["links"].clone()).unwrap();
    assert_eq!(expected.len(), 4);
    wait_until(&mut rt, |rt| {
        rt.find("card-image-84-1").is_some()
            && rt.find("card-image-84-4").is_some()
            && rt.find("card-84-3").is_some()
    });
    assert_eq!(links(&rt), &expected[1..]);
    assert!(rt.find("card-83-0").is_none());
    assert!(rt.find("card-83-1").is_some());
    rt.wheel_event(rune::WheelEvent::new(0., 240.).at(820., 500.));
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    assert!(rt.state.away);
    let before = line_offset(&rt, 70);
    advance_fixture();
    wait_until(&mut rt, |rt| rt.find("card-84-0").is_some());
    rt.settle_all();
    rt.frame(0.016);
    assert!((line_offset(&rt, 70) - before).abs() <= 1.);
    rt.update(|_, tx| tx.scroll_to_bottom_instant("timeline"));
    rt.frame(0.016);
    for view in measured_cases(&web["views"], &[1280, 320], |v| {
        v["width"].as_u64().unwrap()
    }) {
        let width = view["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 980.), 1.);
        settled(&mut rt);
        assert_eq!(links(&rt), expected);
        let [left, top, _, height] = rt
            .elements()
            .into_iter()
            .find(|e| e.key.as_deref() == Some("text-84"))
            .unwrap()
            .rect;
        assert_eq!(items(&view["boxes"]).len(), expected.len());
        for (card, rect) in cards(&rt).iter().zip(items(&view["boxes"])) {
            let [x, y, w, h] = card.rect;
            let actual = [x - left, y - top - height, w, h];
            let browser: [f32; 4] = serde_json::from_value(rect.clone()).unwrap();
            assert!(
                actual
                    .iter()
                    .zip(browser)
                    .all(|(a, b)| (a - b).abs() <= 1.1),
                "{width}px {:?}: Rune {actual:?}, Chromium {browser:?}",
                card.label
            );
        }
    }
    rt.update(|_, tx| tx.focus("card-84-0", true));
    rt.frame(0.016);
    for (i, index) in [0, 1, 3, 4].into_iter().enumerate() {
        let key = format!("card-84-{index}");
        if i > 0 {
            rt.key(Key::Tab.into());
            rt.frame(0.016);
        }
        assert_focused(&rt, &key);
        rt.key(Key::Tab.into());
        rt.frame(0.016);
        let trigger = format!("preview-84-{index}-trigger");
        assert_focused(&rt, &trigger);
        rt.key(Key::Enter.into());
        settled(&mut rt);
        assert!(rt.find(&format!("preview-84-{index}-menu")).is_some());
        let action = rt
            .elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some("preview-action-Site"))
            .unwrap();
        assert_eq!(action.label.as_deref(), web["actions"][i].as_str());
        rt.key(Key::Escape.into());
        settled(&mut rt);
        assert_focused(&rt, &trigger);
    }
    for (i, index) in [1, 4].into_iter().enumerate() {
        let key = format!("card-84-{index}");
        rt.update(|_, tx| tx.focus(&key, true));
        rt.frame(0.016);
        rt.key(Key::Enter.into());
        rt.frame(0.016);
        let viewer = rt.state.viewer.as_ref().unwrap();
        assert_eq!(viewer.info.label, web["viewers"][i]);
        assert_eq!(viewer.link, expected[1 + 2 * i]);
        rt.key(Key::Escape.into());
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        assert!(rt.state.viewer.is_none());
        assert_focused(&rt, &key);
    }
    click(&mut rt, "preview-84-3-trigger");
    click(&mut rt, "preview-action-Site");
    wait_until(&mut rt, |rt| rt.find("card-84-3").is_none());
    assert_eq!(
        links(&rt),
        [&expected[0], &expected[1], &expected[3]].map(String::as_str)
    );
    click(&mut rt, "undo-preview");
    wait_until(&mut rt, |rt| rt.find("card-84-3").is_some());
    assert_eq!(links(&rt), expected);
}

#[test]
#[ignore = "web/e2e/activity.mjs compares link preview bounds"]
fn preview_bounds() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 1400.));
    wait_until(&mut rt, |rt| {
        (81..=83).all(|id| rt.find(&format!("card-image-{id}-0")).is_some())
            && rt.find("card-84-0").is_some()
    });
    let cases = [1280, 320]
        .into_iter()
        .flat_map(|width| (0..layout::SIZES.len() as u64).map(move |size| (width, size)))
        .collect::<Vec<_>>();
    for view in measured_cases(&web, &cases, |v| {
        (v["width"].as_u64().unwrap(), v["size"].as_u64().unwrap())
    }) {
        let width = view["width"].as_f64().unwrap() as f32;
        rt.set_viewport((width, 1400.), 1.);
        rt.frame(0.016);
        choose_size(&mut rt, view["size"].as_u64().unwrap());
        let elements = rt.elements();
        let find = |key: &str| {
            elements
                .iter()
                .find(|e| !e.exiting && e.key.as_deref() == Some(key))
                .unwrap_or_else(|| panic!("missing {key}"))
        };
        let cards = items(&view["cards"]);
        assert_eq!(cards.len(), 4);
        for (id, expected) in (81..=84).zip(cards) {
            let card = find(&format!("card-{id}-0"));
            let [left, top, available, ..] = find(&format!("body-{id}")).rect;
            assert!(card.rect[0] + card.rect[2] <= left + available + 1.);
            let compare = |rect: [f32; 4], web: &Value| {
                let [x, y, w, h] = rect;
                let actual = [x - left, y - top, w, h];
                let browser: [f32; 4] = serde_json::from_value(web.clone()).unwrap();
                assert!(
                    actual
                        .iter()
                        .zip(browser)
                        .all(|(a, b)| (a - b).abs() <= 1.1),
                    "{width}px card {id}: Rune {actual:?}, Chromium {browser:?}"
                );
            };
            compare(card.rect, &expected["box"]);
            if !expected["image"].is_null() {
                compare(find(&format!("card-image-{id}-0")).rect, &expected["image"]);
            }
            let fields: Vec<_> = elements
                .iter()
                .filter(|e| !e.exiting && e.path.starts_with(&card.path) && e.text_size.is_some())
                .collect();
            assert_eq!(fields.len(), items(&expected["fields"]).len());
            for (field, web) in fields.iter().zip(items(&expected["fields"])) {
                compare(field.rect, &web["box"]);
                let [w, h] = field.text_size.unwrap();
                assert!(w <= field.rect[2] + 1. && h <= field.rect[3] + 1.);
                let leading = field.text_style.as_ref().unwrap().line_height;
                let [x, y, field_width, height] = field.rect;
                let mut painted = std::collections::BTreeSet::new();
                for glyph in rt.instances().iter().filter(|p| rune::compose::is_glyph(p)) {
                    let [gx, gy, gw, gh] = glyph.rect;
                    let center = gy + gh / 2. - y;
                    if gx + gw / 2. >= left && (0.0..height).contains(&center) {
                        assert!(
                            gx >= x - 2.
                                && gx + gw <= x + field_width + 2.
                                && gx + gw <= card.rect[0] + card.rect[2]
                                && gx + gw <= left + available,
                            "{width}px glyph outside {id}: {:?} vs {:?} in {:?}, body ends at {}",
                            glyph.rect,
                            field.rect,
                            card.rect,
                            left + available
                        );
                        painted.insert((center / leading) as usize);
                    }
                }
                assert_eq!(painted.len(), web["lines"].as_u64().unwrap() as usize);
                assert_eq!(field.text_cut, painted.len() > 1);
            }
        }
    }
    choose_size(&mut rt, layout::DEFAULT_SIZE);
}

#[test]
#[ignore = "web/e2e/activity.mjs checks preview and inline link activation"]
fn activate_links() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let expected: Vec<String> = serde_json::from_value(web["opened"].clone()).unwrap();
    assert_eq!(expected.len(), 6);
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("card-84-0").is_some());
    rt.settle_all();
    rt.frame(0.016);
    let inline = |rt: &Runtime<Window>| {
        rt.elements()
            .into_iter()
            .find(|e| {
                e.role == "link" && e.text.as_deref() == Some("HtTpS://example.invalid:8443/Path")
            })
            .unwrap()
    };
    let node = |rt: &Runtime<Window>, key: &str| {
        rt.elements()
            .into_iter()
            .find(|e| !e.exiting && e.key.as_deref() == Some(key))
            .unwrap()
    };
    let underline = |rt: &Runtime<Window>, key: &str, thickness: f32| {
        let [left, top, width, height] = node(rt, key).rect;
        let ink = blue().premul_srgb(1.);
        let lines: Vec<_> = rt
            .instances()
            .iter()
            .filter(|p| {
                let [x, y, w, h] = p.rect;
                x >= left - 1.
                    && x < left + width
                    && y >= top
                    && y < top + height
                    && w > 8.
                    && h <= 4.
                    && p.params[1] == 0.
                    && p.fill.iter().zip(ink).all(|(a, b)| (a - b).abs() < 0.003)
            })
            .map(|p| p.rect)
            .collect();
        if thickness == 0. {
            assert!(lines.is_empty(), "unexpected {key} underline {lines:?}");
        } else {
            assert_eq!(
                lines.len(),
                1,
                "{key} underline missing or duplicated {lines:?}"
            );
            assert_eq!(lines[0][3], thickness, "{key} thickness");
        }
    };
    let hover = |rt: &mut Runtime<Window>, (x, y)| {
        rt.pointer_move(x, y);
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
    };
    underline(&rt, "text-84", web["resting"].as_f64().unwrap() as f32);
    let [x, y, w, h] = inline(&rt).rect;
    hover(&mut rt, (x + w / 2., y + h / 2.));
    underline(&rt, "text-84", web["hover"].as_f64().unwrap() as f32);
    underline(&rt, "card-title-84-0", 0.);
    let card = rt.find("card-84-0").unwrap();
    hover(&mut rt, card);
    underline(&rt, "text-84", web["resting"].as_f64().unwrap() as f32);
    underline(
        &rt,
        "card-title-84-0",
        web["titleHover"].as_f64().unwrap() as f32,
    );
    compare_ink(
        node(&rt, "card-84-0").effective_fill.unwrap(),
        &web["surface"]["fill"],
        "preview hover",
    );
    let middle = |rt: &mut Runtime<Window>, key| {
        let (mut x, y) = rt.find(key).unwrap();
        if key == "text-84" {
            let [left, _, width, _] = rt
                .elements()
                .into_iter()
                .find(|e| e.key.as_deref() == Some(key))
                .unwrap()
                .rect;
            x = (1..width as usize)
                .map(|i| left + i as f32)
                .find(|&x| rt.text_offset_at(key, x, y) == Some(10))
                .unwrap();
        }
        rt.pointer_move(x, y);
        rt.frame(0.016);
        rt.button_down(x, y, rune::PointerButton::Middle);
        rt.button_up(x, y, rune::PointerButton::Middle);
        rt.frame(0.016);
    };
    middle(&mut rt, "preview-84-0-trigger");
    assert!(
        rt.take_url_requests().is_empty(),
        "options opened the preview"
    );
    middle(&mut rt, "card-84-0");
    assert_eq!(
        rt.take_url_requests(),
        expected[0..1],
        "middle click on card"
    );
    click(&mut rt, "card-84-0");
    assert_eq!(
        rt.take_url_requests(),
        expected[1..2],
        "primary click on card"
    );
    rt.update(|_, tx| tx.focus("card-84-0", true));
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert_eq!(rt.take_url_requests(), expected[2..3], "Enter on card");
    middle(&mut rt, "text-84");
    assert_eq!(
        rt.take_url_requests(),
        expected[3..4],
        "middle click on inline link"
    );
    let [x, y, w, h] = inline(&rt).rect;
    rt.pointer_down(x + w / 2., y + h / 2.);
    rt.pointer_up(x + w / 2., y + h / 2.);
    rt.frame(0.016);
    assert_eq!(
        rt.take_url_requests(),
        expected[4..5],
        "primary click on inline link"
    );
    hover(&mut rt, (x + w / 2., y + h / 2.));
    rt.update(|_, tx| tx.focus("text-84", true));
    rt.frame(0.016);
    rt.key(Key::Enter.into());
    rt.frame(0.016);
    assert_eq!(
        rt.take_url_requests(),
        expected[5..],
        "Enter on inline link"
    );
    for key in ["inlineFocus", "cardFocus"] {
        rt.key(Key::Text(" ".into()).into());
        rt.frame(0.016);
        assert!(rt.take_url_requests().is_empty(), "Space activated {key}");
        let element = rt
            .elements()
            .into_iter()
            .find(|e| e.focused && e.role == "link")
            .expect("focused link");
        assert_eq!(element.focus_visible, web[key][0]);
        let ink = ring().premul_srgb(1.);
        let [left, top, width, height] = element.rect;
        let stroke = web[key][1].as_f64().unwrap() as f32;
        let gap = web[key][2].as_f64().unwrap() as f32;
        let em = node(&rt, "text-84").text_style.unwrap().size;
        let pad = gap + stroke;
        assert!(
            rt.instances().iter().any(|paint| {
                let [x, y, w, h] = paint.rect;
                (x - left + pad).abs() <= 1.
                    && (w - width - 2. * pad).abs() <= 1.
                    && if key == "inlineFocus" {
                        let leading = (height - em) / 2.;
                        y <= top + leading && y + h >= top + height - leading
                    } else {
                        (y - top + pad).abs() <= 1. && (h - height - 2. * pad).abs() <= 1.
                    }
                    && paint.params[0] == stroke
                    && paint
                        .border
                        .iter()
                        .zip(ink)
                        .all(|(a, b)| (a - b).abs() < 0.003)
            }),
            "missing {key} ring"
        );
        if key == "inlineFocus" {
            assert_eq!(element.path, inline(&rt).path);
            rt.key(Key::Tab.into());
            rt.frame(0.016);
        } else {
            assert_eq!(element.key.as_deref(), Some("card-84-0"));
        }
    }
    assert_eq!(rt.scroll_at_bottom("timeline"), Some(true));
    rt.key(KeyEvent {
        key: Key::Text(" ".into()),
        mods: rune::Mods {
            shift: true,
            ..Default::default()
        },
    });
    rt.frame(0.016);
    rt.settle_all();
    rt.frame(0.016);
    assert_eq!(
        rt.scroll_at_bottom("timeline"),
        Some(false),
        "Shift+Space should scroll"
    );
    assert!(rt.take_url_requests().is_empty());
    rt.update(|_, tx| tx.scroll_to_bottom_instant("timeline"));
    rt.frame(0.016);
    let [x, y, _, h] = node(&rt, "preview-84-0-trigger").rect;
    let (x, y) = (x - 4., y + h / 2.);
    hover(&mut rt, (x, y));
    underline(&rt, "card-title-84-0", 0.);
    rt.button_down(x, y, rune::PointerButton::Middle);
    rt.button_up(x, y, rune::PointerButton::Middle);
    rt.frame(0.016);
    assert!(
        rt.take_url_requests().is_empty(),
        "options edge opened the preview"
    );
    rt.pointer_down(x, y);
    rt.pointer_up(x, y);
    rt.frame(0.016);
    assert!(
        rt.find("preview-84-0-menu").is_some(),
        "options edge missed menu"
    );
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    rt.secondary_down(x, y);
    rt.secondary_up(x, y);
    rt.frame(0.016);
    assert!(
        rt.find("preview-84-0-menu").is_some(),
        "secondary click on options"
    );
    rt.key(Key::Escape.into());
    rt.frame(0.016);
    let url = rt.state.chat.lines.last().unwrap().text.clone();
    rt.update(|s, tx| s.preview(3, &url, tx));
    rt.frame(0.016);
    click(&mut rt, "open-url");
    assert_eq!(
        rt.take_url_requests(),
        expected[0..1],
        "mixed case link in drawer"
    );
    rt.update(|s, _| s.form.set("url", "mailto:example@example.invalid"));
    rt.frame(0.016);
    click(&mut rt, "open-url");
    assert!(rt.take_url_requests().is_empty(), "only browser links");
}

#[test]
#[ignore = "web/e2e/activity.mjs opens setup help from a local preset"]
fn setup_link() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| rt.find("msg-84").is_some());
    click(&mut rt, "add-network");
    settled(&mut rt);
    rt.key(picker_event("Meta+ArrowDown"));
    rt.frame(0.016);
    click(&mut rt, "preset-1");
    rt.settle_all();
    rt.frame(0.016);
    let help = rt
        .elements()
        .into_iter()
        .find(|e| e.key.as_deref() == Some("help-token-IRCKEY"))
        .unwrap();
    assert_eq!(help.text.as_deref(), web["text"].as_str());
    let [left, top, width, height] = help.rect;
    let y = top + height / 2.;
    let x = (1..width as usize)
        .map(|i| left + i as f32)
        .find(|&x| rt.text_offset_at("help-token-IRCKEY", x, y) == Some(15))
        .unwrap();
    rt.pointer_down(x, y);
    rt.pointer_up(x, y);
    rt.frame(0.016);
    assert_eq!(
        json!(rt.take_url_requests()),
        json!([web["link"]]),
        "setup help link"
    );
}

#[test]
#[ignore = "web/e2e/activity.mjs opens every Jump to action"]
fn jump_actions() {
    let web: Value = serde_json::from_str(&env::var("BLABBRR__ACTIVITY").unwrap()).unwrap();
    let mut rt = focused_window((1280., 800.));
    wait_until(&mut rt, |rt| {
        rt.find("msg-84").is_some() && rt.find("people-panel").is_some()
    });
    let options = |rt: &Runtime<Window>| {
        rt.elements()
            .into_iter()
            .filter(|e| !e.exiting && e.role == "option")
            .collect::<Vec<_>>()
    };
    let activate = |rt: &mut Runtime<Window>, key: &str| {
        let choices = options(rt);
        let row = choices
            .iter()
            .position(|c| c.key.as_deref() == Some(key))
            .unwrap_or_else(|| panic!("missing {key}"));
        let title = choices[row].label.clone().unwrap();
        rt.key(Key::Home.into());
        for _ in 0..row {
            rt.key(Key::Down.into());
        }
        rt.frame(0.016);
        assert!(
            options(rt)
                .iter()
                .any(|e| e.item_selected && e.key.as_deref() == Some(key)),
            "select {key}"
        );
        rt.key(Key::Enter.into());
        rt.frame(0.016);
        rt.settle_all();
        rt.frame(0.016);
        title
    };
    let mut remaining = items(&web["keys"]).to_vec();
    remaining.push(json!("history"));
    for (index, action) in items(&web["actions"]).iter().enumerate() {
        let key = string(&action["key"]);
        let query = string(&action["query"]);
        let at = remaining
            .iter()
            .position(|item| item == key)
            .expect("duplicate or unexpected Jump to action");
        remaining.remove(at);
        rt.key(Key::Command('k').into());
        rt.frame(0.016);
        if index == 0 {
            let keys: Vec<_> = options(&rt)
                .into_iter()
                .map(|row| row.key.unwrap())
                .collect();
            assert_eq!(json!(keys), web["keys"], "Jump to inventory");
        }
        if key == "history" {
            replace_input(&mut rt, "filter", query);
        }
        if key == "markall" {
            assert_eq!(rt.state.chat.sidebar.unread, [4]);
        }
        assert_eq!(activate(&mut rt, key), action["title"], "{key}");
        let current = string(&action["current"]);
        let elements = rt.elements();
        let selected = |prefix: &str| {
            elements
                .iter()
                .filter(|e| {
                    !e.exiting
                        && e.item_selected
                        && e.key.as_deref().is_some_and(|k| k.starts_with(prefix))
                })
                .map(|e| e.label.as_deref().unwrap())
                .collect::<Vec<_>>()
        };
        match key {
            "search" | "mentions" | "history" | "bookmarks" => {
                assert_eq!(rt.state.screen, Screen::Search);
                assert_eq!(rt.state.form.get("filter"), query);
                let scope = elements
                    .iter()
                    .find(|e| !e.exiting && e.item_selected && e.role == "radio")
                    .unwrap();
                assert_eq!(scope.label.as_deref(), Some(current), "{key}");
            }
            "modes" => assert_eq!(rt.state.screen, Screen::Modes(3)),
            "add" => assert_eq!(rt.state.screen, Screen::Add),
            "appearance" => assert_eq!(rt.state.screen, Screen::Themes),
            "channels" | "people" => {
                assert_eq!(rt.state.screen, Screen::None);
                assert!(
                    rt.find(if key == "channels" {
                        "sidebar"
                    } else {
                        "people-panel"
                    })
                    .is_none(),
                    "{key}"
                );
            }
            "shortcuts" => assert_eq!(rt.state.screen, Screen::Shortcuts),
            "quiet" => assert_eq!(rt.state.screen, Screen::Quiet(None)),
            "markall" => {
                wait_for(&mut rt, |s| s.chat.sidebar.unread.is_empty());
                assert_eq!(rt.state.screen, Screen::None);
                assert_eq!(rt.state.chat.channel().unwrap().name, current);
            }
            "goto-4" | "unread" => {
                if key == "unread" {
                    assert!(
                        elements
                            .iter()
                            .any(|e| e.text.as_deref() == Some("No other unread conversations."))
                    );
                }
                assert_eq!(rt.state.screen, Screen::None);
                assert_eq!(rt.state.chat.channel().unwrap().name, current);
            }
            _ => {
                assert_eq!(rt.state.screen, Screen::Settings);
                assert_eq!(
                    selected("section-"),
                    [current],
                    "Settings destination for {key}"
                );
            }
        }
        if rt.state.screen != Screen::None {
            rt.key(Key::Escape.into());
            rt.frame(0.016);
            assert_eq!(rt.state.screen, Screen::None, "close {key}");
        }
    }
    assert!(
        remaining.is_empty(),
        "unvisited Jump to actions: {remaining:?}"
    );
    rt.set_viewport((390., 800.), 1.);
    rt.frame(0.016);
    for action in measured_cases(
        &web["narrow"],
        &[json!("settings"), json!("status")],
        |case| case["key"].clone(),
    ) {
        let key = string(&action["key"]);
        rt.key(Key::Command('k').into());
        rt.frame(0.016);
        activate(&mut rt, key);
        assert_eq!(rt.state.screen, Screen::Settings);
        let heading = rt
            .elements()
            .into_iter()
            .find(|e| e.key.as_deref() == Some("panel-title") && !e.exiting)
            .unwrap();
        assert_eq!(
            heading.text.as_deref(),
            action["title"].as_str(),
            "{key} at 390"
        );
        assert_eq!(rt.find("sections").is_some(), key == "status");
        rt.key(Key::Escape.into());
        rt.frame(0.016);
    }
}
