use blabbrr_mobile::{Client, Host};
use serde_json::{Value, json};
use std::{
    path::PathBuf,
    sync::{Mutex, mpsc},
    time::Duration,
};

struct Recorder {
    out: PathBuf,
    count: Mutex<u32>,
    updates: Mutex<mpsc::Sender<Value>>,
}

impl Recorder {
    fn write(&self, kind: &str, json: &str) {
        let mut count = self.count.lock().unwrap();
        *count += 1;
        std::fs::write(self.out.join(format!("{:03}-{kind}.json", *count)), json).unwrap();
    }
}

impl Host for Recorder {
    fn update(&self, json: &str) {
        self.write("update", json);
        let _ = self
            .updates
            .lock()
            .unwrap()
            .send(serde_json::from_str(json).unwrap());
    }
    fn event(&self, json: &str) {
        self.write("event", json);
    }
    fn picture(&self, id: u64, bytes: Option<&[u8]>) {
        self.write(
            "picture",
            &json!({"id":id,"bytes":bytes.map(<[u8]>::len)}).to_string(),
        );
    }
    fn load_session(&self, _: &str) -> Option<String> {
        None
    }
    fn save_session(&self, _: &str, _: Option<&str>) -> bool {
        true
    }
}

fn main() {
    let args: Vec<String> = std::env::args().skip(1).collect();
    let [server, username, password, out, script @ ..] = args.as_slice() else {
        panic!("usage: probe SERVER USERNAME PASSWORD OUT [SCRIPT]");
    };
    let out = PathBuf::from(out);
    std::fs::create_dir_all(&out).unwrap();
    let (updates, seen) = mpsc::channel();
    let host = Recorder {
        out: out.clone(),
        count: Mutex::new(0),
        updates: Mutex::new(updates),
    };
    let client = Client::start(host, out.join("data"));
    let wait = |what: &str, matches: &dyn Fn(&Value) -> bool| loop {
        let update = seen
            .recv_timeout(Duration::from_secs(20))
            .unwrap_or_else(|_| panic!("no update with {what}"));
        if matches(&update) {
            return update;
        }
    };
    let ask = |name: &str, request: Value| {
        let answer = client.ask(request);
        std::fs::write(out.join(format!("ask-{name}.json")), answer.to_string()).unwrap();
        answer
    };

    client.send(json!({"op":"connect","server":server,"remember":false}));
    wait("a locked gate", &|update| {
        update["view"]["auth"] == "locked"
    });
    ask("gate", json!({"kind":"gate","checking":false}));
    client.send(json!({"op":"authenticate","username":username,"password":password,"again":"","remember":false}));
    let synced = wait("a synced session", &|update| {
        update["view"]["synced"] == true && update["channels"].is_array()
    });
    let rooms = synced["channels"].as_array().unwrap();
    let room = rooms
        .iter()
        .find(|room| room["kind"] == "channel" && room["name"] == "#lounge")
        .or_else(|| rooms.iter().find(|room| room["kind"] == "channel"))
        .expect("a channel");
    let id = room["id"].as_u64().unwrap();
    client.send(json!({"op":"open","room":id}));
    wait("a transcript", &|update| {
        update["transcript"]
            .as_array()
            .is_some_and(|parts| !parts.is_empty())
            && update["view"]["active"] == id
    });
    wait("a roster", &|update| update["roster"]["state"] == "ready");

    if let Some(script) = script.first() {
        let text = std::fs::read_to_string(script)
            .expect("a script")
            .replace("\"$room\"", &id.to_string())
            .replace("\"$network\"", &room["network"].to_string());
        for line in text.lines().filter(|line| !line.trim().is_empty()) {
            let step: Value = serde_json::from_str(line).expect("a JSON object per line");
            if let Some(ms) = step["sleep"].as_u64() {
                std::thread::sleep(Duration::from_millis(ms));
            } else if step["send"].is_object() {
                client.send(step["send"].clone());
            } else {
                ask(
                    step["name"].as_str().unwrap_or("answer"),
                    step["ask"].clone(),
                );
            }
        }
        std::thread::sleep(Duration::from_millis(500));
        println!("wrote {}", out.display());
        return;
    }

    ask(
        "composer",
        json!({"kind":"composer","text":"hello","prefix":null}),
    );
    ask(
        "composer-reply",
        json!({"kind":"composer","text":"","prefix":"sunfern"}),
    );
    ask("people", json!({"kind":"people","filter":""}));
    ask("roomMenu", json!({"kind":"roomMenu","id":id}));
    ask(
        "networkMenu",
        json!({"kind":"networkMenu","id":room["network"],"folded":false}),
    );
    ask("jump", json!({"kind":"jump","query":"","docking":null}));
    ask(
        "jump-query",
        json!({"kind":"jump","query":"set","docking":null}),
    );
    ask("quiet", json!({"kind":"quiet","room":null}));
    ask("quiet-room", json!({"kind":"quiet","room":id}));
    ask(
        "searchPanel",
        json!({"kind":"searchPanel","text":"","place":"here","status":{"kind":"idle"}}),
    );
    ask(
        "search",
        json!({"kind":"search","text":"hardlinks","place":"here","move":0}),
    );
    ask("themes", json!({"kind":"themes","query":""}));
    ask(
        "appearance",
        json!({"kind":"appearance","choice":{"theme":"blabbrr","mode":"system","variations":{}},"preview":null,"dark":true}),
    );
    ask(
        "nickActions",
        json!({"kind":"nickActions","nick":"sunfern"}),
    );
    ask(
        "moderation",
        json!({"kind":"moderation","room":id,"nick":"sunfern"}),
    );
    ask(
        "mentions",
        json!({"kind":"mentions","text":"@su","caret":3,"point":null,"dismissed":null,"key":null,"plain":true}),
    );
    ask(
        "complete",
        json!({"kind":"complete","text":"su","caret":2,"nick":null,"previous":null}),
    );
    ask(
        "conversation",
        json!({"kind":"conversation","id":room["network"],"privateChat":false,"name":"","key":"","saving":false}),
    );
    ask(
        "soju",
        json!({"kind":"soju","networks":null,"username":"","skipped":[],"working":false}),
    );
    for section in [
        "chat",
        "appearance",
        "interface",
        "notifications",
        "networks",
        "uploads",
        "storage",
        "account",
    ] {
        ask(
            &format!("settings-{section}"),
            json!({"kind":"settings","chosen":section,"split":false,"size":1,"device":"off","now":1_797_000_000_000u64}),
        );
    }
    ask(
        "chatFont",
        json!({"kind":"chatFont","saved":"theme","trial":{"id":"fira-code","status":"ready"},"now":1_797_000_000_000u64}),
    );
    ask(
        "settings-menu",
        json!({"kind":"settings","chosen":null,"split":false,"size":1,"device":"off","now":1_797_000_000_000u64}),
    );
    client.send(json!({"op":"channel","room":id}));
    std::thread::sleep(Duration::from_millis(1500));
    ask(
        "channelPanel",
        json!({"kind":"channelPanel","id":id,"drafts":{}}),
    );
    client.send(json!({"op":"call","id":9001,"method":"presets","args":[]}));
    client.send(json!({"op":"call","id":9002,"method":"networkSettings","args":[room["network"]]}));
    client.send(json!({"op":"call","id":9003,"method":"search","args":["hardlinks",null,null,0]}));
    client.send(json!({"op":"send","text":"hello from the probe","reply":null,"quote":"auto"}));
    std::thread::sleep(Duration::from_secs(4));
    ask(
        "composer-after",
        json!({"kind":"composer","text":"","prefix":null}),
    );
    println!("wrote {}", out.display());
}
