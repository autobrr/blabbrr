use reqwest::{Method, blocking::RequestBuilder};
use serde_json::{Value, json};

pub enum Call {
    Logout,
    Password(Value),
    Members(u64),
    Settings(u64),
    Moderate(u64, Value),
    Read(u64, u64),
    MuteRoom(u64, bool),
    Previews(u64, String),
    Preview(u64, String),
    Relay(u64, String, bool),
    Reply(u64, String),
    Search(String, Option<u64>, Option<u64>),
    Presets,
    Create(Value),
    Network(u64),
    Edit(u64, Value),
    Connect(u64, bool),
    Mute(u64, bool),
    Order(Vec<u64>),
    Remove(u64),
    Soju(Value),
    Import(Value),
    Preferences(Value),
    Words,
    SaveWords(Vec<String>),
    Matches(Vec<String>),
}

impl Call {
    pub(crate) fn build(self, client: &reqwest::blocking::Client, api: &str) -> RequestBuilder {
        use Method as M;
        let request = |method, path: String| {
            client
                .request(method, format!("{api}/{path}"))
                .header("X-Requested-With", "blabbrr")
        };
        let get = |p| request(M::GET, p);
        let put = |p, v: Value| request(M::PUT, p).json(&v);
        let post = |p, v: Value| request(M::POST, p).json(&v);
        match self {
            Self::Logout => request(M::POST, "auth/logout".into()),
            Self::Password(v) => put("auth/password".into(), v),
            Self::Members(id) => get(format!("buffers/{id}/members")),
            Self::Settings(id) => get(format!("buffers/{id}/settings")),
            Self::Moderate(id, v) => post(format!("buffers/{id}/moderate"), v),
            Self::Read(id, last) => put(format!("buffers/{id}/read"), json!({"upTo":last})),
            Self::MuteRoom(id, on) => put(format!("buffers/{id}/muted"), json!({"muted":on})),
            Self::Previews(id, choice) => {
                put(format!("buffers/{id}/previews"), json!({"previews":choice}))
            }
            Self::Preview(id, link) => {
                get(format!("buffers/{id}/preview")).query(&[("link", link)])
            }
            Self::Relay(id, nick, on) => put(
                format!("buffers/{id}/relays"),
                json!({"nick":nick,"relay":on}),
            ),
            Self::Reply(id, quote) => {
                get(format!("messages/{id}/reply-plan")).query(&[("quote", quote)])
            }
            Self::Search(q, scope, before) => {
                let mut req = get("search?limit=40".into()).query(&[("q", q)]);
                if let Some(id) = scope {
                    req = req.query(&[("buffer", id)])
                }
                if let Some(id) = before {
                    req = req.query(&[("before", id)])
                }
                req
            }
            Self::Presets => get("presets".into()),
            Self::Create(v) => post("networks".into(), v),
            Self::Network(id) => get(format!("networks/{id}")),
            Self::Edit(id, v) => put(format!("networks/{id}"), v),
            Self::Connect(id, on) => {
                put(format!("networks/{id}/connected"), json!({"connected":on}))
            }
            Self::Mute(id, on) => put(format!("networks/{id}/muted"), json!({"muted":on})),
            Self::Order(ids) => put("networks/order".into(), json!({"networks":ids})),
            Self::Remove(id) => request(M::DELETE, format!("networks/{id}")),
            Self::Soju(v) => post("soju/networks".into(), v),
            Self::Import(v) => post("soju/imports".into(), v),
            Self::Preferences(v) => request(M::PATCH, "preferences".into()).json(&v),
            Self::Words => get("mention-words".into()),
            Self::SaveWords(words) => put("mention-words".into(), json!({"words":words})),
            Self::Matches(words) => get("mention-words/preview".into())
                .query(&words.into_iter().map(|w| ("word", w)).collect::<Vec<_>>()),
        }
    }
}
