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
        ..Default::default()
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
            reply: None,
        });
        for step in order {
            match step {
                0 => chat.apply(Event::History {
                    generation: chat.generation,
                    page: Some(Page {
                        messages: vec![line(4), line(7)],
                        has_older: true,
                        has_newer: false,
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
                    opened: None,
                    note: None,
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
            has_newer: false,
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
            has_newer: false,
        }),
    });
    assert_eq!(chat.lines.iter().map(|m| m.id).collect::<Vec<_>>(), [10]);
}

#[test]
fn live_messages_do_not_bridge_a_history_gap() {
    let mut chat = Chat::default();
    chat.jump(3, Some(7));
    chat.apply(Event::History {
        generation: chat.generation,
        page: Some(Page {
            messages: vec![line(7)],
            has_older: true,
            has_newer: true,
        }),
    });
    chat.apply(Event::Incoming(line(20)));
    assert_eq!(chat.lines.iter().map(|m| m.id).collect::<Vec<_>>(), [7]);
    chat.cursor = Cursor::After(7);
    chat.loading = true;
    chat.apply(Event::Incoming(line(22)));
    chat.apply(Event::History {
        generation: chat.generation,
        page: Some(Page {
            messages: vec![line(10), line(20)],
            has_older: false,
            has_newer: false,
        }),
    });
    chat.apply(Event::Incoming(line(20)));
    assert_eq!(
        chat.lines.iter().map(|m| m.id).collect::<Vec<_>>(),
        [7, 10, 20, 22]
    );
    assert!(chat.has_older);
    assert!(!chat.has_newer);
}

#[test]
fn networks_queries_and_read_receipts_keep_their_own_state() {
    let mut chat = Chat::default();
    chat.apply(Event::Online(serde_json::from_value(serde_json::json!({
        "head":6,"networks":[{"id":1,"name":"North"},{"id":2,"name":"South"}],
        "buffers":[{"id":1,"network":1,"kind":"server"},{"id":3,"network":2,"kind":"query","name":"bitowl"}]
    })).unwrap()));
    assert_eq!(chat.active, Some(3));
    chat.apply(Event::Order(vec![2, 1]));
    assert_eq!(chat.networks[0].name, "South");
    chat.apply(Event::Incoming(line(7)));
    chat.apply(Event::Incoming(line(7)));
    assert_eq!(chat.channel().unwrap().mentions, 1);
    chat.apply(Event::Read(Read {
        buffer: 3,
        read_up_to: 7,
        mentions: 0,
        unread: 0,
    }));
    chat.apply(Event::Read(Read {
        buffer: 3,
        read_up_to: 6,
        mentions: 1,
        unread: 1,
    }));
    assert_eq!(chat.channel().unwrap().mentions, 0);
    let mut updated = line(7);
    updated.text = "revised".into();
    chat.apply(Event::Revised(3, vec![updated]));
    assert_eq!(chat.lines[0].text, "revised");
    chat.apply(Event::Removed(2));
    assert_eq!(chat.active, Some(1));
    assert!(chat.lines.is_empty());
}
