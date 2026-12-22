const VERSION: &str = match option_env!("BLABBRR__VERSION") {
    Some(version) if !version.is_empty() => version,
    _ => "dev",
};
const COMMIT: &str = match option_env!("BLABBRR__COMMIT") {
    None => "",
    Some(commit) => commit,
};

pub fn text() -> String {
    describe(VERSION, COMMIT)
}

fn describe(version: &str, commit: &str) -> String {
    let mut text = format!("blabbrr version {version}\n");
    if !commit.is_empty() {
        text += &format!("Commit: {commit}\n");
    }
    if let Some(channel) = update_channel(version) {
        text += &format!("Update channel: {channel}\n");
    }
    text
}

fn update_channel(version: &str) -> Option<&'static str> {
    match version {
        "dev" => None,
        _ if version.contains("-nightly.") => Some("Nightly"),
        _ => Some("Stable"),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn describes_each_kind_of_build() {
        for (version, commit, expected) in [
            ("dev", "", "blabbrr version dev\n"),
            (
                "0.3.1-nightly.20261218153000+8d548ba",
                "8d548ba0c5e1",
                "blabbrr version 0.3.1-nightly.20261218153000+8d548ba\nCommit: 8d548ba0c5e1\nUpdate channel: Nightly\n",
            ),
            (
                "0.3.0",
                "8d548ba0c5e1",
                "blabbrr version 0.3.0\nCommit: 8d548ba0c5e1\nUpdate channel: Stable\n",
            ),
        ] {
            assert_eq!(describe(version, commit), expected);
        }
    }
}
