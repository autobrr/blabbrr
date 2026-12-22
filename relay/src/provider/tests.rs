use super::*;
use crate::{ORIGIN, Relay, set_blocked, stats};
use aws_lc_rs::{
    rand::SystemRandom,
    signature::{ECDSA_P256_SHA256_FIXED_SIGNING, EcdsaKeyPair, KeyPair},
};
use axum::{
    Extension, Router,
    body::{Body, to_bytes},
    extract::ConnectInfo,
    http::{Request, header},
};
use serde::Deserialize;
use serde_json::{Value, json};
use std::{
    collections::BTreeMap,
    fs,
    net::SocketAddr,
    os::unix::fs::PermissionsExt,
    sync::{
        Arc, Mutex,
        atomic::{AtomicU64, Ordering},
    },
};
use tempfile::TempDir;
use tokio::sync::Notify;
use tower::ServiceExt;

#[derive(Deserialize, Clone)]
#[serde(rename_all = "camelCase")]
struct Sample {
    time: u64,
    public_key: String,
    headers: BTreeMap<String, Vec<String>>,
    body: String,
}

fn sample() -> Sample {
    serde_json::from_str(include_str!("../../../internal/push/testdata/relay.json")).unwrap()
}

#[derive(Default)]
struct Capture {
    bodies: Vec<Value>,
    outcome: Option<Outcome>,
    gate: Option<Arc<Notify>>,
}

#[derive(Clone, Default)]
struct Fake(Arc<Mutex<Capture>>);

impl Sender for Fake {
    async fn send(&self, delivery: Delivery<'_>) -> Outcome {
        let value = match delivery.platform() {
            Platform::Apple => {
                let payload = apple::payload(&delivery, "test.app", 10).unwrap();
                assert_eq!(
                    payload.options.apns_collapse_id.as_ref().unwrap().value,
                    delivery.topic()
                );
                assert_eq!(
                    payload.options.apns_priority.as_ref().unwrap().to_string(),
                    "10"
                );
                assert_eq!(payload.options.apns_expiration, Some(43_210));
                assert_eq!(payload.options.apns_topic, Some("test.app"));
                assert_eq!(
                    payload.options.apns_push_type.as_ref().unwrap().to_string(),
                    "alert"
                );
                serde_json::to_value(payload).unwrap()
            }
            Platform::Google => google::message(&delivery),
        };
        assert!(value.to_string().len() <= 4096);
        let (result, gate) = {
            let mut capture = self.0.lock().unwrap();
            capture.bodies.push(value);
            (
                capture.outcome.unwrap_or(Outcome::Accepted),
                capture.gate.clone(),
            )
        };
        if let Some(hold) = gate {
            hold.notified().await;
        }
        result
    }
}

struct Rig {
    app: Router,
    provider: Fake,
    now: Arc<AtomicU64>,
    root: TempDir,
}

#[derive(Clone)]
struct Phone {
    path: String,
    secret: String,
}

struct Reply {
    status: u16,
    body: Value,
    retry: Option<u64>,
}

impl Rig {
    fn new() -> Self {
        let sender = Fake::default();
        let mut rig = Self::with_sender(sender.clone());
        rig.provider = sender;
        rig
    }

    fn with_sender(sender: impl Sender) -> Self {
        let root = tempfile::tempdir().unwrap();
        let now = Arc::new(AtomicU64::new(sample().time));
        let provider = Fake::default();
        let mut rig = Self {
            app: Router::new(),
            provider,
            now,
            root,
        };
        rig.attach(sender);
        rig
    }

    fn behind_proxy() -> Self {
        let mut rig = Self::new();
        let proxy: SocketAddr = "127.0.0.1:9876".parse().unwrap();
        let now = rig.now.clone();
        let mut relay = Relay::with_clock(&rig.db(), rig.provider.clone(), move || {
            now.load(Ordering::SeqCst)
        })
        .unwrap();
        relay.configure(Some(proxy.ip()), None).unwrap();
        rig.app = relay.router().layer(Extension(ConnectInfo(proxy)));
        rig
    }

    fn db(&self) -> std::path::PathBuf {
        self.root.path().join("relay.sqlite")
    }

    fn restart(&mut self) {
        self.attach(self.provider.clone());
    }

    fn attach(&mut self, sender: impl Sender) {
        let now = self.now.clone();
        let relay =
            Relay::with_clock(&self.db(), sender, move || now.load(Ordering::SeqCst)).unwrap();
        self.app = relay.router().layer(Extension(ConnectInfo(
            "192.0.2.55:9876".parse::<SocketAddr>().unwrap(),
        )));
    }

    fn advance(&self, seconds: u64) {
        self.now.fetch_add(seconds, Ordering::SeqCst);
    }

    async fn request(&self, request: Request<Body>) -> Reply {
        let response = self.app.clone().oneshot(request).await.unwrap();
        let status = response.status();
        assert_eq!(
            response.headers().get(header::CACHE_CONTROL).unwrap(),
            "no-store"
        );
        let retry = response
            .headers()
            .get(header::RETRY_AFTER)
            .map(|v| v.to_str().unwrap().parse().unwrap());
        let bytes = to_bytes(response.into_body(), 8192).await.unwrap();
        let body = serde_json::from_slice(&bytes)
            .unwrap_or_else(|_| json!(String::from_utf8_lossy(&bytes)));
        Reply {
            status: status.as_u16(),
            body,
            retry,
        }
    }

    async fn register(&self, body: Value) -> Reply {
        self.request(
            Request::post("/v1/devices")
                .header("X-Real-IP", "192.0.2.55")
                .body(Body::from(body.to_string()))
                .unwrap(),
        )
        .await
    }

    async fn add_phone(&self, account: &Account, server: &str) -> (Phone, Reply) {
        self.advance(2);
        let phone = self.phone(google(&account.at(self))).await;
        let reply = self.confirm_from(server, &phone, &account.at(self)).await;
        (phone, reply)
    }

    async fn phone(&self, body: Value) -> Phone {
        let reply = self.register(body).await;
        assert_eq!(reply.status, 201, "{}", reply.body);
        let path = reply.body["endpoint"]
            .as_str()
            .unwrap()
            .strip_prefix(ORIGIN)
            .unwrap()
            .to_owned();
        let secret = reply.body["secret"].as_str().unwrap().to_owned();
        assert!(path.starts_with("/v1/push/") && path.len() >= 31);
        assert_eq!(secret.len(), 43);
        Phone { path, secret }
    }

    async fn change(&self, phone: &Phone, method: &str, body: Value) -> Reply {
        let request = Request::builder()
            .method(method)
            .uri(&phone.path)
            .header(header::AUTHORIZATION, format!("Bearer {}", phone.secret))
            .body(Body::from(body.to_string()))
            .unwrap();
        self.request(request).await
    }

    async fn push(&self, phone: &Phone, sample: &Sample) -> Reply {
        let mut req = Request::post(&phone.path);
        for (key, values) in &sample.headers {
            for v in values {
                req = req.header(key, v);
            }
        }
        self.request(
            req.body(Body::from(URL.decode(&sample.body).unwrap()))
                .unwrap(),
        )
        .await
    }

    async fn confirm(&self, phone: &Phone, sample: &Sample) -> Reply {
        self.confirm_from("192.0.2.55", phone, sample).await
    }

    async fn confirm_from(&self, source: &str, phone: &Phone, sample: &Sample) -> Reply {
        self.request(
            Request::patch(&phone.path)
                .header("X-Real-IP", source)
                .header(header::AUTHORIZATION, &sample.headers["Authorization"][0])
                .body(Body::empty())
                .unwrap(),
        )
        .await
    }

    fn allowance(&self, account: &Account) -> (u64, u64, u64, Vec<u8>) {
        rusqlite::Connection::open(self.db())
            .unwrap()
            .query_row(
                "SELECT day, accepted, second, buckets FROM accounts WHERE public_key = ?",
                [&account.at(self).public_key],
                |row| Ok((row.get(0)?, row.get(1)?, row.get(2)?, row.get(3)?)),
            )
            .unwrap()
    }

    async fn health(&self) -> Reply {
        self.request(Request::get("/health").body(Body::empty()).unwrap())
            .await
    }
}

pub(super) async fn send_through(sender: impl Sender, platform: Platform, expected: &[u16]) -> u16 {
    let s = sample();
    let rig = Rig::with_sender(sender);
    let body = match platform {
        Platform::Apple => apple(&s),
        Platform::Google => google(&s),
    };
    let phone = rig.phone(body).await;
    for &status in expected {
        assert_eq!(rig.push(&phone, &s).await.status, status);
    }
    rig.health().await.status
}

fn apple(s: &Sample) -> Value {
    json!({"platform":"apple","environment":"production","token":"0123456789abcdef".repeat(4),"publicKey":s.public_key})
}

fn google(s: &Sample) -> Value {
    json!({"platform":"google","token":"test-phone-token","publicKey":s.public_key})
}

struct Account(EcdsaKeyPair);

impl Account {
    fn new() -> Self {
        Self(EcdsaKeyPair::generate(&ECDSA_P256_SHA256_FIXED_SIGNING).unwrap())
    }

    fn sign(&self, aud: &str, expires: u64) -> Sample {
        let mut request = sample();
        let header = URL.encode(br#"{"alg":"ES256","typ":"JWT"}"#);
        let claims = URL.encode(json!({"aud":aud,"exp":expires}).to_string());
        let signed = format!("{header}.{claims}");
        let signature = self
            .0
            .sign(&SystemRandom::new(), signed.as_bytes())
            .unwrap();
        request.public_key = URL.encode(self.0.public_key().as_ref());
        request.headers.insert(
            "Authorization".into(),
            vec![format!(
                "vapid t={signed}.{}, k={}",
                URL.encode(signature.as_ref()),
                request.public_key
            )],
        );
        request
    }

    fn at(&self, rig: &Rig) -> Sample {
        self.sign(ORIGIN, rig.now.load(Ordering::SeqCst) + 3600)
    }
}

fn signed(aud: &str, lifetime: u64) -> Sample {
    Account::new().sign(aud, sample().time + lifetime)
}

#[tokio::test]
async fn go_records_reach_both_providers_unchanged_and_leave_no_trace_in_storage() {
    let r = Rig::new();
    let s = sample();
    let a = r.phone(apple(&s)).await;
    let g = r.phone(google(&s)).await;
    assert_eq!(r.push(&a, &s).await.status, 201);
    assert_eq!(r.push(&g, &s).await.status, 201);
    let health = r.health().await;
    assert_eq!(health.status, 200);
    assert_eq!(health.body["google"]["lastSuccessSecondsAgo"], 0);
    assert!(!health.body.to_string().contains("token"));
    let totals = stats(&r.db()).unwrap();
    assert_eq!(totals["phones"], 2);
    assert_eq!(totals["daily"][0]["accepted"], 2);
    assert_eq!(
        totals["active"],
        json!([{"day":"2000-01-01","version":"dev","country":"ZZ","accounts":1}])
    );
    let capture = r.provider.0.lock().unwrap();
    let apple = &capture.bodies[0];
    assert_eq!(apple["aps"]["alert"]["title"], "blabbrr");
    assert_eq!(apple["aps"]["alert"]["body"], "Someone mentioned you.");
    assert_eq!(apple["aps"]["mutable-content"], 1);
    assert_eq!(apple["ciphertext"], s.body);
    let google = &capture.bodies[1]["message"];
    assert_eq!(google["data"]["ciphertext"], s.body);
    assert_eq!(google["android"]["ttl"], "43200s");
    assert_eq!(google["android"]["priority"], "HIGH");
    assert_eq!(google["android"]["collapse_key"], s.headers["Topic"][0]);
    assert!(google.get("notification").is_none());
    let sealed = URL.decode(&s.body).unwrap();
    for file in fs::read_dir(r.root.path()).unwrap() {
        let bytes = fs::read(file.unwrap().path()).unwrap();
        for marker in [
            &sealed[120..165],
            s.body.as_bytes(),
            a.secret.as_bytes(),
            g.secret.as_bytes(),
            b"192.0.2.55",
            b"zeph in #lounge",
            b"fox: bl",
        ] {
            assert!(!bytes.windows(marker.len()).any(|window| window == marker));
        }
    }
}

#[test]
fn alert_and_address_markers_do_not_reach_the_process_logs() {
    let output = std::process::Command::new(std::env::current_exe().unwrap())
        .args(["--exact","provider::tests::go_records_reach_both_providers_unchanged_and_leave_no_trace_in_storage","--nocapture"])
        .output().unwrap();
    let log = [output.stdout, output.stderr].concat();
    let text = String::from_utf8_lossy(&log);
    assert!(
        output.status.success() && text.contains("1 passed"),
        "privacy fixture did not run"
    );
    let s = sample();
    for marker in [
        "/v1/push/",
        "192.0.2.55",
        "zeph",
        "fox: bl",
        "test-phone-token",
        "0123456789abcdef",
        &s.public_key,
        &s.body[150..214],
        &s.headers["Authorization"][0],
    ] {
        assert!(!text.contains(marker), "private data in relay output");
    }
    let sealed = URL.decode(s.body).unwrap();
    assert!(!log.windows(64).any(|w| w == &sealed[120..184]));
}

#[tokio::test]
async fn owned_device_can_rotate_tokens_switch_accounts_and_leave() {
    let r = Rig::new();
    let a = sample();
    let b = signed(ORIGIN, 43_200);
    let phone = r.phone(google(&a)).await;
    let other = r.phone(google(&b)).await;
    let forged = Phone {
        path: phone.path.clone(),
        secret: other.secret,
    };
    for method in ["PUT", "DELETE", "GET"] {
        assert_eq!(r.change(&forged, method, google(&b)).await.status, 404);
        assert_eq!(
            r.request(
                Request::builder()
                    .method(method)
                    .uri(&phone.path)
                    .body(Body::empty())
                    .unwrap()
            )
            .await
            .status,
            403
        );
    }
    assert_eq!(r.push(&phone, &b).await.status, 403);
    let mut update = google(&b);
    update["token"] = json!("rotated");
    assert_eq!(r.change(&phone, "PUT", update).await.status, 204);
    assert_eq!(r.push(&phone, &a).await.status, 403);
    assert_eq!(r.push(&phone, &b).await.status, 201);
    assert_eq!(
        r.provider.0.lock().unwrap().bodies[0]["message"]["token"],
        "rotated"
    );
    assert_eq!(r.change(&phone, "DELETE", Value::Null).await.status, 204);
    assert_eq!(r.push(&phone, &b).await.status, 404);
}

#[tokio::test]
async fn invalid_credentials_and_records_never_reach_a_sender() {
    let r = Rig::new();
    let valid = sample();
    let phone = r.phone(apple(&valid)).await;
    for request in [
        signed("https://example.invalid", 30),
        signed(ORIGIN, 0),
        signed(ORIGIN, 86_401),
    ] {
        let target = r.phone(google(&request)).await;
        assert_eq!(r.push(&target, &request).await.status, 403);
    }
    let mut changed = valid.clone();
    changed.headers.get_mut("Authorization").unwrap()[0].replace_range(10..11, "A");
    assert_eq!(r.push(&phone, &changed).await.status, 403);
    let mut invalid = valid.clone();
    invalid.headers.remove("Authorization");
    assert_eq!(r.push(&phone, &invalid).await.status, 403);
    for (header, bad) in [
        ("Topic", "not a topic"),
        ("Ttl", "-1"),
        ("Ttl", "2419201"),
        ("Content-Encoding", "aesgcm"),
        ("Urgency", "urgent"),
    ] {
        let mut request = valid.clone();
        request.headers.insert(header.into(), vec![bad.into()]);
        assert_eq!(r.push(&phone, &request).await.status, 400);
    }
    for header in [
        "Authorization",
        "Content-Type",
        "Content-Encoding",
        "Ttl",
        "Topic",
        "Urgency",
    ] {
        let mut request = valid.clone();
        let values = request.headers.get_mut(header).unwrap();
        values.push(values[0].clone());
        let status = if header == "Authorization" { 403 } else { 400 };
        assert_eq!(r.push(&phone, &request).await.status, status);
    }
    let mut too_large = valid.clone();
    too_large.body = URL.encode(vec![1; 2561]);
    assert_eq!(r.push(&phone, &too_large).await.status, 413);
    let unknown = Phone {
        path: "/v1/push/missing".into(),
        secret: String::new(),
    };
    assert_eq!(r.push(&unknown, &too_large).await.status, 413);
    assert_eq!(r.push(&unknown, &invalid).await.status, 404);
    assert_eq!(r.push(&unknown, &valid).await.status, 404);
    assert!(r.provider.0.lock().unwrap().bodies.is_empty());
}

#[tokio::test]
async fn limits_survive_restart_and_are_shared_by_binding_only() {
    let mut r = Rig::new();
    let a = sample();
    let b = signed(ORIGIN, 43_200);
    let left = r.phone(apple(&a)).await;
    let right = r.phone(google(&a)).await;
    let other = r.phone(google(&b)).await;
    for i in 0..60 {
        assert_eq!(
            r.push(if i % 2 == 0 { &left } else { &right }, &a)
                .await
                .status,
            201
        );
    }
    r.restart();
    let paused = r.push(&right, &a).await;
    assert_eq!((paused.status, paused.retry), (429, Some(60)));
    for phone in [&left, &right] {
        assert_eq!(
            r.change(phone, "GET", Value::Null).await.body["pause"]["until"],
            a.time + 60
        );
    }
    assert_eq!(r.push(&other, &b).await.status, 201);
    assert!(r.change(&other, "GET", Value::Null).await.body["pause"].is_null());
    assert_eq!(r.change(&right, "PUT", google(&b)).await.status, 204);
    assert_eq!(r.push(&right, &a).await.status, 403);
    assert_eq!(r.push(&right, &b).await.status, 201);
    assert_eq!(r.push(&left, &a).await.status, 429);
    r.advance(59);
    assert_eq!(r.push(&left, &a).await.retry, Some(1));
    r.advance(1);
    assert_eq!(r.push(&left, &a).await.status, 201);
    set_blocked(&r.db(), &a.public_key, true).unwrap();
    assert_eq!(r.push(&left, &a).await.status, 403);
    assert_eq!(r.push(&right, &b).await.status, 201);
    set_blocked(&r.db(), &a.public_key, false).unwrap();
    assert_eq!(r.push(&left, &a).await.status, 201);
    assert_eq!(stats(&r.db()).unwrap()["active"][0]["accounts"], 2);
}

#[tokio::test]
async fn rebinding_a_phone_below_the_limits_resets_neither_allowance() {
    let r = Rig::new();
    let a = sample();
    let b = signed(ORIGIN, 43_200);
    let moved = r.phone(apple(&a)).await;
    let kept = r.phone(google(&a)).await;
    let other = r.phone(google(&b)).await;
    for _ in 0..40 {
        assert_eq!(r.push(&kept, &a).await.status, 201);
    }
    for _ in 0..50 {
        assert_eq!(r.push(&other, &b).await.status, 201);
    }
    assert_eq!(r.change(&moved, "PUT", apple(&b)).await.status, 204);
    assert_eq!(r.push(&moved, &a).await.status, 403);
    for _ in 0..10 {
        assert_eq!(r.push(&moved, &b).await.status, 201);
    }
    for phone in [&moved, &other] {
        assert_eq!(r.push(phone, &b).await.status, 429);
    }
    for _ in 0..20 {
        assert_eq!(r.push(&kept, &a).await.status, 201);
    }
    assert_eq!(r.push(&kept, &a).await.status, 429);
}

#[tokio::test]
async fn daily_limit_lifts_at_midnight_with_rolling_minute_still_enforced() {
    let r = Rig::new();
    let a = signed(ORIGIN, 86_400);
    let left = r.phone(apple(&a)).await;
    let right = r.phone(google(&a)).await;
    let b = signed(ORIGIN, 86_400);
    let other = r.phone(google(&b)).await;
    for i in 0..1000 {
        if i > 0 && i % 60 == 0 {
            r.advance(61);
        }
        assert_eq!(
            r.push(if i % 2 == 0 { &left } else { &right }, &a)
                .await
                .status,
            201
        );
    }
    let paused = r.push(&left, &a).await;
    assert_eq!(paused.status, 429);
    assert_eq!(paused.body["reason"], "daily");
    assert_eq!(paused.body["until"], 946_771_200);
    for phone in [&left, &right] {
        assert_eq!(
            r.change(phone, "GET", Value::Null).await.body["pause"],
            paused.body
        );
    }
    assert_eq!(r.push(&other, &b).await.status, 201);
    assert!(r.change(&other, "GET", Value::Null).await.body["pause"].is_null());
    assert_eq!(stats(&r.db()).unwrap()["active"][0]["accounts"], 2);
    r.advance(paused.retry.unwrap());
    assert_eq!(r.push(&right, &a).await.status, 201);
}

#[tokio::test]
async fn a_phone_sees_only_its_own_provider_outage_and_can_recover() {
    let r = Rig::new();
    let s = sample();
    let a = r.phone(apple(&s)).await;
    let g = r.phone(google(&s)).await;
    r.provider.0.lock().unwrap().outcome = Some(Outcome::Failed);
    assert_eq!(r.push(&a, &s).await.status, 502);
    r.provider.0.lock().unwrap().outcome = None;
    assert_eq!(r.push(&g, &s).await.status, 201);
    r.advance(12);
    let health = r.health().await;
    assert_eq!(health.status, 503);
    assert_eq!(health.body["apple"]["lastFailureSecondsAgo"], 12);
    assert_eq!(health.body["google"]["failed"], false);
    assert_eq!(r.change(&a, "GET", Value::Null).await.status, 503);
    assert_eq!(r.change(&g, "GET", Value::Null).await.status, 200);
    assert_eq!(r.push(&a, &s).await.status, 201);
    assert_eq!(r.change(&a, "GET", Value::Null).await.status, 200);
    assert_eq!(r.health().await.status, 200);
    set_blocked(&r.db(), &s.public_key, true).unwrap();
    assert_eq!(r.change(&a, "GET", Value::Null).await.status, 403);
    assert_eq!(r.change(&a, "DELETE", Value::Null).await.status, 204);
}

#[tokio::test]
async fn a_refused_phone_leaves_provider_health_as_it_was() {
    let r = Rig::new();
    let s = sample();
    let foreign = r.phone(google(&s)).await;
    let other = r.phone(google(&s)).await;
    r.provider.0.lock().unwrap().outcome = Some(Outcome::Refused);
    assert_eq!(r.push(&foreign, &s).await.status, 502);
    let health = r.health().await;
    assert_eq!(health.status, 200);
    assert!(health.body["google"]["lastFailureSecondsAgo"].is_null());
    assert!(health.body["google"]["lastSuccessSecondsAgo"].is_null());
    assert_eq!(r.change(&other, "GET", Value::Null).await.status, 200);
    r.provider.0.lock().unwrap().outcome = Some(Outcome::Failed);
    assert_eq!(r.push(&other, &s).await.status, 502);
    r.provider.0.lock().unwrap().outcome = Some(Outcome::Refused);
    assert_eq!(r.push(&foreign, &s).await.status, 502);
    assert_eq!(r.health().await.status, 503);
    assert_eq!(r.change(&other, "GET", Value::Null).await.status, 503);
    assert_eq!(r.change(&foreign, "GET", Value::Null).await.status, 503);
    assert_eq!(
        stats(&r.db()).unwrap()["daily"][0],
        json!({"day":"2000-01-01","accepted":0,"refused":0,"failures":3})
    );
}

#[tokio::test]
async fn concurrent_sends_reserve_capacity_without_charging_failures() {
    let r = Arc::new(Rig::new());
    let a = sample();
    let target = r.phone(google(&a)).await;
    r.provider.0.lock().unwrap().outcome = Some(Outcome::Failed);
    for _ in 0..3 {
        assert_eq!(r.push(&target, &a).await.status, 502);
    }
    assert_eq!(r.health().await.status, 503);
    r.provider.0.lock().unwrap().outcome = None;
    let mut workers = tokio::task::JoinSet::new();
    let gate = Arc::new(tokio::sync::Barrier::new(81));
    for _ in 0..80 {
        let (r, phone, s, gate) = (r.clone(), target.clone(), a.clone(), gate.clone());
        workers.spawn(async move {
            gate.wait().await;
            r.push(&phone, &s).await.status
        });
    }
    gate.wait().await;
    let mut codes = Vec::new();
    while let Some(reply) = workers.join_next().await {
        codes.push(reply.unwrap());
    }
    assert_eq!(codes.iter().filter(|&&s| s == 201).count(), 60);
    assert_eq!(codes.iter().filter(|&&s| s == 429).count(), 20);
    r.advance(60);
    assert_eq!(r.health().await.status, 200);
    let report = stats(&r.db()).unwrap();
    assert_eq!(
        report["daily"][0],
        json!({"day":"2000-01-01","accepted":60,"refused":20,"failures":3})
    );
}

#[tokio::test]
async fn refusals_at_the_limit_are_counted_without_a_write_per_request() {
    let r = Rig::new();
    let a = sample();
    let phone = r.phone(google(&a)).await;
    for _ in 0..60 {
        assert_eq!(r.push(&phone, &a).await.status, 201);
    }
    for _ in 0..20 {
        assert_eq!(r.push(&phone, &a).await.status, 429);
    }
    assert_eq!(stats(&r.db()).unwrap()["daily"][0]["refused"], 0);
    r.advance(60);
    assert_eq!(r.health().await.status, 200);
    assert_eq!(stats(&r.db()).unwrap()["daily"][0]["refused"], 20);
}

#[tokio::test]
async fn a_provider_that_hangs_leaves_room_for_the_other_and_for_health() {
    let r = Arc::new(Rig::new());
    let s = sample();
    let other = r.phone(google(&s)).await;
    let gate = Arc::new(Notify::new());
    r.provider.0.lock().unwrap().gate = Some(gate.clone());
    let answered = Arc::new(AtomicU64::new(0));
    let mut held = tokio::task::JoinSet::new();
    let attempts = crate::CAPACITY;
    for account in 0..attempts.div_ceil(57) {
        let s = signed(ORIGIN, 3600);
        let phone = r.phone(apple(&s)).await;
        for _ in 0..57.min(attempts - account * 57) {
            let (r, phone, s, answered) = (r.clone(), phone.clone(), s.clone(), answered.clone());
            held.spawn(async move {
                let status = r.push(&phone, &s).await.status;
                answered.fetch_add(1, Ordering::SeqCst);
                status
            });
        }
    }
    tokio::time::timeout(std::time::Duration::from_secs(5), async {
        while r.provider.0.lock().unwrap().bodies.len() as u64 + answered.load(Ordering::SeqCst)
            < attempts as u64
        {
            tokio::time::sleep(std::time::Duration::from_millis(5)).await;
        }
    })
    .await
    .unwrap();
    let waiting = r.provider.0.lock().unwrap().bodies.len();
    r.provider.0.lock().unwrap().gate = None;
    assert_eq!(r.push(&other, &s).await.status, 201);
    assert_eq!(r.health().await.status, 200);
    let mut codes = Vec::new();
    tokio::time::timeout(std::time::Duration::from_secs(5), async {
        while codes.len() < attempts {
            gate.notify_waiters();
            if let Ok(Some(reply)) =
                tokio::time::timeout(std::time::Duration::from_millis(5), held.join_next()).await
            {
                codes.push(reply.unwrap());
            }
        }
    })
    .await
    .unwrap();
    assert_eq!(codes.iter().filter(|&&c| c == 201).count(), waiting);
    assert_eq!(
        codes.iter().filter(|&&c| c == 503).count(),
        attempts - waiting
    );
}

#[tokio::test]
async fn gone_tokens_and_expired_rows_are_forgotten() {
    let r = Rig::new();
    let a = sample();
    let used = r.phone(apple(&a)).await;
    let idle = r.phone(google(&a)).await;
    let gone = r.phone(apple(&a)).await;
    assert_eq!(r.push(&used, &a).await.status, 201);
    r.provider.0.lock().unwrap().outcome = Some(Outcome::Gone);
    assert_eq!(r.push(&gone, &a).await.status, 410);
    assert_eq!(r.push(&gone, &a).await.status, 404);
    assert_eq!(r.health().await.status, 200);
    r.advance(86400);
    assert_eq!(r.change(&idle, "GET", Value::Null).await.status, 404);
    assert_eq!(r.change(&used, "GET", Value::Null).await.status, 200);
    r.advance(59 * 86400);
    assert_eq!(r.change(&used, "GET", Value::Null).await.status, 404);
    assert_eq!(stats(&r.db()).unwrap()["phones"], 0);
}

#[tokio::test]
async fn a_confirmed_phone_outlives_a_day_without_alerts() {
    let r = Rig::new();
    let a = Account::new();
    let quiet = r.phone(apple(&a.at(&r))).await;
    let unconfirmed = r.phone(google(&a.at(&r))).await;
    assert_eq!(r.confirm(&quiet, &a.at(&r)).await.status, 204);
    r.advance(86400);
    assert_eq!(r.push(&unconfirmed, &a.at(&r)).await.status, 404);
    assert_eq!(r.push(&quiet, &a.at(&r)).await.status, 201);
}

#[tokio::test]
async fn a_confirmation_lasts_sixty_days_and_the_next_one_starts_them_again() {
    let r = Rig::new();
    let a = Account::new();
    let once = r.phone(apple(&a.at(&r))).await;
    let again = r.phone(google(&a.at(&r))).await;
    for phone in [&once, &again] {
        assert_eq!(r.confirm(phone, &a.at(&r)).await.status, 204);
    }
    let midnight = 86400 - r.now.load(Ordering::SeqCst) % 86400;
    r.advance(59 * 86400 + midnight - 5);
    assert_eq!(r.confirm(&again, &a.at(&r)).await.status, 204);
    r.advance(10);
    assert_eq!(stats(&r.db()).unwrap()["phones"], 2);
    assert_eq!(r.confirm(&once, &a.at(&r)).await.status, 404);
    assert_eq!(r.confirm(&again, &a.at(&r)).await.status, 204);
    r.advance(59 * 86400);
    assert_eq!(r.push(&once, &a.at(&r)).await.status, 404);
    assert_eq!(r.push(&again, &a.at(&r)).await.status, 201);
}

#[tokio::test]
async fn refused_confirmations_look_alike_and_keep_nothing() {
    let r = Rig::new();
    let a = Account::new();
    let blocked = Account::new();
    let other = Account::new();
    let phone = r.phone(apple(&a.at(&r))).await;
    let quiet = r.phone(google(&blocked.at(&r))).await;
    let removed = r.phone(google(&a.at(&r))).await;
    assert_eq!(r.change(&removed, "DELETE", Value::Null).await.status, 204);
    set_blocked(&r.db(), &blocked.at(&r).public_key, true).unwrap();
    let unknown = Phone {
        path: "/v1/push/missing".into(),
        secret: String::new(),
    };
    let refused = [
        (&phone, &other),
        (&unknown, &a),
        (&removed, &a),
        (&quiet, &blocked),
    ];
    for (phone, account) in refused {
        let reply = r.confirm(phone, &account.at(&r)).await;
        assert_eq!((reply.status, reply.body), (404, json!("unknown device")));
    }
    for path in [&phone, &unknown] {
        for forged in [
            a.sign("https://example.invalid", sample().time + 30),
            a.sign(ORIGIN, sample().time),
            a.sign(ORIGIN, sample().time + 86_401),
        ] {
            assert_eq!(r.confirm(path, &forged).await.status, 403);
        }
        let mut stolen = other.at(&r);
        let key = [other.at(&r).public_key, a.at(&r).public_key];
        let header = &mut stolen.headers.get_mut("Authorization").unwrap()[0];
        *header = header.replace(&key[0], &key[1]);
        assert_eq!(r.confirm(path, &stolen).await.status, 403);
        let request = Request::patch(&path.path);
        let bare = r.request(request.body(Body::empty()).unwrap()).await;
        assert_eq!(bare.status, 403);
    }
    assert_eq!(stats(&r.db()).unwrap()["phones"], 2);
    set_blocked(&r.db(), &blocked.at(&r).public_key, false).unwrap();
    r.advance(86400 - 5);
    let late = r.phone(google(&other.at(&r))).await;
    r.advance(5);
    assert_eq!(stats(&r.db()).unwrap()["phones"], 3);
    for (phone, account) in [(&phone, &a), (&quiet, &blocked)] {
        assert_eq!(r.confirm(phone, &account.at(&r)).await.status, 404);
    }
    assert_eq!(r.confirm(&late, &other.at(&r)).await.status, 204);
}

#[tokio::test]
async fn an_older_request_that_lands_later_takes_no_day_away() {
    let r = Rig::new();
    let a = Account::new();
    r.advance(86400 - r.now.load(Ordering::SeqCst) % 86400 - 5);
    let confirmed = r.phone(apple(&a.at(&r))).await;
    let alerted = r.phone(google(&a.at(&r))).await;
    r.advance(10);
    for phone in [&confirmed, &alerted] {
        assert_eq!(r.confirm(phone, &a.at(&r)).await.status, 204);
    }
    let latest = r.now.fetch_sub(10, Ordering::SeqCst);
    assert_eq!(r.confirm(&confirmed, &a.at(&r)).await.status, 204);
    assert_eq!(r.push(&alerted, &a.at(&r)).await.status, 201);
    r.now
        .store((latest / 86400 + 60) * 86400 - 1, Ordering::SeqCst);
    for phone in [&confirmed, &alerted] {
        assert_eq!(r.confirm(phone, &a.at(&r)).await.status, 204);
    }
}

#[tokio::test]
async fn a_confirmation_reaches_no_provider_and_uses_no_alerts() {
    let r = Rig::new();
    let a = Account::new();
    let phone = r.phone(google(&a.at(&r))).await;
    for _ in 0..70 {
        assert_eq!(r.confirm(&phone, &a.at(&r)).await.status, 204);
    }
    let body = Request::patch(&phone.path)
        .header(header::AUTHORIZATION, &a.at(&r).headers["Authorization"][0])
        .body(Body::from("{}"))
        .unwrap();
    assert_eq!(r.request(body).await.status, 400);
    assert!(r.provider.0.lock().unwrap().bodies.is_empty());
    let health = r.health().await.body;
    assert!(health["google"]["lastSuccessSecondsAgo"].is_null());
    let totals = stats(&r.db()).unwrap();
    assert_eq!(
        (&totals["daily"], &totals["active"]),
        (&json!([]), &json!([]))
    );
    assert!(r.change(&phone, "GET", Value::Null).await.body["pause"].is_null());
    for _ in 0..60 {
        assert_eq!(r.push(&phone, &a.at(&r)).await.status, 201);
    }
    assert_eq!(r.push(&phone, &a.at(&r)).await.status, 429);
    r.advance(60);
    let quiet = r.phone(apple(&a.at(&r))).await;
    let used = r.allowance(&a);
    for phone in [&quiet, &phone] {
        assert_eq!(r.confirm(phone, &a.at(&r)).await.status, 204);
    }
    assert_eq!(r.allowance(&a), used);
    let totals = stats(&r.db()).unwrap();
    assert_eq!(totals["daily"][0]["accepted"], 60);
    assert_eq!(totals["active"][0]["accounts"], 1);
}

#[tokio::test]
async fn one_key_keeps_twenty_new_phones_an_hour_from_any_source() {
    let r = Rig::behind_proxy();
    let a = Account::new();
    let (first, reply) = r.add_phone(&a, "192.0.2.0").await;
    assert_eq!(reply.status, 204);
    for i in 1..20 {
        let (_, reply) = r.add_phone(&a, &format!("192.0.2.{i}")).await;
        assert_eq!(reply.status, 204);
    }
    let (extra, refused) = r.add_phone(&a, "192.0.2.99").await;
    assert_eq!((refused.status, refused.retry), (429, Some(3560)));
    assert_eq!(
        refused.body,
        json!({"reason":"confirmations","until":sample().time + 3602})
    );
    assert_eq!(r.confirm(&extra, &a.at(&r)).await.status, 429);
    assert_eq!(r.confirm(&first, &a.at(&r)).await.status, 204);
    let (_, other) = r.add_phone(&Account::new(), "192.0.2.99").await;
    assert_eq!(other.status, 204);
    let hidden = r.phone(apple(&Account::new().at(&r))).await;
    assert_eq!(r.confirm(&hidden, &a.at(&r)).await.status, 404);
    let b = Account::new();
    for _ in 0..20 {
        assert_eq!(r.confirm(&hidden, &b.at(&r)).await.status, 404);
    }
    let (_, own) = r.add_phone(&b, "192.0.2.99").await;
    assert_eq!(own.status, 204);
    r.advance(3556);
    assert_eq!(r.confirm(&extra, &a.at(&r)).await.status, 204);
}

#[tokio::test]
async fn phones_kept_for_longer_have_limits_apart_from_new_phones() {
    let r = Rig::behind_proxy();
    let a = Account::new();
    let mut phones = Vec::new();
    for _ in 0..20 {
        phones.push(r.add_phone(&a, "192.0.2.55").await.0);
    }
    r.advance(3600);
    let (waiting, reply) = r.add_phone(&a, "192.0.2.55").await;
    assert_eq!(reply.status, 204);
    r.advance(86400);
    for phone in &phones {
        assert_eq!(r.confirm(phone, &a.at(&r)).await.status, 204);
    }
    for _ in 0..2 {
        let refused = r.confirm(&waiting, &a.at(&r)).await;
        assert_eq!((refused.status, refused.retry), (429, Some(3600)));
    }
    assert_eq!(r.confirm(&phones[0], &a.at(&r)).await.status, 204);
    let (_, new) = r.add_phone(&a, "192.0.2.55").await;
    assert_eq!(new.status, 204);
    r.advance(3600);
    assert_eq!(r.confirm(&waiting, &a.at(&r)).await.status, 204);
}

#[tokio::test]
async fn a_confirmation_that_was_not_stored_uses_up_no_limit() {
    let r = Rig::new();
    let a = Account::new();
    let phone = r.phone(apple(&a.at(&r))).await;
    let fault = rusqlite::Connection::open(r.db()).unwrap();
    fault
        .execute_batch(
            "CREATE TABLE fault (key TEXT REFERENCES accounts DEFERRABLE INITIALLY DEFERRED)",
        )
        .unwrap();
    for _ in ["the first confirmation", "one on a later day"] {
        fault
            .execute_batch(
                "CREATE TRIGGER refuse_commit AFTER UPDATE ON devices BEGIN
                INSERT INTO fault VALUES ('nobody'); END",
            )
            .unwrap();
        for _ in 0..20 {
            assert_eq!(r.confirm(&phone, &a.at(&r)).await.status, 503);
        }
        fault.execute_batch("DROP TRIGGER refuse_commit").unwrap();
        assert_eq!(r.confirm(&phone, &a.at(&r)).await.status, 204);
        r.advance(86400);
    }
}

#[tokio::test]
async fn a_blocked_account_keeps_no_phone_that_it_confirmed_before() {
    let r = Rig::new();
    let a = Account::new();
    let phone = r.phone(apple(&a.at(&r))).await;
    let other = r.phone(google(&a.at(&r))).await;
    for phone in [&phone, &other] {
        assert_eq!(r.confirm(phone, &a.at(&r)).await.status, 204);
    }
    set_blocked(&r.db(), &a.at(&r).public_key, true).unwrap();
    for _ in 0..2 {
        assert_eq!(r.confirm(&phone, &a.at(&r)).await.status, 404);
        r.advance(86400);
    }
    set_blocked(&r.db(), &a.at(&r).public_key, false).unwrap();
    assert_eq!(r.confirm(&other, &a.at(&r)).await.status, 204);
    r.advance(58 * 86400);
    assert_eq!(r.confirm(&phone, &a.at(&r)).await.status, 404);
    assert_eq!(r.confirm(&other, &a.at(&r)).await.status, 204);
}

#[tokio::test]
async fn one_source_keeps_a_hundred_new_phones_an_hour_with_any_keys() {
    for (sources, same, other) in [
        (
            ["2001:db8:0:1::1", "2001:db8:0:1:ffff::1"],
            "2001:db8:0:1::9",
            "2001:db8:0:2::1",
        ),
        (["192.0.2.4", "::ffff:192.0.2.4"], "192.0.2.4", "192.0.2.5"),
    ] {
        let r = Rig::behind_proxy();
        for i in 0..100 {
            let (_, reply) = r.add_phone(&Account::new(), sources[i % 2]).await;
            assert_eq!(reply.status, 204);
        }
        let a = Account::new();
        let (phone, refused) = r.add_phone(&a, same).await;
        assert_eq!(refused.status, 429);
        assert_eq!(r.confirm_from(other, &phone, &a.at(&r)).await.status, 204);
    }
}

#[tokio::test]
async fn all_servers_together_keep_five_hundred_new_phones_an_hour() {
    let r = Rig::behind_proxy();
    let a = Account::new();
    let (first, _) = r.add_phone(&a, "192.0.2.0").await;
    for i in 1..500 {
        let source = format!("192.0.2.{}", i / 100);
        let (_, reply) = r.add_phone(&Account::new(), &source).await;
        assert_eq!(reply.status, 204);
    }
    let b = Account::new();
    let (extra, refused) = r.add_phone(&b, "192.0.2.99").await;
    assert_eq!(refused.status, 429);
    assert_eq!(r.confirm(&first, &a.at(&r)).await.status, 204);
    r.advance(refused.retry.unwrap());
    assert_eq!(r.confirm(&extra, &b.at(&r)).await.status, 204);
}

#[tokio::test]
async fn registration_validates_device_key_environment_and_source_budget() {
    let r = Rig::new();
    let a = sample();
    for (field, value) in [
        ("environment", "sandbox"),
        ("token", "12/345"),
        ("publicKey", "not-a-key"),
    ] {
        let mut body = apple(&a);
        body[field] = json!(value);
        assert_eq!(r.register(body).await.status, 400);
    }
    for _ in 3..30 {
        assert_eq!(r.register(google(&a)).await.status, 201);
    }
    assert_eq!(r.register(google(&a)).await.status, 429);
    r.advance(60);
    assert_eq!(r.register(google(&a)).await.status, 201);
}

#[tokio::test]
async fn only_the_configured_proxy_can_supply_one_client_address() {
    let s = sample();
    let mut r = Rig::new();
    let mut relay = Relay::with_clock(&r.db(), r.provider.clone(), move || s.time).unwrap();
    let proxy: SocketAddr = "127.0.0.1:9876".parse().unwrap();
    relay.configure(Some(proxy.ip()), None).unwrap();
    r.app = relay.router().layer(Extension(ConnectInfo(proxy)));
    let request = |ips: &[&str]| {
        let mut req = Request::post("/v1/devices");
        for ip in ips {
            req = req.header("X-Real-IP", *ip);
        }
        req.body(Body::from(apple(&s).to_string())).unwrap()
    };
    for invalid in [&[][..], &["192.0.2.15", "192.0.2.16"], &["unknown"]] {
        assert_eq!(r.request(request(invalid)).await.status, 400);
    }
    for _ in 0..30 {
        assert_eq!(r.request(request(&["192.0.2.15"])).await.status, 201);
    }
    assert_eq!(r.request(request(&["192.0.2.15"])).await.status, 429);
    assert_eq!(r.request(request(&["192.0.2.16"])).await.status, 201);
    r.app = relay.router().layer(Extension(ConnectInfo(
        "192.0.2.15:7348".parse::<SocketAddr>().unwrap(),
    )));
    assert_eq!(r.request(request(&["192.0.2.17"])).await.status, 429);
}

#[test]
fn only_owner_private_regular_files_can_hold_provider_keys() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("key");
    assert!(private_file(&path).is_err());
    fs::write(&path, b"test file").unwrap();
    for mode in [0o000, 0o604, 0o640, 0o644] {
        fs::set_permissions(&path, fs::Permissions::from_mode(mode)).unwrap();
        assert!(private_file(&path).is_err());
    }
    fs::set_permissions(&path, fs::Permissions::from_mode(0o600)).unwrap();
    assert!(private_file(&path).is_ok());
    let link = dir.path().join("link");
    std::os::unix::fs::symlink(path, &link).unwrap();
    assert!(private_file(&link).is_err());
    assert!(private_file(dir.path()).is_err());
}

#[tokio::test]
async fn a_late_gone_does_not_delete_the_replacement_token() {
    let r = Arc::new(Rig::new());
    let a = sample();
    let phone = r.phone(google(&a)).await;
    let gate = Arc::new(Notify::new());
    {
        let mut fake = r.provider.0.lock().unwrap();
        fake.gate = Some(gate.clone());
        fake.outcome = Some(Outcome::Gone);
    }
    let pending = {
        let (r, phone, a) = (r.clone(), phone.clone(), a.clone());
        tokio::spawn(async move { r.push(&phone, &a).await })
    };
    tokio::time::timeout(std::time::Duration::from_secs(2), async {
        while r.provider.0.lock().unwrap().bodies.is_empty() {
            tokio::task::yield_now().await;
        }
    })
    .await
    .unwrap();
    let mut body = google(&a);
    body["token"] = json!("second");
    assert_eq!(r.change(&phone, "PUT", body).await.status, 204);
    gate.notify_one();
    assert_ne!(
        pending.await.unwrap().status,
        410,
        "a 410 tells the server to drop the new address"
    );
    *r.provider.0.lock().unwrap() = Capture::default();
    assert_eq!(r.push(&phone, &a).await.status, 201);
}

#[tokio::test]
async fn stopped_listener_drains_a_send_and_refuses_new_work() {
    let root = tempfile::tempdir().unwrap();
    let s = sample();
    let fake = Fake::default();
    let gate = Arc::new(Notify::new());
    fake.0.lock().unwrap().gate = Some(gate.clone());
    let relay =
        Relay::with_clock(&root.path().join("relay.db"), fake.clone(), move || s.time).unwrap();
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let addr = listener.local_addr().unwrap();
    let client = reqwest::Client::builder()
        .no_proxy()
        .timeout(std::time::Duration::from_secs(3))
        .build()
        .unwrap();
    let (tx, rx) = tokio::sync::oneshot::channel();
    let app = relay.router().layer(Extension(ConnectInfo(addr)));
    let task = tokio::spawn(relay.serve(listener, async move {
        let _ = rx.await;
    }));
    let phone = client
        .post(format!("http://{addr}/v1/devices"))
        .json(&google(&s))
        .send()
        .await
        .unwrap()
        .json::<Value>()
        .await
        .unwrap();
    let path = phone["endpoint"]
        .as_str()
        .unwrap()
        .strip_prefix(ORIGIN)
        .unwrap();
    let mut send = client
        .post(format!("http://{addr}{path}"))
        .body(URL.decode(&s.body).unwrap());
    for (k, v) in &s.headers {
        send = send.header(k, &v[0]);
    }
    let response = tokio::spawn(send.send());
    tokio::time::timeout(std::time::Duration::from_secs(2), async {
        while fake.0.lock().unwrap().bodies.is_empty() {
            tokio::task::yield_now().await;
        }
        tx.send(()).unwrap();
        loop {
            let reply = app
                .clone()
                .oneshot(Request::get("/health").body(Body::empty()).unwrap())
                .await
                .unwrap();
            if reply.status() == 503 {
                break;
            }
            tokio::task::yield_now().await;
        }
    })
    .await
    .unwrap();
    assert!(!task.is_finished());
    gate.notify_one();
    assert_eq!(response.await.unwrap().unwrap().status(), 201);
    tokio::time::timeout(std::time::Duration::from_secs(2), task)
        .await
        .unwrap()
        .unwrap()
        .unwrap();
}

#[tokio::test]
async fn database_and_journals_are_private_and_links_are_refused() {
    let r = Rig::new();
    r.phone(apple(&sample())).await;
    for path in fs::read_dir(r.root.path()).unwrap() {
        assert_eq!(
            path.unwrap().metadata().unwrap().permissions().mode() & 0o077,
            0
        );
    }
    let alias = r.root.path().join("alias");
    std::os::unix::fs::symlink(r.db(), &alias).unwrap();
    assert!(Relay::open(&alias, Fake::default()).is_err());
    assert!(stats(&alias).is_err());
    let other = r.root.path().join("other");
    fs::write(&other, b"").unwrap();
    fs::set_permissions(&other, fs::Permissions::from_mode(0o640)).unwrap();
    assert!(Relay::open(&other, Fake::default()).is_err());
    assert_eq!(fs::metadata(other).unwrap().len(), 0);
}

#[tokio::test]
async fn a_late_completion_across_midnight_cannot_reset_the_new_days_totals() {
    let r = Rig::new();
    let a = sample();
    let phone = r.phone(apple(&a)).await;
    for at in [a.time, a.time - 4, a.time + 1] {
        r.now.store(at, Ordering::SeqCst);
        assert_eq!(r.push(&phone, &a).await.status, 201);
    }
    let counts = stats(&r.db()).unwrap();
    assert_eq!(
        counts["active"],
        json!([{"day":"2000-01-01", "version":"dev", "country":"ZZ", "accounts":1}])
    );
    assert_eq!(
        counts["daily"],
        json!([{"day":"2000-01-01", "accepted":3, "failures":0, "refused":0}])
    );
}

#[tokio::test]
async fn a_rolled_back_receipt_does_not_repeat_a_delivery_or_lose_the_charge() {
    let mut r = Rig::new();
    let s = sample();
    let a = r.phone(apple(&s)).await;
    let fault = rusqlite::Connection::open(r.db()).unwrap();
    fault
        .execute_batch(
            "CREATE TRIGGER refuse_writes BEFORE INSERT ON totals BEGIN
        SELECT RAISE(ROLLBACK, 'storage unavailable'); END;",
        )
        .unwrap();
    assert_eq!(r.push(&a, &s).await.status, 201);
    assert_eq!(stats(&r.db()).unwrap()["active"], json!([]));
    assert_eq!(r.health().await.status, 503);
    assert_eq!(r.push(&a, &s).await.status, 503);
    assert_eq!(r.provider.0.lock().unwrap().bodies.len(), 1);
    fault.execute_batch("DROP TRIGGER refuse_writes").unwrap();
    assert_eq!(r.health().await.status, 200);
    r.restart();
    assert_eq!(r.push(&a, &s).await.status, 201);
    assert_eq!(r.provider.0.lock().unwrap().bodies.len(), 2);
    let totals = stats(&r.db()).unwrap();
    assert_eq!(totals["daily"][0]["accepted"], 2);
    assert_eq!(totals["active"][0]["accounts"], 1);
}

#[test]
fn refuses_damaged_databases_without_overwriting_them() {
    let root = tempfile::tempdir().unwrap();
    let db = root.path().join("relay.db");
    fs::write(&db, b"an invalid database").unwrap();
    fs::set_permissions(&db, fs::Permissions::from_mode(0o600)).unwrap();
    assert!(Relay::open(&db, Fake::default()).is_err());
    assert_eq!(fs::read(&db).unwrap(), b"an invalid database");
}

fn authorizes(s: &Sample, header: &str) -> bool {
    let device = crate::Device {
        id: String::new(),
        platform: Platform::Apple,
        token: String::new(),
        key: s.public_key.clone(),
        revision: 0,
    };
    crate::auth::verify(device, header, s.time).is_ok()
}

proptest::proptest! {
    #[test]
    fn only_the_signed_authorization_reaches_a_sender(
        position in 6usize..4096, replacement in proptest::char::range('0', '9'), junk in "\\PC{0,300}",
    ) {
        let s = sample();
        let header = s.headers["Authorization"][0].clone();
        proptest::prop_assert!(authorizes(&s, &header));
        proptest::prop_assert!(!authorizes(&s, &junk));
        let extended = format!("{header}{junk}x");
        proptest::prop_assert!(!authorizes(&s, &extended));
        let mut changed = header.into_bytes();
        let at = 6 + position % (changed.len() - 6);
        if changed[at] != replacement as u8 {
            changed[at] = replacement as u8;
            proptest::prop_assert!(!authorizes(&s, std::str::from_utf8(&changed).unwrap()));
        }
    }

    #[test]
    fn only_well_formed_records_can_reach_a_sender(
        size in 0usize..3000, declared in 0u32..5000, key_len in 63u8..67, first in 2u8..6,
    ) {
        let mut body=vec![0;size.max(22)];
        body[16..20].copy_from_slice(&declared.to_be_bytes());
        body[20]=key_len;
        body[21]=first;
        body.truncate(size);
        let mut headers=HeaderMap::new();
        headers.insert("ttl","30".parse().unwrap());
        headers.insert("topic","c".parse().unwrap());
        headers.insert("content-encoding","aes128gcm".parse().unwrap());
        headers.insert("content-type","application/octet-stream".parse().unwrap());
        let expected=(103..=2560).contains(&size) && declared as usize >= size-86 && key_len==65 && first==4;
        proptest::prop_assert_eq!(Alert::parse(&headers,Bytes::from(body)).is_ok(),expected);
    }
}
