use aws_lc_rs::{
    aead::{AES_128_GCM, Aad, LessSafeKey, Nonce, UnboundKey},
    agreement::{ECDH_P256, PrivateKey, UnparsedPublicKey, agree},
    hkdf::{HKDF_SHA256, KeyType, Salt},
    rand::{SecureRandom, SystemRandom},
    signature::{ECDSA_P256_SHA256_FIXED_SIGNING, EcdsaKeyPair, KeyPair},
};
use base64::{Engine, prelude::BASE64_URL_SAFE_NO_PAD as URL};
use bytes::Bytes;
use reqwest::header::HeaderValue;
use serde_json::json;
use std::time::{SystemTime, UNIX_EPOCH};

pub const ORIGIN: &str = "https://push.blabbrr.com";

pub struct Account {
    pub key: String,
    pub auth: HeaderValue,
}

impl Account {
    pub fn new() -> Self {
        let private = EcdsaKeyPair::generate(&ECDSA_P256_SHA256_FIXED_SIGNING).unwrap();
        let key = URL.encode(private.public_key().as_ref());
        let header = URL.encode(br#"{"alg":"ES256","typ":"JWT"}"#);
        let now = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_secs();
        let claims = URL.encode(
            json!({
                "aud": ORIGIN, "exp": now + 7200, "sub": "mailto:fixture@example.invalid"
            })
            .to_string(),
        );
        let signed = format!("{header}.{claims}");
        let sig = private
            .sign(&SystemRandom::new(), signed.as_bytes())
            .unwrap();
        let value = format!("vapid t={signed}.{}, k={key}", URL.encode(sig.as_ref()));
        let mut auth = HeaderValue::from_str(&value).unwrap();
        auth.set_sensitive(true);
        Self { key, auth }
    }
}

pub fn random<const N: usize>() -> [u8; N] {
    let mut bytes = [0; N];
    SystemRandom::new().fill(&mut bytes).unwrap();
    bytes
}

fn derive<const N: usize>(salt: &[u8], material: &[u8], info: &[&[u8]]) -> [u8; N] {
    struct Size(usize);
    impl KeyType for Size {
        fn len(&self) -> usize {
            self.0
        }
    }
    let mut output = [0; N];
    Salt::new(HKDF_SHA256, salt)
        .extract(material)
        .expand(info, Size(N))
        .unwrap()
        .fill(&mut output)
        .unwrap();
    output
}

pub fn record() -> Bytes {
    let receiver = PrivateKey::generate(&ECDH_P256)
        .unwrap()
        .compute_public_key()
        .unwrap();
    let sender = PrivateKey::generate(&ECDH_P256).unwrap();
    let public = sender.compute_public_key().unwrap();
    let salt = random::<16>();
    let shared = agree(
        &sender,
        UnparsedPublicKey::new(&ECDH_P256, receiver.as_ref()),
        (),
        |secret| {
            Ok(derive::<32>(
                &random::<16>(),
                secret,
                &[b"WebPush: info\0", receiver.as_ref(), public.as_ref()],
            ))
        },
    )
    .unwrap();
    let key = derive::<16>(&salt, &shared, &[b"Content-Encoding: aes128gcm\0"]);
    let nonce = derive(&salt, &shared, &[b"Content-Encoding: nonce\0"]);
    let key = LessSafeKey::new(UnboundKey::new(&AES_128_GCM, &key).unwrap());
    let mut body = Vec::with_capacity(2048);
    body.extend(salt);
    body.extend(2048u32.to_be_bytes());
    body.push(65);
    body.extend(public.as_ref());
    body.extend(b"{}\x02");
    body.resize(2048 - 16, 0);
    let tag = key
        .seal_in_place_separate_tag(
            Nonce::assume_unique_for_key(nonce),
            Aad::empty(),
            &mut body[86..],
        )
        .unwrap();
    body.extend(tag.as_ref());
    body.into()
}
