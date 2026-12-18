#![no_main]

use blabbrr_relay::check_authorization;
use libfuzzer_sys::fuzz_target;

const SAMPLE: &str = include_str!("../../../internal/push/testdata/relay.json");
const AFTER_EVERY_SAMPLE_EXPIRES: u64 = u64::MAX / 2;

fn public_key() -> &'static str {
    let (_, rest) = SAMPLE.split_once("\"publicKey\":\"").unwrap();
    rest.split_once('"').unwrap().0
}

fuzz_target!(|data: &[u8]| {
    if let Ok(header) = std::str::from_utf8(data) {
        assert!(!check_authorization(
            header,
            public_key(),
            AFTER_EVERY_SAMPLE_EXPIRES
        ));
    }
});
