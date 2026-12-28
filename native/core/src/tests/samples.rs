use super::*;
use std::cell::RefCell;
use std::collections::{BTreeMap, BTreeSet};
use std::rc::Rc;

const DAY: i64 = 1_750_000_000_000;
const CATALOG_NAME: &str = "Pine Forest";
const CATALOG_SITE: &str = "pine.example";
const MINUTE: i64 = 60_000;
const CERTIFICATE: &str = "cdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcd";

struct Session {
    chat: Chat,
    seen: Rc<RefCell<Vec<Value>>>,
    updates: BTreeMap<&'static str, Vec<Value>>,
    answers: BTreeMap<String, Vec<Value>>,
}

impl Session {
    fn new() -> Self {
        let seen = Rc::new(RefCell::new(Vec::new()));
        let mut chat = Chat {
            model: Some(Model::new(Script::PHONE).unwrap()),
            ..Default::default()
        };
        let heard = seen.clone();
        chat.mirror(move |raw| heard.borrow_mut().push(serde_json::from_str(raw).unwrap()));
        Self {
            chat,
            seen,
            updates: BTreeMap::new(),
            answers: BTreeMap::new(),
        }
    }

    fn keep(&mut self, step: &'static str) {
        let updates = std::mem::take(&mut *self.seen.borrow_mut());
        assert!(!updates.is_empty(), "{step} sent no update");
        assert!(
            self.updates.insert(step, updates).is_none(),
            "{step} is kept twice"
        );
    }

    fn ask(&mut self, request: Value) -> Value {
        let kind = request["kind"].as_str().unwrap().to_owned();
        let model = self.chat.model.as_ref().unwrap();
        let raw = model
            .query_raw(&request.to_string())
            .unwrap_or_else(|reason| panic!("{kind} failed: {reason}"));
        let answer: Value = serde_json::from_str(&raw).unwrap();
        self.answers
            .entry(kind)
            .or_default()
            .push(json!({"request": request, "answer": answer}));
        answer
    }
}

fn said(id: u64, room: u64, minute: i64, nick: &str, text: &str) -> Value {
    json!({"id":id,"buffer":room,"ts":DAY + minute * MINUTE,"nick":nick,"text":text,"kind":"message"})
}

fn with(mut message: Value, fields: Value) -> Value {
    for (key, value) in fields.as_object().unwrap() {
        message[key] = value.clone();
    }
    message
}

fn rooms() -> Value {
    json!({"head":30,"bookmarks":[12],
        "networks":[
            {"id":1,"name":"North","nick":"fox","phase":"ready","revision":1,"connection":"fixture","icon":"https://example.org/icon.png","iconTone":"dark"},
            {"id":2,"name":"South","nick":"fox","phase":"waiting","muted":true,"revision":1,
             "untrusted":CERTIFICATE,"detail":format!("The TLS certificate is not trusted.\nSHA-256 fingerprint\n{CERTIFICATE}")},
            {"id":3,"name":"East","nick":"fox","phase":"ready","revision":1}],
        "sojuJobs":[
            {"network":1,"state":"done","chats":2,"chatsFetched":2,"fetched":40,"added":38,"present":2,"partial":true},
            {"network":3,"state":"failed","reason":"The connection to soju was lost.","chats":4,"chatsFetched":1,"fetched":12,"added":0,"present":0}],
        "sojuMoves":[
            {"network":1,"state":"moved","paused":true,"channels":[{"name":"#help","reason":"You need an invite.","needs":"invite"}]},
            {"network":3,"state":"failed","reason":"The nickname is in use.","fetched":12,"channels":[]}],
        "buffers":[
            {"id":1,"network":1,"kind":"server","name":"North","readUpTo":0,"newest":0,"unread":0,"mentions":0},
            {"id":2,"network":1,"kind":"channel","name":"#lounge","readUpTo":14,"newest":20,"unread":3,"mentions":1,"historyVersion":1,"readVersion":1,
                "topic":{"text":"Welcome to the lounge, see https://example.org/rules","by":"owl","at":DAY,
                    "style":[{"text":"Welcome","bold":true},{"text":" to the lounge, see https://example.org/rules"}]}},
            {"id":3,"network":1,"kind":"channel","name":"#help","pinned":true,"readUpTo":0,"newest":25,"unread":2,"mentions":0,"previews":"off"},
            {"id":4,"network":1,"kind":"query","name":"bitowl","readUpTo":0,"newest":26,"unread":1,"mentions":1},
            {"id":5,"network":2,"kind":"server","name":"South","readUpTo":0,"newest":0,"unread":0,"mentions":0},
            {"id":6,"network":2,"kind":"channel","name":"#quiet","muted":true,"readUpTo":0,"newest":27,"unread":4,"mentions":0},
            {"id":7,"network":3,"kind":"server","name":"East","readUpTo":0,"newest":0,"unread":0,"mentions":0},
            {"id":8,"network":3,"kind":"channel","name":"#east","readUpTo":28,"newest":28,"unread":0,"mentions":0},
            {"id":9,"network":3,"kind":"query","name":"lark","pinned":true,"readUpTo":0,"newest":0,"unread":0,"mentions":0}],
        "features":["search-zone","mention-controls","conversation-order","conversation-reset","conversation-pins","conversation-close"],
        "order":{"pinned":[9,3],"channels":[2,6,8],"direct":[4]}})
}

fn soju_draft(source: &str, fields: Value) -> Value {
    let offer = json!({"soju":"7","state":"connected","network":0,"name":"North","address":"irc.example.org:6697","tls":true,"nick":"fox",
        "username":"fox","realname":"Fox","login":"password","paused":false,"history":"available","complete":false,"templates":[],"channels":[
            {"name":"#lounge","state":"joined","detached":false,"hidden":false,"join":true,"inviteOnly":true,"key":"unknown","checked":true},
            {"name":"#old","state":"parted","detached":true,"hidden":false,"join":false,"inviteOnly":false,"key":"none","checked":false}]});
    json!({"source":source,"fields":fields,"offers":[offer,
        with(offer.clone(), json!({"soju":"8","network":3,"name":"East","history":"offline"})),
        with(offer.clone(), json!({"soju":"9","name":"Direct","direct":true}))]})
}

fn history() -> Vec<Value> {
    let event = |id, minute, nick: &str, kind: &str| {
        with(said(id, 2, minute, nick, ""), json!({"kind":kind}))
    };
    vec![
        event(5, -2 * 24 * 60, "wren", "join"),
        event(6, -2 * 24 * 60 + 1, "lark", "join"),
        event(7, -2 * 24 * 60 + 2, "lark", "quit"),
        with(said(8, 2, 0, "owl", "Morning all"), json!({"role":"op"})),
        with(
            said(9, 2, 1, "owl", "waves"),
            json!({"kind":"action","role":"op"}),
        ),
        with(
            said(10, 2, 2, "wren", "bold red and plain https://example.org/a"),
            json!({"style":[
                {"text":"bold red","bold":true,"fg":"#ff0000","bg":"#000000","italic":true,"underline":true,"strike":true,"mono":true,"reverse":true},
                {"text":" and plain https://example.org/a"}]}),
        ),
        said(11, 2, 3, "wren", "> a quoted line"),
        with(
            said(12, 2, 4, "fox", "My own line, see #help"),
            json!({"self":true,"bookmarked":true}),
        ),
        with(
            said(13, 2, 5, "owl", "fox: yes, that one"),
            json!({"role":"op","highlight":true,"reply":{"to":12,"nick":"fox","snippet":"My own line","body":"yes, that one","certainty":"addressed"}}),
        ),
        with(
            said(14, 2, 6, "bridge", "<remote> hello from the other side"),
            json!({"via":"bridge"}),
        ),
        said(15, 2, 7, "wren", "unread one"),
        with(
            said(16, 2, 8, "owl", "fox: unread two"),
            json!({"highlight":true,"role":"op","reply":{"unavailable":true,"to":3,"nick":"lark","snippet":"long gone","certainty":"tagged"}}),
        ),
        with(
            said(17, 2, 9, "North", "A notice"),
            json!({"kind":"notice"}),
        ),
        said(18, 2, 10, "wren", "unread three"),
        event(19, 11, "lark", "join"),
        said(20, 2, 12, "lark", "back again"),
    ]
}

fn open() -> Session {
    let mut session = Session::new();
    let chat = &mut session.chat;
    chat.input(json!({"op":"start","preferred":2,"site":"https://chat.example/blabbrr/"}));
    let me = chat.http("/auth/me");
    chat.response(me, json!({"username":"fox","uploadLimit":1024}));
    session.keep("start");
    session.chat.frame("snapshot", rooms());
    assert_eq!(session.chat.active, Some(2), "{}", session.chat.problem);
    session.keep("sync");
    assert!(session.updates["sync"][0]["sidebar"]["quiet"][0]["trust"].is_string());
    session.chat.frame(
        "preferences",
        json!({"revision":1,"unreadBadges":"mentions"}),
    );
    session.keep("mentions-only");
    session
        .chat
        .frame("preferences", json!({"revision":2,"unreadBadges":"all"}));
    session.keep("all-unread");
    let page = session.chat.http("/messages?");
    session.chat.response(
        page,
        json!({"head":30,"messages":history(),"hasOlder":true,"hasNewer":false}),
    );
    session.keep("history");
    session.chat.frame(
        "preferences",
        json!({"revision":3,"unreadBadges":"all","statusMessages":"margin"}),
    );
    session.keep("margin");
    session.ask(
        json!({"kind":"settings","chosen":"chat","split":false,"size":1,"device":"off","now":DAY}),
    );
    session
        .chat
        .frame("preferences", json!({"revision":4,"unreadBadges":"all"}));
    session.keep("grouped");
    let members = session.chat.http("/members");
    session.chat.response(
        members,
        json!({"members":[
            {"nick":"owl","role":"op","host":"owl@example.org","account":"owl"},
            {"nick":"wren","role":"voice","host":"wren@example.net"},{"nick":"fox","role":"op"},{"nick":"lark"},{"nick":"bridge"}],
            "may":["kick","ban","unban","quiet","unquiet","op","deop","voice","devoice","topic"]}),
    );
    session.keep("roster");
    session
        .chat
        .frame("message", said(31, 2, 20, "wren", "a live line"));
    session.keep("live");
    session.chat.frame(
        "message",
        with(
            said(32, 3, 21, "owl", "fox: over here"),
            json!({"highlight":true}),
        ),
    );
    session.keep("badges");
    assert!(session.chat.send("hello from the samples"));
    session.keep("sent");
    let send = session.chat.http("/messages");
    let echo = with(
        said(33, 2, 22, "fox", "hello from the samples"),
        json!({"self":true,"clientTag":session.chat.pending[0].tag}),
    );
    session
        .chat
        .response(send, json!({"messages":[echo.clone()],"partial":false}));
    session.keep("confirmed");
    session.chat.frame("message", echo);
    session.keep("echo");
    let target = session.chat.draft_reply(13).unwrap();
    assert!(
        session
            .chat
            .send_reply("this one is refused", Some((&target, QuoteMode::Never)))
    );
    let send = session.chat.http("/messages");
    session
        .chat
        .http_result(send, 400, json!({"error":"rejected"}));
    session.keep("failed");
    session.chat.frame(
        "notification",
        json!({"title":"owl in #help","body":"fox: over here","buffer":3,"message":32}),
    );
    session.keep("notification");
    session.chat.jump(2, Some(12));
    session.keep("jump");
    session.chat.input(json!({"op":"channel","room":2}));
    let modes = session.chat.http("/settings");
    session.chat.response(
        modes,
        json!({"settings":{"moderated":true,"inviteOnly":false,"topicLock":true,"key":"secret","limit":50,"note":"Set by services",
            "lists":[
                {"name":"bans","entries":[{"mask":"*!*@spam.example","by":"owl","at":"2025-06-15T12:00:00Z"}]},
                {"name":"quiets","entries":[],"note":"Not available here"},
                {"name":"exemptions","entries":[]},{"name":"invexes","entries":[]}]},
            "may":["kick","ban","unban","quiet","unquiet","op","deop","voice","devoice","topic"]}),
    );
    session.keep("modes");
    session.chat.frame(
        "message",
        said(
            34,
            2,
            23,
            "owl",
            "#help https://trail.test/map https://pic.test/mark.png",
        ),
    );
    session.keep("previews");
    session
}

fn questions(session: &mut Session) {
    let settings = json!({"id":1,"name":"North","address":"irc.example.org:6697","tls":true,"nick":"fox","account":"fox",
        "hasAccountPassword":true,"hasServerPassword":false,"accountPasswordState":"saved","serverPasswordState":"none",
        "inviteRevision":"1","inviteCommands":[],
        "invites":[{"id":"a","template":"/msg bot invite {key}","state":"saved"},{"id":"b","once":true,"state":"saved"}],
        "inviteSecrets":[{"name":"key","state":"saved","usedBy":["a"]}],
        "connected":true,"website":"https://example.org","guessedWebsite":CATALOG_SITE});
    let preset = json!({"id":"custom","name":"Another network","network":"Any IRC server","address":"","tls":true,
        "fields":[
            {"name":"key","label":"Invite key","help":"From your profile","secret":true,"required":true,"fill":[]},
            {"name":"invite_command","label":"Chat invite","default":"Bot join USERNAME IRCKEY","fill":["USERNAME","IRCKEY"],"required":true,"secret":true},
            {"name":"auth.account","label":"Account","help":"Leave it empty when the network has no accounts.","secret":false,"required":false,"fill":[]}],
        "announce":["#announce"],"bots":["alphabot"],"chat":["#alpha"],"keyPage":"https://alpha.example/profile"});
    let review = json!({"token":"t","name":"soju","address":"bouncer.example:6697","tls":true,"nick":"fox","username":"fox",
        "realname":"Fox","complete":true,"templates":[],
        "targets":[{"id":1,"name":"North","channels":[
            {"name":"#lounge","state":"joined","detached":false,"hidden":false,"join":true},
            {"name":"#old","state":"parted","detached":true,"hidden":false,"join":false}]}]});
    for request in [
        json!({"kind":"interruptedSends"}),
        json!({"kind":"copySelection","parts":[["owl","Morning all"],["fox","My own line"]]}),
        json!({"kind":"draftReply","id":13}),
        json!({"kind":"composer","text":"hello","prefix":null}),
        json!({"kind":"composer","text":"owl: hello","prefix":"owl: "}),
        json!({"kind":"composer","text":"/nonsense","prefix":null}),
        json!({"kind":"composerPaste","files":[{"name":""}],"text":"pasted"}),
        json!({"kind":"attachLink","text":"see ","caret":4,"link":"https://example.org/a.png"}),
        json!({"kind":"pingDraft"}),
        json!({"kind":"isWordList","text":"alpha, beta"}),
        json!({"kind":"unavailable"}),
        json!({"kind":"secure"}),
        json!({"kind":"checkPassword","lengths":{"current":8,"next":3,"again":3},"same":true}),
        json!({"kind":"checkPassword","lengths":{"current":8,"next":12,"again":12},"same":true}),
        json!({"kind":"themes","query":""}),
        json!({"kind":"themes","query":"no such theme"}),
        json!({"kind":"appearance","choice":{"theme":"meridian","mode":"system","variations":{}},"preview":null,"dark":false}),
        json!({"kind":"appearance","choice":{"theme":"meridian","mode":"dark","variations":{}},"preview":"darcula","dark":true}),
        json!({"kind":"networkMenu","id":1,"folded":false}),
        json!({"kind":"networkMenu","id":2,"folded":true}),
        json!({"kind":"orderReset","channelsOf":1}),
        json!({"kind":"orderReset","channelsOf":null}),
        json!({"kind":"orderReset","channelsOf":999}),
        json!({"kind":"directChats","drafts":[]}),
        json!({"kind":"directChats","drafts":[3]}),
        json!({"kind":"directChats","drafts":[3],"view":{"network":1,"text":"no such chat","accepted":[3]}}),
        json!({"kind":"order","id":1,"over":3}),
        json!({"kind":"order","id":1,"over":2}),
        json!({"kind":"searchPanel","text":"","place":"here","status":{"failed":false,"empty":false,"count":null,"more":false,"loadingMore":false,"query":null}}),
        json!({"kind":"searchPanel","text":"from:owl hello","place":"everywhere","status":{"failed":false,"empty":false,"count":2,"more":true,"loadingMore":false,"query":null}}),
        json!({"kind":"searchPanel","text":"hello","place":"mentions","status":{"failed":true,"empty":false,"count":null,"more":false,"loadingMore":false,"query":null}}),
        json!({"kind":"search","text":"hello","place":"here","move":0}),
        json!({"kind":"site","site":"example.org","hide":true}),
        json!({"kind":"gif","id":12,"link":"https://example.org/circle.gif","reducedMotion":false,"inView":true,"shown":true,"hovered":false,"toggle":false}),
        json!({"kind":"previewOptions","id":2,"site":"example.org"}),
        json!({"kind":"previewOptions","id":3,"site":"example.org"}),
        json!({"kind":"anchor","id":12}),
        json!({"kind":"conversation","id":1,"privateChat":false,"name":"","key":"","saving":false}),
        json!({"kind":"conversation","id":1,"privateChat":true,"name":"wren","key":"","saving":false}),
        json!({"kind":"conversation","id":1,"privateChat":false,"name":"#new","key":"secret","saving":true}),
        json!({"kind":"nickActions","nick":"owl"}),
        json!({"kind":"roomMenu","id":1}),
        json!({"kind":"roomMenu","id":2}),
        json!({"kind":"roomMenu","id":3}),
        json!({"kind":"roomMenu","id":4}),
        json!({"kind":"roomMenu","id":6}),
        json!({"kind":"roomMenu","id":9,"collapsed":{"networks":[]}}),
        json!({"kind":"conversationDrag","id":2,"collapsed":{"networks":[]}}),
        json!({"kind":"conversationDrag","id":1,"collapsed":{"networks":[]}}),
        json!({"kind":"conversationDrop","id":2,"collapsed":{"networks":[]},"list":"pinned","index":1}),
        json!({"kind":"conversationDrop","id":2,"collapsed":{"networks":[]},"list":"network:3","index":0}),
        json!({"kind":"conversationDrop","id":2,"collapsed":{"networks":[]},"list":"direct","index":0}),
        json!({"kind":"deletion","id":2,"messages":null}),
        json!({"kind":"deletion","id":2,"messages":40}),
        json!({"kind":"deletion","id":3,"messages":1}),
        json!({"kind":"deletion","id":1,"messages":0}),
        json!({"kind":"channelPanel","id":2,"drafts":{}}),
        json!({"kind":"channelPanel","id":2,"drafts":{"topic":{"base":"Welcome","text":"A new topic"},"key":{"base":"secret","text":""}}}),
        json!({"kind":"people","filter":""}),
        json!({"kind":"people","filter":"no such person"}),
        json!({"kind":"moderation","room":2,"nick":"wren"}),
        json!({"kind":"moderation","room":2,"nick":"owl"}),
        json!({"kind":"moderation","room":2,"nick":"owl","draft":{"action":"ban","reason":"spam","reach":"host","kick":true}}),
        json!({"kind":"moderation","room":2,"nick":"owl","draft":{"action":"kick","reason":""}}),
        json!({"kind":"moderation","room":2,"nick":"owl","draft":{"action":"quiet","reason":""}}),
        json!({"kind":"soju","draft":null,"working":false}),
        json!({"kind":"soju","draft":soju_draft("setup", json!({"soju-way":"keep","soju-history":"yes"})),"working":false}),
        json!({"kind":"soju","draft":soju_draft("setup", json!({"soju-way":"move","soju-0-channels":"yes","soju-0-address":"irc.example.org:6697",
            "soju-0-nick":"fox","soju-0-tls":"yes","soju-0-untrusted":CERTIFICATE})),"working":false}),
        json!({"kind":"soju","draft":soju_draft("older", json!({"soju-way":"keep"})),"working":true}),
        json!({"kind":"sojuProgress"}),
        json!({"kind":"wheel","origin":"chat","dx":12.0,"at":0.0}),
        json!({"kind":"wheel","origin":"chat","dx":600.0,"at":5000.0}),
        json!({"kind":"quiet","room":null}),
        json!({"kind":"quiet","room":2}),
        json!({"kind":"unreadTarget","backwards":false}),
        json!({"kind":"conversationTarget","collapsed":{"pinned":false,"direct":false,"following":false,"muted":false,"networks":[]},"backwards":false}),
        json!({"kind":"jump","query":"","docking":null}),
        json!({"kind":"jump","query":"help","docking":null}),
        json!({"kind":"jump","query":"zzzz no match","docking":null}),
        json!({"kind":"appendSearchFilter","text":"hello","example":"from:zeph"}),
        json!({"kind":"appendMention","text":"hi","nick":"owl"}),
        json!({"kind":"guardDraft","text":"/quit"}),
        json!({"kind":"guardDraft","text":"/oper fox a-password"}),
        json!({"kind":"recall","text":"","direction":-1}),
        json!({"kind":"mentionTrigger","text":"hi @ow","caret":6}),
        json!({"kind":"mentionTrigger","text":"hi :smi","caret":7}),
        json!({"kind":"mentions","recent":[],"text":"hi @ow","caret":6,"point":null,"dismissed":null,"key":null,"plain":false}),
        json!({"kind":"mentions","recent":[],"text":"hi @","caret":4,"point":null,"dismissed":null,"key":"ArrowDown","plain":true}),
        json!({"kind":"mentions","recent":[],"text":"hi @","caret":4,"point":null,"dismissed":null,"key":"Enter","plain":true}),
        json!({"kind":"mentions","recent":[],"text":"hi @","caret":4,"point":null,"dismissed":null,"key":"Escape","plain":true}),
        json!({"kind":"mentions","recent":[],"text":"hi @zzzz","caret":8,"point":null,"dismissed":null,"key":null,"plain":false}),
        json!({"kind":"mentions","recent":["😄"],"text":"hi :smi","caret":7,"point":null,"dismissed":null,"key":null,"plain":false}),
        json!({"kind":"mentions","recent":[],"text":"hi :smi","caret":7,"point":null,"dismissed":null,"key":"Enter","plain":true}),
        json!({"kind":"emojiPicker","query":"","category":0,"recent":["😄"]}),
        json!({"kind":"emojiPicker","query":"thumbs up","category":0,"recent":[]}),
        json!({"kind":"emojiEdit","text":"hi :smile:","caret":10,"action":{"kind":"input"},"recent":[]}),
        json!({"kind":"emojiEdit","text":"hi 😄","caret":5,"action":{"kind":"undo"},"recent":["😄"]}),
        json!({"kind":"emojiEdit","text":"hi :smi","caret":7,"action":{"kind":"pick","base":"😄"},"recent":[]}),
        json!({"kind":"emojiEdit","text":"hi ","caret":3,"action":{"kind":"insert","base":"👍","start":3},"recent":["😄"]}),
        json!({"kind":"complete","text":"ow","caret":2,"nick":null,"previous":null}),
        json!({"kind":"reply","direction":-1,"current":null}),
    ] {
        session.ask(request);
    }
    for chosen in [
        Value::Null,
        json!("chat"),
        json!("appearance"),
        json!("interface"),
        json!("notifications"),
        json!("networks"),
        json!("uploads"),
        json!("storage"),
        json!("account"),
    ] {
        for device in ["off", "blocked"] {
            session.ask(json!({"kind":"settings","chosen":chosen,"split":false,"size":1,"device":device,"now":DAY}));
        }
    }
    let look = json!({"theme":"meridian","font":"fira-code"});
    let panel = session.ask(json!({"kind":"settings","chosen":"appearance","split":false,"size":1,"device":"off","now":DAY,"look":look}));
    assert_eq!(
        panel["menu"][1]["summary"],
        "Meridian. Chat in Fira Code. Default text."
    );
    for status in ["loading", "ready", "failed"] {
        let panel = session.ask(json!({"kind":"chatFont","saved":"inter","trial":{"id":"fira-code","status":status},"now":DAY}));
        let shown = if status == "ready" {
            "fira-code"
        } else {
            "inter"
        };
        assert_eq!(panel["shown"], shown);
        assert_eq!(panel["ready"], status == "ready");
        assert!(!panel["rows"].as_array().unwrap().is_empty());
    }
    session.ask(json!({"kind":"chatFont","saved":"unknown","trial":null,"now":DAY}));
    session.chat.storage(crate::storage::StorageAction::Enter);
    let report = session.chat.http("/storage");
    let forever = json!({"days":0,"count":0,"includeEarlier":false});
    session.chat.response(
        report,
        json!({"revision":1,"default":forever,"expired":0,"lastCheck":0,"paused":false,"fileBytes":4096,"databaseBytes":4096,"walBytes":0,"reusableBytes":0,
            "networks":[{"id":1,"name":"North","rule":null}],
            "rooms":[{"id":2,"network":1,"name":"#lounge","kind":"channel","type":"auto","detectedBy":CATALOG_NAME,
                "rule":null,"effective":forever,"source":"default","closed":false}]}),
    );
    session
        .chat
        .storage(crate::storage::StorageAction::Select("room-2"));
    let panel = session.ask(json!({"kind":"settings","chosen":"storage","split":false,"size":1,"device":"off","now":DAY}));
    assert!(panel["storage"]["scope"]["channel"]["auto"].is_string());
    let attempt = session.ask(json!({"kind":"beginCopy","id":12}));
    session.ask(json!({"kind":"finishCopy","id":12,"attempt":attempt.as_u64().unwrap_or(1),"accepted":true}));
    let draft = session.ask(json!({"kind":"initialNetwork","settings":settings}));
    session.ask(json!({"kind":"networkEditor","name":"North","settings":settings,"draft":draft,"saving":false}));
    let waiting = with(
        settings,
        json!({
            "id":2,"name":"South","connected":false,"invites":[],"inviteSecrets":[],
            "pins":["ab".repeat(32)],"untrusted":CERTIFICATE,
            "onConnect":{
                "revision":"r1","enabled":true,"saveOperator":false,"operator":"none","secrets":{"key":"saved"},
                "rows":[
                    {"id":"a","template":"/mode +R","state":"none"},
                    {"id":"b","template":"/msg Bot auth ${secret:key}","state":"none"},
                    {"id":"c","state":"saved"}
                ]
            }
        }),
    );
    let draft = session.ask(json!({"kind":"initialNetwork","settings":waiting}));
    let editor = session.ask(json!({"kind":"networkEditor","name":"South","settings":waiting,"draft":draft,"saving":false}));
    let fields = editor["form"]["fields"].as_array().unwrap();
    let commands = fields.iter().find(|f| f["kind"] == "commands").unwrap();
    assert_eq!(commands["rows"][1]["up"]["order"], json!([1, 0, 2]));
    assert_eq!(commands["rows"][2]["masked"], true);
    assert!(fields.iter().any(|f| f["key"] == "connect-key"));
    assert!(fields.iter().any(|f| f["key"] == "trustCertificate"));
    session.ask(
        json!({"kind":"networkEditor","name":"North","settings":null,"draft":null,"saving":false}),
    );
    let draft = session.ask(json!({"kind":"initialSetup","preset":preset}));
    session.ask(json!({"kind":"setup","draft":draft,"saving":false}));
    session.ask(json!({"kind":"whole","draft":draft,"key":"invite_command"}));
    let draft = json!({"review":review,"fields":{}});
    session.ask(json!({"kind":"directMove","draft":draft,"working":false}));
    session.ask(json!({"kind":"directStep","draft":draft,"stage":"login"}));
    let draft = json!({"review":review,"fields":{"direct-target":"1","direct-stage":"channels","direct-address":review["address"]}});
    session.ask(json!({"kind":"directMove","draft":draft,"working":false}));
}

fn welcome() -> Session {
    let mut session = Session::new();
    let chat = &mut session.chat;
    chat.input(json!({"op":"start","preferred":null,"site":"https://chat.example/blabbrr/"}));
    let me = chat.http("/auth/me");
    chat.response(me, json!({"username":"fox"}));
    chat.frame("snapshot", json!({"head":0,"networks":[],"buffers":[]}));
    session.keep("welcome");
    let stages = &session.updates["welcome"];
    assert!(
        stages
            .iter()
            .any(|update| update["view"]["stage"]["kind"] == "welcome")
    );
    session
}

fn locked() -> Session {
    let mut session = Session::new();
    session
        .chat
        .input(json!({"op":"start","preferred":null,"site":"https://chat.example/blabbrr/"}));
    let me = session.chat.http("/auth/me");
    session.chat.http_result(me, 401, json!(null));
    let check = session.chat.http("/auth/check-setup");
    session.chat.response(check, json!({"setupRequired":false}));
    session.keep("locked");
    session.ask(json!({"kind":"gate","checking":false}));
    session.ask(json!({"kind":"gate","checking":true}));
    session.ask(json!({"kind":"gateProblem","lengths":{"username":0,"password":0},"same":true}));
    session.ask(json!({"kind":"gateProblem","lengths":{"username":3,"password":12},"same":true}));
    session
}

fn shape(at: &str, value: &Value, found: &mut BTreeMap<String, BTreeSet<&'static str>>) {
    let kind = match value {
        Value::Null => "null",
        Value::Bool(_) => "bool",
        Value::Number(_) => "number",
        Value::String(_) => "string",
        Value::Array(_) => "array",
        Value::Object(_) => "object",
    };
    found.entry(at.to_owned()).or_default().insert(kind);
    match value {
        Value::Array(items) => {
            for item in items {
                shape(&format!("{at}[]"), item, found);
            }
        }
        Value::Object(fields) => {
            for (key, item) in fields {
                let numbered = !key.is_empty() && key.bytes().all(|byte| byte.is_ascii_digit());
                shape(
                    &format!("{at}.{}", if numbered { "*" } else { key }),
                    item,
                    found,
                );
            }
        }
        _ => {}
    }
}

#[test]
fn mobile_hosts_receive_the_first_preview_and_the_full_list() {
    let session = open();
    let transcript = session.updates["previews"][0]["transcript"]
        .as_array()
        .unwrap();
    let row = &transcript.last().unwrap()["insert"]["rows"][0];
    assert_eq!(row["preview"], "https://trail.test/map");
    assert_eq!(
        row["previews"],
        json!(["https://trail.test/map", "https://pic.test/mark.png"])
    );
}

#[test]
fn samples_cover_every_question_and_update() {
    let mut open = open();
    questions(&mut open);
    open.chat.attach(
        2,
        vec![Attachment::Bytes {
            name: "cat.png".into(),
            bytes: vec![1, 2, 3],
        }],
        None,
    );
    open.keep("upload");
    for _ in 0..2 {
        let prompt = open.chat.upload.as_ref().unwrap().id;
        open.chat.answer_upload(prompt, true);
    }
    let upload = open.chat.http("/uploads?");
    open.chat.http_result(
        upload,
        201,
        json!({"url":"uploads/k3wq9d2mzp7abc5x/cat.png","name":"cat.png","size":3}),
    );
    open.keep("attached");
    open.chat.frame(
        "upload-destinations",
        json!({"services":["chibisafe","zipline","s3"],"destinations":[
            {"version":{"id":"vault","configuration":"c1","credential":"k1"},"uploadBase":"https://files.example/","readBase":"https://files.example/",
             "name":"Vault","service":"chibisafe","allowed":true,"credential":"saved"}]}),
    );
    open.keep("destinations");
    for device in ["off", "blocked"] {
        open.ask(json!({"kind":"settings","chosen":"uploads","split":false,"size":1,"device":device,"now":DAY}));
    }
    open.chat.attach(
        2,
        vec![Attachment::Bytes {
            name: "notes.txt".into(),
            bytes: vec![1, 2, 3],
        }],
        None,
    );
    open.keep("route");
    let prompt = open.chat.upload.as_ref().unwrap().id;
    open.chat.choose_route(prompt, 1);
    open.keep("routed");
    let prompt = open.chat.upload.as_ref().unwrap().id;
    open.chat.answer_upload(prompt, false);
    open.keep("unrouted");
    open.chat.command(2, "/oper");
    open.keep("operator");
    open.chat.frame("message", json!({"id":"not a message"}));
    open.keep("problem");
    open.chat.open(4);
    let page = open.chat.http("/buffers/4/messages?");
    open.chat
        .http_result(page, 500, json!({"error":"The history did not load"}));
    open.keep("history-failed");
    open.chat.frame("error", Value::Null);
    open.chat.advance_clock(60_000);
    open.chat.input(json!({"op":"tick"}));
    open.keep("offline");
    let locked = locked();
    let mut updates = open.updates;
    updates.extend(locked.updates);
    updates.extend(welcome().updates);
    let mut answers = open.answers;
    answers.extend(locked.answers);

    for (kind, samples) in &answers {
        assert!(
            samples.iter().any(|sample| !sample["answer"].is_null()),
            "{kind} only answers null"
        );
    }
    let asked: BTreeSet<&str> = answers.keys().map(String::as_str).collect();
    let known: BTreeSet<&str> = QUESTIONS.iter().copied().collect();
    assert_eq!(
        asked, known,
        "Give every question a sample in native/core/src/tests/samples.rs"
    );

    let shown = updates
        .values()
        .flatten()
        .chain(answers.values().flatten().map(|sample| &sample["answer"]));
    for value in shown {
        let text = value.to_string();
        assert!(
            !text.to_lowercase().contains("tracker")
                && !text.contains(CATALOG_NAME)
                && !text.contains(CATALOG_SITE),
            "Give the phone clients their own wording in web/src/native/phone.ts: {text}"
        );
    }

    let mut found = BTreeMap::new();
    for update in updates.values().flatten() {
        shape("update", update, &mut found);
    }
    for (kind, samples) in &answers {
        for sample in samples {
            shape(&format!("answer.{kind}"), &sample["answer"], &mut found);
        }
    }
    let lines: Vec<String> = found
        .iter()
        .map(|(path, kinds)| {
            format!(
                "{path} {}",
                kinds.iter().copied().collect::<Vec<_>>().join("|")
            )
        })
        .collect();

    if let Some(directory) = std::env::var_os("BLABBRR__SAMPLES") {
        let directory = std::path::PathBuf::from(directory);
        std::fs::create_dir_all(&directory).unwrap();
        let samples = json!({"updates": updates, "answers": answers});
        std::fs::write(
            directory.join("samples.json"),
            serde_json::to_vec_pretty(&samples).unwrap(),
        )
        .unwrap();
        std::fs::write(directory.join("shape.txt"), lines.join("\n") + "\n").unwrap();
    }
}
