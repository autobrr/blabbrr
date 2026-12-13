fn main() {
    let bindings = std::env::var("DEP_BLABBRR_CLIENT_BINDINGS").unwrap();
    println!("cargo::rustc-env=BLABBRR_BINDINGS={bindings}");
}
