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
    let data = THEMES.get_or_init(|| {
        serde_json::from_str(
            include_str!("../../../web/src/ui/theme/catalog.gen.ts")
                .split_once("= ")
                .unwrap()
                .1,
        )
        .expect("web theme catalog")
    });
    items(&data["themes"])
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
pub fn use_theme(settings: &Value) {
    let name = settings["theme"].as_str().unwrap_or("meridian");
    if let Some(t) = catalog().iter().find(|t| t["id"] == name) {
        let scheme = if settings["light"] == true {
            "light"
        } else {
            "dark"
        };
        let swatch = &t["swatch"];
        let colors = if swatch[scheme].is_object() {
            &swatch[scheme]
        } else if swatch["dark"].is_object() {
            &swatch["dark"]
        } else {
            &swatch["light"]
        };
        let color = |key: &str| parse(string(&colors[key])).unwrap_or(Color::srgb(0x808080));
        THEME.set(Palette {
            bg: color("background"),
            fg: color("foreground"),
            accent: color("primary"),
            side: color("sidebar"),
        });
    }
}
