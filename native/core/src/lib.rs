mod transport;

use serde::Deserialize;
use transport::Connection;
use uuid::Uuid;

#[derive(Deserialize, Debug, Clone)]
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
}

#[derive(Deserialize, Debug)]
#[serde(rename_all = "camelCase")]
pub struct Page {
    pub messages: Vec<Message>,
    pub has_older: bool,
}

#[derive(Deserialize, Debug)]
pub struct Channel {
    pub id: u64,
    pub name: String,
    pub topic: Option<Topic>,
    kind: String,
}

#[derive(Deserialize, Debug)]
pub struct Topic {
    pub text: String,
}

#[derive(Deserialize, Debug, Default)]
pub struct Network {
    pub name: String,
    pub nick: String,
}

#[derive(Deserialize, Debug)]
pub struct Snapshot {
    pub head: u64,
    networks: Vec<Network>,
    buffers: Vec<Channel>,
}

#[derive(Debug)]
pub enum Event {
    Online(Snapshot),
    Network(Network),
    Incoming(Message),
    Reset,
    Disconnected,
    LoginFailed,
    History {
        generation: u64,
        page: Option<Page>,
    },
    Sent {
        tag: String,
        messages: Vec<Message>,
        partial: bool,
    },
    SendFailed(String),
}

#[derive(Default, PartialEq, Debug)]
pub enum Link {
    #[default]
    Connecting,
    Live,
    Reconnecting,
    Refused,
}

pub struct Pending {
    pub room: u64,
    pub text: String,
    pub failed: bool,
    tag: String,
}

#[derive(Default)]
pub struct Chat {
    connection: Option<Connection>,
    pub link: Link,
    pub network: Network,
    pub channels: Vec<Channel>,
    pub active: Option<u64>,
    pub lines: Vec<Message>,
    pub pending: Option<Pending>,
    pub partial: bool,
    pub loading: bool,
    pub history_failed: bool,
    has_older: bool,
    generation: u64,
    row_version: u64,
}

impl Chat {
    pub fn demo(
        port: u16,
        password: String,
        notify: impl Fn(Event) + Send + Sync + 'static,
    ) -> Self {
        Self {
            connection: Some(Connection::demo(port, password, notify)),
            ..Self::default()
        }
    }

    pub fn channel(&self) -> Option<&Channel> {
        self.channels.iter().find(|c| Some(c.id) == self.active)
    }

    pub fn open(&mut self, id: u64) {
        self.active = Some(id);
        self.lines.clear();
        self.generation += 1;
        self.row_version += 1;
        self.loading = false;
        self.has_older = true;
        self.load_older();
    }

    pub fn load_older(&mut self) -> bool {
        let (Some(room), Some(client)) = (self.active, &self.connection) else {
            return false;
        };
        if !self.has_older || self.loading {
            return false;
        }
        self.history_failed = false;
        self.loading = true;
        client.history(room, self.lines.first().map(|m| m.id), self.generation);
        true
    }

    pub fn send(&mut self, text: &str) -> bool {
        let (Some(room), Some(client)) = (self.active, &self.connection) else {
            return false;
        };
        let text = text.trim();
        if text.is_empty() || self.pending.is_some() || self.link != Link::Live {
            return false;
        }
        let tag = Uuid::new_v4().to_string();
        client.send(room, text, &tag);
        self.pending = Some(Pending {
            room,
            text: text.to_owned(),
            tag,
            failed: false,
        });
        self.partial = false;
        true
    }

    pub fn retry(&mut self) {
        if let (Some(pending), Some(client)) = (&mut self.pending, &self.connection)
            && pending.failed
            && self.link == Link::Live
        {
            pending.failed = false;
            client.send(pending.room, &pending.text, &pending.tag);
        }
    }

    pub fn row_version(&self) -> u64 {
        self.row_version
    }

    fn insert(&mut self, message: Message) {
        if let Some(p) = &self.pending
            && message.client_tag.as_ref() == Some(&p.tag)
        {
            self.pending = None;
        }
        if Some(message.buffer) == self.active
            && let Err(at) = self.lines.binary_search_by_key(&message.id, |m| m.id)
        {
            if at != self.lines.len() {
                self.row_version += 1;
            }
            self.lines.insert(at, message);
        }
    }

    pub fn apply(&mut self, event: Event) {
        match event {
            Event::Online(snapshot) => {
                self.link = Link::Live;
                self.network = snapshot.networks.into_iter().next().unwrap_or_default();
                self.channels = snapshot
                    .buffers
                    .into_iter()
                    .filter(|c| c.kind == "channel")
                    .collect();
                self.channels.sort_by(|a, b| a.name.cmp(&b.name));
                if self.channel().is_none()
                    && let Some(room) = self
                        .channels
                        .iter()
                        .find(|c| c.name == "#lounge")
                        .or(self.channels.first())
                {
                    self.open(room.id);
                }
            }
            Event::Network(network) => self.network = network,
            Event::Disconnected => self.link = Link::Reconnecting,
            Event::LoginFailed => self.link = Link::Refused,
            Event::Reset => {
                if let Some(active) = self.active {
                    self.open(active);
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
                    self.has_older = page.has_older && !page.messages.is_empty();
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
            } => {
                if self.pending.as_ref().is_some_and(|p| p.tag == tag) {
                    self.pending = None;
                }
                self.partial = partial;
                for line in messages {
                    self.insert(line);
                }
            }
            Event::SendFailed(tag) => {
                if let Some(p) = &mut self.pending
                    && p.tag == tag
                {
                    p.failed = true;
                }
            }
        }
    }
}

#[cfg(test)]
mod tests;
