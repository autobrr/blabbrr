include!(concat!(env!("OUT_DIR"), "/compat.rs"));

pub const VERSION: &str = match option_env!("BLABBRR__VERSION") {
    Some(version) if !version.is_empty() => version,
    _ => "dev",
};

#[cfg(test)]
mod tests {
    #[test]
    fn the_build_carries_the_minimum_server_version_from_the_shared_file() {
        let file: serde_json::Value =
            serde_json::from_str(include_str!("../../../internal/compat/compat.json")).unwrap();
        assert_eq!(file["minimumServerVersion"], super::MINIMUM_SERVER_VERSION);
    }
}
