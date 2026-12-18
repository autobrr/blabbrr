use super::{Delivery, Outcome};
use crate::{Error, Result, now};
use apns_h2::{
    Client, ClientConfig, CollapseId, DefaultNotificationBuilder, Endpoint, ErrorReason,
    NotificationBuilder, NotificationOptions, Priority, PushType, request::payload::Payload,
};
use std::time::Duration;

pub struct Apple {
    client: Client,
    topic: String,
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
        let mut config = ClientConfig::new(Endpoint::Production);
        config.request_timeout = Some(Duration::from_secs(7));
        let client = Client::token(key, key_id, team, config).map_err(|_| Error::KeyFile)?;
        Ok(Self {
            client,
            topic: topic.into(),
        })
    }

    pub async fn send(&self, delivery: Delivery<'_>) -> Outcome {
        let Ok(payload) = payload(&delivery, &self.topic, now()) else {
            return Outcome::Failed;
        };
        match self.client.send(payload).await {
            Ok(_) => Outcome::Accepted,
            Err(apns_h2::Error::ResponseError(response))
                if response.code == 410
                    || matches!(
                        response.error.as_ref().map(|e| &e.reason),
                        Some(
                            ErrorReason::BadDeviceToken
                                | ErrorReason::Unregistered
                                | ErrorReason::DeviceTokenNotForTopic
                        )
                    ) =>
            {
                Outcome::Gone
            }
            _ => Outcome::Failed,
        }
    }
}
