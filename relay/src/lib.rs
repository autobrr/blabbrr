#![forbid(unsafe_code)]

mod auth;
mod limits;
mod provider;
mod store;

pub use provider::{Delivery, Outcome, Providers, Sender};
pub use store::{set_blocked, stats};

use axum::{
    Extension, Json, Router,
    body::Bytes,
    extract::{ConnectInfo, DefaultBodyLimit, Path, Request, State},
    handler::Handler,
    http::{HeaderMap, HeaderValue, StatusCode, header},
    middleware::{self, Next},
    response::{IntoResponse, Response},
    routing::{get, post},
};
use maxminddb::{Reader, path};
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use std::{
    collections::HashMap,
    net::{IpAddr, SocketAddr},
    path::Path as FilePath,
    sync::{
        Arc, Mutex,
        atomic::{AtomicBool, Ordering},
    },
    time::{Duration, SystemTime, UNIX_EPOCH},
};
use tokio::{
    net::TcpListener,
    sync::{OwnedSemaphorePermit, Semaphore},
    time::timeout,
};

pub const ORIGIN: &str = "https://push.blabbrr.app";
const CAPACITY: usize = 512;
const SENDING: usize = CAPACITY * 3 / 4;
const DELIVERY_TIMEOUT: Duration = Duration::from_secs(8);

fn now() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_secs()
}

#[derive(Clone, Copy, Deserialize, PartialEq, Eq, Debug)]
#[serde(rename_all = "lowercase")]
pub enum Platform {
    Apple,
    Google,
}

impl Platform {
    fn name(self) -> &'static str {
        match self {
            Self::Apple => "apple",
            Self::Google => "google",
        }
    }
}

struct Device {
    id: String,
    platform: Platform,
    token: String,
    key: String,
    revision: i64,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
struct Registration {
    platform: Platform,
    token: String,
    environment: Option<String>,
    public_key: String,
}

impl Registration {
    fn check(&self) -> Result<()> {
        let token = &self.token;
        let valid = match self.platform {
            Platform::Apple => {
                self.environment.as_deref() == Some("production")
                    && token.len().is_multiple_of(2)
                    && token.bytes().all(|b| b.is_ascii_hexdigit())
            }
            Platform::Google => {
                self.environment.is_none() && token.bytes().all(|b| b.is_ascii_graphic())
            }
        };
        if !valid || token.is_empty() || token.len() > 2048 || auth::key(&self.public_key).is_none()
        {
            return Err(Error::Invalid);
        }
        Ok(())
    }
}

#[derive(Clone, Copy, Serialize, Debug)]
pub struct Pause {
    reason: &'static str,
    until: u64,
}

#[derive(Debug)]
pub enum Error {
    Invalid,
    Forbidden,
    Missing,
    Oversize,
    Limited(Pause, u64),
    RegistrationLimit,
    Gone,
    Provider,
    Unavailable,
    KeyFile,
}

type Result<T> = std::result::Result<T, Error>;

impl IntoResponse for Error {
    fn into_response(self) -> Response {
        use StatusCode as Code;
        let (code, reason) = match self {
            Self::Invalid => (Code::BAD_REQUEST, "invalid request"),
            Self::Forbidden => (Code::FORBIDDEN, "not authorized"),
            Self::Missing => (Code::NOT_FOUND, "unknown device"),
            Self::Oversize => (Code::PAYLOAD_TOO_LARGE, "record too large"),
            Self::Limited(pause, now) => {
                return (
                    Code::TOO_MANY_REQUESTS,
                    [(
                        header::RETRY_AFTER,
                        pause.until.saturating_sub(now).max(1).to_string(),
                    )],
                    Json(pause),
                )
                    .into_response();
            }
            Self::RegistrationLimit => {
                return (
                    Code::TOO_MANY_REQUESTS,
                    [(header::RETRY_AFTER, "60")],
                    "registration limit",
                )
                    .into_response();
            }
            Self::Gone => (Code::GONE, "device gone"),
            Self::Provider => (Code::BAD_GATEWAY, "provider unavailable"),
            Self::Unavailable | Self::KeyFile => (Code::SERVICE_UNAVAILABLE, "relay unavailable"),
        };
        (code, reason).into_response()
    }
}

#[derive(Default)]
struct Health {
    success: Option<u64>,
    failure: Option<u64>,
    failed: bool,
}

impl Health {
    fn record(&mut self, outcome: Outcome, at: u64) {
        match outcome {
            Outcome::Accepted | Outcome::Gone => {
                self.failed = false;
                self.success = Some(at);
            }
            Outcome::Failed => {
                self.failed = true;
                self.failure = Some(at);
            }
            Outcome::Refused => {}
        }
    }

    fn report(&self, now: u64) -> Value {
        let age = |t: u64| now.saturating_sub(t);
        json!({"lastSuccessSecondsAgo":self.success.map(age), "lastFailureSecondsAgo":self.failure.map(age),
            "failed":self.failed})
    }
}

struct Service<S> {
    db: store::Database,
    sender: S,
    clock: Arc<dyn Fn() -> u64 + Send + Sync>,
    health: Mutex<[Health; 2]>,
    registrations: Mutex<HashMap<IpAddr, (u64, u32)>>,
    countries: Option<Reader<Vec<u8>>>,
    proxy: Option<IpAddr>,
    stopping: AtomicBool,
    active: Arc<Semaphore>,
    sending: [Arc<Semaphore>; 2],
}

impl<S> Service<S> {
    fn client(&self, peer: SocketAddr, headers: &HeaderMap) -> Result<IpAddr> {
        if self.proxy == Some(peer.ip()) {
            return single_header(headers, "x-real-ip")
                .and_then(|s| s.parse().ok())
                .ok_or(Error::Invalid);
        }
        Ok(peer.ip())
    }

    fn country(&self, ip: IpAddr) -> String {
        self.countries
            .as_ref()
            .and_then(|db| db.lookup(ip).ok())
            .and_then(|entry| {
                entry
                    .decode_path::<&str>(&path!["country", "iso_code"])
                    .ok()
                    .flatten()
            })
            .filter(|code| code.len() == 2 && code.bytes().all(|b| b.is_ascii_uppercase()))
            .unwrap_or("ZZ")
            .into()
    }

    fn allow_registration(&self, source: IpAddr, now: u64) -> Result<()> {
        let mut addresses = self.registrations.lock().map_err(|_| Error::Unavailable)?;
        if addresses.len() >= 16_384 {
            addresses.retain(|_, (until, _)| *until > now);
            if addresses.len() >= 16_384 && !addresses.contains_key(&source) {
                return Err(Error::RegistrationLimit);
            }
        }
        let entry = addresses.entry(source).or_default();
        if now >= entry.0 {
            *entry = (now + 60, 0);
        }
        if entry.1 >= 30 {
            return Err(Error::RegistrationLimit);
        }
        entry.1 += 1;
        Ok(())
    }
}

pub struct Relay<S>(Arc<Service<S>>);

impl<S: Sender> Relay<S> {
    pub fn open(path: &FilePath, sender: S) -> Result<Self> {
        Self::with_clock(path, sender, now)
    }

    fn with_clock(
        path: &FilePath,
        sender: S,
        clock: impl Fn() -> u64 + Send + Sync + 'static,
    ) -> Result<Self> {
        Ok(Self(Arc::new(Service {
            db: store::Database::open(path, clock())?,
            sender,
            clock: Arc::new(clock),
            health: Mutex::default(),
            registrations: Mutex::default(),
            countries: None,
            proxy: None,
            stopping: AtomicBool::new(false),
            active: Arc::new(Semaphore::new(CAPACITY)),
            sending: [(); 2].map(|()| Arc::new(Semaphore::new(SENDING))),
        })))
    }

    pub fn configure(&mut self, proxy: Option<IpAddr>, countries: Option<&FilePath>) -> Result<()> {
        let service = Arc::get_mut(&mut self.0).ok_or(Error::Unavailable)?;
        service.proxy = proxy;
        service.countries = countries
            .map(Reader::open_readfile)
            .transpose()
            .map_err(|_| Error::Unavailable)?;
        Ok(())
    }

    pub fn router(&self) -> Router {
        Router::new()
            .route("/health", get(health::<S>))
            .route(
                "/v1/devices",
                post(register::<S>).layer(DefaultBodyLimit::max(4096)),
            )
            .route(
                "/v1/push/{id}",
                get(status::<S>)
                    .put(update::<S>)
                    .delete(delete::<S>)
                    .patch(confirm::<S>)
                    .post(push::<S>.layer(DefaultBodyLimit::max(provider::MAX_BODY)))
                    .layer(DefaultBodyLimit::max(4096)),
            )
            .layer(middleware::from_fn_with_state(self.0.clone(), guard::<S>))
            .with_state(self.0.clone())
    }

    pub async fn serve(
        self,
        listener: TcpListener,
        shutdown: impl Future<Output = ()> + Send + 'static,
    ) -> std::io::Result<()> {
        let service = self.0.clone();
        let router = self
            .router()
            .into_make_service_with_connect_info::<SocketAddr>();
        axum::serve(listener, router)
            .with_graceful_shutdown(async move {
                tokio::pin!(shutdown);
                let mut cleanup = tokio::time::interval(Duration::from_secs(60));
                loop {
                    tokio::select! {
                        _ = &mut shutdown => break,
                        _ = cleanup.tick() => {
                            let now = (service.clock)();
                            if let Ok(mut addresses) = service.registrations.lock() {
                                addresses.retain(|_, (until, _)| *until > now);
                            }
                            if service.db.run(move |db| db.maintain(now)).await.is_err() {
                                eprintln!("relay: storage maintenance failed");
                            }
                        }
                    }
                }
                service.stopping.store(true, Ordering::Release);
            })
            .await?;
        let _drained = self.0.active.acquire_many(CAPACITY as u32).await;
        let now = (self.0.clock)();
        self.0
            .db
            .run(move |db| db.close(now))
            .await
            .map_err(|_| std::io::Error::other("relay storage unavailable during shutdown"))
    }
}

type Shared<S> = State<Arc<Service<S>>>;

async fn guard<S: Sender>(State(service): Shared<S>, mut req: Request, next: Next) -> Response {
    if service.stopping.load(Ordering::Acquire) {
        return Error::Unavailable.into_response();
    }
    let Ok(guard) = service.active.clone().try_acquire_owned() else {
        return Error::Unavailable.into_response();
    };
    req.extensions_mut().insert(Arc::new(guard));
    let mut response = match timeout(Duration::from_secs(10), next.run(req)).await {
        Ok(response) => response,
        Err(_) => Error::Unavailable.into_response(),
    };
    response
        .headers_mut()
        .insert(header::CACHE_CONTROL, HeaderValue::from_static("no-store"));
    response
}

async fn health<S: Sender>(State(service): Shared<S>) -> Result<impl IntoResponse> {
    let now = (service.clock)();
    service.db.run(move |db| db.maintain(now)).await?;
    let health = service.health.lock().map_err(|_| Error::Unavailable)?;
    let status = if health.iter().any(|h| h.failed) {
        StatusCode::SERVICE_UNAVAILABLE
    } else {
        StatusCode::OK
    };
    Ok((
        status,
        Json(json!({
            "apple": health[Platform::Apple as usize].report(now),
            "google": health[Platform::Google as usize].report(now),
        })),
    ))
}

async fn register<S: Sender>(
    State(service): Shared<S>,
    ConnectInfo(peer): ConnectInfo<SocketAddr>,
    headers: HeaderMap,
    bytes: Bytes,
) -> Result<impl IntoResponse> {
    let now = (service.clock)();
    service.allow_registration(service.client(peer, &headers)?, now)?;
    let body: Registration = serde_json::from_slice(&bytes).map_err(|_| Error::Invalid)?;
    body.check()?;
    let id = auth::random::<24>()?;
    let secret = auth::random::<32>()?;
    let address = format!("{ORIGIN}/v1/push/{id}");
    let hash = auth::hash(&secret);
    service
        .db
        .run(move |db| db.register(&id, &hash, body, now))
        .await?;
    Ok((
        StatusCode::CREATED,
        Json(json!({"endpoint":address, "secret":secret})),
    ))
}

fn single_header<'a>(headers: &'a HeaderMap, name: &str) -> Option<&'a str> {
    let mut values = headers.get_all(name).iter();
    let value = values.next()?.to_str().ok()?;
    values.next().is_none().then_some(value)
}

fn authorization(headers: &HeaderMap) -> Result<&str> {
    single_header(headers, header::AUTHORIZATION.as_str()).ok_or(Error::Forbidden)
}

fn device_secret(headers: &HeaderMap) -> Result<Vec<u8>> {
    let secret = authorization(headers)?
        .strip_prefix("Bearer ")
        .filter(|s| s.len() == 43)
        .ok_or(Error::Forbidden)?;
    Ok(auth::hash(secret))
}

async fn status<S: Sender>(
    State(service): Shared<S>,
    Path(id): Path<String>,
    headers: HeaderMap,
) -> Result<Json<Value>> {
    let hash = device_secret(&headers)?;
    let now = (service.clock)();
    let (platform, pause) = service.db.run(move |db| db.status(&id, &hash, now)).await?;
    if pause.is_none()
        && service.health.lock().map_err(|_| Error::Unavailable)?[platform as usize].failed
    {
        return Err(Error::Unavailable);
    }
    Ok(Json(json!({"pause":pause})))
}

async fn update<S: Sender>(
    State(service): Shared<S>,
    Path(id): Path<String>,
    headers: HeaderMap,
    bytes: Bytes,
) -> Result<StatusCode> {
    let hash = device_secret(&headers)?;
    let body: Registration = serde_json::from_slice(&bytes).map_err(|_| Error::Invalid)?;
    body.check()?;
    let now = (service.clock)();
    service
        .db
        .run(move |db| db.change(&id, &hash, Some(body), now))
        .await?;
    Ok(StatusCode::NO_CONTENT)
}

async fn delete<S: Sender>(
    State(service): Shared<S>,
    Path(id): Path<String>,
    headers: HeaderMap,
) -> Result<StatusCode> {
    let hash = device_secret(&headers)?;
    let now = (service.clock)();
    service
        .db
        .run(move |db| db.change(&id, &hash, None, now))
        .await?;
    Ok(StatusCode::NO_CONTENT)
}

async fn confirm<S: Sender>(
    State(service): Shared<S>,
    Path(id): Path<String>,
    ConnectInfo(peer): ConnectInfo<SocketAddr>,
    headers: HeaderMap,
    bytes: Bytes,
) -> Result<StatusCode> {
    let source = service.client(peer, &headers)?;
    if !bytes.is_empty() {
        return Err(Error::Invalid);
    }
    let now = (service.clock)();
    let key = auth::signer(authorization(&headers)?, now)?.to_owned();
    service
        .db
        .run(move |db| db.confirm(&id, &key, source, now))
        .await?;
    Ok(StatusCode::NO_CONTENT)
}

fn version(headers: &HeaderMap) -> String {
    let Some(value) = headers
        .get(header::USER_AGENT)
        .and_then(|h| h.to_str().ok())
        .and_then(|s| s.strip_prefix("blabbrr/"))
        .and_then(|s| s.split_ascii_whitespace().next())
    else {
        return "unknown".into();
    };
    let mut parts = value.strip_prefix('v').unwrap_or(value).split('.');
    if value == "dev"
        || (value.len() <= 24
            && parts.clone().count() == 3
            && parts.all(|n| n.bytes().all(|b| b.is_ascii_digit()) && n.parse::<u32>().is_ok()))
    {
        value.into()
    } else {
        "unknown".into()
    }
}

async fn push<S: Sender>(
    State(service): Shared<S>,
    Path(id): Path<String>,
    ConnectInfo(peer): ConnectInfo<SocketAddr>,
    Extension(guard): Extension<Arc<OwnedSemaphorePermit>>,
    headers: HeaderMap,
    bytes: Bytes,
) -> Result<StatusCode> {
    let now = (service.clock)();
    let device = service.db.run(move |db| db.destination(id, now)).await?;
    let platform = device.platform;
    let verified = auth::verify(device, authorization(&headers)?, now)?;
    let alert = provider::Alert::parse(&headers, bytes)?;
    let country = service.country(service.client(peer, &headers)?);
    let version = version(&headers);
    let sending = service.sending[platform as usize]
        .clone()
        .try_acquire_owned()
        .map_err(|_| Error::Unavailable)?;
    tokio::spawn(async move {
        let _guard = guard;
        let _sending = sending;
        let permit = service.db.run(move |db| db.reserve(verified, now)).await?;
        let result = timeout(
            DELIVERY_TIMEOUT,
            service.sender.send(Delivery::new(&permit, &alert)),
        )
        .await
        .unwrap_or(Outcome::Failed);
        let at = (service.clock)();
        service.health.lock().map_err(|_| Error::Unavailable)?[platform as usize]
            .record(result, at);
        let result = service
            .db
            .run(move |db| db.finish(permit, result, at, version, country))
            .await?;
        match result {
            Outcome::Accepted => Ok(StatusCode::CREATED),
            Outcome::Gone => Err(Error::Gone),
            Outcome::Refused | Outcome::Failed => Err(Error::Provider),
        }
    })
    .await
    .map_err(|_| Error::Unavailable)?
}

#[cfg(feature = "parser-tests")]
pub fn check_record(headers: &HeaderMap, bytes: Bytes) -> bool {
    provider::Alert::parse(headers, bytes).is_ok()
}

#[cfg(feature = "parser-tests")]
pub fn check_authorization(header: &str, public_key: &str, now: u64) -> bool {
    let device = Device {
        id: String::new(),
        platform: Platform::Apple,
        token: String::new(),
        key: public_key.into(),
        revision: 0,
    };
    auth::verify(device, header, now).is_ok()
}
