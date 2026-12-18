use super::{Delivery, Outcome};
use crate::{Error, Result, now};
use apns_h2::{
    CollapseId, DefaultNotificationBuilder, Endpoint, ErrorBody, ErrorReason, NotificationBuilder,
    NotificationOptions, Priority, PushType, request::payload::Payload,
};
use aws_lc_rs::{
    rand::SystemRandom,
    signature::{ECDSA_P256_SHA256_FIXED_SIGNING, EcdsaKeyPair},
};
use base64::{Engine, prelude::BASE64_URL_SAFE_NO_PAD as URL};
use reqwest::{Client, StatusCode, redirect::Policy};
use serde_json::json;
use std::{sync::Mutex, time::Duration};

struct Credential {
    bearer: String,
    issued: u64,
}

pub struct Apple {
    client: Client,
    topic: String,
    url: String,
    key: EcdsaKeyPair,
    header: String,
    team: String,
    token: Mutex<Option<Credential>>,
}

pub(super) fn payload<'a>(
    delivery: &'a Delivery<'_>,
    topic: &'a str,
    now: u64,
) -> std::result::Result<Payload<'a>, apns_h2::Error> {
    let ttl = delivery.alert.ttl;
    let options = NotificationOptions {
        apns_topic: Some(topic),
        apns_push_type: Some(PushType::Alert),
        apns_collapse_id: Some(CollapseId::new(delivery.topic())?),
        apns_expiration: Some(if ttl == 0 { 0 } else { now + u64::from(ttl) }),
        apns_priority: Some(if delivery.alert.high {
            Priority::High
        } else {
            Priority::Normal
        }),
        ..Default::default()
    };
    let mut payload = DefaultNotificationBuilder::new()
        .title("blabbrr")
        .body("Someone mentioned you.")
        .mutable_content()
        .build(delivery.token(), options);
    payload.add_custom_data("ciphertext", &delivery.ciphertext())?;
    Ok(payload)
}

impl Apple {
    pub fn new(key: &[u8], key_id: &str, team: &str, topic: &str) -> Result<Self> {
        let valid_id = |id: &str| !id.is_empty() && id.bytes().all(|b| b.is_ascii_alphanumeric());
        if !valid_id(key_id)
            || !valid_id(team)
            || topic.is_empty()
            || !topic
                .bytes()
                .all(|b| b.is_ascii_alphanumeric() || matches!(b, b'-' | b'.'))
        {
            return Err(Error::KeyFile);
        }
        let pem = pem::parse(key).map_err(|_| Error::KeyFile)?;
        let key = EcdsaKeyPair::from_pkcs8(&ECDSA_P256_SHA256_FIXED_SIGNING, pem.contents())
            .map_err(|_| Error::KeyFile)?;
        let client = Client::builder()
            .no_proxy()
            .http2_prior_knowledge()
            .redirect(Policy::none())
            .timeout(Duration::from_secs(7))
            .build()
            .map_err(|_| Error::Unavailable)?;
        Ok(Self {
            client,
            topic: topic.into(),
            url: format!("https://{}/3/device", Endpoint::Production),
            key,
            header: URL.encode(json!({"alg":"ES256","kid":key_id}).to_string()),
            team: team.into(),
            token: Mutex::new(None),
        })
    }

    fn bearer(&self, now: u64) -> Option<String> {
        let mut cached = self.token.lock().ok()?;
        if let Some(token) = cached
            .as_ref()
            .filter(|t| (t.issued..t.issued + 3_000).contains(&now))
        {
            return Some(token.bearer.clone());
        }
        let claims = URL.encode(json!({"iss":self.team,"iat":now}).to_string());
        let signed = format!("{}.{claims}", self.header);
        let signature = self
            .key
            .sign(&SystemRandom::new(), signed.as_bytes())
            .ok()?;
        let bearer = format!("{signed}.{}", URL.encode(signature.as_ref()));
        *cached = Some(Credential {
            bearer: bearer.clone(),
            issued: now,
        });
        Some(bearer)
    }

    pub async fn send(&self, delivery: Delivery<'_>) -> Outcome {
        let at = now();
        let (Ok(payload), Some(bearer)) = (payload(&delivery, &self.topic, at), self.bearer(at))
        else {
            return Outcome::Failed;
        };
        let options = &payload.options;
        let (Some(kind), Some(expiry), Some(priority), Some(collapse)) = (
            &options.apns_push_type,
            options.apns_expiration,
            &options.apns_priority,
            &options.apns_collapse_id,
        ) else {
            return Outcome::Failed;
        };
        let Ok(response) = self
            .client
            .post(format!("{}/{}", self.url, delivery.token()))
            .bearer_auth(&bearer)
            .header("apns-push-type", kind.to_string())
            .header("apns-topic", &self.topic)
            .header("apns-priority", priority.to_string())
            .header("apns-expiration", expiry)
            .header("apns-collapse-id", collapse.value)
            .json(&payload)
            .send()
            .await
        else {
            return Outcome::Failed;
        };
        let status = response.status();
        if status == StatusCode::OK {
            return Outcome::Accepted;
        }
        if status == StatusCode::GONE {
            return Outcome::Gone;
        }
        match (
            status,
            response.json::<ErrorBody>().await.map(|body| body.reason),
        ) {
            (StatusCode::BAD_REQUEST, Ok(ErrorReason::BadDeviceToken)) => Outcome::Gone,
            (StatusCode::BAD_REQUEST, Ok(ErrorReason::DeviceTokenNotForTopic))
            | (StatusCode::TOO_MANY_REQUESTS, Ok(ErrorReason::TooManyRequests)) => Outcome::Refused,
            (StatusCode::FORBIDDEN, Ok(ErrorReason::ExpiredProviderToken)) => {
                if let Ok(mut token) = self.token.lock()
                    && token
                        .as_ref()
                        .is_some_and(|t| t.bearer == bearer && at >= t.issued + 1_200)
                {
                    *token = None;
                }
                Outcome::Failed
            }
            _ => Outcome::Failed,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{Platform, Sender};
    use aws_lc_rs::signature::{ECDSA_P256_SHA256_FIXED, KeyPair, UnparsedPublicKey};
    use axum::{
        Json, Router,
        http::{HeaderMap, Version},
        routing::post,
    };
    use serde_json::Value;
    use std::sync::{
        Arc,
        atomic::{AtomicUsize, Ordering},
    };
    use tokio::net::TcpListener;

    impl Sender for Apple {
        async fn send(&self, delivery: Delivery<'_>) -> Outcome {
            self.send(delivery).await
        }
    }

    fn apple() -> Apple {
        let der =
            EcdsaKeyPair::generate_pkcs8(&ECDSA_P256_SHA256_FIXED_SIGNING, &SystemRandom::new())
                .unwrap();
        let key = pem::encode(&pem::Pem::new("PRIVATE KEY", der.as_ref()));
        Apple::new(key.as_bytes(), "TESTKEY123", "TESTTEAM12", "test.app").unwrap()
    }

    #[test]
    fn reuses_the_apple_token_for_fifty_minutes() {
        let sender = apple();
        let a = sender.bearer(10_000).unwrap();
        assert_eq!(sender.bearer(12_999).unwrap(), a);
        assert_ne!(sender.bearer(13_000).unwrap(), a);
    }

    #[tokio::test]
    async fn apple_receives_a_signed_http2_alert_and_only_dead_phones_are_removed() {
        let mut sender = apple();
        let public = sender.key.public_key().as_ref().to_vec();
        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        sender.url = format!("http://{}/3/device", listener.local_addr().unwrap());
        let calls = Arc::new(AtomicUsize::new(0));
        let count = calls.clone();
        let url = format!("/3/device/{}", "0123456789abcdef".repeat(4));
        let provider = Router::new().route(
            &url,
            post(
                move |v: Version, headers: HeaderMap, Json(data): Json<Value>| {
                    let public = public.clone();
                    let count = count.clone();
                    async move {
                        assert_eq!(v, Version::HTTP_2);
                        let jwt = headers["authorization"]
                            .to_str()
                            .unwrap()
                            .strip_prefix("Bearer ")
                            .unwrap();
                        let (signed, sig) = jwt.rsplit_once('.').unwrap();
                        let (head, claims) = signed.split_once('.').unwrap();
                        let decode = |part: &str| -> Value {
                            serde_json::from_slice(&URL.decode(part).unwrap()).unwrap()
                        };
                        assert_eq!(decode(head), json!({"alg":"ES256","kid":"TESTKEY123"}));
                        let claims = decode(claims);
                        assert_eq!(claims["iss"], "TESTTEAM12");
                        let issued = claims["iat"].as_u64().unwrap();
                        assert!(issued <= now() && issued + 3600 > now());
                        UnparsedPublicKey::new(&ECDSA_P256_SHA256_FIXED, public)
                            .verify(signed.as_bytes(), &URL.decode(sig).unwrap())
                            .unwrap();
                        assert_eq!(headers["apns-topic"], "test.app");
                        assert_eq!(headers["apns-push-type"], "alert");
                        assert_eq!(headers["apns-priority"], "10");
                        let expiry = headers["apns-expiration"]
                            .to_str()
                            .unwrap()
                            .parse::<u64>()
                            .unwrap();
                        assert!((issued + 43_200..=now() + 43_200).contains(&expiry));
                        let sample: Value = serde_json::from_str(include_str!(
                            "../../../internal/push/testdata/relay.json"
                        ))
                        .unwrap();
                        assert_eq!(
                            headers["apns-collapse-id"],
                            sample["headers"]["Topic"][0].as_str().unwrap()
                        );
                        assert_eq!(data["ciphertext"], sample["body"]);
                        assert_eq!(data["aps"]["mutable-content"], 1);
                        assert!(data["aps"].get("badge").is_none());
                        match count.fetch_add(1, Ordering::SeqCst) {
                            0 => (StatusCode::OK, Json(json!({}))),
                            1 => (
                                StatusCode::FORBIDDEN,
                                Json(json!({"reason":"ExpiredProviderToken"})),
                            ),
                            2 => (
                                StatusCode::BAD_REQUEST,
                                Json(json!({"reason":"DeviceTokenNotForTopic"})),
                            ),
                            3 => (StatusCode::OK, Json(json!({}))),
                            _ => (StatusCode::GONE, Json(json!({"reason":"Unregistered"}))),
                        }
                    }
                },
            ),
        );
        let task = tokio::spawn(async move { axum::serve(listener, provider).await.unwrap() });
        super::super::tests::send_through(sender, Platform::Apple, &[201, 502, 502, 201, 410, 404])
            .await;
        assert_eq!(calls.load(Ordering::SeqCst), 5);
        task.abort();
        let _ = task.await;
    }

    #[tokio::test]
    async fn a_phone_apple_throttles_leaves_provider_health_as_it_was() {
        for (reason, health) in [
            ("TooManyRequests", 200),
            ("TooManyProviderTokenUpdates", 503),
        ] {
            let mut sender = apple();
            let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
            sender.url = format!("http://{}/3/device", listener.local_addr().unwrap());
            let provider = Router::new().route(
                &format!("/3/device/{}", "0123456789abcdef".repeat(4)),
                post(move || async move {
                    (
                        StatusCode::TOO_MANY_REQUESTS,
                        Json(json!({ "reason": reason })),
                    )
                }),
            );
            let task = tokio::spawn(async move { axum::serve(listener, provider).await.unwrap() });
            let status = super::super::tests::send_through(sender, Platform::Apple, &[502]).await;
            assert_eq!(status, health, "{reason}");
            task.abort();
            let _ = task.await;
        }
    }
}
