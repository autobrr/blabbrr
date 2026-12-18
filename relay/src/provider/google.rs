use super::{Delivery, Outcome};
use crate::{Error, Result, now};
use aws_lc_rs::{
    rand::SystemRandom,
    signature::{RSA_PKCS1_SHA256, RsaKeyPair},
};
use base64::{Engine, prelude::BASE64_URL_SAFE_NO_PAD as URL};
use reqwest::{Client, StatusCode, redirect::Policy};
use serde::Deserialize;
use serde_json::{Value, json};
use std::time::Duration;
use tokio::sync::Mutex;

const OAUTH: &str = "https://oauth2.googleapis.com/token";
const SCOPE: &str = "https://www.googleapis.com/auth/firebase.messaging";

#[derive(Deserialize)]
struct ServiceAccount {
    client_email: String,
    private_key: String,
    project_id: String,
}

#[derive(Deserialize)]
struct Token {
    access_token: String,
    expires_in: u64,
}

struct Cached {
    bearer: String,
    expires: u64,
}

pub struct Google {
    client: Client,
    email: String,
    key: RsaKeyPair,
    url: String,
    oauth: String,
    token: Mutex<Option<Cached>>,
}

pub(super) fn message(delivery: &Delivery<'_>) -> Value {
    json!({"message":{
        "token":delivery.token(),
        "data":{"ciphertext":delivery.ciphertext()},
        "android":{
            "priority":"HIGH",
            "ttl": format!("{}s", delivery.alert.ttl),
            "collapse_key":delivery.topic()
        }
    }})
}

fn failure(status: StatusCode, body: &Value) -> Outcome {
    let unregistered = body
        .pointer("/error/details")
        .and_then(Value::as_array)
        .is_some_and(|details| {
            details.iter().any(|detail| {
                detail["@type"] == "type.googleapis.com/google.firebase.fcm.v1.FcmError"
                    && detail["errorCode"] == "UNREGISTERED"
            })
        });
    if status == StatusCode::NOT_FOUND && unregistered {
        Outcome::Gone
    } else {
        Outcome::Failed
    }
}

impl Google {
    pub fn new(bytes: &[u8]) -> Result<Self> {
        let info: ServiceAccount = serde_json::from_slice(bytes).map_err(|_| Error::KeyFile)?;
        if info.project_id.is_empty()
            || !info
                .project_id
                .bytes()
                .all(|b| b.is_ascii_alphanumeric() || b == b'-')
            || !info.client_email.contains('@')
        {
            return Err(Error::KeyFile);
        }
        let pem = pem::parse(info.private_key).map_err(|_| Error::KeyFile)?;
        let key = RsaKeyPair::from_pkcs8(pem.contents()).map_err(|_| Error::KeyFile)?;
        let client = Client::builder()
            .no_proxy()
            .redirect(Policy::none())
            .timeout(Duration::from_secs(7))
            .build()
            .map_err(|_| Error::Unavailable)?;
        Ok(Self {
            client,
            email: info.client_email,
            key,
            url: format!(
                "https://fcm.googleapis.com/v1/projects/{}/messages:send",
                info.project_id
            ),
            oauth: OAUTH.to_owned(),
            token: Mutex::new(None),
        })
    }

    fn assertion(&self, now: u64) -> Option<String> {
        let header = URL.encode(br#"{"alg":"RS256","typ":"JWT"}"#);
        let claims = URL.encode(
            json!({
                "iss": self.email, "scope": SCOPE, "aud": OAUTH,
                "iat": now, "exp": now + 3600
            })
            .to_string(),
        );
        let signed = format!("{header}.{claims}");
        let mut signature = vec![0; self.key.public_modulus_len()];
        self.key
            .sign(
                &RSA_PKCS1_SHA256,
                &SystemRandom::new(),
                signed.as_bytes(),
                &mut signature,
            )
            .ok()?;
        Some(format!("{signed}.{}", URL.encode(signature)))
    }

    async fn bearer(&self) -> Option<String> {
        let mut cached = self.token.lock().await;
        let now = now();
        if let Some(token) = cached.as_ref().filter(|t| t.expires > now + 60) {
            return Some(token.bearer.clone());
        }
        let assertion = self.assertion(now)?;
        let token = self
            .client
            .post(&self.oauth)
            .form(&[
                ("grant_type", "urn:ietf:params:oauth:grant-type:jwt-bearer"),
                ("assertion", &assertion),
            ])
            .send()
            .await
            .ok()?
            .error_for_status()
            .ok()?
            .json::<Token>()
            .await
            .ok()?;
        if token.access_token.is_empty() || token.expires_in == 0 {
            return None;
        }
        *cached = Some(Cached {
            bearer: token.access_token.clone(),
            expires: now + token.expires_in.min(3600),
        });
        Some(token.access_token)
    }

    pub async fn send(&self, delivery: Delivery<'_>) -> Outcome {
        let Some(bearer) = self.bearer().await else {
            return Outcome::Failed;
        };
        let Ok(response) = self
            .client
            .post(&self.url)
            .bearer_auth(&bearer)
            .json(&message(&delivery))
            .send()
            .await
        else {
            return Outcome::Failed;
        };
        let status = response.status();
        if status.is_success() {
            return Outcome::Accepted;
        }
        if status == StatusCode::UNAUTHORIZED {
            let mut token = self.token.lock().await;
            if token.as_ref().is_some_and(|t| t.bearer == bearer) {
                *token = None;
            }
        }
        failure(status, &response.json::<Value>().await.unwrap_or_default())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{Relay, Sender};
    use aws_lc_rs::{
        encoding::{AsDer, Pkcs8V1Der},
        rsa::KeySize,
        signature::{KeyPair, RSA_PKCS1_2048_8192_SHA256, UnparsedPublicKey},
    };
    use axum::{Json, Router, http::HeaderMap, routing::post};
    use std::sync::{
        Arc,
        atomic::{AtomicUsize, Ordering},
    };
    use tokio::net::TcpListener;

    impl Sender for Google {
        async fn send(&self, delivery: Delivery<'_>) -> Outcome {
            self.send(delivery).await
        }
    }

    #[tokio::test]
    async fn refreshes_expired_credentials_without_removing_the_phone() {
        let key = RsaKeyPair::generate(KeySize::Rsa2048).unwrap();
        let der: Pkcs8V1Der<'_> = key.as_der().unwrap();
        let info = json!({
            "client_email":"relay@example.invalid", "project_id":"fake-project",
            "private_key":pem::encode(&pem::Pem::new("PRIVATE KEY",der.as_ref())),
        });
        let mut sender = Google::new(info.to_string().as_bytes()).unwrap();
        let service = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let base = format!("http://{}", service.local_addr().unwrap());
        sender.url = format!("{base}/send");
        sender.oauth = format!("{base}/token");
        let tokens = Arc::new(AtomicUsize::new(0));
        let count = tokens.clone();
        let public = key.public_key().as_ref().to_vec();
        let provider = Router::new()
            .route(
                "/token",
                post(move |form: String| {
                    let count = count.clone();
                    let public = public.clone();
                    async move {
                        let assertion = form.split_once("&assertion=").unwrap().1;
                        let (signed, signature) = assertion.rsplit_once('.').unwrap();
                        UnparsedPublicKey::new(&RSA_PKCS1_2048_8192_SHA256, public)
                            .verify(signed.as_bytes(), &URL.decode(signature).unwrap())
                            .unwrap();
                        let claims: Value = serde_json::from_slice(
                            &URL.decode(signed.split_once('.').unwrap().1).unwrap(),
                        )
                        .unwrap();
                        assert_eq!(claims["scope"], SCOPE);
                        assert_eq!(claims["aud"], OAUTH);
                        let id = count.fetch_add(1, Ordering::SeqCst);
                        Json(json!({"expires_in":3600,"access_token":format!("mock-{id}")}))
                    }
                }),
            )
            .route(
                "/send",
                post(|headers: HeaderMap, Json(data): Json<Value>| async move {
                    assert_eq!(data["message"]["token"], "local-token");
                    let body = data["message"]["data"]["ciphertext"].as_str().unwrap();
                    assert_eq!(URL.decode(body).unwrap().len(), 2048);
                    if headers["authorization"] == "Bearer mock-0" {
                        StatusCode::UNAUTHORIZED
                    } else {
                        StatusCode::OK
                    }
                }),
            );
        let fake = tokio::spawn(async move { axum::serve(service, provider).await.unwrap() });
        let server = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let host = format!("http://{}", server.local_addr().unwrap());
        let s: Value =
            serde_json::from_str(include_str!("../../../internal/push/testdata/relay.json"))
                .unwrap();
        let t = s["time"].as_u64().unwrap();
        let root = tempfile::tempdir().unwrap();
        let relay = Relay::with_clock(&root.path().join("db"), sender, move || t).unwrap();
        let (stop, done) = tokio::sync::oneshot::channel();
        let task = tokio::spawn(relay.serve(server, async move {
            let _ = done.await;
        }));
        let client = Client::builder()
            .no_proxy()
            .timeout(Duration::from_secs(5))
            .build()
            .unwrap();
        let registered = client
            .post(format!("{host}/v1/devices"))
            .json(&json!({"platform":"google","token":"local-token","publicKey":s["publicKey"]}))
            .send()
            .await
            .unwrap()
            .json::<Value>()
            .await
            .unwrap();
        let path = registered["endpoint"]
            .as_str()
            .unwrap()
            .strip_prefix(crate::ORIGIN)
            .unwrap();
        for expected in [502, 201, 201] {
            let mut req = client
                .post(format!("{host}{path}"))
                .body(URL.decode(s["body"].as_str().unwrap()).unwrap());
            for (k, v) in s["headers"].as_object().unwrap() {
                req = req.header(k, v[0].as_str().unwrap());
            }
            assert_eq!(req.send().await.unwrap().status().as_u16(), expected);
        }
        assert_eq!(tokens.load(Ordering::SeqCst), 2);
        stop.send(()).unwrap();
        task.await.unwrap().unwrap();
        fake.abort();
        let _ = fake.await;
    }

    #[test]
    fn an_unknown_project_is_not_a_dead_device() {
        let gone = json!({"error":{"details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"UNREGISTERED"}]}});
        assert_eq!(failure(StatusCode::NOT_FOUND, &gone), Outcome::Gone);
        assert_eq!(
            failure(
                StatusCode::NOT_FOUND,
                &json!({"error":{"status":"NOT_FOUND"}})
            ),
            Outcome::Failed
        );
        assert_eq!(failure(StatusCode::BAD_REQUEST, &gone), Outcome::Failed);
    }
}
