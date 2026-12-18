//! Shows waiting chat outside the window: a dot on the tray icon and a count on the taskbar
//! button, or on the Dock icon on macOS.

use super::*;
use rune::{TrayError, TrayIcon};

/// What waits in rooms that are not muted. A private message counts as a mention.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub(super) enum Waiting {
    #[default]
    Nothing,
    Unread,
    Mentions(u64),
}

/// The dot painted over the corner of the tray icon.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum Dot {
    Unread,
    Mention,
}

impl Waiting {
    pub(super) fn of(signed_in: bool, sidebar: &blabbrr_core::Sidebar) -> Self {
        match sidebar.mentions {
            _ if !signed_in => Self::Nothing,
            0 if sidebar.has_unread() => Self::Unread,
            0 => Self::Nothing,
            count => Self::Mentions(count),
        }
    }

    pub(super) fn dot(self) -> Option<Dot> {
        match self {
            Self::Nothing => None,
            Self::Unread => Some(Dot::Unread),
            Self::Mentions(_) => Some(Dot::Mention),
        }
    }

    pub(super) fn tooltip(self) -> String {
        match self {
            Self::Nothing => "blabbrr".into(),
            Self::Unread => "blabbrr · unread messages".into(),
            Self::Mentions(_) => format!("blabbrr · {}", self.description()),
        }
    }

    /// The taskbar counts mentions alone. Unread totals on IRC grow too large to act on.
    fn count(self) -> u32 {
        match self {
            Self::Mentions(count) => u32::try_from(count).unwrap_or(u32::MAX),
            _ => 0,
        }
    }

    /// What a screen reader says for the count.
    fn description(self) -> String {
        match self.count() {
            0 => String::new(),
            1 => "1 mention".into(),
            count => format!("{count} mentions"),
        }
    }
}

/// Where the dot sits on the 512 pixel icon, and the radius of the ring that sets it apart
/// from the drawing beneath.
const CENTER: f32 = 396.;
const RING: f32 = 116.;
const FILL: f32 = 88.;
/// The ring takes the icon's own background, so a pale dot still shows on a light panel.
const RING_COLOR: [u8; 3] = [32, 42, 60];

impl Dot {
    fn color(self) -> [u8; 3] {
        match self {
            Self::Unread => [244, 245, 247],
            Self::Mention => [242, 63, 67],
        }
    }
}

/// Lays `color` over one straight-alpha pixel.
fn over(pixel: &mut image::Rgba<u8>, color: [u8; 3], coverage: f32) {
    if coverage <= 0. {
        return;
    }
    let under = f32::from(pixel[3]) / 255. * (1. - coverage);
    let alpha = coverage + under;
    for (channel, top) in color.into_iter().enumerate() {
        let mixed = (f32::from(top) * coverage + f32::from(pixel[channel]) * under) / alpha;
        pixel[channel] = mixed.round() as u8;
    }
    pixel[3] = (alpha * 255.).round() as u8;
}

pub(super) fn paint(icon: &mut image::RgbaImage, dot: Dot) {
    let scale = icon.width() as f32 / 512.;
    let (center, ring, fill) = (CENTER * scale, RING * scale, FILL * scale);
    for (x, y, pixel) in icon.enumerate_pixels_mut() {
        let distance = (x as f32 + 0.5 - center).hypot(y as f32 + 0.5 - center);
        let covered = |radius: f32| (radius - distance + 0.5).clamp(0., 1.);
        over(pixel, RING_COLOR, covered(ring));
        over(pixel, dot.color(), covered(fill));
    }
}

fn marked(dot: Dot) -> Result<Vec<u8>, TrayError> {
    let failed = |error: image::ImageError| TrayError::Backend(error.to_string());
    let mut icon = image::load_from_memory_with_format(ICON, image::ImageFormat::Png)
        .map_err(failed)?
        .into_rgba8();
    paint(&mut icon, dot);
    let mut png = Vec::new();
    icon.write_to(&mut std::io::Cursor::new(&mut png), image::ImageFormat::Png)
        .map_err(failed)?;
    Ok(png)
}

/// The tray icon at both panel scales.
pub(super) fn icon(dot: Option<Dot>) -> Result<TrayIcon, TrayError> {
    let png = match dot {
        Some(dot) => std::borrow::Cow::Owned(marked(dot)?),
        None => std::borrow::Cow::Borrowed(ICON),
    };
    Ok(TrayIcon::from_png_resized(&png, 32)?
        .with_representation(TrayIcon::from_png_resized(&png, 64)?))
}

pub(super) trait Button {
    fn set_taskbar(&self, state: rune::Taskbar);
}

impl Button for rune::WindowHandle {
    fn set_taskbar(&self, state: rune::Taskbar) {
        rune::WindowHandle::set_taskbar(self, state)
    }
}

/// The count on the window's taskbar button.
#[derive(Default)]
pub(super) struct Count {
    button: Option<Box<dyn Button>>,
    shown: u32,
}

impl Count {
    /// A new native window starts without a count, so the next turn sends it again.
    pub(super) fn attach(&mut self, button: impl Button + 'static) {
        *self = Self {
            button: Some(Box::new(button)),
            shown: 0,
        };
    }

    pub(super) fn show(&mut self, waiting: Waiting) {
        let count = waiting.count();
        if let Some(button) = &self.button
            && self.shown != count
        {
            button.set_taskbar(rune::Taskbar::new().badge(count, waiting.description()));
            self.shown = count;
        }
    }
}

impl Window {
    pub(super) fn waiting(&self) -> Waiting {
        Waiting::of(self.chat.auth == Auth::Open, &self.chat.sidebar)
    }

    pub(super) fn refresh_taskbar(&mut self) {
        let waiting = self.waiting();
        self.taskbar.show(waiting);
    }
}
