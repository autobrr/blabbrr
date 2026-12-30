use super::*;

mod samples;

fn line(id: u64) -> Value {
    json!({"id":id,"buffer":3,"ts":0,"nick":"bitowl","text":format!("Line {id}"),"kind":"message","highlight":true})
}

fn snapshot(head: u64) -> Value {
    json!({"head":head,"networks":[
        {"id":1,"name":"North","nick":"fox","phase":"ready","revision":1},
        {"id":2,"name":"South","nick":"fox","phase":"ready","revision":1}],
        "buffers":[
        {"id":1,"network":1,"kind":"server","name":"North","readUpTo":0,"newest":0,"unread":0,"mentions":0},
        {"id":3,"network":2,"kind":"query","name":"bitowl","readUpTo":0,"newest":0,"unread":0,"mentions":0}]})
}
fn page(messages: Vec<Value>, head: u64, newer: bool) -> Value {
    json!({"head":head,"messages":messages,"hasOlder":true,"hasNewer":newer})
}

fn waiting<'a>(events: impl IntoIterator<Item = (&'a str, String)>) -> Inbox {
    let inbox = Inbox::default();
    for (kind, data) in events {
        inbox.push(kind.into(), data);
    }
    inbox
}

impl Chat {
    fn input(&mut self, input: impl Into<Input>) {
        assert!(self.apply(input).is_some(), "{}", self.problem);
    }
    fn http(&mut self, path: &str) -> u64 {
        let i = self
            .effects
            .iter()
            .position(|e| matches!(e,Effect::Http{path:p,..} if p.contains(path)))
            .unwrap_or_else(|| panic!("missing {path}: {:?} {}", self.effects, self.problem));
        let Effect::Http { id, .. } = self.effects.remove(i) else {
            unreachable!()
        };
        id
    }
    fn response(&mut self, id: u64, payload: Value) {
        self.http_result(id, 200, payload);
    }
    fn http_result(&mut self, id: u64, status: i32, payload: Value) -> Changes {
        self.apply(Input::Response {
            id,
            status,
            body: payload.to_string(),
        })
        .unwrap_or_else(|| panic!("{}", self.problem))
    }
    fn stream_id(&self) -> u64 {
        self.effects
            .iter()
            .rev()
            .find_map(|e| match e {
                Effect::Stream { id, .. } => Some(*id),
                _ => None,
            })
            .unwrap()
    }
    fn frame(&mut self, kind: &str, value: Value) -> Changes {
        let id = self.stream_id();
        self.apply(Input::Frames {
            id,
            inbox: waiting([(kind, value.to_string())]),
        })
        .expect("accepted frame")
    }
    fn ids(&self) -> Vec<u64> {
        self.lines.iter().map(|m| m.id).collect()
    }
}

fn connected() -> Chat {
    connected_with(snapshot(6))
}

fn connected_with(initial: Value) -> Chat {
    connected_at(initial, "http://127.0.0.1/")
}

fn connected_at(initial: Value, site: &str) -> Chat {
    let mut chat = Chat {
        model: Some(Model::new(Script::DESKTOP).unwrap()),
        ..Default::default()
    };
    chat.input(json!({"op":"start","preferred":3,"site":site}));
    let me = chat.http("/auth/me");
    chat.response(me, json!({"username":"fox"}));
    chat.frame("snapshot", initial);
    assert_eq!(chat.active, Some(3), "{}", chat.problem);
    chat
}

fn comparing() -> Chat {
    let mut chat = Chat {
        model: Some(Model::new(Script::DESKTOP).unwrap()),
        ..Default::default()
    };
    chat.input(json!({
        "op":"start","preferred":3,"site":"http://127.0.0.1/","build":Build::stamped("1.5.0", "1.2.0"),
    }));
    let me = chat.http("/auth/me");
    chat.response(me, json!({"username":"fox"}));
    chat
}

fn running(version: &str) -> Value {
    json!({"version":version,"minimumClientVersion":"1.0.0","features":[]})
}

#[test]
fn the_margin_is_offered_once_the_server_lists_it() {
    for (features, offered) in [(json!([]), false), (json!(["margin"]), true)] {
        let mut chat = comparing();
        let offers = |chat: &Chat| {
            chat.controls
                .iter()
                .any(|control| control.choices.iter().any(|choice| choice.id == "margin"))
        };
        assert!(!offers(&chat));
        let version = chat.http("/version");
        chat.response(
            version,
            json!({"version":"1.4.0","minimumClientVersion":"1.0.0","features":features}),
        );
        assert_eq!(offers(&chat), offered);
    }
}

fn asks_for(chat: &Chat, wanted: &str) -> bool {
    chat.effects
        .iter()
        .any(|effect| matches!(effect, Effect::Http { path, .. } if path.contains(wanted)))
}

fn streams(chat: &Chat) -> usize {
    chat.effects
        .iter()
        .filter(|effect| matches!(effect, Effect::Stream { .. }))
        .count()
}

#[test]
fn chat_and_push_wait_for_the_version_check() {
    let mut chat = comparing();
    chat.input(json!({"op":"call","id":1,"method":"pushKey","args":[]}));
    assert_eq!(chat.auth, Auth::Checking);
    assert_eq!(streams(&chat), 0);
    assert!(!asks_for(&chat, "/push"));
    let version = chat.http("/version");
    chat.response(version, running("1.4.0"));
    assert_eq!(chat.auth, Auth::Open);
    assert_eq!(streams(&chat), 1);
    assert!(asks_for(&chat, "/push"));
}

#[test]
fn a_push_registration_waits_for_a_sign_in_that_is_under_way() {
    let mut chat = Chat {
        model: Some(Model::new(Script::DESKTOP).unwrap()),
        ..Default::default()
    };
    chat.input(json!({
        "op":"start","preferred":null,"site":"http://127.0.0.1/","build":Build::stamped("1.5.0", "1.2.0"),
    }));
    let me = chat.http("/auth/me");
    chat.http_result(me, 401, json!({"error":"unauthorized"}));
    let setup = chat.http("/check-setup");
    chat.response(setup, json!({"setupRequired":false}));
    chat.input(json!({"op":"authenticate","login":{"username":"fox","password":"hunter22","rememberMe":true}}));
    chat.input(json!({"op":"call","id":1,"method":"pushKey","args":[]}));
    assert!(!asks_for(&chat, "/push"));
    let login = chat.http("/auth/login");
    chat.response(login, json!({"username":"fox"}));
    let version = chat.http("/version");
    chat.response(version, running("1.0.0"));
    assert_eq!(chat.auth, Auth::Outdated);
    assert!(!asks_for(&chat, "/push"));
}

#[test]
fn a_server_found_too_old_after_chat_opened_loses_the_stream() {
    let mut chat = comparing();
    let version = chat.http("/version");
    chat.http_result(version, 0, Value::Null);
    assert_eq!(chat.auth, Auth::Open);
    let hangups = |chat: &Chat| {
        chat.effects
            .iter()
            .filter(|effect| matches!(effect, Effect::Hangup))
            .count()
    };
    assert_eq!((streams(&chat), hangups(&chat)), (1, 0));
    for _ in 0..2 {
        chat.advance_clock(30_500);
        chat.frame("ping", json!({}));
        chat.input(json!({"op":"tick"}));
    }
    let version = chat.http("/version");
    chat.response(version, running("1.0.0"));
    assert_eq!(chat.auth, Auth::Outdated);
    assert_eq!((streams(&chat), hangups(&chat)), (1, 1));
}

#[test]
fn an_older_server_gets_no_stream_and_no_push_registration() {
    let mut chat = comparing();
    chat.input(json!({"op":"call","id":1,"method":"savePushDevice","args":[{}]}));
    let version = chat.http("/version");
    chat.response(version, running("1.0.0"));
    assert_eq!(chat.auth, Auth::Outdated);
    assert_eq!(streams(&chat), 0);
    assert!(!asks_for(&chat, "/push"));
    let panel = chat.outdated.as_ref().unwrap();
    assert_eq!(panel.side, OutdatedSide::Server);
    let message = panel.message.clone();
    assert!(message.starts_with("This server runs 1.0.0."));
    assert!(chat.effects.iter().any(|effect| matches!(effect,
        Effect::Result { id: 1, error: Some(reason), .. } if *reason == message)));

    chat.input(json!({"op":"call","id":2,"method":"dropPushDevice","args":["https://push.test/"]}));
    assert!(asks_for(&chat, "/push/devices"));

    chat.recheck();
    assert!(chat.outdated.as_ref().unwrap().checking);
    let me = chat.http("/auth/me");
    chat.response(me, json!({"username":"fox"}));
    let version = chat.http("/version");
    chat.response(version, running("1.2.0"));
    assert_eq!(chat.auth, Auth::Open);
    assert!(chat.outdated.is_none());
    assert_eq!(streams(&chat), 1);
}

#[test]
fn a_network_change_or_a_visible_window_checks_an_older_server_again() {
    for again in [
        json!({"op":"network"}),
        json!({"op":"visibility","visible":true}),
    ] {
        let mut chat = comparing();
        let version = chat.http("/version");
        chat.response(version, running("1.0.0"));
        chat.input(json!({"op":"visibility","visible":false}));
        assert!(!asks_for(&chat, "/auth/me"));
        chat.input(again);
        assert!(asks_for(&chat, "/auth/me"));
    }
}

#[test]
fn operator_sign_in_does_not_prompt_or_send_over_remote_http() {
    let mut initial = snapshot(6);
    initial["networks"][1]["connection"] = json!("fixture");
    let mut chat = connected_at(initial.clone(), "http://chat.example.invalid/blabbrr/");
    chat.command(3, "/oper");
    assert!(chat.operator.is_none());
    assert!(chat.problem.contains("HTTPS"), "{}", chat.problem);
    chat.sign_in_operator("simop", "fixture");
    assert!(
        !chat
            .effects
            .iter()
            .any(|e| matches!(e, Effect::Http { path, .. } if path.ends_with("/operator")))
    );

    let mut secure = connected_at(initial, "https://chat.example.invalid/blabbrr/");
    secure.command(3, "/oper");
    assert!(secure.operator.is_some(), "{}", secure.problem);
}

#[test]
fn remote_http_refuses_destination_keys_and_grants_before_any_request() {
    let mut initial = snapshot(6);
    let mut photos = json!({
        "name":"Photos","uploadBase":"https://put.test/","readBase":"https://get.test/",
        "version":{"id":"photos","configuration":"a","credential":"b"},
        "service":"chibisafe","credential":"saved","allowed":true
    });
    initial["uploads"] = json!({"services":["chibisafe"],"destinations":[photos]});
    let mut chat = connected_at(initial, "http://chat.example.invalid/blabbrr/");
    chat.http("/messages?");
    photos["apiKey"] = json!("fixture");
    chat.request(1, Call::SaveDestination(photos));
    assert!(chat.effects.iter().any(|e| matches!(e,
        Effect::Result { id: 1, error: Some(reason), .. } if reason.contains("HTTPS before saving")
    )));
    chat.attach(
        3,
        vec![Attachment::Bytes {
            name: "notes.txt".into(),
            bytes: b"notes".to_vec(),
        }],
        None,
    );
    chat.answer_upload(chat.upload.as_ref().unwrap().id, true);
    assert!(
        chat.session_notice
            .as_deref()
            .is_some_and(|text| text.contains("HTTPS before uploading"))
    );
    assert!(
        !chat
            .effects
            .iter()
            .any(|e| matches!(e, Effect::Http { .. }))
    );
}

#[test]
fn a_form_dismissed_by_a_notification_still_reports_a_rejection() {
    let mut chat = connected();
    chat.request(1, Call::Remove(1));
    let request = chat.http("/networks/1");
    let change = chat
        .apply(json!({"op":"notification","room":3,"id":5}))
        .unwrap();
    assert!(change.opened_notification);
    chat.http_result(request, 409, json!({"error":"Network changed"}));
    assert_eq!(chat.session_notice.as_deref(), Some("Network changed"));
}

#[test]
fn a_notification_for_a_new_conversation_waits_for_the_room() {
    let mut chat = connected();
    let tap = chat
        .apply(json!({"op":"notification","room":8,"id":7}))
        .unwrap();
    assert!(!tap.opened_notification);
    assert_eq!(chat.active, Some(3));
    let room = json!({"id":8,"network":2,"kind":"query","name":"reed","readUpTo":0,"newest":7,"unread":1,"mentions":1});
    let change = chat.frame("buffer", room.clone());
    assert!(change.opened_notification);
    assert_eq!(chat.active, Some(8));
    let history = chat.http("around=7");
    chat.read(true, true);
    chat.frame("reset", json!({"head":3000}));
    let mut first = line(7);
    first["buffer"] = json!(8);
    chat.response(history, page(vec![first], 3000, true));
    assert_eq!(chat.flash, Some(7));
    chat.open(3);
    assert!(!chat.frame("buffer", room).opened_notification);
    assert_eq!(chat.active, Some(3));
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
        let mut chat = connected();
        let history = chat.http("/messages?");
        assert!(chat.send("Line 7"));
        let send = chat.http("/messages");
        let mut echo = line(7);
        echo["clientTag"] = json!(chat.pending[0].tag);
        for step in order {
            match step {
                0 => chat.response(history, page(vec![line(4), echo.clone()], 7, false)),
                1 => {
                    chat.frame("message", echo.clone());
                    chat.frame("message", line(10));
                }
                _ => chat.response(send, json!({"messages":[echo],"partial":false})),
            }
        }
        assert_eq!(chat.ids(), [4, 7, 10], "{order:?}");
        assert!(chat.pending.is_empty());
    }
}

#[test]
fn a_late_page_cannot_replace_history_after_switching_channels_or_resetting() {
    let mut chat = connected();
    let stale = chat.http("/messages?");
    chat.open(1);
    chat.response(stale, page(vec![line(3)], 6, false));
    assert!(chat.lines.is_empty());
    chat.open(3);
    chat.jump(3, Some(9));
    let older = chat.http("around=9");
    chat.jump(3, Some(20));
    let newer = chat.http("around=20");
    chat.response(newer, page(vec![line(20)], 20, true));
    chat.response(older, page(vec![line(9)], 9, true));
    assert_eq!(chat.ids(), [20]);
    chat.frame("reset", json!({"head":30}));
    chat.frame("message", line(31));
    assert!(!chat.ids().contains(&9));
}

#[test]
fn scrolling_cancels_only_the_pending_jump_and_keeps_the_loaded_page() {
    let mut chat = connected();
    let latest = chat.http("/messages?");
    chat.response(latest, page(vec![line(100)], 100, false));
    chat.jump(3, Some(7));
    let pending = chat.http("around=7");
    chat.input(json!({"op":"cancelJump","room":3,"id":6}));
    chat.input(json!({"op":"cancelJump","room":1,"id":7}));
    assert!(chat.loading);
    chat.input(json!({"op":"cancelJump","room":3,"id":7}));
    assert!(!chat.loading);
    chat.page_history(true);
    let earlier = chat.http("before=100");
    chat.response(pending, page(vec![line(7)], 100, true));
    assert!(chat.loading);
    chat.response(earlier, page(vec![line(99)], 100, false));
    assert_eq!(chat.ids(), [99, 100]);
    assert!(!chat.has_newer);
    assert!(chat.target.is_none());
}

#[test]
fn one_history_step_stops_at_the_next_page_even_before_the_window_fills() {
    let mut chat = connected();
    let latest = chat.http("/messages?");
    chat.response(latest, page(vec![line(10)], 10, false));
    chat.jump(3, Some(7));
    let around = chat.http("around=7");
    chat.response(around, page(vec![line(7)], 10, true));
    assert!(!chat.full_window);

    for (older, cursor, id) in [(true, "before=7", 6), (false, "after=7", 8)] {
        chat.page_history(older);
        let request = chat.http(cursor);
        chat.page_history(older);
        chat.page_history(!older);
        chat.response(request, page(vec![line(id)], 10, true));
        assert!(!chat.loading);
        assert!(!chat.near_older && !chat.near_newer);
        assert!(!chat.effects.iter().any(
            |effect| matches!(effect, Effect::Http { path, .. } if path.contains("/messages?"))
        ));
    }
    assert_eq!(chat.ids(), [6, 7, 8]);
}

#[test]
fn live_messages_do_not_bridge_a_history_gap() {
    let mut chat = connected();
    chat.jump(3, Some(7));
    let around = chat.http("around=7");
    chat.response(around, page(vec![line(7)], 10, true));
    chat.frame("message", line(20));
    assert_eq!(chat.ids(), [7]);
    chat.near(false, true);
    let after = chat.http("after=7");
    chat.frame("message", line(22));
    chat.response(after, page(vec![line(10), line(20)], 20, false));
    chat.frame("message", line(20));
    assert_eq!(chat.ids(), [7, 10, 20, 22]);
    assert!(!chat.has_newer);
}

#[test]
fn networks_queries_and_read_receipts_keep_their_own_state() {
    let mut chat = connected();
    let history = chat.http("/messages?");
    chat.response(history, page(vec![], 6, false));
    chat.frame("networks-ordered", json!({"networks":[2,1]}));
    assert_eq!(chat.networks[0].name, "South");
    chat.frame("message", line(7));
    chat.frame("message", line(7));
    assert_eq!(chat.channel().unwrap().mentions, 1);
    for (id, count) in [(7, 0), (6, 1)] {
        chat.frame(
            "read",
            json!({"buffer":3,"readUpTo":id,"unread":count,"mentions":count}),
        );
    }
    assert_eq!(chat.channel().unwrap().mentions, 0);
    let mut updated = line(7);
    updated["text"] = json!("revised");
    chat.frame("revised", json!({"buffer":3,"messages":[updated]}));
    assert_eq!(chat.lines[0].text, "revised");
    chat.frame("network-removed", json!({"id":2}));
    assert_eq!(chat.active, Some(1));
    assert!(chat.lines.is_empty());
}

#[test]
fn pending_sends_belong_to_their_room_and_settle_independently() {
    let mut chat = connected();
    chat.http("/messages?");
    assert!(chat.send("first"));
    let first = chat.http("/messages");
    assert!(chat.send("second"));
    let _second = chat.http("/messages");
    assert_eq!(chat.pending.len(), 2);
    let tag = chat.pending[1].tag.clone();
    chat.open(1);
    chat.http("/messages?");
    assert!(chat.pending.is_empty());
    let mut echo = line(7);
    echo["clientTag"] = json!(tag);
    chat.frame("message", echo);
    chat.open(3);
    assert_eq!(chat.pending.len(), 1);
    assert_eq!(chat.pending[0].text, "first");
    chat.http_result(first, 400, json!({"error":"rejected"}));
    assert_eq!(chat.pending[0].nick, "fox");
    assert!(
        matches!(&chat.pending[0].delivery, Delivery::Failed {note,actions} if note=="Not sent: rejected" && actions.len()==3)
    );
    let version = chat.row_version();
    let tag = chat.pending[0].tag.clone();
    chat.retry(&tag);
    assert_eq!(chat.pending[0].tag, tag);
    assert!(chat.row_version() > version);
    assert!(matches!(chat.pending[0].delivery, Delivery::Sending { .. }));
    chat.discard(&tag);
    assert_eq!(chat.pending.len(), 1);
    let retry = chat.http("/messages");
    chat.http_result(retry, 400, json!({"error":"rejected"}));
    chat.discard(&tag);
    assert!(chat.pending.is_empty());
}

#[test]
fn repeated_jump_restarts_the_flash_deadline() {
    let mut chat = connected();
    let request = chat.http("/messages?");
    chat.response(request, page((1..=6).map(line).collect(), 6, false));
    let tick = |chat: &mut Chat, ms: u64| {
        chat.advance_clock(ms);
        chat.input(json!({"op":"tick"}));
    };
    let duration = layout::FLASHMS as u64;
    tick(&mut chat, 0);
    chat.jump(3, Some(3));
    assert!(matches!(
        chat.target.take(),
        Some(Landing {
            id: 3,
            unread: false
        })
    ));
    tick(&mut chat, duration / 2);
    chat.jump(3, Some(3));
    assert!(matches!(
        chat.target.take(),
        Some(Landing {
            id: 3,
            unread: false
        })
    ));
    tick(&mut chat, duration - 1);
    assert_eq!(chat.flash, Some(3), "Repeated jump expired early");
    tick(&mut chat, 1);
    assert_eq!(chat.flash, None, "Repeated jump never expired");
}

#[test]
fn message_ids_after_many_reserved_ranges_stay_exact() {
    const FIRST: u64 = (1 << 52) - 9;
    let mut chat = connected();
    let history = chat.http("/messages?");
    let page_of = |ids: &[u64]| page(ids.iter().copied().map(line).collect(), FIRST + 3, false);
    chat.response(history, page_of(&[FIRST, FIRST + 1, FIRST + 3]));
    chat.frame("message", line(FIRST + 4));
    chat.frame("message", line(FIRST + 4));
    chat.page_history(true);
    let older = chat.http(&format!("before={FIRST}"));
    chat.response(older, page_of(&[FIRST - 2, FIRST - 1]));
    assert_eq!(
        chat.ids(),
        [-2, -1, 0, 1, 3, 4].map(|step| FIRST.strict_add_signed(step))
    );
    chat.frame(
        "read",
        json!({"buffer":3,"readUpTo":FIRST + 4,"unread":0,"mentions":0}),
    );
    chat.frame("message", line(FIRST + 5));
    assert_eq!(chat.channel().unwrap().mentions, 1);
    chat.frame("error", Value::Null);
    chat.advance_clock(1000);
    chat.input(json!({"op":"tick"}));
    let resumed = format!("/api/events?after={}&notifications=1", FIRST + 5);
    assert!(
        chat.effects
            .iter()
            .any(|effect| matches!(effect, Effect::Stream { path, .. } if *path == resumed))
    );
}

#[test]
fn a_second_drop_during_replay_keeps_the_last_delivered_position() {
    let mut chat = connected();
    for (head, cursor) in [(72, 6), (83, 53), (99, 90)] {
        chat.frame("error", Value::Null);
        chat.advance_clock(1000);
        chat.input(json!({"op":"tick"}));
        assert!(chat.effects.iter().any(
            |e| matches!(e,Effect::Stream{path,..} if path==&format!("/api/events?after={cursor}&notifications=1"))
        ));
        chat.frame("snapshot", snapshot(head));
        if head == 72 {
            chat.frame("message", line(53));
        }
        if head == 83 {
            chat.frame("reset", json!({"head":90}));
        }
    }
}

#[test]
fn activity_stops_at_a_new_day_and_replies_keep_styled_links() {
    let mut chat = connected();
    let id = chat.http("/messages?");
    let mut events = Vec::new();
    for (id, time) in [(1, 0), (2, 1), (3, 86400000)] {
        let mut event = line(id);
        event["kind"] = json!("join");
        event["ts"] = json!(time);
        events.push(event);
    }
    let mut message = line(4);
    message["text"] = json!("fox: see https://example.org/a,");
    message["reply"] = json!({"to":1,"nick":"fox","snippet":"question","body":"see https://example.org/a,","certainty":"explicit"});
    message["style"] = json!([{"text":"fox: see ","bold":true},{"text":"https://example.org/a,"}]);
    events.push(message);
    chat.response(id, page(events, 6, false));
    assert_eq!(chat.rows.len(), 3);
    let Some(Activity::Group { text, lines }) = &chat.rows[0].activity else {
        panic!("expected grouped joins")
    };
    assert_eq!(lines.len(), 2);
    assert_eq!(text, "bitowl joined");
    assert!(
        chat.rows[1]
            .day_label
            .as_ref()
            .is_some_and(|day| day.contains("1970"))
    );
    let row = &chat.rows[2];
    assert!(row.lead);
    let actions = row.actions.as_ref().unwrap();
    let reply = actions.context.as_ref().unwrap();
    assert_eq!(reply.to, 1);
    assert_eq!(reply.snippet, "question");
    assert_eq!(reply.hint, "Jump to the message this replies to");
    assert!(matches!(row.links.as_slice(), [TextLink::Url(url)] if url == "https://example.org/a"));
    assert_eq!(row.previews, ["https://example.org/a"]);
    assert_eq!(row.pieces[0].text, "see ");
    assert!(row.pieces[0].look.as_ref().unwrap().bold);
}

#[test]
fn only_relay_candidates_and_existing_relays_get_a_relay_action() {
    let mut chat = connected();
    let id = chat.http("/messages?");
    let mut lines: Vec<_> = (1..=6).map(line).collect();
    lines[1]["text"] = json!("[ivy] hi");
    lines[2]["via"] = json!("bridge");
    lines[3]["text"] = json!("[ivy] hi");
    lines[3]["self"] = json!(true);
    lines[4]["kind"] = json!("notice");
    lines[4]["text"] = json!("[ivy] hi");
    lines[5]["reply"] = json!({"to":1,"nick":"fox","snippet":"a question","certainty":"addressed"});
    chat.response(id, page(lines, 6, false));
    let add = chat.rows[1].relay.as_ref().unwrap();
    assert!(add.enable);
    assert_eq!(add.nick, "bitowl");
    let remove = chat.rows[2].relay.as_ref().unwrap();
    assert!(!remove.enable);
    assert_eq!(remove.nick, "bridge");
    for i in [0, 3, 4, 5] {
        assert!(chat.rows[i].relay.is_none());
    }
    let context = chat.rows[5]
        .actions
        .as_ref()
        .unwrap()
        .context
        .as_ref()
        .unwrap();
    assert_eq!(context.certainty, "addressed");
    assert_eq!(
        context.hint,
        "Probably a reply to this message. Jump to it."
    );
}

#[test]
fn nick_completion_cycles_and_replaces_the_whole_mention_after_emoji() {
    let mut chat = connected();
    let id = chat.http("/messages?");
    let mut next = line(6);
    next["nick"] = json!("bitfox");
    chat.response(id, page(vec![line(5), next], 6, false));
    let first = chat.complete("bi", 2, None, &Value::Null).unwrap();
    assert_eq!(first.text, "bitfox: ");
    let second = chat
        .complete(&first.text, first.before.len(), None, &first.cycle)
        .unwrap();
    assert_eq!(second.text, "bitowl: ");
    let text = "🦀 @itowzzz ok";
    let pos = "🦀 @itow".len();
    let mut cursor = MentionCursor::default();
    let panel = chat.mentions(text, pos, &cursor).unwrap();
    assert_eq!(panel.options.len(), 1);
    let hit = &panel.options[0];
    assert_eq!(hit.nick, "bitowl");
    assert_eq!(hit.activity.as_deref(), Some("talked lately"));
    let matched = hit.highlight.as_ref().unwrap();
    assert_eq!((&*matched.before, &*matched.text), ("b", "itow"));
    let trigger = chat.mention_trigger(text, pos).unwrap();
    assert!(
        chat.mention_key(text, pos, &cursor, "Enter", false)
            .is_none()
    );
    assert!(
        matches!(chat.mention_key(text,pos,&cursor,"Enter",true),Some(MentionAction::Pick{nick}) if nick=="bitowl")
    );
    cursor.dismissed = Some(trigger);
    assert!(chat.mentions(text, pos, &cursor).is_none());
    let mention = chat
        .complete(text, pos, Some("bitowl"), &Value::Null)
        .unwrap();
    assert_eq!(mention.text, "🦀 bitowl ok");
    assert_eq!(mention.before, "🦀 bitowl ");
}

#[test]
fn jump_offers_matching_actions_and_excludes_the_current_room() {
    let chat = connected();
    let palette = chat.palette("", Some((true, None)));
    let all: Vec<_> = palette.choices().collect();
    assert!(all.iter().any(|c| c.target == Destination::Add));
    assert!(all.iter().any(|c| c.target == Destination::Channels));
    assert!(!all.iter().any(|c| c.room == Some(3)
        || c.target == Destination::People
        || c.target == Destination::Modes));
    assert!(all.iter().all(|c| c.room.is_some() == c.network.is_some()));
    assert_eq!(
        chat.palette("stngs", None).choices().next().unwrap().target,
        Destination::Settings
    );
    let palette = chat.palette("dark", None);
    let matches: Vec<_> = palette.choices().collect();
    assert_eq!(matches[0].target, Destination::Themes);
    assert_eq!(matches.last().unwrap().target, Destination::SearchFor);
}

#[test]
fn jump_keeps_the_selected_room_when_a_mention_changes_the_order() {
    let mut chat = connected();
    let mut state = snapshot(6);
    state["buffers"].as_array_mut().unwrap().push(json!({
        "id":4,"network":2,"kind":"channel","name":"#garden","readUpTo":0,"newest":0,"unread":0,"mentions":0
    }));
    chat.frame("snapshot", state);
    let before = chat.palette("", None);
    let first = before.choices().next().unwrap();
    assert_eq!(first.room, Some(1));
    let mut message = line(7);
    message["buffer"] = json!(4);
    chat.frame("message", message);
    let after = chat.palette("", None);
    assert_eq!(after.choices().next().unwrap().room, Some(4));
    assert_eq!(after.choices().next().unwrap().network, Some(2));
    for choice in before.choices() {
        let selected = after.choices().nth(after.selected(&choice.key)).unwrap();
        assert_eq!(selected.key, choice.key);
    }
    assert_eq!(after.selected("missing"), 0);
}

#[test]
fn editor_rejects_a_blank_invite_key() {
    let chat = connected();
    let settings = json!({
        "id":1, "name":"Test", "nick":"reader", "address":"127.0.0.1:6667", "tls":false,
        "account":"", "website":"", "guessedWebsite":"", "connected":true,
        "hasAccountPassword":false, "hasServerPassword":false,
        "inviteRevision":"original", "inviteCommands":[], "invites":[{"id":"c1", "state":"none",
            "template":"Gate join ${secret:irc_key}"}], "inviteSecrets":[]
    });
    let mut draft = chat.initial_network(&settings).unwrap();
    assert_eq!(draft.invite_revision, "original");
    draft.secrets.insert("irc_key".into(), Some("   ".into()));
    let form = chat
        .network_editor("Test", &settings, draft, false)
        .unwrap()
        .form
        .unwrap();
    assert_eq!(
        form.invalid.map(|bad| bad.field),
        Some("secret-irc_key".into())
    );
}

#[test]
fn tracker_list_starts_closed_and_matches_words_across_name_and_network() {
    let chat = connected();
    let list = [
        json!({"id":"pine","name":"Pîne Forest","network":"West Shore"}),
        json!({"id":"hill","name":"Hill","network":"West Shore"}),
    ];
    let trackers = Trackers::new(&list);
    assert!(trackers.picker(&chat, false, "").choices.is_empty());
    assert_eq!(trackers.picker(&chat, true, "pine sho").choices, [0]);
}

#[test]
fn only_a_client_with_the_tracker_list_receives_the_catalog_and_its_wording() {
    let entry = |id: &str, address: &str| json!({"id":id,"name":id,"network":"West Shore","address":address,"tls":true,"fields":[],"announce":[],"bots":[],"chat":[]});
    let catalog = json!({"source":"test","custom":entry("custom", ""),
        "presets":[entry("pine", "irc.pine.example:6697"),entry("hill", "irc.hill.example:6697")]});
    let started = |script: Script| {
        let mut chat = Chat {
            model: Some(Model::new(script).unwrap()),
            ..Default::default()
        };
        chat.input(json!({"op":"start","preferred":null,"site":"http://127.0.0.1/"}));
        let me = chat.http("/auth/me");
        chat.response(me, json!({"username":"fox"}));
        chat.request(1, Call::Presets);
        let presets = chat.http("/presets");
        chat.response(presets, catalog.clone());
        let received = chat
            .effects
            .iter()
            .find_map(|effect| match effect {
                Effect::Result { id: 1, value, .. } => Some(value.clone()),
                _ => None,
            })
            .unwrap();
        let back = chat.soju_panel(None, false).unwrap().back;
        (received, back)
    };
    let (received, back) = started(Script::DESKTOP);
    assert_eq!(received, catalog);
    assert_eq!(back, "Back to the tracker list");
    let (received, back) = started(Script::PHONE);
    assert_eq!(received, json!({"custom":catalog["custom"]}));
    assert_eq!(back, "Back to Add a network");
}

#[test]
fn a_client_with_the_tracker_list_keeps_the_suggested_site_and_invite_examples() {
    let shown = |script: Script| {
        let mut chat = Chat {
            model: Some(Model::new(script).unwrap()),
            ..Default::default()
        };
        chat.input(json!({"op":"start","preferred":null,"site":"http://127.0.0.1/"}));
        let me = chat.http("/auth/me");
        chat.response(me, json!({"username":"fox"}));
        let mut call = |id: u64, call: Call, path: &str, payload: Value| {
            chat.request(id, call);
            let sent = chat.http(path);
            chat.response(sent, payload);
            chat.effects
                .iter()
                .find_map(|effect| match effect {
                    Effect::Result {
                        id: found, value, ..
                    } if *found == id => Some(value.clone()),
                    _ => None,
                })
                .unwrap()
        };
        let settings = call(
            1,
            Call::Network(1),
            "/networks/1",
            json!({"id":1,"name":"Shore","address":"irc.shore.example:6697","tls":true,"nick":"fox","account":"",
                "hasAccountPassword":false,"hasServerPassword":false,"connected":true,"website":"","guessedWebsite":"pine.example"}),
        );
        let login = SojuLogin {
            address: "soju.example:6697".into(),
            username: "fox".into(),
            password: "disposable".into(),
            tls: true,
        };
        let mut setup = call(
            3,
            Call::RetrySoju(1),
            "/soju/moves/plan",
            json!({"network":1,"name":"Shore","address":"irc.shore.example:6697","tls":true,"nick":"fox","username":"fox","realname":"Fox","login":"none",
                "paused":false,"complete":true,"templates":["Gatekeeper enter #pine USERNAME IRCKEY"],"channels":[]}),
        )["draft"]
            .take();
        setup["fields"]["soju-0-channels"] = json!("yes");
        let mut draft = call(
            2,
            Call::ReviewSoju(login, "1".into(), "Shore".into()),
            "/soju/review",
            json!({"token":"t","name":"Shore","address":"irc.shore.example:6697","tls":true,"nick":"fox","username":"fox","realname":"Fox",
                "complete":true,"templates":["Gatekeeper enter #pine USERNAME IRCKEY"],"targets":[{"id":1,"name":"Shore","channels":[]}]}),
        );
        draft["fields"]["direct-stage"] = json!("channels");
        let ask = |request: Value| -> Value {
            let model = chat.model.as_ref().unwrap();
            serde_json::from_str(&model.query_raw(&request.to_string()).unwrap()).unwrap()
        };
        let edit = ask(json!({"kind":"initialNetwork","settings":settings}));
        let editor = ask(
            json!({"kind":"networkEditor","name":"Shore","settings":settings,"draft":edit,"saving":false}),
        );
        let find = |rows: &Value, key: &str| {
            let rows = rows.as_array().unwrap();
            rows.iter().find(|row| row["key"] == key).cloned()
        };
        let website = find(&editor["form"]["fields"], "website").unwrap();
        let direct = ask(json!({"kind":"directMove","draft":draft,"working":false}));
        let examples = find(&direct["controls"], "templates").map(|hint| hint["text"].clone());
        let panel = ask(json!({"kind":"soju","draft":setup,"working":false}));
        let channels = &panel["rows"][0]["sections"][1]["controls"];
        assert_eq!(
            find(channels, "soju-0-templates").map(|hint| hint["text"].clone()),
            examples
        );
        let jump = ask(json!({"kind":"jump","query":"tracker","docking":null}));
        (website, examples, jump.to_string().contains(r#""Add""#))
    };
    let (website, examples, add) = shown(Script::DESKTOP);
    assert_eq!(website["placeholder"], "pine.example");
    assert_eq!(
        website["hint"],
        "Its icon shows beside the network’s name. Leave it empty to use pine.example."
    );
    assert_eq!(
        examples.unwrap(),
        "Invite examples from the matching tracker. Replace the placeholders before sending.\nGatekeeper enter #pine USERNAME IRCKEY"
    );
    assert!(add);
    let (website, examples, add) = shown(Script::PHONE);
    assert_eq!(website["placeholder"], "example.org");
    assert_eq!(examples, None);
    assert!(!add);
}

#[test]
fn setup_drafts_keep_unfilled_parts_and_mask_completed_keys() {
    let chat = connected();
    let preset = json!({"id":"example","name":"Example","tls":true,"chat":["#test"],"address":"irc.example.test:6697","announce":[],
        "fields":[{"name":"invite_command","label":"Invite","secret":true,"required":true,"default":"invite  USERNAME KEY","fill":["USERNAME","KEY"]}]});
    let mut draft = chat.initial_setup(&preset).unwrap();
    draft.fields.insert("field-nick".into(), "fox".into());
    let panel = chat.setup_panel(&draft, false).unwrap();
    assert_eq!(panel.invalid.unwrap().field, "token-KEY");
    draft.fields.insert("token-KEY".into(), "demo".into());
    let panel = chat.setup_panel(&draft, false).unwrap();
    assert!(panel.invalid.is_none());
    let SetupControl::Invite { preview, .. } = &panel.main[1] else {
        panic!("invite")
    };
    assert_eq!(
        preview.iter().map(|s| s.text.as_str()).collect::<String>(),
        "invite  fox ••••••"
    );
    assert_eq!(
        chat.setup_command(&draft, "invite_command").unwrap().value,
        "invite  fox demo"
    );
}

fn in_channel() -> Chat {
    let mut initial = snapshot(6);
    initial["buffers"][1]["kind"] = json!("channel");
    initial["buffers"][1]["name"] = json!("#test");
    connected_with(initial)
}

#[test]
fn history_and_live_messages_have_nicknames_before_the_people_list_arrives() {
    fn names(row: &Row) -> Vec<&str> {
        row.pieces
            .iter()
            .filter_map(|piece| piece.nick.as_ref().map(|nick| nick.name.as_str()))
            .collect()
    }

    let mut chat = in_channel();
    let members = chat.http("/members");
    let history = chat.http("/messages?");
    let mut first = page(vec![line(6)], 6, false);
    first["messages"][0]["text"] = json!("Thanks [MAPLE] and Cedar!");
    first["nicks"] = json!(["Maple"]);
    chat.response(history, first);
    assert_eq!(names(&chat.rows[0]), ["Maple"]);
    assert!(chat.roster.members().is_empty());

    chat.frame(
        "members",
        json!({"buffer":3,"removed":"Maple","added":"Cedar"}),
    );
    let mut next = line(7);
    next["text"] = json!("Hi cedar");
    chat.frame("message", next);
    assert_eq!(names(&chat.rows[0]), ["Cedar"]);
    assert_eq!(names(&chat.rows[1]), ["Cedar"]);
    assert!(chat.roster.members().is_empty());

    chat.response(members, json!({"members":[{"nick":"Maple"}],"may":[]}));
    assert_eq!(names(&chat.rows[1]), ["Cedar"]);
}

#[test]
fn unrelated_network_updates_reuse_the_active_member_list() {
    let mut chat = in_channel();
    let id = chat.http("/members");
    let members: Vec<_> = (0..5000)
        .map(|i| json!({"nick":format!("guest{i}")}))
        .collect();
    chat.response(id, json!({"members":members,"may":[]}));
    let list = chat.people("");
    assert!(list.rows.len() >= 5000);
    chat.frame("networks-ordered", json!({"networks":[2,1]}));
    assert_eq!(chat.networks[0].name, "South");
    assert!(
        std::rc::Rc::ptr_eq(&list, &chat.people("")),
        "rebuilt members on reorder"
    );
    chat.frame(
        "network",
        json!({"id":1,"name":"North","nick":"guest1","phase":"ready","revision":2}),
    );
    assert_eq!(chat.networks[1].nick, "guest1");
    assert!(
        std::rc::Rc::ptr_eq(&list, &chat.people("")),
        "rebuilt members on unrelated nick"
    );
    chat.frame(
        "network",
        json!({"id":2,"name":"South","nick":"fox","phase":"connecting","revision":2}),
    );
    assert_eq!(chat.networks[0].phase, "connecting");
    assert!(
        std::rc::Rc::ptr_eq(&list, &chat.people("")),
        "rebuilt members on status change"
    );
    chat.frame(
        "network",
        json!({"id":2,"name":"South","nick":"guest2","phase":"ready","revision":3}),
    );
    let current = chat.people("");
    assert!(
        current.rows.iter().any(|row| row.key == "member-guest2"
            && matches!(row.content, MemberContent::Member { mine: true, .. })),
        "missed own nick change"
    );
    chat.open(1);
    assert!(chat.people("").rows.is_empty());
    chat.frame(
        "network",
        json!({"id":1,"name":"New North","nick":"guest1","phase":"ready","revision":3}),
    );
    assert_eq!(chat.roster.button.show, "Show the people in New North");
}

#[test]
fn nick_completion_offers_someone_who_joins_in_the_order_of_the_full_list() {
    let mut chat = in_channel();
    let members = chat.http("/members");
    chat.response(
        members,
        json!({"members":[{"nick":"alto","role":"voice"},{"nick":"alex"}],"may":[]}),
    );
    chat.frame(
        "members",
        json!({"buffer":3,"added":"alan","member":{"nick":"alan"}}),
    );
    let mut text = "al".to_owned();
    let mut cycle = Value::Null;
    for expected in ["alto: ", "alan: ", "alex: "] {
        let next = chat.complete(&text, text.len(), None, &cycle).unwrap();
        assert_eq!(next.text, expected);
        (text, cycle) = (next.text, next.cycle);
    }
}

#[test]
fn roster_follows_changes_during_a_read_and_ignores_late_results_after_returning() {
    let mut chat = in_channel();
    let first = chat.http("/members");
    chat.frame("members", json!({"buffer":3}));
    chat.response(first, json!({"members":[{"nick":"old"}],"may":[]}));
    let refresh = chat.http("/members");
    chat.open(1);
    chat.open(3);
    let current = chat.http("/members");
    chat.response(current, json!({"members":[{"nick":"new"}],"may":["voice"]}));
    chat.response(refresh, json!({"members":[{"nick":"old"}],"may":["voice"]}));
    assert_eq!(chat.roster.button.show, "Show the 1 person in #test");
    assert_eq!(chat.roster.members()[0].nick, "new");
    assert!(!chat.member_moves(3, "new").is_empty());
    assert!(chat.member_moves(3, "old").is_empty());
    assert!(
        chat.people("new")
            .rows
            .iter()
            .any(|row| row.key == "member-new")
    );
}

#[test]
fn member_actions_respect_standing_identity_and_available_masks() {
    let mut chat = in_channel();
    let id = chat.http("/members");
    chat.response(
        id,
        json!({"members":[
        {"nick":"fox","role":"op"},{"nick":"Deer","role":"owner"},
        {"nick":"bitowl","account":"owl"}],
        "may":["kick","ban","quiet","op","deop"],
        "byAccount":{"ban":"$a:"}}),
    );
    assert!(chat.member_moves(3, "deer").is_empty());
    assert!(chat.member_moves(3, "FOX").is_empty());
    let options = chat.member_moves(3, "bitowl");
    assert_eq!(
        options
            .iter()
            .flatten()
            .map(|v| v.kind.as_str())
            .collect::<Vec<_>>(),
        ["op", "quiet", "kick", "ban"]
    );
    let mut draft = ModerationDraft {
        action: "ban".into(),
        reach: Some("account".into()),
        ..Default::default()
    };
    let prompt = chat.moderation_prompt(3, "bitowl", &draft).unwrap();
    assert_eq!(prompt.scope.unwrap().mask.as_deref(), Some("$a:owl"));
    assert_eq!(
        prompt.request.unwrap(),
        json!({"kind":"ban","nick":"bitowl","reach":"account","kick":true})
    );
    assert!(chat.moderation_prompt(1, "bitowl", &draft).is_none());
    assert!(chat.moderation_prompt(3, "Deer", &draft).is_none());
    draft.action = "quiet".into();
    assert!(
        chat.moderation_prompt(3, "bitowl", &draft)
            .unwrap()
            .request
            .is_none()
    );
    let filtered = chat.people("OW");
    assert_eq!(filtered.summary, "1 of 3 people");
    assert_eq!(filtered.rows[1].key, "member-bitowl");
    assert_eq!(chat.people("").rows.len(), 6);
}

#[test]
fn moving_over_a_hundred_rooms_limits_history_requests_without_delaying_open() {
    let mut initial = snapshot(6);
    for id in 4..=104 {
        let mut room = initial["buffers"][1].clone();
        room["id"] = json!(id);
        room["name"] = json!(format!("guest{id}"));
        initial["buffers"].as_array_mut().unwrap().push(room);
    }
    let mut chat = connected_with(initial);
    chat.http("/buffers/3/messages?");
    for id in 4..=103 {
        chat.warm(id);
    }
    assert_eq!(chat.active, Some(3));
    let requests = |chat: &Chat| {
        chat.effects
            .iter()
            .filter(
                |effect| matches!(effect, Effect::Http { path, .. } if path.contains("/messages?")),
            )
            .count()
    };
    assert_eq!(requests(&chat), 2);
    let first = chat.http("/buffers/4/messages?");
    chat.response(first, page(vec![], 6, false));
    chat.http("/buffers/103/messages?");
    assert_eq!(requests(&chat), 1);
    chat.open(104);
    chat.http("/buffers/104/messages?");
    assert_eq!(chat.active, Some(104));
}

#[test]
fn warming_a_second_room_loads_history_once_without_selecting_it() {
    let mut chat = connected();
    let first = chat.http("/messages?");
    chat.response(first, page(vec![line(4)], 6, false));
    chat.warm(1);
    let next = chat.http("/buffers/1/messages?");
    chat.warm(1);
    let mut other = line(5);
    other["buffer"] = json!(1);
    chat.response(next, page(vec![other], 6, false));
    assert_eq!(chat.active, Some(3));
    assert_eq!(chat.ids(), [4]);
    chat.open(1);
    assert_eq!(chat.ids(), [5]);
    assert!(
        !chat
            .effects
            .iter()
            .any(|e| matches!(e,Effect::Http{path,..} if path.contains("/buffers/1/messages?")))
    );
}

#[test]
fn a_search_names_the_time_zone_of_this_computer() {
    for (features, zone, sent) in [
        (json!(["search-zone"]), "Asia/Tokyo", true),
        (json!(["search-zone"]), "", false),
        (json!([]), "Asia/Tokyo", false),
    ] {
        let mut chat = comparing();
        chat.model.as_ref().unwrap().0.with(|ctx| {
            let clock = Function::new(ctx.clone(), move || zone).unwrap();
            ctx.globals().set("timeZone", clock).unwrap();
        });
        let version = chat.http("/version");
        let mut server = running("1.4.0");
        server["features"] = features;
        chat.response(version, server);
        chat.frame("snapshot", snapshot(6));
        chat.request(8, Call::Search("after:2026-07-04".into(), None, None, 0));
        assert!(asks_for(&chat, "/search?q=after"));
        assert_eq!(asks_for(&chat, "&zone="), sent);
        if sent {
            assert!(asks_for(&chat, "&zone=Asia%2FTokyo"));
        }
    }
}

fn resuming(features: Value, records: Value) -> Chat {
    let mut chat = Chat {
        model: Some(Model::new(Script::DESKTOP).unwrap()),
        ..Default::default()
    };
    chat.input(json!({
        "op":"start","preferred":3,"site":"http://127.0.0.1/","signedIn":true,
        "build":Build::stamped("1.5.0", "1.2.0"),"appearance":records,
    }));
    let me = chat.http("/auth/me");
    chat.response(me, json!({"username":"fox","userId":"user-fox"}));
    let version = chat.http("/version");
    let mut server = running("1.4.0");
    server["features"] = features;
    chat.response(version, server);
    chat
}

#[test]
fn an_earlier_look_waits_for_an_answer_and_is_saved_for_its_user() {
    let legacy = json!({"legacy":{"username":"fox","previous":{
        "theme":"nord","mode":"dark","variations":{},"font":"theme","size":2,
    }}});
    for (features, home) in [
        (json!(["user-identity"]), "user:http://127.0.0.1/#user-fox"),
        (json!([]), "local:http://127.0.0.1/#fox"),
    ] {
        let mut chat = resuming(features, legacy.clone());
        let offer = chat.appearance.offer.clone().unwrap();
        assert!(offer.gate);
        assert_eq!(chat.appearance.theme, "blabbrr");
        let answers: Vec<_> = offer.actions.iter().map(|action| action.answer).collect();
        assert_eq!(
            answers,
            [
                AppearanceAnswer::Keep,
                AppearanceAnswer::Later,
                AppearanceAnswer::Decline
            ]
        );
        chat.answer_appearance(AppearanceAnswer::Keep);
        assert!(chat.appearance.offer.is_none());
        assert_eq!(
            (
                chat.appearance.theme.as_str(),
                chat.appearance.size.as_str()
            ),
            ("nord", "large")
        );
        chat.choose_appearance(json!({"font":"inter"}));
        assert_eq!(chat.appearance.font, "inter");
        let record = chat.take_appearance_record().unwrap();
        assert_eq!(record["legacy"], "retired");
        assert_eq!(
            record[home]["choices"],
            json!({"theme":"nord","mode":"dark","size":"large","font":"inter"})
        );
        assert!(chat.take_appearance_record().is_none());
        assert!(!asks_for(&chat, "/preferences"));

        let resumed = resuming(json!([]), record);
        assert_eq!(resumed.appearance.offer, None);
        assert_eq!(resumed.appearance.theme, "nord");
    }
}

#[test]
fn a_look_is_shared_once_and_never_over_another_devices() {
    let records = json!({"legacy":"retired","user:http://127.0.0.1/#user-fox":{
        "choices":{"theme":"nord","font":"inter"},"held":{},"deferred":false,
    }});
    let sharing = |chat: &Chat| chat.appearance.share.clone().map(|share| share.state);
    let worn = |chat: &Chat| [chat.appearance.theme.clone(), chat.appearance.font.clone()];

    let mut older = resuming(json!(["user-identity"]), records.clone());
    older.frame("snapshot", snapshot(0));
    assert_eq!(sharing(&older), None);
    older.share_appearance();
    assert!(!asks_for(&older, "/preferences"));

    let mut chat = resuming(json!(["user-identity", "shared-appearance"]), records);
    chat.frame("snapshot", snapshot(0));
    assert_eq!(sharing(&chat), Some(AppearanceSharing::Ready));
    for (status, answer, state) in [
        (
            503,
            json!({"error":"Unavailable"}),
            AppearanceSharing::Failed,
        ),
        (409, json!({"error":"taken"}), AppearanceSharing::Conflict),
    ] {
        chat.share_appearance();
        let share = chat.appearance.share.clone().unwrap();
        assert_eq!(
            (share.state, share.busy),
            (AppearanceSharing::Pending, true)
        );
        let sent = chat.effects.iter().find_map(|effect| match effect {
            Effect::Http {
                method, path, body, ..
            } if path.contains("/preferences") => Some((method.clone(), body.clone().unwrap())),
            _ => None,
        });
        assert_eq!(
            sent.unwrap(),
            (
                "PATCH".to_owned(),
                json!({"shareAppearance":{"userId":"user-fox","choices":{"theme":"nord","font":"inter"}}})
            )
        );
        let request = chat.http("/preferences");
        chat.http_result(request, status, answer);
        if status == 409 {
            let winner = chat.http("/preferences");
            chat.response(
                winner,
                json!({"revision":2,"appearance":{"theme":"dracula","size":"large"}}),
            );
        }
        let share = chat.appearance.share.clone().unwrap();
        assert_eq!((share.state, share.busy), (state, false));
        assert_eq!(share.problem.is_some(), state == AppearanceSharing::Failed);
        assert_eq!(share.action.is_some(), state == AppearanceSharing::Failed);
        assert_eq!(share.status.is_some(), state == AppearanceSharing::Conflict);
    }
    assert_eq!(worn(&chat), ["nord", "inter"]);
    assert_eq!(chat.appearance.size, "large");
    chat.share_appearance();
    assert!(!asks_for(&chat, "/preferences"));
}

#[test]
fn one_setting_stays_here_while_the_rest_changes_the_shared_look() {
    let features = json!([
        "user-identity",
        "shared-appearance",
        "shared-appearance-edits"
    ]);
    let shared = |revision: u64, theme: &str, size: &str| json!({"revision":revision,"appearance":{"theme":theme,"size":size,"variations":{"catppuccin":"peach"}}});
    let mut snapshot = snapshot(0);
    snapshot["preferences"] = shared(4, "catppuccin", "small");
    let mut chat = resuming(features, json!({}));
    assert!(chat.appearance.scopes.is_none());
    chat.frame("snapshot", snapshot);
    let scope = |chat: &Chat| {
        let scopes = chat.appearance.scopes.clone().unwrap();
        [
            scopes.theme.scope,
            scopes.accent.unwrap().scope,
            scopes.size.scope,
        ]
    };
    let (device, follows) = (AppearanceScope::Device, AppearanceScope::Shared);
    assert_eq!(scope(&chat), [follows; 3]);

    chat.scope_appearance(&AppearanceSetting::Size, device);
    chat.scope_appearance(&AppearanceSetting::Accent("catppuccin".into()), device);
    chat.choose_appearance(json!({"size":"larger","variations":{"catppuccin":"green"}}));
    assert_eq!(scope(&chat), [follows, device, device]);
    assert!(!asks_for(&chat, "/preferences"));
    chat.frame("preferences", shared(5, "catppuccin", "large"));
    assert_eq!(chat.appearance.size, "larger");

    chat.choose_appearance(json!({"theme":"nord"}));
    let sent = chat.effects.iter().find_map(|effect| match effect {
        Effect::Http { path, body, .. } if path.contains("/preferences") => body.clone(),
        _ => None,
    });
    assert_eq!(
        sent,
        Some(json!({"changeAppearance":{"userId":"user-fox","choices":{"theme":"nord"}}}))
    );
    let state = |chat: &Chat| chat.appearance.share.clone().unwrap().state;
    assert_eq!(state(&chat), AppearanceSharing::Saving);
    assert_eq!(chat.appearance.theme, "nord");
    let request = chat.http("/preferences");
    chat.http_result(request, 503, json!({"error":"Unavailable"}));
    assert_eq!(state(&chat), AppearanceSharing::Unsaved);
    assert_eq!(chat.appearance.theme, "catppuccin");
    assert_eq!(scope(&chat), [follows, device, device]);

    chat.scope_appearance(&AppearanceSetting::Size, follows);
    assert_eq!(chat.appearance.size, "large");
    assert_eq!(chat.appearance.variations["catppuccin"], "green");
}

#[test]
fn edits_from_an_earlier_version_are_offered_on_top_of_the_saved_look() {
    let saved = json!({"theme":"meridian","mode":"dark","font":"jetbrains-mono","size":"larger"});
    for (features, id, home) in [
        (
            json!(["user-identity"]),
            json!("user-fox"),
            "user:http://127.0.0.1/#user-fox",
        ),
        (json!([]), Value::Null, "local:http://127.0.0.1/#fox"),
    ] {
        for (previous, answer, expected) in [
            (
                json!({"theme":null,"mode":"light","variations":null,"font":null,"size":0}),
                Some(AppearanceAnswer::Keep),
                ("light", "small"),
            ),
            (
                json!({"theme":null,"mode":"light","variations":null,"font":null,"size":0}),
                Some(AppearanceAnswer::Decline),
                ("dark", "larger"),
            ),
            (
                json!({"theme":"blabbrr","mode":"system","variations":{},"font":null,"size":null}),
                None,
                ("dark", "larger"),
            ),
        ] {
            let mut records = json!({
                "legacy":"retired",
                "resume:http://127.0.0.1/":{"tag":"a","username":"fox","id":id,"choices":saved},
                "rolledBack":{"server":"http://127.0.0.1/","username":"fox","previous":previous},
            });
            records[home] = json!({"choices":saved,"held":{},"deferred":false});
            let mut chat = resuming(features.clone(), records);
            let worn = |chat: &Chat| {
                assert_eq!(chat.appearance.theme, "meridian");
                assert_eq!(chat.appearance.font, "jetbrains-mono");
                (chat.appearance.mode.clone(), chat.appearance.size.clone())
            };
            assert_eq!(worn(&chat), ("dark".into(), "larger".into()));
            assert_eq!(chat.appearance.offer.is_some(), answer.is_some());
            if let Some(answer) = answer {
                chat.answer_appearance(answer);
            }
            assert!(chat.appearance.offer.is_none());
            assert_eq!(worn(&chat), (expected.0.into(), expected.1.into()));
            let record = chat.take_appearance_record().unwrap();
            assert_eq!(record.get("rolledBack"), None);
            assert_eq!(record["legacy"], "retired");
            assert_eq!(
                record[home],
                json!({
                    "choices":{"theme":"meridian","mode":expected.0,"font":"jetbrains-mono","size":expected.1},
                    "held":{},"deferred":false,
                })
            );
            assert_eq!(resuming(features.clone(), record).appearance.offer, None);
        }
    }
}

#[test]
fn mention_choices_show_only_when_the_server_lists_and_sends_them() {
    for (features, sent, offered) in [
        (json!(["mention-controls"]), true, true),
        (json!(["mention-controls"]), false, false),
        (json!([]), true, false),
    ] {
        let listed = features != json!([]);
        let mut chat = comparing();
        let version = chat.http("/version");
        let mut server = running("1.4.0");
        server["features"] = features;
        chat.response(version, server);
        let mut initial = snapshot(6);
        if sent {
            initial["buffers"][0]["mentionsExcluded"] = json!(true);
            initial["buffers"][1]["mentionsExcluded"] = json!(false);
        }
        chat.frame("snapshot", initial);
        let room = chat.room_menu(3, &Collapsed::default()).unwrap().groups;
        let exclude = room
            .iter()
            .flatten()
            .any(|item| item.command == RoomCommand::Exclude);
        let network = chat.network_menu(1, false);
        let notices = network
            .iter()
            .flatten()
            .find(|item| item.command == NetworkCommand::Notices);
        assert_eq!(exclude, offered);
        assert_eq!(
            notices.map(|item| item.checked),
            offered.then_some(Some(false))
        );
        chat.request(8, Call::ExcludeMentions(3, true));
        let asked = chat.effects.iter().any(|effect| {
            matches!(effect, Effect::Http { method, path, body, .. }
                if method == "PUT" && path.ends_with("/buffers/3/mentions") && *body == Some(json!({"excluded":true})))
        });
        assert_eq!(asked, listed);
    }
}

#[test]
fn pins_move_past_other_networks_only_when_the_server_lists_the_order() {
    for listed in [true, false] {
        let mut chat = comparing();
        let version = chat.http("/version");
        let mut server = running("1.4.0");
        server["features"] = if listed {
            json!(["conversation-order"])
        } else {
            json!([])
        };
        chat.response(version, server);
        let pin = |id: u64, network: u64, kind: &str| json!({"id":id,"network":network,"kind":kind,"name":format!("room{id}"),"pinned":true,"readUpTo":0,"newest":0,"unread":0,"mentions":0});
        let mut initial = snapshot(6);
        initial["networks"][1]["muted"] = json!(true);
        initial["buffers"] = json!([
            pin(11, 1, "channel"),
            pin(12, 1, "channel"),
            pin(21, 2, "query")
        ]);
        if listed {
            initial["order"] = json!({"pinned":[11,21,12],"channels":[],"direct":[]});
        }
        chat.frame("snapshot", initial);
        let pins = |chat: &Chat| -> Vec<u64> {
            let rooms = chat.sidebar.pinned.iter();
            rooms.map(|index| chat.channels[*index].id).collect()
        };
        assert_eq!(
            pins(&chat),
            if listed { [11, 21, 12] } else { [11, 12, 21] }
        );
        let menu = chat.room_menu(12, &Collapsed::default()).unwrap();
        chat.order_buffer(12, menu.pinned, menu.up);
        let (path, body) = if listed {
            (
                "/buffers/12/place",
                json!({"from":"pinned","to":"pinned","view":"mixed","before":21}),
            )
        } else {
            (
                "/buffers/12/order",
                json!({"buffers":[12,11],"pinned":true}),
            )
        };
        assert!(chat.effects.iter().any(|effect| {
            matches!(effect, Effect::Http { method, path: asked, body: sent, .. }
                if method == "PUT" && asked.ends_with(path) && *sent == Some(body.clone()))
        }));
        if listed {
            chat.frame(
                "conversations-ordered",
                json!({"pinned":[11,12,21],"channels":[],"direct":[]}),
            );
            chat.frame("buffers-ordered", json!({"buffers":[12,11],"pinned":true}));
            assert_eq!(pins(&chat), [11, 12, 21]);
        } else {
            chat.frame("buffers-ordered", json!({"buffers":[12,11],"pinned":true}));
            assert_eq!(pins(&chat), [12, 11, 21]);
        }
    }
}

#[test]
fn a_pin_returns_to_its_place_only_when_the_server_remembers_it() {
    for listed in [true, false] {
        let mut chat = comparing();
        let version = chat.http("/version");
        let mut server = running("1.4.0");
        server["features"] = if listed {
            json!(["conversation-order", "conversation-pins"])
        } else {
            json!(["conversation-order"])
        };
        chat.response(version, server);
        let room = |id: u64, kind: &str, pinned: bool| json!({"id":id,"network":1,"kind":kind,"name":format!("room{id}"),"pinned":pinned,"readUpTo":0,"newest":0,"unread":0,"mentions":0});
        let mut initial = snapshot(6);
        initial["buffers"] = json!([
            room(11, "channel", true),
            room(12, "channel", true),
            room(21, "query", false),
            room(22, "query", false)
        ]);
        initial["order"] = json!({"pinned":[11,12],"channels":[],"direct":[21,22]});
        chat.frame("snapshot", initial);
        for (id, pinned, restored, older) in [
            (
                21,
                true,
                json!({"from":"direct","to":"pinned","restore":true}),
                json!({"buffers":[21],"pinned":true}),
            ),
            (
                12,
                false,
                json!({"from":"pinned","to":"channels","restore":true}),
                json!({"buffers":[12],"pinned":false}),
            ),
        ] {
            chat.effects.clear();
            chat.order_buffer(id, pinned, None);
            let (path, body) = if listed {
                (format!("/buffers/{id}/place"), restored)
            } else {
                (format!("/buffers/{id}/order"), older)
            };
            let sent: Vec<_> = chat
                .effects
                .iter()
                .filter_map(|effect| match effect {
                    Effect::Http {
                        method, path, body, ..
                    } if method == "PUT" => Some((path.as_str(), body.as_ref())),
                    _ => None,
                })
                .collect();
            assert!(
                matches!(sent[..], [(asked, Some(sent))] if asked.ends_with(&path) && *sent == body),
                "{sent:?}"
            );
        }
    }
}

#[test]
fn one_list_is_sorted_only_when_the_server_offers_it() {
    for listed in [true, false] {
        let mut chat = comparing();
        let version = chat.http("/version");
        let mut server = running("1.4.0");
        server["features"] = if listed {
            json!(["conversation-order", "conversation-reset"])
        } else {
            json!(["conversation-order"])
        };
        chat.response(version, server);
        let room = |id: u64, network: u64, kind: &str| json!({"id":id,"network":network,"kind":kind,"name":format!("room{id}"),"readUpTo":0,"newest":0,"unread":0,"mentions":0});
        let mut initial = snapshot(6);
        initial["buffers"] = json!([
            room(11, 1, "channel"),
            room(12, 1, "channel"),
            room(21, 2, "query"),
            room(13, 1, "query")
        ]);
        initial["order"] = json!({"pinned":[],"channels":[12,11],"direct":[21,13]});
        chat.frame("snapshot", initial);
        let rooms = |chat: &Chat| -> [Vec<u64>; 2] {
            let ids = |list: &[usize]| list.iter().map(|index| chat.channels[*index].id).collect();
            let sidebar = &chat.sidebar;
            [
                ids(&sidebar.section(1).unwrap().rooms),
                ids(&sidebar.direct),
            ]
        };
        assert_eq!(rooms(&chat), [[12, 11], [21, 13]]);
        let offered = |menu: &[Vec<CommandItem<NetworkCommand>>]| {
            let mut items = menu.iter().flatten();
            items.any(|item| item.command == NetworkCommand::Reset)
        };
        assert_eq!(offered(&chat.network_menu(1, false)), listed);
        assert!(!offered(&chat.network_menu(2, false)));
        assert_eq!(offered(&chat.sidebar.direct_menu), listed);
        assert!(chat.order_reset(Some(2)).is_none());
        assert_eq!(chat.order_reset(Some(1)).is_some(), listed);
        assert_eq!(chat.order_reset(None).is_some(), listed);

        for (ticket, list, body) in [
            (8, Some(1), json!({"list":"channels","network":1})),
            (9, None, json!({"list":"direct"})),
        ] {
            chat.request(ticket, Call::ResetConversations(list));
            let asked = chat.effects.iter().any(|effect| {
                matches!(effect, Effect::Http { method, path, body: sent, .. }
                    if method == "POST" && path.ends_with("/conversations/reset") && *sent == Some(body.clone()))
            });
            assert_eq!(asked, listed);
        }
        if listed {
            chat.frame(
                "conversations-ordered",
                json!({"pinned":[],"channels":[12,11],"direct":[13,21]}),
            );
            assert_eq!(rooms(&chat), [[12, 11], [13, 21]]);
        }
    }
}

#[test]
fn search_tracks_mentions_while_the_same_results_stay_open() {
    let mut chat = connected();
    chat.open(1);
    chat.frame("message", line(7));
    let data = json!({"hits":[line(7), line(6)]});
    let panel = |chat: &Chat| {
        chat.search_panel("", "mentions", &data, false, false)
            .unwrap()
    };
    chat.frame(
        "read",
        json!({"buffer":3,"readUpTo":6,"unread":1,"mentions":1}),
    );
    assert_eq!(panel(&chat).unread, [7].into());
    assert!(!panel(&chat).mark_mentions.unwrap().disabled);
    chat.mark_mentions_read();
    assert!(panel(&chat).mark_mentions.unwrap().disabled);
    let request = chat.http("/buffers/3/read");
    chat.response(
        request,
        json!({"buffer":3,"readUpTo":6,"mentionsUpTo":7,"unread":0,"mentions":0}),
    );
    assert!(panel(&chat).unread.is_empty());
    assert!(panel(&chat).mark_mentions.is_none());
    assert_eq!(chat.active, Some(1));
}

#[test]
fn reading_another_room_keeps_the_current_conversation_open() {
    let mut chat = connected();
    chat.frame("message", line(7));
    chat.open(1);
    assert!(chat.channels.iter().any(|c| c.id == 3 && c.waiting));
    chat.mark_read(&[3]);
    assert_eq!(chat.active, Some(1));
    assert!(!chat.channels.iter().any(|c| c.behind));
    chat.frame("preferences", json!({"revision":3,"linkPreviews":true}));
    assert!(chat.channels.iter().any(|c| c.id == 3 && c.previews_shown));
    assert!(!chat.channel().unwrap().previews_shown);
}

#[test]
fn link_cards_wait_for_permission_even_while_the_switch_shows_the_new_choice() {
    let mut chat = connected();
    chat.request(8, Call::Preferences(json!({"linkPreviews":true})));
    let id = chat.http("/preferences");
    assert_eq!(chat.preferences["linkPreviews"], true);
    assert!(!chat.channel().unwrap().previews_shown);
    chat.response(id, json!({"revision":3,"linkPreviews":true}));
    assert!(chat.channel().unwrap().previews_shown);
    chat.request(9, Call::Preferences(json!({"linkPreviews":false})));
    assert!(!chat.channel().unwrap().previews_shown);
}

#[test]
fn link_cards_wait_for_the_room_choice_to_save() {
    let mut chat = connected();
    chat.request(8, Call::Previews(3, "on".into()));
    let id = chat.http("/buffers/3/previews");
    assert!(!chat.channel().unwrap().previews_shown);
    let mut room = snapshot(6)["buffers"][1].clone();
    room["previews"] = json!("on");
    chat.response(id, room);
    assert!(chat.channel().unwrap().previews_shown);
}

#[test]
fn a_preview_in_flight_respects_a_new_site_exclusion() {
    let mut chat = connected();
    let url = "https://example.invalid/photo";
    chat.frame("preferences", json!({"revision":3,"linkPreviews":true}));
    chat.request(8, Call::Preview(3, url.into()));
    let id = chat.http("/preview?");
    chat.frame(
        "preferences",
        json!({"revision":4,"linkPreviews":true,"neverPreview":["example.invalid"]}),
    );
    chat.response(id, json!({"link":url,"site":"example.invalid","kind":"image","picture":{"token":"test","width":600,"height":200}}));
    assert!(
        chat.effects.iter().any(|e| matches!(
            e,
            Effect::Result {
                id: 8,
                error: None,
                value: Value::Null
            }
        )),
        "{:?}",
        chat.effects
    );
}

#[test]
fn reordering_follows_the_visible_network_group() {
    let mut chat = connected();
    let mut state = snapshot(6);
    state["networks"][1]["muted"] = json!(true);
    state["networks"].as_array_mut().unwrap().push(json!({
        "id": 3, "name": "#West", "nick": "fox", "phase": "ready", "revision": 1
    }));
    chat.frame("snapshot", state);
    assert_eq!(chat.sidebar.section(1).unwrap().down, Some(3));
    assert_eq!(chat.network_order(1, 3), Some(vec![3, 2, 1]));
    assert_eq!(chat.network_order(1, 2), None);
    chat.frame("preferences", json!({"revision":3,"gatherMuted":false}));
    assert_eq!(chat.sidebar.section(1).unwrap().down, Some(2));
    assert_eq!(chat.network_order(1, 3), Some(vec![2, 3, 1]));
}

#[test]
fn notifications_come_from_the_server_instead_of_each_incoming_message() {
    let mut chat = connected();
    assert!(
        chat.effects
            .iter()
            .any(|e| matches!(e, Effect::Stream{path,..} if path=="/api/events?notifications=1"))
    );
    assert!(chat.frame("message", line(7)).notifications.is_empty());
    assert!(chat.frame("message", line(8)).notifications.is_empty());
    let update = chat.frame(
        "notification",
        json!({"title":"bitowl", "body":"Line 8","buffer":3,"message":8}),
    );
    let [note] = update.notifications.as_slice() else {
        panic!("missing grouped notification")
    };
    assert_eq!(
        (
            note.buffer,
            note.message,
            note.title.as_str(),
            note.body.as_str()
        ),
        (3, 8, "bitowl", "Line 8")
    );
    assert!(chat.frame("message", line(8)).notifications.is_empty());
}

#[test]
fn a_reply_keeps_its_target_when_it_leaves_the_window() {
    let mut chat = connected();
    let history = chat.http("/messages?");
    chat.response(history, page(vec![line(4)], 6, false));
    let target = chat.draft_reply(4).unwrap();
    chat.jump(3, Some(150));
    let newer = chat.http("around=150");
    chat.response(newer, page(vec![line(150)], 150, false));
    assert!(chat.draft_reply(4).is_none());
    chat.frame("error", Value::Null);
    assert_ne!(chat.link, Link::Live);
    assert!(chat.send_reply("answer", Some((&target, QuoteMode::Never))));
    let queued = &chat.pending[0];
    assert_eq!(queued.quote, QuoteMode::Never);
    let reply = queued.reply.as_ref().unwrap();
    assert_eq!(reply.to, 4);
    assert_eq!(reply.nick, "bitowl");
    assert_eq!(reply.snippet, "Line 4");
    assert!(chat.effects.iter().any(|e|matches!(e,Effect::Http{body:Some(body),..} if body["replyTo"]==4 && body["quote"]=="never")));
}

#[test]
fn a_refused_command_keeps_the_draft_and_clears_the_error_on_edit() {
    let mut chat = connected();
    chat.http("/messages?");
    let command = "/join #locked";
    assert!(chat.send(command));
    assert!(chat.composer(command, None).unwrap().disabled);
    assert!(!chat.send(command));
    let request = chat.http("/messages");
    chat.http_result(request, 400, json!({"error":"channel locked"}));
    let composer = chat.composer(command, None).unwrap();
    assert!(!composer.disabled);
    assert_eq!(composer.error.as_deref(), Some("channel locked"));
    chat.edited();
    assert!(chat.composer(command, None).unwrap().error.is_none());
}

#[test]
fn resume_connects_the_network_once_without_submitting_a_draft() {
    let mut initial = snapshot(6);
    initial["networks"][1]["phase"] = json!("stopped");
    let mut chat = connected_with(initial);
    chat.http("/messages?");
    assert!(matches!(
        chat.composer("draft", None).unwrap().body,
        ComposerBody::Connect
    ));
    chat.resume_conversation();
    assert!(chat.composer("draft", None).unwrap().disabled);
    chat.resume_conversation();
    let request = chat.http("/networks/2/connected");
    assert!(!chat.effects.iter().any(|effect|matches!(effect,Effect::Http{path,..} if path.ends_with("/connected") || path.ends_with("/messages"))));
    let mut network = snapshot(7)["networks"][1].clone();
    network["revision"] = json!(2);
    chat.response(request, network);
    let panel = chat.composer("draft", None).unwrap();
    assert!(matches!(panel.body, ComposerBody::Write { .. }));
    assert!(!panel.disabled);
}

#[test]
fn the_server_selects_the_form_before_submission() {
    for setup in [true, false] {
        let mut chat = Chat {
            model: Some(Model::new(Script::DESKTOP).unwrap()),
            ..Default::default()
        };
        chat.input(json!({"op":"start","preferred":null,"site":"http://127.0.0.1/"}));
        assert_eq!(chat.auth, Auth::Checking);
        let me = chat.http("/auth/me");
        chat.http_result(me, 401, json!(null));
        let check = chat.http("/auth/check-setup");
        chat.response(check, json!({"setupRequired":setup}));
        assert_eq!(chat.auth, if setup { Auth::Setup } else { Auth::Locked });
        let panel = chat.gate_panel(false).unwrap();
        assert_eq!(panel.remember.is_none(), setup);
        assert!(!panel.disabled);
        assert!(chat.gate_panel(true).unwrap().disabled);
        let short = "🦀".repeat(7);
        if setup {
            assert_eq!(
                chat.authenticate("demo", &short, &short, None)
                    .unwrap_err()
                    .field,
                GateField::Password
            );
            assert_eq!(
                chat.authenticate("demo", "abcdefgh", "abcdEfgh", None)
                    .unwrap_err()
                    .field,
                GateField::Again
            );
        }
        assert_eq!(
            chat.authenticate("   ", "abcdefgh", "abcdefgh", None)
                .unwrap_err()
                .field,
            GateField::Username
        );
        assert!(
            !chat
                .effects
                .iter()
                .any(|e| matches!(e, Effect::Http { .. }))
        );
        let password = if setup { "  test  " } else { " x " };
        chat.authenticate(" demo ", password, if setup { password } else { "" }, None)
            .unwrap();
        let request = chat
            .effects
            .iter()
            .find_map(|e| match e {
                Effect::Http {
                    path,
                    body: Some(body),
                    session: Some(transport::SessionChange::Save),
                    ..
                } => Some((path, body)),
                _ => None,
            })
            .unwrap();
        assert_eq!(
            request.0,
            if setup {
                "/api/auth/setup"
            } else {
                "/api/auth/login"
            }
        );
        assert_eq!(request.1["username"], "demo");
        assert!(request.1["password"] == password);
        assert_eq!(request.1.get("rememberMe").is_none(), setup);
        assert_eq!(request.1["lasting"], false);
        assert!(request.1.get("again").is_none());
    }
}

#[test]
fn staying_signed_in_asks_the_server_for_a_lasting_sign_in() {
    struct Keyring;
    impl SessionStore for Keyring {
        fn load(&self, _: &str) -> Option<String> {
            None
        }
        fn save(&self, _: &str, _: Option<&str>) -> bool {
            true
        }
    }
    for stay in [true, false] {
        let store =
            || stay.then(|| std::sync::Arc::new(Keyring) as std::sync::Arc<dyn SessionStore>);
        for (setup, path) in [(true, "/api/auth/setup"), (false, "/api/auth/login")] {
            let mut chat = Chat {
                model: Some(Model::new(Script::DESKTOP).unwrap()),
                ..Default::default()
            };
            chat.input(json!({"op":"start","preferred":null,"site":"http://127.0.0.1/"}));
            let me = chat.http("/auth/me");
            chat.http_result(me, 401, json!(null));
            let check = chat.http("/auth/check-setup");
            chat.response(check, json!({"setupRequired":setup}));
            chat.authenticate("demo", "abcdefgh", "abcdefgh", store())
                .unwrap();
            let body = chat.effects.iter().find_map(|e| match e {
                Effect::Http {
                    path: sent, body, ..
                } if sent == path => body.as_ref(),
                _ => None,
            });
            assert_eq!(body.unwrap()["lasting"], stay, "{path}");
        }
    }
}

#[test]
fn remote_http_refuses_the_account_password_before_any_request() {
    let sent = |chat: &Chat| {
        chat.effects
            .iter()
            .any(|e| matches!(e, Effect::Http { path, .. } if path.starts_with("/api/auth/")))
    };
    for (site, secure) in [
        ("http://192.0.2.10:7478/", false),
        ("http://chat.example.invalid/blabbrr/", false),
        ("https://chat.example.invalid/blabbrr/", true),
        ("http://[::1]:7478/", true),
    ] {
        for setup in [true, false] {
            let mut chat = Chat {
                model: Some(Model::new(Script::DESKTOP).unwrap()),
                ..Default::default()
            };
            chat.input(json!({"op":"start","preferred":null,"site":site}));
            let me = chat.http("/auth/me");
            chat.http_result(me, 401, json!(null));
            let check = chat.http("/auth/check-setup");
            chat.response(check, json!({"setupRequired":setup}));
            assert_eq!(chat.secure(), secure, "{site}");
            chat.authenticate("demo", "abcdefgh", "abcdefgh", None)
                .unwrap();
            assert_eq!(sent(&chat), secure, "{site}");
            let refused = chat.effects.iter().find_map(|e| match e {
                Effect::Refused { error } => Some(error.as_str()),
                _ => None,
            });
            assert_eq!(refused.is_none(), secure, "{site}");
            if let Some(reason) = refused {
                assert!(reason.contains("Connect over HTTPS to"), "{reason}");
                assert_eq!(reason.contains("blabbrr create-user"), setup, "{reason}");
            }
        }
        let mut chat = connected_at(snapshot(6), site);
        chat.request(1, Call::Password("before".into(), "after".into()));
        assert_eq!(sent(&chat), secure, "{site}");
        let refused = chat.effects.iter().any(|e| {
            matches!(e, Effect::Result { id: 1, error: Some(reason), .. }
                if reason.contains("HTTPS to change your password"))
        });
        assert_ne!(refused, secure, "{site}");
        assert_eq!(chat.auth, Auth::Open);
    }
}

#[test]
fn an_openid_connect_code_is_redeemed_over_remote_http() {
    let mut chat = Chat {
        model: Some(Model::new(Script::DESKTOP).unwrap()),
        ..Default::default()
    };
    chat.input(json!({"op":"start","preferred":null,"site":"http://192.0.2.10:7478/"}));
    let me = chat.http("/auth/me");
    chat.http_result(me, 401, json!(null));
    let check = chat.http("/auth/check-setup");
    chat.response(
        check,
        json!({"setupRequired":false,"mode":"both","oidcAvailable":true}),
    );
    chat.input(json!({"op":"authenticate","login":{
        "code":"fixture","verifier":"fixture","rememberMe":false
    }}));
    let redeem = chat.http("/auth/oidc/rune/redeem");
    chat.response(redeem, json!({"username":"fox"}));
    assert_eq!(chat.auth, Auth::Open);
}

#[test]
fn reconnect_waits_for_the_password_response_and_replays_chat() {
    let mut chat = connected();
    let history = chat.http("/messages?");
    chat.response(history, page(vec![line(6)], 6, false));
    let old = chat.stream_id();
    chat.request(1, Call::Password("before".into(), "after".into()));
    let change = chat.http("/auth/password");
    chat.frame("message", line(7));
    chat.frame("error", Value::Null);
    chat.advance_clock(2000);
    chat.input(json!({"op":"tick"}));
    assert_eq!(chat.stream_id(), old, "reconnected with the old cookie");
    assert!(
        !chat
            .effects
            .iter()
            .any(|e| matches!(e, Effect::Http {path, ..} if path.contains("/auth/me")))
    );
    chat.response(change, json!({"username":"fox", "uploadLimit":2048}));
    let me = chat.http("/auth/me");
    chat.response(me, json!({"username":"fox", "uploadLimit":2048}));
    chat.input(json!({"op":"tick"}));
    assert!(chat.effects.iter().any(
        |e| matches!(e, Effect::Stream { path, .. } if path == "/api/events?after=7&notifications=1")
    ));
    chat.frame("snapshot", snapshot(8));
    chat.frame("message", line(8));
    assert_eq!(chat.auth, Auth::Open);
    assert_eq!(chat.link, Link::Live);
    assert!(chat.ids().ends_with(&[7, 8]));
}

#[test]
fn a_refused_read_during_a_password_change_keeps_chat_open() {
    let mut chat = connected();
    let history = chat.http("/messages?");
    chat.response(history, page(vec![line(6)], 6, false));
    chat.request(1, Call::Password("before".into(), "after".into()));
    let change = chat.http("/auth/password");
    chat.frame("message", line(7));
    chat.read(true, true);
    chat.advance_clock(500);
    chat.input(json!({"op":"tick"}));
    let read = chat.http("/read");
    chat.http_result(read, 401, json!(null));
    chat.response(change, json!({"username":"fox", "uploadLimit":2048}));
    assert_eq!(chat.auth, Auth::Open);
    assert_eq!(chat.link, Link::Live);
}

#[test]
fn a_revoked_device_locks_on_password_change_before_the_stream_ends() {
    let mut chat = connected();
    chat.request(1, Call::Password("before".into(), "after".into()));
    let change = chat.http("/auth/password");
    chat.http_result(change, 401, json!(null));
    assert_eq!(chat.auth, Auth::Locked);
}

#[test]
fn sign_out_stops_new_requests_until_the_logout_result() {
    let mut chat = connected();
    chat.effects.clear();
    chat.request(1, Call::Logout);
    let logout = chat.http("/auth/logout");
    chat.request(2, Call::Password("before".into(), "after".into()));
    assert!(
        matches!(&chat.effects[..], [Effect::Hangup]),
        "{:?}",
        chat.effects
    );
    chat.http_result(logout, 204, Value::Null);
    assert!(matches!(
        &chat.effects[..],
        [
            Effect::Hangup,
            Effect::Result {
                id: 1,
                error: None,
                ..
            }
        ]
    ));
}

#[test]
fn password_rotation_replaces_the_saved_session_and_logout_clears_it() {
    use transport::SessionChange;
    for (call, change) in [
        (
            Call::Password("before".into(), "after".into()),
            SessionChange::Save,
        ),
        (Call::Logout, SessionChange::Clear),
    ] {
        let mut chat = connected();
        chat.effects.clear();
        chat.request(1, call);
        let requests: Vec<_> = chat
            .effects
            .iter()
            .filter(|effect| !matches!(effect, Effect::Hangup))
            .collect();
        assert!(
            matches!(&requests[..], [Effect::Http { session: Some(actual), .. }] if actual == &change)
        );
    }
}

#[test]
fn unreachable_servers_do_not_offer_login_or_setup() {
    let mut chat = Chat {
        model: Some(Model::new(Script::DESKTOP).unwrap()),
        ..Default::default()
    };
    chat.input(json!({"op":"start","preferred":null,"site":"http://127.0.0.1/"}));
    let me = chat.http("/auth/me");
    chat.http_result(me, 503, json!(null));
    assert_eq!(chat.auth, Auth::Unreachable);
    assert!(chat.gate_panel(false).is_none());
    assert_eq!(chat.unavailable().unwrap().retry, "Try again");
    assert!(
        chat.authenticate("demo", "abcdefgh", "abcdefgh", None)
            .is_err()
    );
    assert!(
        !chat
            .effects
            .iter()
            .any(|e| matches!(e, Effect::Http { .. }))
    );
}

#[test]
#[ignore = "make rune-check starts the local IRC simulator"]
fn startup_only_reads_the_session() {
    check_session_storage(true);
    check_session_storage(false);
}

fn check_session_storage(writable: bool) {
    use std::cell::Cell;
    use std::sync::{Arc, Mutex, mpsc};
    use std::time::{Duration, Instant};

    #[derive(Default)]
    struct Keyring {
        writable: bool,
        cookie: Mutex<Option<String>>,
        writes: Mutex<Vec<bool>>,
    }

    impl SessionStore for Keyring {
        fn load(&self, _: &str) -> Option<String> {
            self.cookie.lock().unwrap().clone()
        }
        fn save(&self, _: &str, cookie: Option<&str>) -> bool {
            self.writes.lock().unwrap().push(cookie.is_some());
            if !self.writable {
                return false;
            }
            *self.cookie.lock().unwrap() = cookie.map(str::to_owned);
            true
        }
    }

    let server = std::env::var("BLABBRR__URL").unwrap();
    assert!(server.starts_with("http://127.0.0.1:"));
    let store = Arc::new(Keyring {
        writable,
        ..Default::default()
    });
    let restarts = if writable { 2 } else { 0 };
    for launch in 0..=restarts {
        let (tx, rx) = mpsc::channel();
        let mut chat = Chat::connect(
            Login {
                client: "test",
                autobrr_dialogs: false,
                script: Script::DESKTOP,
                server: server.clone(),
                store: Some(store.clone()),
                preferred: None,
                build: Build::default(),
                appearance: None,
            },
            move |event| {
                let _ = tx.send(event);
            },
        )
        .unwrap();
        let until = Instant::now() + Duration::from_secs(10);
        let notices = Cell::new(0);
        let next = || loop {
            let event = rx
                .recv_timeout(until.saturating_duration_since(Instant::now()))
                .unwrap();
            if let Event::Notice(reason) = event {
                let expected = if notices.get() == 0 {
                    "Couldn’t update the system keyring."
                } else {
                    "Couldn’t remove the saved session from the system keyring."
                };
                assert_eq!(reason, expected);
                notices.set(notices.get() + 1);
            } else {
                break event;
            }
        };
        while chat.auth == Auth::Checking {
            let Event::Input(input) = next() else {
                panic!("startup failed")
            };
            chat.input(input);
        }
        if launch == 0 {
            assert_eq!(chat.auth, Auth::Locked);
            assert!(store.writes.lock().unwrap().is_empty());
            chat.authenticate(
                "demo",
                &std::env::var("BLABBRR__DEMO_PASSWORD").unwrap(),
                "",
                Some(store.clone()),
            )
            .unwrap();
            while chat.auth != Auth::Open {
                let Event::Input(input) = next() else {
                    panic!("login failed")
                };
                chat.input(input);
            }
        }
        assert_eq!(chat.auth, Auth::Open);
        while !chat.synced {
            let Event::Input(input) = next() else {
                panic!("startup failed before the first snapshot")
            };
            chat.input(input);
        }
        assert_eq!(*store.writes.lock().unwrap(), [true]);
        assert_eq!(store.cookie.lock().unwrap().is_some(), writable);
        assert_eq!(notices.get(), usize::from(!writable));
        if launch == restarts {
            chat.request(1, Call::Logout);
            loop {
                match next() {
                    Event::Input(input) => chat.input(input),
                    Event::Response(1, Ok(_)) => break,
                    Event::LoginFailed(reason) => panic!("session ended during logout: {reason}"),
                    Event::Notice(reason) => panic!("notice during logout: {reason}"),
                    Event::Response(1, Err(reason)) => panic!("logout failed: {reason}"),
                    Event::Response(id, _) => panic!("unexpected response {id} during logout"),
                }
            }
            assert_eq!(*store.writes.lock().unwrap(), [true, false]);
            assert_eq!(notices.get(), 2 * usize::from(!writable));
            assert!(store.cookie.lock().unwrap().is_none());
        }
    }
}

#[test]
fn chat_font_preview_keeps_the_right_lines_across_a_day_boundary() {
    let mut chat = connected();
    let history = chat.http("/messages?");
    let mut today = line(6);
    today["ts"] = json!(86_400_000);
    chat.response(history, page(vec![line(5), today], 6, false));

    let preview = chat
        .chat_font("theme", Some("jetbrains-mono"), 86_400_000)
        .unwrap();
    let texts: Vec<_> = preview
        .rows
        .iter()
        .map(|row| preview.lines[row.first].text.as_str())
        .collect();
    assert_eq!(texts, ["Line 5", "Line 6"]);
}

#[test]
fn paging_reuses_unchanged_messages_and_recomputes_day_boundaries() {
    let mut chat = connected_with(snapshot(1100));
    let history = chat.http("/messages?");
    chat.response(history, page((901..=1100).map(line).collect(), 1100, false));
    chat.read(false, true);
    for page_number in 1..=8 {
        let start = 901 - page_number * 100;
        let text = chat.lines[125].text.as_ptr();
        let pieces = chat.rows[125].pieces.as_ptr();
        chat.near(true, false);
        let older = chat.http(&format!("before={}", start + 100));
        chat.near(false, false);
        let messages = (start..start + 100)
            .map(|id| {
                let mut message = line(id);
                message["ts"] = json!(-(page_number as i64) * 86_400_000);
                message
            })
            .collect();
        chat.response(older, page(messages, 1100, true));
        let end = (start + 799).min(1100);
        assert_eq!(chat.ids(), (start..=end).collect::<Vec<_>>());
        assert_eq!(chat.rows.len(), chat.lines.len());
        for (i, row) in chat.rows.iter().enumerate() {
            assert_eq!(row.first, i);
            assert_eq!(
                row.day_label.is_some(),
                i > 0 && i % 100 == 0 && start + i as u64 <= 901,
                "day at {start} + {i}"
            );
        }
        assert_eq!(text, chat.lines[225].text.as_ptr());
        assert_eq!(pieces, chat.rows[225].pieces.as_ptr());
    }
    assert!(chat.has_newer);
}

#[test]
fn a_relay_revision_updates_grouping_without_rebuilding_its_neighbors() {
    let mut chat = connected_with(snapshot(800));
    let history = chat.http("/messages?");
    chat.response(history, page((1..=800).map(line).collect(), 800, false));
    let kept: Vec<_> = chat.lines.iter().map(|line| line.text.as_ptr()).collect();
    let edits: Vec<_> = (25..=800)
        .step_by(50)
        .map(|id| {
            let mut edited = line(id);
            edited["nick"] = json!("maple");
            edited["via"] = json!("bridge");
            edited
        })
        .collect();
    chat.frame("revised", json!({"buffer":3,"messages":edits}));
    assert_eq!(chat.ids(), (1..=800).collect::<Vec<_>>());
    assert_eq!(chat.rows.len(), 800);
    for (i, row) in chat.rows.iter().enumerate() {
        let offset = i % 50;
        assert_eq!(row.first, i);
        assert_eq!(
            chat.lines[row.first].nick,
            if offset == 24 { "maple" } else { "bitowl" }
        );
        assert_eq!(row.lead, matches!(offset, 0 | 24 | 25));
        if !matches!(offset, 24 | 25) {
            assert_eq!(
                kept[i],
                chat.lines[i].text.as_ptr(),
                "unchanged message {i}"
            );
        }
    }
    let mut corrected = edits[0].clone();
    corrected["text"] = json!("Updated text");
    chat.frame("revised", json!({"buffer":3,"messages":[corrected]}));
    assert_eq!(chat.lines[24].text, "Updated text");
    assert_eq!(chat.rows[24].pieces[0].text, "Updated text");
}

#[test]
fn setup_links_display_the_browser_host() {
    for (address, expected) in [
        ("HTTPS://Example.test:8443/path", "example.test:8443"),
        ("http://example.test:80/help", "example.test"),
        ("https://[::1]:8123/", "[::1]:8123"),
        ("invalid", "invalid"),
    ] {
        let field: SetupInput = serde_json::from_value(json!({"key":"x","label":"x","link":address,"secret":false,"required":false,"fallback":"","placeholder":""})).unwrap();
        assert_eq!(field.link_host().as_deref(), Some(expected), "{address}");
    }
}

#[test]
fn waiting_send_is_confirmed_once_after_reconnecting() {
    #[derive(Debug)]
    enum Interruption {
        Disconnect,
        Wake,
        Network,
    }
    use Interruption::*;
    for interruption in [Disconnect, Wake, Network] {
        for echo_first in [true, false] {
            let mut chat = connected();
            let history = chat.http("/messages?");
            chat.response(history, page(vec![line(6)], 6, false));
            assert!(chat.send("Line 7"));
            let tag = chat.pending[0].tag.clone();
            let sent = |chat: &Chat| {
                chat.effects
                    .iter()
                    .filter_map(|effect| match effect {
                        Effect::Http {
                            id,
                            path,
                            body: Some(body),
                            ..
                        } if path.ends_with("/messages") => Some((*id, body.clone())),
                        _ => None,
                    })
                    .collect::<Vec<_>>()
            };
            let first = sent(&chat);
            assert_eq!(first.len(), 1);
            let request = &first[0].1;
            assert_eq!(request["clientTag"], tag);
            chat.http_result(first[0].0, 0, json!(null));
            assert!(matches!(chat.pending[0].delivery, Delivery::Waiting { .. }));
            let old = chat.stream_id();
            match interruption {
                Disconnect => {
                    chat.frame("error", Value::Null);
                    chat.input(json!({"op":"visibility","visible":true}));
                }
                Wake => {
                    chat.input(json!({"op":"visibility","visible":false}));
                    chat.advance_clock(25000);
                    chat.input(json!({"op":"visibility","visible":true}));
                }
                Network => chat.input(json!({"op":"network"})),
            }
            chat.input(json!({"op":"tick"}));
            assert_ne!(chat.stream_id(), old, "{interruption:?}");
            chat.frame("snapshot", snapshot(6));
            let attempts = sent(&chat);
            assert_eq!(attempts.len(), 2, "{interruption:?}");
            let (retry, body) = &attempts[1];
            assert_eq!(body, request);
            let mut echo = line(7);
            echo["clientTag"] = json!(tag);
            if echo_first {
                chat.frame("message", echo.clone());
                assert!(chat.pending.is_empty());
            }
            chat.response(*retry, json!({"messages":[echo],"partial":false}));
            chat.frame("message", echo.clone());
            chat.frame("message", echo.clone());
            chat.advance_clock(25000);
            chat.input(json!({"op":"tick"}));
            assert_eq!(
                sent(&chat),
                attempts,
                "unexpected retry after {interruption:?}"
            );
            assert!(chat.pending.is_empty());
            assert_eq!(
                chat.ids(),
                [6, 7],
                "{interruption:?}, echo first {echo_first}"
            );
        }
    }
}

#[test]
fn resume_checks_the_stream_without_reopening_a_fresh_connection() {
    let mut chat = connected();
    let streams = |chat: &Chat| {
        chat.effects
            .iter()
            .filter(|effect| matches!(effect, Effect::Stream { .. }))
            .count()
    };
    chat.input(json!({"op":"visibility","visible":false}));
    chat.input(json!({"op":"visibility","visible":true}));
    assert_eq!(chat.link, Link::Live);
    chat.advance_clock(25000);
    chat.input(json!({"op":"visibility","visible":false}));
    assert_eq!(chat.link, Link::Live);
    chat.input(json!({"op":"visibility","visible":true}));
    assert_eq!(chat.link, Link::Reconnecting, "probe stale stream on show");
    chat.input(json!({"op":"tick"}));
    assert_eq!(streams(&chat), 2);
    chat.frame("snapshot", snapshot(6));
    chat.frame("error", Value::Null);
    chat.input(json!({"op":"visibility","visible":false}));
    chat.input(json!({"op":"visibility","visible":true}));
    chat.input(json!({"op":"tick"}));
    assert_eq!(streams(&chat), 3, "show ends reconnect backoff");
    chat.frame("snapshot", snapshot(6));
    let old = chat.stream_id();
    chat.input(json!({"op":"network"}));
    assert_eq!(
        chat.link,
        Link::Reconnecting,
        "network change must reconnect"
    );
    chat.input(json!({"op":"tick"}));
    assert_eq!(streams(&chat), 4);
    assert_ne!(chat.stream_id(), old);
    chat.input(Input::Frames {
        id: old,
        inbox: waiting([("snapshot", snapshot(6).to_string())]),
    });
    assert_eq!(
        chat.link,
        Link::Reconnecting,
        "discard the prior stream snapshot"
    );
    chat.frame("snapshot", snapshot(6));
    chat.input(Input::Frames {
        id: old,
        inbox: waiting([("error", String::new())]),
    });
    assert_eq!(chat.link, Link::Live, "discard the prior stream error");
}

#[test]
fn reconnect_refreshes_hosting_after_a_failed_probe() {
    let mut chat = Chat {
        model: Some(Model::new(Script::DESKTOP).unwrap()),
        ..Default::default()
    };
    let checking_uploads = |chat: &Chat| {
        let answer = chat.answer(r#"{"kind":"composer","text":"","prefix":null}"#);
        serde_json::from_str::<Value>(&answer).unwrap()["checkingUploads"]
            .as_bool()
            .unwrap()
    };
    let paperclip = |chat: &mut Chat| {
        matches!(
            chat.composer("", None).unwrap().body,
            ComposerBody::Write {
                attach: Some(_),
                ..
            }
        )
    };
    chat.input(json!({"op":"start","preferred":3,"site":"https://chat.example/blabbrr/"}));
    let me = chat.http("/auth/me");
    chat.response(me, json!({"username":"fox","uploadLimit":1024}));
    chat.frame("snapshot", snapshot(6));
    assert!(paperclip(&mut chat));
    assert!(!checking_uploads(&chat));
    for enabled in [false, true] {
        chat.input(json!({"op":"network"}));
        assert!(!paperclip(&mut chat));
        assert!(checking_uploads(&chat));
        let probe = chat.http("/auth/me");
        chat.http_result(probe, 503, json!(null));
        chat.input(json!({"op":"tick"}));
        chat.frame("snapshot", snapshot(6));
        assert!(!paperclip(&mut chat));
        assert!(checking_uploads(&chat));
        let refresh = chat.http("/auth/me");
        let hosting = if enabled {
            json!({"status":"enabled","limit":1024,"readBase":"chat"})
        } else {
            json!({"status":"disabled","limit":0})
        };
        chat.response(refresh, json!({"username":"fox","localHosting":hosting}));
        assert_eq!(paperclip(&mut chat), enabled);
        assert!(!checking_uploads(&chat));
        assert_eq!(chat.link, Link::Live);
    }
}

#[test]
fn an_upload_returns_its_link_on_the_site_and_releases_the_file() {
    let mut chat = Chat {
        model: Some(Model::new(Script::DESKTOP).unwrap()),
        ..Default::default()
    };
    chat.input(json!({"op":"start","preferred":3,"site":"https://chat.example/blabbrr/"}));
    let me = chat.http("/auth/me");
    chat.response(me, json!({"username":"fox","uploadLimit":1024}));
    chat.frame("snapshot", snapshot(6));
    let Some(ComposerBody::Write {
        attach: Some(control),
        ..
    }) = chat.composer("", None).map(|panel| panel.body)
    else {
        panic!("a conversation takes files when the server does")
    };
    assert_eq!(control.label, "Attach a file");
    chat.http("/messages?");
    let command = "/join #locked";
    assert!(chat.send(command));
    let request = chat.http("/messages");
    chat.http_result(request, 400, json!({"error":"channel locked"}));
    assert!(chat.composer(command, None).unwrap().error.is_some());
    chat.attach(
        3,
        vec![Attachment::Bytes {
            name: "cat.png".into(),
            bytes: vec![1, 2, 3],
        }],
        None,
    );
    let prompt = chat.upload.as_ref().unwrap();
    assert!(prompt.warning.contains("cannot verify"));
    assert_eq!(prompt.details[0].value, "https://chat.example/blabbrr/");
    assert_eq!(prompt.details[1].value, "Unverified");
    chat.answer_upload(prompt.id, true);
    let prompt = chat.upload.as_ref().unwrap();
    assert_eq!(prompt.action, "Original file");
    assert!(
        !chat
            .effects
            .iter()
            .any(|e| matches!(e, Effect::Http { file: Some(_), .. }))
    );
    chat.answer_upload(prompt.id, true);
    let upload = chat
        .effects
        .iter()
        .position(|e| matches!(e, Effect::Http { path, file: Some(file), timeout_ms: 600000, .. } if path == "/api/uploads?name=cat.png&readBase=unverified&configuration=unverified" && file == "upload:1"))
        .unwrap_or_else(|| panic!("{:?}", chat.effects));
    let Effect::Http { id, .. } = chat.effects.remove(upload) else {
        unreachable!()
    };
    let change = chat.http_result(
        id,
        201,
        json!({"url":"uploads/k3wq9d2mzp7abc5x/cat.png","name":"cat.png","size":3}),
    );
    assert!(
        matches!(&change.attached[..], [Attached { room: 3, link }] if link == "https://chat.example/blabbrr/uploads/k3wq9d2mzp7abc5x/cat.png")
    );
    assert!(
        chat.effects
            .iter()
            .any(|e| matches!(e, Effect::Released { paths } if paths == &["upload:1"]))
    );
    assert!(chat.composer(command, None).unwrap().error.is_none());
    let placed = chat
        .attach_link("look at this", Some(4), "https://chat.example/a.png")
        .unwrap();
    assert_eq!(placed.text, "look https://chat.example/a.png at this");
    assert_eq!(placed.before, "look https://chat.example/a.png");
    let placed = chat
        .attach_link("café", None, "https://chat.example/a.png")
        .unwrap();
    assert_eq!(placed.text, "café https://chat.example/a.png ");
}

#[test]
fn unavailable_encoder_offers_a_cleaned_copy_and_still_warns_for_the_original() {
    let mut chat = Chat {
        model: Some(Model::new(Script::DESKTOP).unwrap()),
        ..Default::default()
    };
    chat.input(json!({"op":"start","preferred":3,"site":"https://chat.example/"}));
    let me = chat.http("/auth/me");
    chat.response(me, json!({"username":"fox","localHosting":{"status":"enabled","limit":1024,"readBase":"chat"}}));
    chat.frame("snapshot", snapshot(6));
    chat.attach(
        3,
        vec![Attachment::Bytes {
            name: "photo.jpg".into(),
            bytes: vec![255, 216, 255],
        }],
        None,
    );
    for response in [json!("unavailable"), json!(100)] {
        let id = chat
            .effects
            .iter()
            .rev()
            .find_map(|effect| match effect {
                Effect::Image { id, .. } => Some(*id),
                _ => None,
            })
            .unwrap();
        chat.response(id, response);
    }
    let prompt = chat.upload.as_ref().unwrap();
    assert_eq!(prompt.action, "Use PNG");
    assert_eq!(prompt.original.as_deref(), Some("Original file"));
    chat.image_mode(prompt.id, Some("original"));
    let approval = chat.upload.as_ref().unwrap();
    assert_eq!(approval.action, "Allow uploads");
    chat.answer_upload(approval.id, true);
    let warning = chat.upload.as_ref().unwrap();
    assert_eq!(warning.action, "Original file");
    chat.answer_upload(warning.id, false);
    assert!(
        !chat
            .effects
            .iter()
            .any(|e| matches!(e, Effect::Http { file: Some(_), .. }))
    );
}

#[test]
fn cancelled_upload_releases_its_handle_once_and_ignores_a_late_link() {
    let mut chat = Chat {
        model: Some(Model::new(Script::DESKTOP).unwrap()),
        ..Default::default()
    };
    chat.input(json!({"op":"start","preferred":3,"site":"https://chat.example/"}));
    let me = chat.http("/auth/me");
    let hosting = json!({"status":"enabled","limit":1024,"readBase":"https://files.example/pub/"});
    chat.response(me, json!({"username":"fox","localHosting":hosting}));
    chat.frame("snapshot", snapshot(6));
    let file = || Attachment::Bytes {
        name: "a.txt".into(),
        bytes: vec![1],
    };
    chat.attach(3, vec![file(), file()], None);
    chat.answer_upload(chat.upload.as_ref().unwrap().id, true);
    let old = chat.http("/api/uploads");
    chat.cancel_upload(3);
    chat.answer_upload(chat.upload.as_ref().unwrap().id, true);
    let next = chat.http("/api/uploads");
    let releases = |chat: &Chat| {
        chat.effects
            .iter()
            .filter_map(|effect| match effect {
                Effect::Released { paths } => Some(paths.clone()),
                _ => None,
            })
            .flatten()
            .collect::<Vec<_>>()
    };
    assert_eq!(releases(&chat), ["upload:1"]);
    let link = "https://files.example/pub/uploads/k3wq9d2mzp7abc5x/a.txt";
    let saved = json!({"url":link,"name":"a.txt","size":1});
    assert!(
        chat.http_result(old, 201, saved.clone())
            .attached
            .is_empty()
    );
    let change = chat.http_result(next, 201, saved);
    assert!(matches!(&change.attached[..], [Attached {room: 3, link: url}] if url == link));
    assert_eq!(releases(&chat), ["upload:1", "upload:2"]);
}

#[test]
fn buffered_messages_match_individual_delivery_in_every_room() {
    fn run(batched: bool) -> Chat {
        let mut chat = connected();
        let history = chat.http("/messages?");
        chat.response(history, page(vec![line(6)], 6, false));
        chat.read(true, true);
        let mut events = vec![];
        for id in 7..70 {
            let mut message = line(id);
            if id % 3 == 0 {
                message["buffer"] = json!(1);
            }
            if batched {
                events.push(("message", message.to_string()));
            } else {
                chat.frame("message", message);
            }
        }
        if batched {
            chat.input(Input::Frames {
                id: chat.stream_id(),
                inbox: waiting(events),
            });
        }
        chat
    }
    let batch = run(true);
    let single = run(false);
    assert_eq!(single.ids(), batch.ids());
    assert_eq!(batch.lines.last().unwrap().id, 68);
    assert_eq!(batch.channel().unwrap().read_up_to, 68);
    assert_eq!(batch.sidebar.mentions, single.sidebar.mentions);
    assert_eq!(batch.channels[0].mentions, 21);
    assert_eq!(batch.channels[0].unread, single.channels[0].unread);
    assert_eq!(batch.channels[0].newest, 69);
    for chat in [&single, &batch] {
        let north = &chat.sidebar.following[0];
        assert_eq!(north.server_badge.as_ref().unwrap().label, "21");
        assert_eq!(chat.sidebar.networks_badge.as_ref().unwrap().label, "21");
        assert!(chat.sidebar.has_unread());
    }
    assert_eq!(
        batch.sidebar.following[0].unread,
        single.sidebar.following[0].unread
    );
}

#[test]
fn live_chat_only_appends_keys_until_history_or_pending_rows_move() {
    let mut chat = connected();
    let history = chat.http("/messages?");
    chat.response(history, page((2..=6).map(line).collect(), 6, false));
    chat.read(true, true);
    let version = chat.row_version();
    chat.frame("message", line(7));
    assert_eq!(chat.ids(), [2, 3, 4, 5, 6, 7]);
    assert_eq!(chat.row_version(), version);
    assert!(chat.send("draft"));
    let version = chat.row_version();
    chat.frame("message", line(8));
    assert!(chat.row_version() > version);
    chat.near(true, false);
    let older = chat.http("before=");
    let version = chat.row_version();
    chat.response(
        older,
        json!({"head":8, "messages":[line(1)], "hasOlder":false, "hasNewer":false}),
    );
    assert_eq!(chat.ids(), [1, 2, 3, 4, 5, 6, 7, 8]);
    assert!(chat.row_version() > version);
}

#[test]
fn activity_noted_before_sign_in_is_reported_once_the_server_supports_it() {
    for (features, reported) in [(json!([]), false), (json!(["activity"]), true)] {
        let mut chat = Chat {
            model: Some(Model::new(Script::DESKTOP).unwrap()),
            ..Default::default()
        };
        chat.note_activity("active");
        chat.input(json!({
            "op":"start","preferred":3,"site":"http://127.0.0.1/","build":Build::stamped("1.5.0", "1.2.0"),
        }));
        let me = chat.http("/auth/me");
        chat.response(me, json!({"username":"fox"}));
        let version = chat.http("/version");
        chat.response(
            version,
            json!({"version":"1.4.0","minimumClientVersion":"1.0.0","features":features}),
        );
        let mut first = snapshot(8);
        first["connection"] = json!("link");
        chat.frame("snapshot", first);
        let sent = chat
            .effects
            .iter()
            .any(|e| matches!(e, Effect::Http { path, .. } if path.contains("/activity")));
        assert_eq!(sent, reported, "{:?}", chat.effects);
    }
}
