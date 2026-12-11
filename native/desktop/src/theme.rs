use super::*;
use std::{cell::Cell, sync::OnceLock};

#[derive(Clone, Copy)]
struct Palette {
    bg: Color,
    fg: Color,
    accent: Color,
    side: Color,
}
thread_local! {
    static THEME:Cell<Palette>=Cell::new(Palette{bg:Color::srgb(0x101010),fg:Color::srgb(0xe8e8e8),accent:Color::srgb(0x80aaff),side:Color::srgb(0x171717)});
}
pub fn bg() -> Color {
    THEME.get().bg
}
pub fn foreground() -> Color {
    THEME.get().fg
}
pub fn blue() -> Color {
    THEME.get().accent
}
pub fn panel() -> Color {
    THEME.get().side
}
pub fn mix(a: Color, b: Color, t: f32) -> Color {
    let a = a.to_oklab();
    let b = b.to_oklab();
    Color::from_oklab(std::array::from_fn(|i| a[i] + t * (b[i] - a[i])))
}
pub fn hover() -> Color {
    mix(panel(), foreground(), 0.08)
}
pub fn edge() -> Color {
    mix(bg(), foreground(), 0.14)
}
pub fn dim() -> Color {
    mix(bg(), foreground(), 0.74)
}
pub fn tint() -> Color {
    mix(panel(), blue(), 0.20)
}

pub fn catalog() -> &'static [Value] {
    static THEMES: OnceLock<Value> = OnceLock::new();
    let data =
        THEMES.get_or_init(|| serde_json::from_str(layout::THEMES).expect("web theme catalog"));
    items(data)
}
thread_local! {static LIGHT:Cell<bool>=const { Cell::new(false) };}
pub fn selected(settings: &Value) -> &'static Value {
    catalog()
        .iter()
        .find(|t| t["id"] == settings["theme"])
        .unwrap_or(&catalog()[0])
}
pub fn scheme(theme: &Value) -> &'static str {
    if theme["scheme"] == "light" || (theme["scheme"] != "dark" && LIGHT.get()) {
        "light"
    } else {
        "dark"
    }
}
pub fn parse(value: &str) -> Option<Color> {
    if let Some(hex) = value.strip_prefix('#') {
        return u32::from_str_radix(hex, 16).ok().map(Color::srgb);
    }
    let mut parts = value
        .strip_prefix("oklch(")?
        .strip_suffix(')')?
        .split_whitespace()
        .map(str::parse::<f32>);
    Some(rune::oklch(
        parts.next()?.ok()?,
        parts.next()?.ok()?,
        parts.next()?.ok()?,
    ))
}
pub fn use_theme(settings: &Value, dark: bool) {
    LIGHT.set(settings["light"].as_bool().unwrap_or(!dark));
    let theme = selected(settings);
    let id = string(&theme["id"]);
    let mode = scheme(theme);
    let colors = &theme["swatch"][mode];
    let variations = items(&theme["variations"]);
    let choice = variations
        .iter()
        .find(|v| v["id"] == settings["variations"][id])
        .or_else(|| variations.first());
    let color = |key: &str| parse(string(&colors[key])).unwrap_or(Color::srgb(0x808080));
    THEME.set(Palette {
        bg: color("background"),
        fg: color("foreground"),
        accent: choice
            .and_then(|v| parse(string(&v[mode])))
            .unwrap_or_else(|| color("primary")),
        side: color("sidebar"),
    });
}
