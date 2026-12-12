use std::{env, path::PathBuf, process::Command};

fn main() {
    let out = PathBuf::from(env::var_os("OUT_DIR").unwrap());
    println!("cargo::metadata=bindings={}", out.display());
    for input in [
        "src",
        "public/themes",
        "scripts/themes/compile.mjs",
        "scripts/rune.mjs",
        "scripts/rune-fonts.mjs",
        "scripts/rune-bundle.mjs",
        "package.json",
        "pnpm-lock.yaml",
    ] {
        println!("cargo:rerun-if-changed=../../web/{input}");
    }
    let status = Command::new("node")
        .current_dir("../../web")
        .arg("scripts/rune.mjs")
        .arg(out.join("client.js"))
        .status()
        .expect("Install Node.js to build the shared client");
    assert!(
        status.success(),
        "Run pnpm install --frozen-lockfile in web and rebuild"
    );
}
