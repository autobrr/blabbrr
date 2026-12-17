//! Remembers the window's size and maximized state between launches.
//!
//! The window system does not do this for us: Wayland compositors leave the size to the app, and
//! macOS, Windows and X11 only restore it for apps that save it.

use super::*;
use rune::WindowGeometry;

pub(super) const SETTING: &str = "window";
/// The size of a first launch, in points.
pub(super) const DEFAULT: (f32, f32) = (1140., 760.);
/// Rune's default minimum window size. A smaller saved size opens at this.
const MIN: (f32, f32) = (420., 400.);
/// Ignore saved sizes no display could show, such as a corrupt file.
const MAX: f32 = 16384.;

#[derive(Clone, Copy, Debug, PartialEq)]
pub(super) struct Frame {
    /// The content size in points while the window is neither maximized nor full screen.
    pub(super) size: (f32, f32),
    pub(super) maximized: bool,
}

/// What the window reports, in points.
#[derive(Clone, Copy, Debug, PartialEq)]
pub(super) struct Sample {
    pub(super) size: (f32, f32),
    pub(super) maximized: bool,
    pub(super) full_screen: bool,
}

impl From<WindowGeometry> for Sample {
    fn from(g: WindowGeometry) -> Self {
        Sample {
            size: points(g.physical_size, g.scale_factor),
            maximized: g.maximized,
            full_screen: g.full_screen,
        }
    }
}

fn points((w, h): (u32, u32), scale: f64) -> (f32, f32) {
    let scale = if scale.is_finite() && scale > 0. {
        scale
    } else {
        1.
    };
    ((f64::from(w) / scale) as f32, (f64::from(h) / scale) as f32)
}

impl Frame {
    /// The frame saved in `settings`, if it holds a usable one.
    pub(super) fn read(settings: &Value) -> Option<Frame> {
        let saved = &settings[SETTING];
        let side = |key: &str, min: f32| {
            let v = saved[key].as_f64()? as f32;
            (v.is_finite() && v > 0. && v <= MAX).then(|| v.max(min))
        };
        Some(Frame {
            size: (side("width", MIN.0)?, side("height", MIN.1)?),
            maximized: saved["maximized"] == true,
        })
    }

    /// How the window opens: as it was saved, or at the default size.
    pub(super) fn opening(settings: &Value) -> Frame {
        Frame::read(settings).unwrap_or(Frame {
            size: DEFAULT,
            maximized: false,
        })
    }

    pub(super) fn value(self) -> Value {
        json!({
            "width": self.size.0,
            "height": self.size.1,
            "maximized": self.maximized,
        })
    }

    /// The frame to save after the window reports `sample`. A maximized window keeps the size it
    /// restores to, and full screen or a minimized window with no content area changes nothing.
    pub(super) fn observe(saved: Option<Frame>, sample: Sample) -> Option<Frame> {
        if sample.full_screen {
            return saved;
        }
        if sample.maximized {
            return Some(Frame {
                size: saved.map_or(DEFAULT, |f| f.size),
                maximized: true,
            });
        }
        let (w, h) = (sample.size.0.round(), sample.size.1.round());
        if !(w >= 1. && h >= 1.) {
            return saved;
        }
        Some(Frame {
            size: (w, h),
            maximized: false,
        })
    }
}

/// The size to shrink to when `size` fits on none of `displays`, given in points: the one that
/// keeps the most of it, or the first of those that tie. A display may have shrunk or gone since
/// the size was saved. Rune may shrink it further to the screen the window opened on.
fn fit(size: (f32, f32), displays: &[(f32, f32)]) -> Option<(f32, f32)> {
    let displays: Vec<_> = displays
        .iter()
        .filter(|(w, h)| *w >= 1. && *h >= 1.)
        .collect();
    if displays.iter().any(|(w, h)| size.0 <= *w && size.1 <= *h) {
        return None;
    }
    displays
        .into_iter()
        .map(|(w, h)| (size.0.min(*w), size.1.min(*h)))
        .reduce(|best, next| {
            if next.0 * next.1 > best.0 * best.1 {
                next
            } else {
                best
            }
        })
}

fn displays() -> Vec<(f32, f32)> {
    rune::displays()
        .iter()
        .map(|d| points(d.size, d.scale))
        .collect()
}

/// Tracks the frame between the window's reports and the settings file.
#[derive(Default)]
pub(super) struct Watch {
    /// Whether the window has reported its first sample since launch.
    opened: bool,
    /// Whether the window has been checked against the displays since launch, at its own size.
    fitted: bool,
    /// The frame last written to the settings file.
    written: Option<Frame>,
}

impl Watch {
    /// Records that `settings` reached the file. Every successful settings write calls this, as
    /// each one carries the current frame.
    pub(super) fn wrote(&mut self, settings: &Value) {
        self.written = Frame::read(settings);
    }

    /// Whether the frame in `settings` differs from the one in the file.
    fn unsaved(&self, settings: &Value) -> bool {
        Frame::read(settings) != self.written
    }
}

impl Window {
    pub(super) fn window_geometry(&mut self, geometry: WindowGeometry, tx: &mut Tx) -> bool {
        let saved = Frame::read(&self.settings);
        if !std::mem::replace(&mut self.frame.opened, true) {
            self.frame.wrote(&self.settings);
        }
        let sample = Sample::from(geometry);
        // A Wayland window has no display until the compositor maps it. A window that opens
        // maximized or full screen is fitted once it returns to its own size.
        if geometry.has_output
            && !sample.maximized
            && !sample.full_screen
            && !std::mem::replace(&mut self.frame.fitted, true)
            && let Some(size) = fit(sample.size, &displays())
        {
            tx.resize_window_instant(size);
        }
        if let Some(next) = Frame::observe(saved, sample)
            && Some(next) != saved
        {
            self.settings[SETTING] = next.value();
        }
        false
    }

    /// Writes the frame to the settings file when it changed. Runs when the window loses focus,
    /// hides and quits, rather than on every step of a drag.
    pub(super) fn save_frame(&mut self) {
        if self.frame.unsaved(&self.settings) {
            self.persist();
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn sample(w: f32, h: f32) -> Sample {
        Sample {
            size: (w, h),
            maximized: false,
            full_screen: false,
        }
    }

    const SAVED: Frame = Frame {
        size: (900., 600.),
        maximized: false,
    };

    #[test]
    fn opens_at_the_default_without_a_saved_frame() {
        for settings in [
            json!({}),
            json!({"window": null}),
            json!({"window": {"width": "wide", "height": 600}}),
            json!({"window": {"width": -1, "height": 600}}),
            json!({"window": {"width": 900, "height": 1e9}}),
        ] {
            assert_eq!(
                Frame::opening(&settings),
                Frame {
                    size: DEFAULT,
                    maximized: false
                },
                "{settings}"
            );
        }
    }

    #[test]
    fn reads_back_what_it_saved() {
        let maximized = Frame {
            maximized: true,
            ..SAVED
        };
        for frame in [SAVED, maximized] {
            let settings = json!({ SETTING: frame.value() });
            assert_eq!(Frame::opening(&settings), frame);
        }
    }

    #[test]
    fn raises_a_saved_size_below_the_minimum() {
        let settings = json!({"window": {"width": 200, "height": 100}});
        assert_eq!(Frame::opening(&settings).size, MIN);
    }

    #[test]
    fn records_the_size_in_whole_points() {
        assert_eq!(
            Frame::observe(Some(SAVED), sample(1000.4, 700.6)),
            Some(Frame {
                size: (1000., 701.),
                maximized: false
            })
        );
        assert_eq!(
            Frame::observe(None, sample(1000., 700.)).map(|f| f.size),
            Some((1000., 700.))
        );
    }

    #[test]
    fn maximizing_keeps_the_size_it_restores_to() {
        let maximized = Sample {
            maximized: true,
            ..sample(2560., 1400.)
        };
        assert_eq!(
            Frame::observe(Some(SAVED), maximized),
            Some(Frame {
                size: SAVED.size,
                maximized: true
            })
        );
        assert_eq!(
            Frame::observe(None, maximized),
            Some(Frame {
                size: DEFAULT,
                maximized: true
            })
        );
    }

    #[test]
    fn full_screen_and_minimized_windows_change_nothing() {
        let full = Sample {
            full_screen: true,
            ..sample(2560., 1440.)
        };
        assert_eq!(Frame::observe(Some(SAVED), full), Some(SAVED));
        assert_eq!(Frame::observe(Some(SAVED), sample(0., 0.)), Some(SAVED));
        assert_eq!(Frame::observe(None, sample(0., 0.)), None);
    }

    #[test]
    fn saves_a_frame_another_settings_write_overtook() {
        let restored = json!({ SETTING: SAVED.value() });
        let maximized = json!({ SETTING: Frame { maximized: true, ..SAVED }.value() });
        let mut watch = Watch::default();
        watch.wrote(&restored);
        assert!(!watch.unsaved(&restored));
        assert!(watch.unsaved(&maximized));
        // Switching channels writes the settings while the window is maximized.
        watch.wrote(&maximized);
        assert!(!watch.unsaved(&maximized));
        // Restoring the window must reach the file again.
        assert!(watch.unsaved(&restored));
    }

    #[test]
    fn shrinks_only_a_window_no_display_can_hold() {
        // A landscape display and a portrait one with the same area.
        let displays = [(2560., 1440.), (1440., 2560.)];
        assert_eq!(fit((1000., 700.), &displays), None);
        assert_eq!(fit((2560., 1440.), &displays), None);
        assert_eq!(fit((1400., 2000.), &displays), None);
        assert_eq!(fit((2000., 1600.), &displays), Some((2000., 1440.)));
        assert_eq!(fit((1600., 2000.), &displays), Some((1440., 2000.)));
        assert_eq!(fit((6000., 4000.), &displays), Some((2560., 1440.)));
        assert_eq!(fit((6000., 4000.), &[]), None);
        assert_eq!(fit((6000., 4000.), &[(0., 0.)]), None);
    }

    #[test]
    fn converts_physical_pixels_to_points() {
        assert_eq!(points((1800, 1200), 2.), (900., 600.));
        assert_eq!(points((1800, 1200), 1.5), (1200., 800.));
        assert_eq!(points((1800, 1200), 0.), (1800., 1200.));
        assert_eq!(points((1800, 1200), f64::NAN), (1800., 1200.));
    }
}
