mod apple;
mod google;

use crate::{Error, Platform, Result, store::Permit};
use axum::{body::Bytes, http::HeaderMap};
use base64::{Engine, prelude::BASE64_URL_SAFE_NO_PAD as URL};
use rustix::fs::{Mode, OFlags, open};
use std::{fs::File, io::Read, os::unix::fs::MetadataExt, path::Path};

pub const MAX_BODY: usize = 2560;
const HEADER: usize = 86;
const SMALLEST: usize = HEADER + 17;

pub(crate) struct Alert {
    sealed: Bytes,
    topic: String,
    ttl: u32,
    high: bool,
}

impl Alert {
    pub fn parse(headers: &HeaderMap, body: Bytes) -> Result<Self> {
        if body.len() > MAX_BODY {
            return Err(Error::Oversize);
        }
        let header = |key: &str| -> Result<Option<&str>> {
            let mut values = headers.get_all(key).iter();
            let value = values
                .next()
                .map(|v| v.to_str())
                .transpose()
                .map_err(|_| Error::Invalid)?;
            if values.next().is_some() {
                return Err(Error::Invalid);
            }
            Ok(value)
        };
        if header("content-encoding")? != Some("aes128gcm")
            || header("content-type")? != Some("application/octet-stream")
            || body.len() < SMALLEST
            || body[20] != 65
            || body[21] != 4
        {
            return Err(Error::Invalid);
        }
        let size =
            u32::from_be_bytes(body[16..20].try_into().map_err(|_| Error::Invalid)?) as usize;
        if size < 18 || size < body.len() - HEADER {
            return Err(Error::Invalid);
        }
        let topic = header("topic")?.ok_or(Error::Invalid)?;
        if topic.is_empty()
            || topic.len() > 32
            || !topic
                .bytes()
                .all(|b| b.is_ascii_alphanumeric() || b == b'-' || b == b'_')
        {
            return Err(Error::Invalid);
        }
        let ttl = header("ttl")?
            .filter(|s| s.bytes().all(|b| b.is_ascii_digit()))
            .and_then(|s| s.parse::<u32>().ok())
            .filter(|&v| v <= 2_419_200)
            .ok_or(Error::Invalid)?;
        let high = match header("urgency")? {
            Some("high") => true,
            Some("normal" | "low" | "very-low") | None => false,
            _ => return Err(Error::Invalid),
        };
        Ok(Self {
            sealed: body,
            topic: topic.into(),
            ttl,
            high,
        })
    }
}

pub struct Delivery<'a> {
    permit: &'a Permit,
    alert: &'a Alert,
}

impl<'a> Delivery<'a> {
    pub(crate) fn new(permit: &'a Permit, alert: &'a Alert) -> Self {
        Self { permit, alert }
    }

    pub fn platform(&self) -> Platform {
        self.permit.device().platform
    }

    pub fn token(&self) -> &str {
        &self.permit.device().token
    }

    pub fn topic(&self) -> &str {
        &self.alert.topic
    }

    fn ciphertext(&self) -> String {
        URL.encode(&self.alert.sealed)
    }
}

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Outcome {
    Accepted,
    Gone,
    Refused,
    Failed,
}

pub trait Sender: Send + Sync + 'static {
    fn send(&self, delivery: Delivery<'_>) -> impl Future<Output = Outcome> + Send;
}

pub struct Providers {
    apple: apple::Apple,
    google: google::Google,
}

fn private_file(path: &Path) -> Result<Vec<u8>> {
    let fd = open(
        path,
        OFlags::RDONLY | OFlags::CLOEXEC | OFlags::NOFOLLOW | OFlags::NONBLOCK,
        Mode::empty(),
    )
    .map_err(|_| Error::KeyFile)?;
    let file = File::from(fd);
    let meta = file.metadata().map_err(|_| Error::KeyFile)?;
    if !meta.is_file()
        || meta.mode() & 0o077 != 0
        || meta.mode() & 0o400 == 0
        || meta.uid() != rustix::process::geteuid().as_raw()
        || meta.len() > 65536
    {
        return Err(Error::KeyFile);
    }
    let mut bytes = Vec::new();
    file.take(65537)
        .read_to_end(&mut bytes)
        .map_err(|_| Error::KeyFile)?;
    if bytes.len() > 65536 {
        return Err(Error::KeyFile);
    }
    Ok(bytes)
}

impl Providers {
    pub fn new(
        apple_key: &Path,
        key_id: &str,
        team: &str,
        topic: &str,
        google_key: &Path,
    ) -> Result<Self> {
        let apple = apple::Apple::new(&private_file(apple_key)?, key_id, team, topic)?;
        let google = google::Google::new(&private_file(google_key)?)?;
        Ok(Self { apple, google })
    }
}

impl Sender for Providers {
    async fn send(&self, delivery: Delivery<'_>) -> Outcome {
        match delivery.platform() {
            Platform::Apple => self.apple.send(delivery).await,
            Platform::Google => self.google.send(delivery).await,
        }
    }
}

#[cfg(test)]
mod tests;
