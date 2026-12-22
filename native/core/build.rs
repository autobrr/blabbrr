use std::{env, path::PathBuf, process::Command};

fn main() {
    if env::var("CARGO_CFG_TARGET_OS").as_deref() == Ok("macos") {
        println!("cargo:rerun-if-changed=src/image_io.c");
        cc::Build::new().file("src/image_io.c").compile("image_io");
        for name in ["CoreFoundation", "CoreGraphics", "ImageIO"] {
            println!("cargo:rustc-link-lib=framework={name}");
        }
    }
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
    println!("cargo:rerun-if-changed=../../internal/compat/compat.json");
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
