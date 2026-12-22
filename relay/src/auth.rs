use crate::{Device, Error, ORIGIN, Result};
use aws_lc_rs::{
    digest::{self, SHA256},
    rand::{SecureRandom, SystemRandom},
    signature::{ECDSA_P256_SHA256_FIXED, ParsedPublicKey},
};
use base64::{Engine, prelude::BASE64_URL_SAFE_NO_PAD as URL};
use serde::Deserialize;

pub fn random<const N: usize>() -> Result<String> {
    let mut bytes = [0; N];
    SystemRandom::new()
        .fill(&mut bytes)
        .map_err(|_| Error::Unavailable)?;
    Ok(URL.encode(bytes))
}

pub fn hash(secret: &str) -> Vec<u8> {
    digest::digest(&SHA256, secret.as_bytes()).as_ref().into()
}

pub fn key(encoded: &str) -> Option<ParsedPublicKey> {
    let bytes = URL.decode(encoded).ok()?;
    if bytes.len() != 65 || bytes[0] != 4 {
        return None;
    }
    ParsedPublicKey::new(&ECDSA_P256_SHA256_FIXED, &bytes).ok()
}

#[derive(Deserialize)]
struct Header {
    alg: String,
    #[serde(default)]
    crit: Option<serde::de::IgnoredAny>,
    #[serde(default)]
    b64: Option<bool>,
}

#[derive(Deserialize)]
struct Claims {
    aud: String,
    exp: u64,
}

fn credentials(header: &str) -> Option<(&str, &str)> {
    let (scheme, params) = header.split_once(' ')?;
    if !scheme.eq_ignore_ascii_case("vapid") {
        return None;
    }
    let (mut token, mut public) = (None, None);
    for pair in params.split(',') {
        match pair.trim().split_once('=')? {
            ("t", value) if token.is_none() => token = Some(value),
            ("k", value) if public.is_none() => public = Some(value),
            _ => return None,
        }
    }
    Some((token?, public?))
}

pub struct Verified(Device);

impl Verified {
    pub fn device(&self) -> &Device {
        &self.0
    }

    pub fn into_device(self) -> Device {
        self.0
    }
}

pub fn verify(device: Device, header: &str, now: u64) -> Result<Verified> {
    if signer(header, now)? != device.key {
        return Err(Error::Forbidden);
    }
    Ok(Verified(device))
}

pub fn signer(header: &str, now: u64) -> Result<&str> {
    let (jwt, public) = credentials(header).ok_or(Error::Forbidden)?;
    if jwt.len() > 2048 {
        return Err(Error::Forbidden);
    }
    let (signed, signature) = jwt.rsplit_once('.').ok_or(Error::Forbidden)?;
    let (protected, payload) = signed.split_once('.').ok_or(Error::Forbidden)?;
    let decode = |part: &str| URL.decode(part).map_err(|_| Error::Forbidden);
    let jose: Header = serde_json::from_slice(&decode(protected)?).map_err(|_| Error::Forbidden)?;
    if jose.alg != "ES256" || jose.crit.is_some() || jose.b64 == Some(false) {
        return Err(Error::Forbidden);
    }
    key(public)
        .ok_or(Error::Forbidden)?
        .verify_sig(signed.as_bytes(), &decode(signature)?)
        .map_err(|_| Error::Forbidden)?;
    let claims: Claims = serde_json::from_slice(&decode(payload)?).map_err(|_| Error::Forbidden)?;
    if claims.aud != ORIGIN || claims.exp <= now || claims.exp > now.saturating_add(86_400) {
        return Err(Error::Forbidden);
    }
    Ok(public)
}
