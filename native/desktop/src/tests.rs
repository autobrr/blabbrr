use super::*;
use rune::{Env, Runtime};
use std::time::{Duration, Instant};

fn wait_for(rt: &mut Runtime<Window>, condition: impl Fn(&Window) -> bool) {
    let until = Instant::now() + Duration::from_secs(12);
    loop {
        rt.frame(1.0 / 60.0);
        if condition(&rt.state) {
            return;
        }
        assert!(
            Instant::now() < until,
            "demo timed out, {:?}, {} rows, loading {}, history failed {}",
            rt.state.chat.link,
            rt.state.chat.lines.len(),
            rt.state.chat.loading,
            rt.state.chat.history_failed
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
    let mut rt = app().headless_runtime((1040.0, 760.0), Env::new(true, 1.0));
    wait_for(&mut rt, |s| s.chat.lines.len() >= 100);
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
        s.chat.pending.is_none()
            && s.chat
                .lines
                .iter()
                .any(|m| m.id > previous && m.text == "Hei 🦀 世界")
    });
    assert!(rt.state.draft.text.is_empty());

    let rows = visible(&rt);
    assert!(rows.len() > 5);
    rt.pointer_down(423.0, rows[1].1);
    rt.pointer_move(505.0, rows[3].1);
    rt.pointer_up(505.0, rows[3].1);
    rt.frame(0.016);
    let copied = rt.selected_text().expect("drag selects a transcript");
    assert!(copied.lines().count() >= 3, "{copied:?}");

    rt.key(KeyEvent {
        key: Key::Command('c'),
        mods: rune::Mods {
            cmd: true,
            ..Default::default()
        },
    });
    rt.frame(0.016);
    let write = rt.take_copy_request().expect("copy the transcript");
    assert_eq!(write.content().text(), copied);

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
    let unseen = rt.state.unseen;
    wait_for(&mut rt, |s| s.unseen > unseen);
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
    rt.click("jump");
    wait_for(&mut rt, |s| !s.away);
    assert_eq!(rt.scroll_at_bottom("timeline"), Some(true));
    assert_eq!(rt.state.unseen, 0);
}
