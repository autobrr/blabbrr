mod api;
mod transport;
pub use api::Call;
use serde::Deserialize;
use serde_json::Value;
use transport::Connection;
pub use transport::{Login, SessionStore};
use uuid::Uuid;

#[derive(Deserialize, Debug, Clone, Default)]
#[serde(rename_all = "camelCase")]
pub struct Message {
    pub id: u64,
    pub buffer: u64,
    pub ts: i64,
    pub nick: String,
    pub text: String,
    pub kind: String,
    pub client_tag: Option<String>,
    #[serde(default)]
    pub highlight: bool,
    #[serde(default, rename = "self")]
    pub mine: bool,
    pub reply: Option<Reply>,
    pub via: Option<String>,
    pub role: Option<String>,
    #[serde(default)]
    pub style: Vec<Value>,
}

#[derive(Deserialize, Debug, Clone)]
pub struct Reply {
    pub to: u64,
    pub nick: String,
    pub snippet: String,
    pub body: Option<String>,
    pub certainty: String,
}

#[derive(Deserialize, Debug)]
#[serde(rename_all = "camelCase")]
pub struct Page {
    pub messages: Vec<Message>,
    pub has_older: bool,
    pub has_newer: bool,
}

#[derive(Deserialize, Debug, Default)]
#[serde(rename_all = "camelCase", default)]
pub struct Channel {
    pub id: u64,
    pub network: u64,
    pub name: String,
    pub topic: Option<Topic>,
    pub kind: String,
    pub newest: u64,
    pub read_up_to: u64,
    pub unread: u64,
    pub mentions: u64,
    pub muted: bool,
    pub closed: bool,
    pub previews: String,
}
#[derive(Deserialize, Debug)]
pub struct Topic {
    pub text: String,
    pub by: Option<String>,
}

#[derive(Deserialize, Debug, Default)]
#[serde(default)]
pub struct Network {
    pub id: u64,
    pub name: String,
    pub nick: String,
    pub phase: String,
    pub detail: String,
    pub muted: bool,
    pub revision: u64,
    pub icon: String,
}
#[derive(Deserialize, Debug)]
pub struct Snapshot {
    pub head: u64,
    networks: Vec<Network>,
    buffers: Vec<Channel>,
    #[serde(default)]
    preferences: Value,
}

#[derive(Deserialize, Debug)]
#[serde(rename_all = "camelCase")]
pub struct Read {
    pub buffer: u64,
    read_up_to: u64,
    unread: u64,
    mentions: u64,
}

#[derive(Debug, Clone, Copy, Default, PartialEq)]
pub enum Cursor {
    #[default]
    Latest,
    Before(u64),
    After(u64),
    Around(u64),
}

#[derive(Debug, Clone, PartialEq, Eq, Hash)]
pub enum Picture {
    Icon(u64, String),
    Preview(String),
}

#[derive(Debug)]
pub enum Event {
    Online(Snapshot),
    Network(Network),
    Incoming(Message),
    Buffer(Channel),
    Read(Read),
    Revised(u64, Vec<Message>),
    Members(u64),
    Preferences(Value),
    Order(Vec<u64>),
    Removed(u64),
    Reset,
    Disconnected,
    LoginFailed(String),
    History {
        generation: u64,
        page: Option<Page>,
    },
    Sent {
        tag: String,
        messages: Vec<Message>,
        partial: bool,
        opened: Option<u64>,
        note: Option<String>,
    },
    SendFailed(String, String),
    Response(u64, Result<Value, String>),
    Notice(String),
}

#[derive(Default, PartialEq, Debug)]
pub enum Link {
    #[default]
    Connecting,
    Live,
    Reconnecting,
    Refused,
}

#[derive(Default)]
pub struct Pending {
    pub room: u64,
    pub text: String,
    pub failed: bool,
    tag: String,
    pub reply: Option<(u64, String)>,
}

#[derive(Default)]
pub struct Chat {
    connection: Option<Connection>,
    pub link: Link,
    pub networks: Vec<Network>,
    pub channels: Vec<Channel>,
    pub preferences: Value,
    pub active: Option<u64>,
    pub lines: Vec<Message>,
    pub pending: Option<Pending>,
    pub partial: bool,
    pub loading: bool,
    pub history_failed: bool,
    pub has_newer: bool,
    pub notice: String,
    pub target: Option<u64>,
    has_older: bool,
    arrivals: Vec<Message>,
    generation: u64,
    row_version: u64,
    cursor: Cursor,
    read_requests: std::collections::HashMap<u64, u64>,
}

impl Chat {
    pub fn connect(
        login: Login,
        notify: impl Fn(Event) + Send + Sync + 'static,
    ) -> Result<Self, String> {
        Ok(Self {
            connection: Some(Connection::connect(login, notify)?),
            ..Self::default()
        })
    }
    pub fn picture(&self, key: Picture, done: impl FnOnce(Option<Vec<u8>>) + Send + 'static) {
        if let Some(connection) = &self.connection {
            connection.picture(key, done)
        }
    }
    pub fn request(&self, id: u64, call: Call) {
        if let Some(client) = &self.connection {
            client.request(id, call)
        }
    }
    pub fn channel(&self) -> Option<&Channel> {
        self.channels.iter().find(|c| Some(c.id) == self.active)
    }
    pub fn network(&self) -> Option<&Network> {
        let id = self.channel()?.network;
        self.networks.iter().find(|n| n.id == id)
    }
    pub fn open(&mut self, id: u64) {
        let unread = self
            .channels
            .iter()
            .find(|c| c.id == id && c.unread >= 50 && c.read_up_to > 0)
            .map(|c| c.read_up_to);
        self.jump(id, unread);
    }
    pub fn jump(&mut self, id: u64, target: Option<u64>) {
        self.active = Some(id);
        self.arrivals.clear();
        self.lines.clear();
        self.generation += 1;
        self.row_version += 1;
        self.loading = false;
        self.has_older = true;
        self.has_newer = target.is_some();
        self.target = target;
        self.load(target.map_or(Cursor::Latest, Cursor::Around));
    }
    fn load(&mut self, cursor: Cursor) -> bool {
        let (Some(room), Some(client)) = (self.active, &self.connection) else {
            return false;
        };
        if self.loading {
            return false;
        }
        self.cursor = cursor;
        self.history_failed = false;
        self.loading = true;
        client.history(room, cursor, self.generation);
        true
    }
    pub fn read_marker(&self) -> Option<u64> {
        let c = self.channel()?;
        (c.unread > 0 && c.read_up_to > 0).then_some(c.read_up_to)
    }
    pub fn load_older(&mut self) -> bool {
        self.has_older
            && self.load(
                self.lines
                    .first()
                    .map_or(Cursor::Latest, |m| Cursor::Before(m.id)),
            )
    }
    pub fn load_newer(&mut self) -> bool {
        self.has_newer
            && self
                .lines
                .last()
                .map(|m| m.id)
                .is_some_and(|last| self.load(Cursor::After(last)))
    }
    pub fn retry_history(&mut self) {
        self.load(self.cursor);
    }
    pub fn mark_read(&mut self) {
        if self.has_newer || self.link != Link::Live || self.target.is_some() {
            return;
        }
        let (Some(c), Some(last)) = (self.channel(), self.lines.last()) else {
            return;
        };
        if self.loading
            || last.id < c.newest
            || last.id <= c.read_up_to
            || self.read_requests.contains_key(&c.id)
        {
            return;
        }
        let id = c.id;
        self.request(0, Call::Read(id, last.id));
        self.read_requests.insert(id, last.id);
    }
    pub fn send(&mut self, text: &str) -> bool {
        self.send_reply(text, None)
    }
    pub fn send_reply(&mut self, text: &str, reply: Option<(u64, String)>) -> bool {
        let (Some(room), Some(client)) = (self.active, &self.connection) else {
            return false;
        };
        let text = text.trim();
        if text.is_empty() || self.pending.is_some() || self.link != Link::Live {
            return false;
        }
        let pending = Pending {
            room,
            text: text.into(),
            tag: Uuid::new_v4().to_string(),
            reply,
            failed: false,
        };
        client.send(&pending);
        self.pending = Some(pending);
        self.partial = false;
        self.notice.clear();
        true
    }
    pub fn retry(&mut self) {
        if let (Some(p), Some(client)) = (&mut self.pending, &self.connection)
            && p.failed
            && self.link == Link::Live
        {
            p.failed = false;
            client.send(p);
        }
    }
    pub fn row_version(&self) -> u64 {
        self.row_version
    }
    fn insert(&mut self, message: Message) {
        if self
            .pending
            .as_ref()
            .is_some_and(|p| message.client_tag.as_ref() == Some(&p.tag))
        {
            self.pending = None
        }
        if let Some(c) = self.channels.iter_mut().find(|c| c.id == message.buffer)
            && message.id > c.newest
        {
            c.newest = message.id;
            if !message.mine
                && message.id > c.read_up_to
                && matches!(message.kind.as_str(), "message" | "action" | "notice")
            {
                c.unread += 1;
                c.mentions += u64::from(message.highlight || c.kind == "query");
            }
        }
        if self.has_newer
            && self.loading
            && Some(message.buffer) == self.active
            && matches!(self.cursor, Cursor::After(_) | Cursor::Around(_))
        {
            self.arrivals.push(message);
            return;
        }
        if !self.has_newer
            && Some(message.buffer) == self.active
            && let Err(at) = self.lines.binary_search_by_key(&message.id, |m| m.id)
        {
            if at != self.lines.len() {
                self.row_version += 1
            }
            self.lines.insert(at, message);
        }
    }
    fn ensure_active(&mut self) {
        if self.channel().is_some_and(|c| !c.closed) {
            return;
        }
        self.active = None;
        self.lines.clear();
        self.generation += 1;
        self.loading = false;
        if let Some(room) =
            self.channels
                .iter()
                .filter(|c| !c.closed)
                .min_by_key(|c| match c.kind.as_str() {
                    "channel" if c.name == "#lounge" => 0,
                    "channel" => 1,
                    "query" => 2,
                    _ => 3,
                })
        {
            self.open(room.id)
        }
    }
    fn sort_rooms(&mut self) {
        self.channels
            .sort_by(|a, b| (&a.kind, &a.name).cmp(&(&b.kind, &b.name)));
    }
    pub fn apply(&mut self, event: Event) {
        match event {
            Event::Online(snapshot) => {
                self.link = Link::Live;
                self.networks = snapshot.networks;
                self.channels = snapshot.buffers;
                self.preferences = snapshot.preferences;
                self.read_requests.clear();
                self.sort_rooms();
                self.ensure_active();
            }
            Event::Network(n) => {
                if let Some(old) = self.networks.iter_mut().find(|v| v.id == n.id) {
                    if old.revision <= n.revision {
                        *old = n
                    }
                } else {
                    self.networks.push(n)
                }
            }
            Event::Order(ids) => self
                .networks
                .sort_by_key(|n| ids.iter().position(|id| *id == n.id).unwrap_or(usize::MAX)),
            Event::Removed(id) => {
                self.networks.retain(|n| n.id != id);
                self.channels.retain(|c| c.network != id);
                self.ensure_active()
            }
            Event::Buffer(c) => {
                if let Some(old) = self.channels.iter_mut().find(|v| v.id == c.id) {
                    *old = c
                } else {
                    self.channels.push(c)
                }
                self.sort_rooms();
                self.ensure_active()
            }
            Event::Read(r) => {
                if let Some(c) = self.channels.iter_mut().find(|c| c.id == r.buffer)
                    && r.read_up_to >= c.read_up_to
                {
                    c.read_up_to = r.read_up_to;
                    c.unread = r.unread;
                    c.mentions = r.mentions;
                }
            }
            Event::Response(0, reply) => {
                if let Some(r) = reply
                    .ok()
                    .and_then(|v| serde_json::from_value::<Read>(v).ok())
                {
                    self.read_requests.remove(&r.buffer);
                    self.apply(Event::Read(r));
                } else {
                    self.notice = "Couldn’t mark the conversation read".into();
                    self.read_requests.clear()
                }
            }
            Event::Revised(id, updates) if Some(id) == self.active => {
                for m in updates {
                    if m.buffer == id
                        && let Ok(i) = self.lines.binary_search_by_key(&m.id, |v| v.id)
                    {
                        self.lines[i] = m
                    }
                }
                self.row_version += 1;
            }
            Event::Preferences(p) => {
                if p["revision"].as_u64() >= self.preferences["revision"].as_u64() {
                    self.preferences = p;
                    self.row_version += 1
                }
            }
            Event::Disconnected => self.link = Link::Reconnecting,
            Event::LoginFailed(reason) => {
                self.link = Link::Refused;
                self.notice = reason;
                self.connection = None
            }
            Event::Reset => {
                if let Some(active) = self.active {
                    self.open(active)
                }
            }
            Event::Incoming(line) => self.insert(line),
            Event::History { generation, page } => {
                if generation != self.generation {
                    return;
                }
                self.loading = false;
                self.history_failed = page.is_none();
                if let Some(mut page) = page {
                    if !matches!(self.cursor, Cursor::After(_)) {
                        self.has_older = page.has_older && !page.messages.is_empty()
                    }
                    if !matches!(self.cursor, Cursor::Before(_)) {
                        self.has_newer = page.has_newer;
                    }
                    if !self.has_newer {
                        page.messages.append(&mut self.arrivals)
                    }
                    self.arrivals.clear();
                    page.messages.append(&mut self.lines);
                    page.messages.sort_by_key(|m| m.id);
                    page.messages.dedup_by_key(|m| m.id);
                    self.lines = page.messages;
                    self.row_version += 1;
                }
            }
            Event::Sent {
                messages,
                tag,
                partial,
                note,
                ..
            } => {
                if self.pending.as_ref().is_some_and(|p| p.tag == tag) {
                    self.pending = None
                }
                self.partial = partial;
                self.notice = note.unwrap_or_default();
                for line in messages {
                    self.insert(line)
                }
            }
            Event::SendFailed(tag, reason) => {
                if let Some(p) = &mut self.pending
                    && p.tag == tag
                {
                    p.failed = true;
                    self.notice = reason
                }
            }
            Event::Notice(reason) => self.notice = reason,
            _ => {}
        }
    }
}

#[cfg(test)]
mod tests;
