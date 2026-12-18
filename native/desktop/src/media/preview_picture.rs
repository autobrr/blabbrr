#![allow(clippy::disallowed_types)]

use super::*;
use blabbrr_core::{GifInput, GifState};
use rune::{AnimationControl, Image, ImageCache, ImageLimits, IntersectionSpec, SurfaceFit};
use std::sync::Arc;

pub(super) struct Photo {
    pub(super) poster: Pixels,
    animation: Option<Image>,
}

impl Photo {
    pub(super) fn decode(bytes: Vec<u8>, animated: bool) -> Option<Self> {
        if !animated {
            return Some(Self {
                poster: decode(bytes)?,
                animation: None,
            });
        }
        if !matches!(
            image::guess_format(&bytes).ok()?,
            image::ImageFormat::Gif | image::ImageFormat::WebP | image::ImageFormat::Png
        ) {
            return None;
        }
        let limits = ImageLimits::new()
            .with_max_side(MAX_SIDE)
            .with_max_alloc(MAX_ALLOC)
            .with_stream_animations_over(4 << 20);
        let image =
            ImageCache::new(Arc::new(|| {})).load_scaled_with_limits(bytes, 560., 1., limits);
        image.wait().ok()?;
        let first = AnimationControl::new();
        first.pause();
        first.seek_frame(0);
        Some(Self {
            poster: image.controlled(&first),
            animation: image.is_animated().then_some(image),
        })
    }
}

pub(super) struct Player {
    control: AnimationControl,
    pixels: Pixels,
}

impl Player {
    fn new(image: &Image) -> Self {
        let control = AnimationControl::new();
        Self {
            pixels: image.controlled(&control),
            control,
        }
    }

    fn set_playing(&self, playing: bool) {
        if playing {
            self.control.play();
        } else if self.control.is_playing() {
            self.control.pause();
            self.control.seek_frame(0);
        }
    }
}

impl Window {
    fn hover_gif(&mut self, id: CardId, over: bool) {
        if over || self.media.hovered == Some(id) {
            self.media.hovered = over.then_some(id);
            self.version += 1;
        }
    }

    pub(super) fn preview_picture(
        &self,
        id: CardId,
        url: &str,
        photo: &Photo,
        look: &str,
        image: El,
        device: Device,
    ) -> (El, Option<El>) {
        let fit = if look == "thumb" {
            SurfaceFit::Fill
        } else {
            SurfaceFit::Fit
        };
        let Some(animation) = photo.animation.clone() else {
            return (image.pixels_fit(&photo.poster, fit), None);
        };
        let image = image
            .on_intersection(
                IntersectionSpec::default(),
                move |s: &mut Window, entry, _| {
                    if entry.is_intersecting {
                        s.media
                            .players
                            .entry(id)
                            .or_insert_with(|| Player::new(&animation));
                    } else {
                        s.media.players.remove(&id);
                        s.hover_gif(id, false);
                    }
                    s.version += 1;
                },
            )
            .on_hover_change(move |s: &mut Window, over, _| s.hover_gif(id, over));
        let player = self.media.players.get(&id);
        let input = GifInput {
            id: id.message,
            link: url.to_owned(),
            reduced_motion: device.reduced_motion,
            in_view: player.is_some(),
            shown: !self.hidden,
            hovered: self.media.hovered == Some(id),
        };
        let state = self.chat.gif(&input, false);
        let pixels = if let Some(player) = player {
            player.set_playing(matches!(state, GifState::Playing { .. }));
            &player.pixels
        } else {
            &photo.poster
        };
        let image = image.pixels_fit(pixels, fit);
        let (label, glyph, reveal) = match state {
            GifState::Playing { label } => (label, &chrome::PAUSE, !device.touch),
            GifState::Still { label } => (label, &chrome::PLAY, false),
            GifState::Paused => return (image, None),
        };
        let rem = self.rem();
        let size = rem
            * if device.touch {
                layout::GIFTOUCH
            } else {
                layout::GIFBUTTON
            };
        let inset = rem * layout::GIFINSET;
        let mut button = chrome::button(&format!("gif-{id}"), &label, glyph)
            .focus_ring(2., 2., ring())
            .size(size, size)
            .radius(size / 2.)
            .fill(bg().alpha(0.9))
            .hover_fill(bg())
            .on_hover_change(move |s: &mut Window, over, _| s.hover_gif(id, over))
            .on_middle_press(|_: &mut Window| {})
            .on_press(move |s: &mut Window| {
                s.chat.gif(&input, true);
                s.version += 1;
            });
        if reveal {
            button = button
                .group_opacity(0., 1.)
                .group_focus_within(format!("preview-group-{id}"));
        }
        let button = match look {
            "thumb" => button.pin(
                None,
                Some(0.5 * rem + inset),
                Some(6.75 * rem - inset - size),
                None,
            ),
            "wide" => button.pin(
                Some(3. + 0.75 * rem + inset),
                Some(0.6 * rem + inset),
                None,
                None,
            ),
            _ => button.pin(Some(inset), Some(inset), None, None),
        };
        (image, Some(button))
    }
}
