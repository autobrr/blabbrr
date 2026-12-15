use super::*;

#[derive(serde::Serialize, Clone, Copy)]
#[serde(tag = "kind", content = "text", rename_all = "lowercase")]
pub enum StorageAction<'a> {
    Enter,
    Leave,
    Choose,
    Back,
    Earlier,
    Review,
    Resume,
    Confirm,
    Previous,
    Next,
    Select(&'a str),
    Search(&'a str),
    Days(&'a str),
    Count(&'a str),
    Mode(&'a str),
    Type(&'a str),
}

#[derive(Deserialize)]
pub struct StoragePanel {
    pub revision: u64,
    pub labels: Labels,
    pub busy: Option<String>,
    pub problem: Option<String>,
    pub saved: Option<String>,
    pub usage: Option<String>,
    pub warning: Option<String>,
    pub paused: bool,
    pub picker: Option<Picker>,
    pub scope: Option<Scope>,
    pub draft: Draft,
    pub review: Option<Review>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Labels {
    pub change: String,
    pub find: String,
    pub none: String,
    pub keep: String,
    pub limits: String,
    pub days: String,
    pub count: String,
    pub earlier: String,
    pub help: String,
    pub protected: String,
    pub r#type: String,
    pub type_help: String,
    pub paused: String,
    pub resume: String,
    pub review: String,
    pub cancel: String,
    pub retry: String,
    pub message_history: String,
    pub retention: String,
    pub previous: String,
    pub next: String,
    pub auto: String,
    pub chat: String,
    pub announce: String,
}

#[derive(Deserialize)]
pub struct Picker {
    pub search: String,
    pub previous: bool,
    pub next: bool,
    pub choices: Vec<Choice>,
}

#[derive(Deserialize)]
pub struct Choice {
    pub key: String,
    pub label: String,
    pub summary: String,
}

#[derive(Deserialize)]
pub struct Scope {
    pub label: String,
    pub current: String,
    pub inherited: Option<String>,
    pub channel: Option<Channel>,
    pub next: Option<String>,
}

#[derive(Deserialize)]
pub struct Channel {
    pub r#type: String,
    pub auto: String,
}

#[derive(Deserialize)]
pub struct Draft {
    pub mode: String,
    pub days: String,
    pub count: String,
    pub earlier: bool,
}

#[derive(Deserialize)]
pub struct Review {
    pub expires: bool,
    pub policy: String,
    pub title: String,
    pub summary: String,
    pub detail: String,
    pub warning: String,
    pub examples: Vec<String>,
    pub remaining: Option<String>,
    pub confirm: String,
}

impl Chat {
    pub fn storage(&mut self, action: StorageAction<'_>) {
        self.apply(json!({"op":"storage", "action": action}));
    }
}
