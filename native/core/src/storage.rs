use super::*;

#[derive(serde::Serialize, Clone, Copy)]
#[serde(tag = "kind", content = "text", rename_all = "lowercase")]
pub enum StorageAction<'a> {
    Enter,
    Leave,
    Choose,
    Logging,
    Cleanup,
    #[serde(rename = "cleanupEvent")]
    CleanupEvent(&'a str),
    #[serde(rename = "cleanupEarlier")]
    CleanupEarlier,
    #[serde(rename = "reviewCleanup")]
    ReviewCleanup,
    #[serde(rename = "removeEvents")]
    RemoveEvents,
    #[serde(rename = "stopCleanup")]
    StopCleanup,
    Event(&'a str),
    #[serde(rename = "resetEvents")]
    ResetEvents,
    #[serde(rename = "saveEvents")]
    SaveEvents,
    Back,
    Deleted,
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
    pub unavailable: Option<String>,
    pub retry: bool,
    pub saved: Option<String>,
    pub usage: Option<String>,
    pub warning: Option<String>,
    pub paused: bool,
    pub picker: Option<Picker>,
    pub scope: Option<Scope>,
    pub draft: Draft,
    pub review: Option<Review>,
    pub logging: Option<Logging>,
    #[serde(rename = "canClean")]
    pub can_clean: bool,
    pub clean: String,
    pub cleanup: Option<Cleanup>,
    pub progress: Option<CleanupProgress>,
}

#[derive(Deserialize)]
pub struct CleanupProgress {
    pub title: String,
    pub detail: String,
    pub stop: Option<String>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Cleanup {
    pub target: String,
    pub title: String,
    pub help: String,
    pub protected: String,
    pub choices: Vec<CleanupChoice>,
    pub earlier: String,
    pub include_earlier: bool,
    pub submit: String,
    pub can_review: bool,
    pub review: Option<CleanupReview>,
}

#[derive(Deserialize)]
pub struct CleanupChoice {
    pub key: String,
    pub title: String,
    pub selected: bool,
}

#[derive(Deserialize)]
pub struct CleanupReview {
    pub heading: String,
    pub rows: Vec<String>,
    pub range: String,
    pub warning: Option<String>,
    pub confirm: Option<String>,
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
    pub logging: String,
    pub edit_events: String,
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
    pub events: Option<String>,
    pub inherited: Option<String>,
    pub channel: Option<Channel>,
    pub next: Option<String>,
    pub deletion: Option<Deletion>,
}

#[derive(Deserialize)]
pub struct Deletion {
    pub room: u64,
    pub title: String,
    pub help: String,
    pub action: String,
}

#[derive(Deserialize)]
pub struct Channel {
    pub r#type: String,
    pub auto: String,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Logging {
    pub target: String,
    pub help: String,
    pub note: String,
    pub summary: String,
    pub reset: String,
    pub can_reset: bool,
    pub dirty: bool,
    pub submit: String,
    pub rows: Vec<EventRow>,
}

#[derive(Deserialize)]
pub struct EventRow {
    pub key: String,
    pub title: String,
    pub detail: Option<String>,
    pub options: Vec<EventOption>,
}

#[derive(Deserialize)]
pub struct EventOption {
    pub key: String,
    pub label: String,
    pub selected: bool,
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
