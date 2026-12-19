#![no_main]

use axum::{
    body::Bytes,
    http::{HeaderMap, HeaderValue},
};
use blabbrr_relay::check_record;
use libfuzzer_sys::fuzz_target;

fuzz_target!(|data: &[u8]| {
    let mut headers = HeaderMap::new();
    for (key, value) in [
        ("content-type", "application/octet-stream"),
        ("content-encoding", "aes128gcm"),
        ("topic", "room"),
        ("urgency", "high"),
        ("ttl", "1"),
    ] {
        headers.insert(key, HeaderValue::from_static(value));
    }
    let body = Bytes::copy_from_slice(data);
    if check_record(&headers, body.clone()) {
        assert!((103..=2560).contains(&body.len()));
        assert_eq!(&body[20..22], &[65, 4]);
        assert!(u32::from_be_bytes(body[16..20].try_into().unwrap()) as usize >= body.len() - 86);
    }
    if let Ok(value) = HeaderValue::from_bytes(data) {
        let mut record = vec![0; 2048];
        record[16..20].copy_from_slice(&2048_u32.to_be_bytes());
        record[20..22].copy_from_slice(&[65, 4]);
        headers.insert("topic", value.clone());
        let valid = !data.is_empty()
            && data.len() <= 32
            && data
                .iter()
                .all(|b| b.is_ascii_alphanumeric() || b"-_".contains(b));
        assert_eq!(check_record(&headers, record.clone().into()), valid);
        headers.append("topic", value);
        assert!(!check_record(&headers, record.into()));
    }
});
