use std::{env, path::PathBuf, process::Command};

fn main() {
    let out = PathBuf::from(env::var_os("OUT_DIR").unwrap()).join("client.js");
    for input in ["src", "scripts/rune.mjs", "package.json", "pnpm-lock.yaml"] {
        println!("cargo:rerun-if-changed=../../web/{input}");
    }
    let status = Command::new("node")
        .current_dir("../../web")
        .arg("scripts/rune.mjs")
        .arg(out)
        .status()
        .expect("Install Node.js to build the shared client");
    assert!(
        status.success(),
        "Run pnpm install --frozen-lockfile in web and rebuild"
    );
}
