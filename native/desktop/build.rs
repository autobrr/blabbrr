use std::{env, fs, path::PathBuf};

fn main() {
    let bindings = env::var("DEP_BLABBRR_CLIENT_BINDINGS").unwrap();
    println!("cargo::rustc-env=BLABBRR__BINDINGS={bindings}");
    let manifest = PathBuf::from(bindings).join("fonts.txt");
    let out = PathBuf::from(env::var_os("OUT_DIR").unwrap());
    println!("cargo::rerun-if-changed={}", manifest.display());
    for (index, font) in fs::read_to_string(manifest).unwrap().lines().enumerate() {
        let source = PathBuf::from("../../web/node_modules").join(font);
        println!("cargo::rerun-if-changed={}", source.display());
        let bytes = fs::read(&source).unwrap_or_else(|e| panic!("{}: {e}", source.display()));
        let decoded = rune_text::decode_woff2(&bytes).unwrap_or_else(|e| panic!("{font}: {e}"));
        fs::write(out.join(format!("font-{index}")), decoded).unwrap();
    }
}
