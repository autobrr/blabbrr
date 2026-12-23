include!(concat!(env!("OUT_DIR"), "/compat.rs"));

pub const VERSION: &str = match option_env!("BLABBRR__VERSION") {
    Some(version) if !version.is_empty() => version,
    _ => "dev",
};

/// What the shared session compares with the server. The fields stay private, so a renderer
/// cannot compare versions itself.
#[derive(Clone, Debug, serde::Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Build {
    pub(crate) version: String,
    minimum_server_version: String,
}

impl Default for Build {
    fn default() -> Self {
        Self {
            version: VERSION.into(),
            minimum_server_version: MINIMUM_SERVER_VERSION.into(),
        }
    }
}

#[cfg(any(test, feature = "test-clock"))]
impl Build {
    pub fn stamped(version: &str, minimum_server_version: &str) -> Self {
        Self {
            version: version.into(),
            minimum_server_version: minimum_server_version.into(),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_build_carries_its_version_and_the_minimum_from_the_shared_file() {
        let file: serde_json::Value =
            serde_json::from_str(include_str!("../../../internal/compat/compat.json")).unwrap();
        assert_eq!(
            serde_json::to_value(Build::default()).unwrap(),
            serde_json::json!({
                "version": VERSION,
                "minimumServerVersion": file["minimumServerVersion"],
            })
        );
    }
}
