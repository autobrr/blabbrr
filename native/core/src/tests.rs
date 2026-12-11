use super::*;

fn line(id: u64) -> Message {
    Message {
        id,
        buffer: 3,
        ts: 0,
        nick: "bitowl".into(),
        text: format!("Line {id}"),
        kind: "message".into(),
        client_tag: Some(format!("test-{id}")),
        highlight: false,
    }
}

#[test]
fn history_live_events_and_send_confirmations_converge_in_any_order() {
    for order in [
        [0, 1, 2],
        [0, 2, 1],
        [1, 0, 2],
        [1, 2, 0],
        [2, 0, 1],
        [2, 1, 0],
    ] {
        let mut chat = Chat::default();
        chat.open(3);
        chat.pending = Some(Pending {
            room: 3,
            text: "Line 7".into(),
            tag: "test-7".into(),
            failed: false,
        });
        for step in order {
            match step {
                0 => chat.apply(Event::History {
                    generation: chat.generation,
                    page: Some(Page {
                        messages: vec![line(4), line(7)],
                        has_older: true,
                    }),
                }),
                1 => {
                    chat.apply(Event::Incoming(line(7)));
                    chat.apply(Event::Incoming(line(10)));
                }
                _ => chat.apply(Event::Sent {
                    tag: "test-7".into(),
                    messages: vec![line(7)],
                    partial: false,
                }),
            }
        }
        assert_eq!(
            chat.lines.iter().map(|m| m.id).collect::<Vec<_>>(),
            [4, 7, 10],
            "{order:?}"
        );
        assert!(chat.pending.is_none());
    }
}

#[test]
fn a_late_page_cannot_replace_history_after_switching_channels_or_resetting() {
    let mut chat = Chat::default();
    chat.open(3);
    let stale = chat.generation;
    chat.open(2);
    chat.apply(Event::Incoming(line(1)));
    chat.apply(Event::History {
        generation: stale,
        page: Some(Page {
            messages: vec![line(2)],
            has_older: true,
        }),
    });
    assert!(chat.lines.is_empty());
    chat.open(3);
    let older = chat.generation;
    chat.apply(Event::Incoming(line(4)));
    chat.apply(Event::Reset);
    chat.apply(Event::Incoming(line(10)));
    chat.apply(Event::History {
        generation: older,
        page: Some(Page {
            messages: vec![line(3)],
            has_older: false,
        }),
    });
    assert_eq!(chat.lines.iter().map(|m| m.id).collect::<Vec<_>>(), [10]);
}
