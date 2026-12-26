use rquickjs::{CatchResultExt, Context, Module, Runtime, WriteOptions};
use std::{
    env, fs,
    path::{Path, PathBuf},
    process::Command,
};

/// Compiles a bundled client, because parsing it held up the first window on every start.
fn compile(out: &Path, name: &str) {
    let bundle = fs::read_to_string(out.join(name).with_extension("js")).unwrap();
    let source = format!("{bundle}\nglobalThis.Blabbrr = Blabbrr;");
    let context = Context::full(&Runtime::new().unwrap()).unwrap();
    let bytecode = context.with(|ctx| {
        let module = Module::declare(ctx.clone(), name, source)
            .catch(&ctx)
            .unwrap_or_else(|error| panic!("QuickJS could not compile {name}: {error}"));
        module.write(WriteOptions {
            strip_source: true,
            ..WriteOptions::default()
        })
    });
    fs::write(out.join(name).with_extension("qjs"), bytecode.unwrap()).unwrap();
}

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
    for name in ["client", "phone"] {
        compile(&out, name);
    }
}
