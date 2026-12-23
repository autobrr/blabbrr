use std::{
    env, fs,
    path::{Path, PathBuf},
};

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
    if env::var("CARGO_CFG_TARGET_OS").as_deref() == Ok("windows") {
        windows_resource(&out);
    }
}

fn windows_resource(out: &Path) {
    let icon = "../windows/blabbrr.ico";
    println!("cargo::rerun-if-changed={icon}");
    fs::copy(icon, out.join("blabbrr.ico")).unwrap();
    let setting = |name: &str, default: &str| {
        println!("cargo::rerun-if-env-changed={name}");
        env::var(name)
            .ok()
            .filter(|value| !value.is_empty())
            .unwrap_or(default.into())
    };
    let version = setting("BLABBRR__VERSION", "dev");
    let file_version = setting("BLABBRR__WINDOWS_FILE_VERSION", "0.0.0.0");
    let numbers = file_version.replace('.', ",");
    let resource = out.join("blabbrr.rc");
    fs::write(
        &resource,
        format!(
            r#"1 ICON "blabbrr.ico"
1 VERSIONINFO
FILEVERSION {numbers}
PRODUCTVERSION {numbers}
FILEOS 0x40004
FILETYPE 0x1
{{
  BLOCK "StringFileInfo"
  {{
    BLOCK "040904B0"
    {{
      VALUE "CompanyName", "autobrr"
      VALUE "FileDescription", "blabbrr"
      VALUE "FileVersion", "{file_version}"
      VALUE "InternalName", "blabbrr"
      VALUE "LegalCopyright", "Licensed under GPL-2.0-or-later"
      VALUE "OriginalFilename", "blabbrr.exe"
      VALUE "ProductName", "blabbrr"
      VALUE "ProductVersion", "{version}"
    }}
  }}
  BLOCK "VarFileInfo"
  {{
    VALUE "Translation", 0x409, 1200
  }}
}}
"#
        ),
    )
    .unwrap();
    embed_resource::compile(&resource, embed_resource::NONE)
        .manifest_required()
        .unwrap();
}
