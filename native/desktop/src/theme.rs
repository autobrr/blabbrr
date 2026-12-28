use super::*;
include!(concat!(env!("BLABBRR__BINDINGS"), "/fonts.rs"));
use std::{cell::Cell, sync::OnceLock};

#[derive(Clone, Copy, Default)]
struct Palette {
    id: &'static str,
    accent_id: &'static str,
    light: bool,
    bg: Color,
    fg: Color,
    accent: Color,
    ring: Color,
    primary: Color,
    primary_ink: Color,
    selection: Color,
    selection_ink: Color,
    danger: Color,
    danger_ink: Color,
    success: Color,
    card: Color,
    popover: Color,
    popover_ink: Color,
    quiet: Color,
    muted: Color,
    input: Color,
    radius: f32,
    border: Color,
    side: SidebarColors,
    shadow_md: &'static [Layer],
    shadow_lg: &'static [Layer],
    brand: &'static str,
    chat: Typeface,
}
#[derive(Clone, Copy, Default)]
pub struct SidebarColors {
    pub bg: Color,
    pub fg: Color,
    pub read: Color,
    pub unread: Color,
    pub detail: Color,
    pub room_hover: Color,
    pub active: Color,
    pub active_fg: Color,
    pub border: Color,
    pub brand: Color,
    pub quiet: Color,
    pub dim: Color,
}
thread_local! {
    static THEME: Cell<Palette> = Cell::new(Palette::default());
}
struct Layer {
    lengths: [[f32; 2]; 4],
    color: Color,
    inset: bool,
}

fn shadows(id: &'static str, mode: &str) -> &'static [Vec<Layer>; 2] {
    use std::collections::HashMap;
    type Stacks = HashMap<(&'static str, bool), [Vec<Layer>; 2]>;
    static LAYERS: OnceLock<Stacks> = OnceLock::new();
    let layers = LAYERS.get_or_init(|| {
        let mut stacks = Stacks::new();
        for theme in catalog() {
            for (scheme, colors) in theme["colors"].as_object().unwrap() {
                let stack = ["md", "lg"].map(|size| {
                    items(&colors["shadows"][size])
                        .iter()
                        .rev()
                        .map(|layer| Layer {
                            lengths: serde_json::from_value(layer["lengths"].clone()).unwrap(),
                            color: parse(string(&layer["color"]))
                                .unwrap()
                                .alpha(layer["alpha"].as_f64().unwrap() as f32),
                            inset: layer["inset"].as_bool().unwrap(),
                        })
                        .collect()
                });
                stacks.insert((string(&theme["id"]), scheme == "light"), stack);
            }
        }
        stacks
    });
    &layers[&(id, mode == "light")]
}

fn shadow(el: El, rem: f32, layers: &[Layer]) -> El {
    layers.iter().fold(el, |el, layer| {
        let [x, y, blur, spread] = layer.lengths.map(|[px, units]| px + units * rem);
        el.box_shadow(rune::Shadow {
            x,
            y,
            blur,
            spread,
            color: layer.color,
            inset: layer.inset,
        })
    })
}

pub fn shadow_md(el: El, rem: f32) -> El {
    shadow(el, rem, THEME.get().shadow_md)
}

pub fn shadow_lg(el: El, rem: f32) -> El {
    shadow(el, rem, THEME.get().shadow_lg)
}

pub fn contrast_text(fill: Color) -> Color {
    if fill.luminance() < layout::CONTRASTTHRESHOLD {
        Color::WHITE
    } else {
        Color::BLACK
    }
}
pub fn sidebar_colors() -> SidebarColors {
    THEME.get().side
}
pub fn is_light() -> bool {
    THEME.get().light
}
pub fn bg() -> Color {
    THEME.get().bg
}
pub fn foreground() -> Color {
    THEME.get().fg
}
pub fn primary() -> Color {
    THEME.get().primary
}
pub fn primary_ink() -> Color {
    THEME.get().primary_ink
}
pub fn blue() -> Color {
    THEME.get().accent
}
pub fn danger() -> Color {
    THEME.get().danger
}
pub fn danger_ink() -> Color {
    THEME.get().danger_ink
}
pub fn success() -> Color {
    THEME.get().success
}
pub fn popover() -> Color {
    THEME.get().popover
}
pub fn popover_ink() -> Color {
    THEME.get().popover_ink
}
pub fn panel() -> Color {
    THEME.get().card
}
pub fn mix(a: Color, b: Color, t: f32) -> Color {
    let a = a.to_oklab();
    let b = b.to_oklab();
    Color::from_oklab(std::array::from_fn(|i| a[i] + t * (b[i] - a[i])))
}
pub fn brand(size: f32) -> TextStyle {
    TextStyle::new(size, 800.)
        .family(rune::Family::Named(THEME.get().brand))
        .variations("'CASL' 1")
}
pub fn hover() -> Color {
    mix(panel(), foreground(), 0.08)
}
pub fn ring() -> Color {
    THEME.get().ring
}
pub fn edge() -> Color {
    THEME.get().border
}
pub fn muted() -> Color {
    THEME.get().muted
}
pub(super) fn style_key(rem: f32) -> impl std::hash::Hash + Copy {
    let theme = THEME.get();
    (
        theme.id,
        theme.accent_id,
        theme.light,
        theme.chat.0,
        rem.to_bits(),
        rune::text::font_epoch(),
    )
}

#[derive(Default)]
struct Ascents {
    epoch: u64,
    values: HashMap<(rune::Family, u32, bool), Option<f32>>,
}

fn ascent(style: TextStyle) -> Option<f32> {
    thread_local! {
        static ASCENTS: std::cell::RefCell<Ascents> = std::cell::RefCell::default();
    }
    ASCENTS.with_borrow_mut(|cache| {
        let epoch = rune::text::font_epoch();
        if cache.epoch != epoch {
            cache.epoch = epoch;
            cache.values.clear();
        }
        let key = (style.family, style.weight.to_bits(), style.italic);
        *cache
            .values
            .entry(key)
            .or_insert_with(|| rune::text::primary_extents(style).map(|(up, _)| up))
    })
}

pub fn underline(
    bytes: std::ops::Range<usize>,
    style: TextStyle,
    offset: f32,
    thickness: f32,
    ink: Color,
) -> rune::TextDecoration {
    let line = match ascent(style) {
        Some(ascent) => {
            rune::TextDecoration::overline(bytes).offset((ascent + offset) * style.size)
        }
        None => rune::TextDecoration::underline(bytes),
    };
    line.color(ink).thickness(thickness)
}

pub fn radius_2xl(rem: f32) -> f32 {
    radius_lg(rem) + layout::RADIUS2XLOUTSET
}
pub fn radius_xl(rem: f32) -> f32 {
    radius_lg(rem) + layout::RADIUSXLOUTSET
}
pub fn radius_lg(rem: f32) -> f32 {
    THEME.get().radius * rem
}
pub fn radius_md(rem: f32) -> f32 {
    (radius_lg(rem) - layout::RADIUSMDINSET).max(0.)
}
pub fn radius_sm(rem: f32) -> f32 {
    (radius_lg(rem) - layout::RADIUSSMINSET).max(0.)
}
pub fn input_edge() -> Color {
    THEME.get().input
}
pub fn message_ink() -> Color {
    mix(bg(), foreground(), layout::MSGDIM)
}
pub fn dim() -> Color {
    THEME.get().quiet
}

fn selection_fill() -> Color {
    primary().alpha(layout::MSGSELECTIONALPHA)
}

pub(super) fn text_input(edit: &TextEdit, style: TextStyle) -> El {
    rune::text_input(edit, style).selection_color(selection_fill())
}

pub(super) trait SelectableText {
    fn selectable_text(self, enabled: bool) -> Self;
}

impl SelectableText for El {
    fn selectable_text(self, enabled: bool) -> Self {
        self.selectable(enabled).selection_color(selection_fill())
    }
}

pub fn selection() -> Color {
    THEME.get().selection
}
pub fn selection_ink() -> Color {
    THEME.get().selection_ink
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
thread_local! {
    static LIGHT: Cell<bool> = const { Cell::new(false) };
    static SYSTEM_DARK: Cell<bool> = const { Cell::new(false) };
}
pub fn system_dark() -> bool {
    SYSTEM_DARK.get()
}
pub(super) fn chat_font() -> Typeface {
    THEME.get().chat
}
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
#[derive(Clone, Copy, Default)]
pub(super) struct Typeface(rune::Family);

fn sans(colors: &'static Value) -> &'static str {
    let names = string(&colors["sans"]);
    #[cfg(target_os = "linux")]
    {
        static APPLE: OnceLock<Option<String>> = OnceLock::new();
        if names.starts_with("-apple-system,") {
            return APPLE
                .get_or_init(|| {
                    let output = std::process::Command::new("fc-pattern")
                        .args(["-c", "-f", "%{family[0]}", "--", r"\-apple\-system"])
                        .output()
                        .ok()?;
                    let name = String::from_utf8(output.stdout).ok()?;
                    (output.status.success() && !name.is_empty() && name != "-apple-system")
                        .then_some(name)
                })
                .as_deref()
                .unwrap_or(names);
        }
    }
    names
}

impl Typeface {
    pub(super) fn selected(settings: &Value) -> Self {
        let theme = selected(settings);
        Self(rune::Family::Named(sans(&theme["colors"][scheme(theme)])))
    }

    pub(super) fn chat(id: &str) -> Self {
        layout::CHAT_FONTS
            .iter()
            .find(|(known, _)| *known == id)
            .and_then(|(_, family)| *family)
            .map_or_else(Self::default, |family| Self(rune::Family::Named(family)))
    }

    pub(super) fn style(self, size: f32, weight: f32) -> TextStyle {
        TextStyle::new(size, weight).family(self.0)
    }

    pub(super) fn label(
        self,
        value: impl Into<String>,
        size: f32,
        weight: f32,
        color: Color,
    ) -> El {
        text(value.into())
            .font(self.style(size, weight))
            .color(color)
    }
}

pub fn parse(value: &str) -> Option<Color> {
    parse_as(value, rune::oklch)
}

fn parse_as(value: &str, oklch: fn(f32, f32, f32) -> Color) -> Option<Color> {
    if let Some(hex) = value.strip_prefix('#') {
        return u32::from_str_radix(hex, 16).ok().map(Color::srgb);
    }
    let mut parts = value
        .strip_prefix("oklch(")?
        .strip_suffix(')')?
        .split_whitespace()
        .map(str::parse::<f32>);
    Some(oklch(
        parts.next()?.ok()?,
        parts.next()?.ok()?,
        parts.next()?.ok()?,
    ))
}
pub fn use_theme(
    settings: &Value,
    dark: bool,
    appearance: Option<&blabbrr_core::Appearance>,
) -> El {
    SYSTEM_DARK.set(dark);
    LIGHT.set(settings["light"].as_bool().unwrap_or(!dark));
    let theme = appearance
        .and_then(|panel| catalog().iter().find(|t| t["id"] == panel.shown))
        .unwrap_or_else(|| selected(settings));
    let id = string(&theme["id"]);
    let mode = appearance.map_or_else(|| scheme(theme), |panel| panel.scheme.as_str());
    let colors = &theme["colors"][mode];
    let variations = items(&theme["variations"]);
    let choice = variations
        .iter()
        .find(|v| v["id"] == settings["variations"][id])
        .or_else(|| variations.first());
    let read = |key: &str, oklch: fn(f32, f32, f32) -> Color| {
        let value = string(&colors[key]);
        let raw = if value == "variation" {
            string(&choice.expect("theme variation")[mode])
        } else {
            value
        };
        parse_as(raw, oklch)
            .unwrap_or_else(|| panic!("invalid {mode} theme color {id} {key}: {raw}"))
    };
    let color = |key: &str| read(key, rune::oklch);
    let readable = |key: &str, light: f32, dark: f32| {
        let mut lab = read(key, rune::oklch_wide).to_oklab();
        lab[0] = if mode == "light" {
            lab[0].min(light)
        } else {
            lab[0].max(dark)
        };
        Color::from_oklab(lab)
    };
    let side = color("sidebar");
    let active = color("sidebar-accent");
    let brand = color("sidebar-primary");
    let ink = color("sidebar-foreground");
    let [shadow_md, shadow_lg] = shadows(id, mode);
    THEME.set(Palette {
        id,
        accent_id: choice.map_or("", |v| string(&v["id"])),
        shadow_md,
        shadow_lg,
        brand: string(&colors["brand"]),
        chat: Typeface::chat(string(&settings["chatFont"])),
        light: mode == "light",
        bg: color("background"),
        fg: color("foreground"),
        danger: color("destructive"),
        danger_ink: readable("destructive", 0.52, 0.72),
        success: color("success"),
        primary: color("primary"),
        primary_ink: color("primary-foreground"),
        accent: readable("primary", 0.52, 0.72),
        selection: color("accent"),
        selection_ink: color("accent-foreground"),
        border: color("border"),
        ring: color("ring"),
        quiet: readable("muted-foreground", 0.55, 0.68),
        muted: color("muted"),
        input: color("input"),
        radius: colors["radius"].as_f64().expect("compiled theme radius") as f32,
        card: color("card"),
        popover: color("popover"),
        popover_ink: color("popover-foreground"),
        side: SidebarColors {
            bg: side,
            fg: ink,
            read: color("room-read"),
            unread: color("room-unread"),
            detail: color("room-detail"),
            room_hover: mix(side, ink, 0.07),
            active,
            active_fg: contrast_text(active),
            border: color("sidebar-border"),
            brand: mix(brand, ink, 0.5),
            quiet: mix(side, ink, 0.74),
            dim: mix(side, ink, 0.84),
        },
    });
    let sans = sans(colors);
    let mono = string(&colors["mono"]);
    el().key(format!("fonts-{id}-{mode}"))
        .pin(Some(0.), Some(0.), None, None)
        .size(0., 0.)
        .on_mount(move |_: &mut Window, tx| tx.set_font_families(sans, mono))
}
