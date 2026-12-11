use super::*;
use serde::de::DeserializeOwned;

#[derive(Deserialize)]
pub struct Edit {
    pub text: String,
    pub before: String,
    pub cycle: Value,
}

impl Chat {
    fn query<T: DeserializeOwned + Default>(&self, request: Value) -> T {
        let Some(model) = &self.model else {
            return T::default();
        };
        let output = model.0.with(|ctx| {
            let module: Object = ctx
                .globals()
                .get("Blabbrr")
                .map_err(|e: rquickjs::Error| e.to_string())?;
            let function: Function = module
                .get("query")
                .map_err(|e: rquickjs::Error| e.to_string())?;
            function
                .call::<_, String>((request.to_string(),))
                .catch(&ctx)
                .map_err(|e| e.to_string())
        });
        match output.and_then(|s| serde_json::from_str(&s).map_err(|e| e.to_string())) {
            Ok(v) => v,
            Err(reason) => {
                eprintln!("Presentation error: {reason}");
                T::default()
            }
        }
    }
    pub fn mentions(&self, text: &str, pos: usize) -> Vec<String> {
        if !text[..pos].contains('@') {
            return Vec::new();
        }
        self.query(
            json!({"kind":"mentions","text":text,"caret":text[..pos].encode_utf16().count()}),
        )
    }
    pub fn complete(
        &self,
        text: &str,
        pos: usize,
        nick: Option<&str>,
        previous: &Value,
    ) -> Option<Edit> {
        self.query(json!({"kind":"complete","text":text,"caret":text[..pos].encode_utf16().count(),"nick":nick,"previous":previous}))
    }
    pub fn reply_target(&self, current: Option<u64>, up: bool) -> Option<u64> {
        self.query(json!({"kind":"reply","direction":if up{-1}else{1},"current":current}))
    }
}

include!(concat!(env!("OUT_DIR"), "/destinations.rs"));

#[derive(Deserialize, Clone)]
pub struct Choice {
    pub target: Destination,
    pub room: Option<u64>,
    pub key: String,
    pub title: String,
    pub detail: Option<String>,
    pub shortcut: Option<String>,
    #[serde(default)]
    pub badge: u64,
    #[serde(default)]
    pub muted: bool,
}

impl Chat {
    pub fn choices(&self, query: &str, docking: Option<(bool, Option<bool>)>) -> Vec<Choice> {
        let docking =
            docking.map(|(channels, people)| json!({"channels":channels,"people":people}));
        self.query(json!({"kind":"jump","query":query,"docking":docking}))
    }
}

#[derive(Deserialize)]
pub struct Part {
    pub token: String,
    pub label: String,
    pub secret: bool,
}

impl Chat {
    pub fn trackers(&self, list: &Value, open: bool, query: &str) -> Vec<usize> {
        self.query(json!({"kind":"trackers","trackers":list,"open":open,"query":query}))
    }
    pub fn parts(&self, fill: &Value) -> Vec<Part> {
        self.query(json!({"kind":"parts","fill":fill}))
    }
    pub fn invite(&self, field: &Value, nick: &str, typed: Value) -> String {
        self.query(json!({"kind":"invite","template":field["default"].as_str().unwrap_or_default(),"fill":field["fill"],"typed":typed,"nick":nick}))
    }
}

#[derive(Deserialize)]
pub struct People {
    pub title: String,
    pub symbol: String,
    pub role: Option<String>,
    pub members: Vec<Person>,
}

#[derive(Deserialize)]
pub struct Person {
    pub index: usize,
    pub nick: String,
    pub mine: bool,
}

#[derive(Deserialize)]
pub struct Move {
    pub kind: String,
    pub label: String,
    pub asks: bool,
    pub mask: String,
}

impl Chat {
    pub fn people(&self, filter: &str) -> Vec<People> {
        self.query(json!({"kind":"people","filter":filter}))
    }
    pub fn moderation(&self, nick: &str, reach: &str) -> Vec<Move> {
        self.query(json!({"kind":"moderation","nick":nick,"reach":reach}))
    }
}
