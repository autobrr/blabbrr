use super::*;
use blabbrr_core::{Picture, PreviewCommand};
use menus::Overlay;
use preview_picture::{Photo, Player};
use rune::Pixels;
use std::collections::HashSet;

mod preview_picture;

const MAX_SIDE: u32 = 8192;
const MAX_ALLOC: u64 = 64 << 20;
/// The largest preview card at two pixels per point.
const PICTURE_SIZE: (u32, u32) = (720, 560);

#[derive(Clone, Copy, Hash, Eq, PartialEq)]
pub(super) struct Device {
    pub(super) reduced_motion: bool,
    pub(super) touch: bool,
}

#[derive(Clone)]
pub enum Undo {
    Site(String),
    Room(u64, String),
}

#[derive(Clone, Copy, Debug, Hash, Eq, PartialEq)]
pub(super) struct CardId {
    pub(super) message: u64,
    pub(super) link: usize,
}

impl std::fmt::Display for CardId {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{}-{}", self.message, self.link)
    }
}

struct Card {
    data: Option<Value>,
    attempt: u64,
}

pub struct CardRequest {
    key: (u64, String),
    attempt: u64,
}

#[derive(Default)]
pub struct Media {
    photos: HashMap<Picture, Option<Photo>>,
    players: HashMap<CardId, Player>,
    hovered: Option<CardId>,
    inflight: HashSet<Picture>,
    cards: HashMap<(u64, String), Card>,
    requests: HashMap<u64, CardRequest>,
    attempt: u64,
}
impl Media {
    pub(super) fn card_data(&self, room: u64, url: &str) -> Option<&Value> {
        self.cards.get(&(room, url.to_owned()))?.data.as_ref()
    }
    #[cfg(test)]
    pub(super) fn settled(&self) -> bool {
        self.requests.is_empty() && self.inflight.is_empty()
    }
    pub(super) fn photo(&self, key: &Picture) -> Option<&Pixels> {
        Some(&self.photos.get(key)?.as_ref()?.poster)
    }
    fn failed(&self, key: &Picture) -> bool {
        self.photos.get(key).is_some_and(Option::is_none)
    }
}

pub(super) fn bunny(size: f32) -> El {
    static MARK: std::sync::LazyLock<Pixels> = std::sync::LazyLock::new(|| {
        decode(include_bytes!("../../../web/public/bunny.png").to_vec())
            .expect("bundled blabbrr mark")
    });
    el().key("bunny")
        .size(size, size)
        .pixels_fit(&MARK, rune::SurfaceFit::Fit)
}

/// Reads a picture and, like a browser, turns a JPEG the way its Exif data asks for.
pub(super) struct UprightReader<'a> {
    reader: image::ImageReader<std::io::Cursor<&'a [u8]>>,
    limits: image::Limits,
}

impl<'a> UprightReader<'a> {
    pub(super) fn new(bytes: &'a [u8]) -> Option<Self> {
        let reader = image::ImageReader::new(std::io::Cursor::new(bytes))
            .with_guessed_format()
            .ok()?;
        Some(Self {
            reader,
            limits: image::Limits::default(),
        })
    }

    pub(super) fn limits(&mut self, limits: image::Limits) {
        self.reader.limits(limits.clone());
        self.limits = limits;
    }

    pub(super) fn decode(self) -> image::ImageResult<image::DynamicImage> {
        use image::{ImageDecoder, metadata::Orientation};
        let turns = self.reader.format() == Some(image::ImageFormat::Jpeg);
        let mut decoder = self.reader.into_decoder()?;
        let mut limits = self.limits;
        limits.reserve(decoder.total_bytes())?;
        decoder.set_limits(limits)?;
        let orientation = if turns {
            decoder.orientation().unwrap_or(Orientation::NoTransforms)
        } else {
            Orientation::NoTransforms
        };
        let mut picture = image::DynamicImage::from_decoder(decoder)?;
        picture.apply_orientation(orientation);
        Ok(picture)
    }
}

fn decode(bytes: Vec<u8>) -> Option<Pixels> {
    let mut reader = UprightReader::new(&bytes)?;
    let mut limits = image::Limits::default();
    limits.max_image_width = Some(MAX_SIDE);
    limits.max_image_height = Some(MAX_SIDE);
    limits.max_alloc = Some(MAX_ALLOC);
    reader.limits(limits);
    let mut photo = reader.decode().ok()?;
    if photo.width() > PICTURE_SIZE.0 || photo.height() > PICTURE_SIZE.1 {
        photo = photo.thumbnail(PICTURE_SIZE.0, PICTURE_SIZE.1);
    }
    let photo = photo.into_rgba8();
    Some(Pixels::from_rgba(
        photo.width(),
        photo.height(),
        photo.into_raw(),
    ))
}
impl Window {
    pub(super) fn preview_command(
        &mut self,
        room: u64,
        site: &str,
        command: PreviewCommand,
        tx: &mut Tx,
    ) {
        let Some(options) = self.chat.preview_options(room, site) else {
            return;
        };
        let (change, notice, undo) = match command {
            PreviewCommand::Site => (
                self.chat.preview_site(site, true),
                options.site_notice,
                Undo::Site(site.to_owned()),
            ),
            PreviewCommand::Room => (
                Call::Previews(room, options.choice.unwrap_or_default()).into(),
                options.room_notice,
                Undo::Room(room, options.before.unwrap_or_default()),
            ),
        };
        self.notices.preview(notice, options.undo, undo, tx);
        self.apply_preview(change);
        self.show(Screen::None, tx);
    }

    fn apply_preview(&mut self, change: blabbrr_core::Call) {
        self.ticket += 1;
        self.chat.request(self.ticket, change);
        self.version += 1;
        self.load_media();
    }

    pub(super) fn undo_preview(&mut self, undo: Undo) {
        match undo {
            Undo::Site(host) => self.apply_preview(self.chat.preview_site(&host, false)),
            Undo::Room(room, before) => self.apply_preview(Call::Previews(room, before).into()),
        }
    }

    fn open_preview_menu(
        &mut self,
        room: u64,
        id: CardId,
        site: &str,
        point: Option<rune::PointerPress>,
    ) {
        self.overlay = Some(Overlay::Preview {
            room,
            id,
            site: site.to_owned(),
            point,
        });
        self.version += 1;
    }

    fn fetch_photo(&mut self, key: Picture, animated: bool) {
        if self.media.photos.contains_key(&key) || self.media.inflight.len() >= 3 {
            return;
        }
        let Some(handle) = self.handle.clone() else {
            return;
        };
        let session = self.session;
        let attempt = self.media.attempt;
        if !self.media.inflight.insert(key.clone()) {
            return;
        }
        self.chat.picture(key.clone(), move |bytes| {
            let photo = bytes.and_then(|data| Photo::decode(data, animated));
            handle.update(move |s, _| {
                if s.session == session {
                    s.media.inflight.remove(&key);
                    if photo.is_some() || s.media.attempt == attempt {
                        s.media.photos.insert(key, photo);
                    }
                    s.version += 1;
                    s.load_media();
                }
            });
        });
    }
    fn allowed_previews(&self) -> bool {
        self.chat.channel().is_some_and(|c| c.previews_shown)
    }
    pub(super) fn show_card(&self, site: &str) -> bool {
        self.allowed_previews()
            && !items(&self.chat.preferences["neverPreview"])
                .iter()
                .any(|entry| entry == site)
    }

    fn shifted_gif_rows(&self) -> Vec<usize> {
        let mut shifted = Vec::new();
        if self.media.players.is_empty() || self.paging.matches_rows(&self.chat) {
            return shifted;
        }
        let mut missing: HashSet<_> = self.media.players.keys().map(|id| id.message).collect();
        for i in self.paging.visible.clone() {
            if let Some(row) = self.chat.rows.get(i) {
                missing.remove(&self.chat.lines[row.first].id);
            }
        }
        for (i, row) in self.chat.rows.iter().enumerate() {
            if missing.is_empty() {
                break;
            }
            if missing.remove(&self.chat.lines[row.first].id) {
                shifted.push(i);
            }
        }
        shifted
    }

    pub fn load_media(&mut self) {
        self.reconcile_viewer();
        if let Some(Overlay::Preview { room, site, .. }) = &self.overlay
            && (self.chat.active != Some(*room) || !self.show_card(site))
        {
            self.overlay = None;
            self.version += 1;
        }
        let mut needed = Vec::new();
        if self.chat.preferences["networkIcons"] != false {
            for n in &self.chat.networks {
                if !n.icon.is_empty() {
                    needed.push((Picture::Icon(n.id, n.icon.clone()), false))
                }
            }
        }
        let mut visible = HashSet::new();
        let mut gifs = HashSet::new();
        let mut requests = Vec::new();
        if self.allowed_previews() {
            for index in self.paging.visible.clone().chain(self.shifted_gif_rows()) {
                let Some(item) = self.chat.rows.get(index) else {
                    continue;
                };
                let m = &self.chat.lines[item.first];
                for (link, url) in item.previews.iter().enumerate() {
                    let key = (m.buffer, url.to_owned());
                    let card = self.media.cards.get(&key);
                    let mut wanted = card.is_none_or(|card| card.data.is_none());
                    if let Some(v) = card.and_then(|card| card.data.as_ref())
                        && let Some(token) = v["picture"]["token"].as_str()
                        && v["site"].as_str().is_some_and(|site| self.show_card(site))
                    {
                        let animated = v["picture"]["animated"] == true;
                        if animated {
                            gifs.insert(CardId {
                                message: m.id,
                                link,
                            });
                        }
                        let picture = Picture::Preview(token.into());
                        wanted = self.media.failed(&picture);
                        needed.push((picture, animated))
                    }
                    if wanted
                        && card.is_none_or(|card| card.attempt != self.media.attempt)
                        && self.media.requests.len() < 3
                        && !self.media.requests.values().any(|r| r.key == key)
                    {
                        self.ticket += 1;
                        self.media.requests.insert(
                            self.ticket,
                            CardRequest {
                                key: key.clone(),
                                attempt: self.media.attempt,
                            },
                        );
                        requests.push((self.ticket, Call::Preview(m.buffer, url.clone())));
                    }
                    visible.insert(key);
                }
            }
        }
        self.media.players.retain(|id, _| gifs.contains(id));
        self.media.hovered = self.media.hovered.filter(|id| gifs.contains(id));
        for (ticket, request) in requests {
            self.chat.request(ticket, request);
        }
        if self.media.cards.len() > 100 {
            self.media.cards.retain(|k, _| visible.contains(k))
        }
        if self.media.photos.len() > 50 {
            let keep: HashSet<_> = needed.iter().map(|(key, _)| key).collect();
            self.media.photos.retain(|k, _| keep.contains(k))
        }
        for (key, animated) in needed {
            self.fetch_photo(key, animated)
        }
    }
    pub fn media_response(&mut self, id: u64) -> Option<CardRequest> {
        self.media.requests.remove(&id)
    }
    pub fn finish_card(&mut self, request: CardRequest, result: Result<Value, String>) {
        let CardRequest { key, attempt } = request;
        if self
            .chat
            .channels
            .iter()
            .any(|room| room.id == key.0 && room.previews_shown)
        {
            if let Ok(data) = &result
                && let Some(token) = data["picture"]["token"].as_str()
            {
                let picture = Picture::Preview(token.into());
                if self.media.failed(&picture) {
                    self.media.photos.remove(&picture);
                }
            }
            let data = result.ok().or_else(|| self.media.cards.remove(&key)?.data);
            self.media.cards.insert(key, Card { data, attempt });
            self.version += 1;
        }
        self.load_media()
    }
    #[cfg(test)]
    pub(super) fn save_card(&mut self, key: (u64, String), data: Value) {
        let attempt = self.media.attempt;
        self.finish_card(CardRequest { key, attempt }, Ok(data));
    }
    pub fn retry_media(&mut self) {
        self.media.attempt += 1;
        self.media
            .photos
            .retain(|key, photo| photo.is_some() || matches!(key, Picture::Preview(_)));
    }
    pub fn invalidate_cards(&mut self) {
        self.media
            .cards
            .retain(|_, card| card.data.as_ref().is_some_and(Value::is_object));
        self.media.requests.clear();
        self.retry_media();
        self.version += 1;
    }
    pub(super) fn cards(
        &self,
        m: &Message,
        links: &[String],
        size: f32,
        device: Device,
    ) -> impl Iterator<Item = El> {
        links
            .iter()
            .enumerate()
            .filter_map(move |(link, url)| {
                let id = CardId {
                    message: m.id,
                    link,
                };
                self.card(id, m.buffer, url, size, device)
            })
            .enumerate()
            .map(|(i, card)| {
                if i == 0 {
                    card.mt(0.15 * self.rem())
                } else {
                    card
                }
            })
    }

    fn card(&self, id: CardId, room: u64, url: &str, size: f32, device: Device) -> Option<El> {
        let v = self.media.card_data(room, url)?;
        let site = v["site"].as_str()?;
        if !self.show_card(site) {
            return None;
        }
        let rem = self.rem();
        let shape = &v["shape"];
        let photo = v["picture"]["token"]
            .as_str()
            .and_then(|token| self.media.photos.get(&Picture::Preview(token.into())))
            .and_then(Option::as_ref);
        let look = if photo.is_some() {
            shape["look"].as_str()?
        } else {
            "words"
        };
        let picture = look == "picture";
        let wide = look == "wide";
        let thumb = look == "thumb";
        let leading = (size * layout::LINEHEIGHT).round();
        let caption = |value: &str, font: TextStyle, color| {
            text(value.to_owned())
                .font(font.lh(leading))
                .color(color)
                .wrap_anywhere()
        };
        let mut words = col()
            .shrink()
            .clip_rounded(0.)
            .gap(0.125 * rem)
            .child(caption(
                v["name"].as_str().unwrap_or(site),
                TextStyle::new(0.75 * rem, 400.),
                dim(),
            ));
        let source = conversation::LinkSource::Card(id);
        if let Some(title) = v["title"].as_str() {
            let font = TextStyle::new(size, 650.);
            let mut heading = caption(title, font, blue())
                .key(format!("card-title-{id}"))
                .max_lines(2);
            if self.hovered_link == Some((source, 0)) {
                heading = heading.text_decoration(underline(
                    0..title.len(),
                    font,
                    layout::MSGLINKOFFSET,
                    layout::MSGLINKTHICKNESS,
                    blue(),
                ));
            }
            words = words.child(heading);
        }
        if let Some(info) = v["description"].as_str() {
            words =
                words.child(caption(info, TextStyle::new(0.8125 * rem, 400.), dim()).max_lines(3));
        }
        let mut card = if wide {
            col().gap(0.5 * rem)
        } else {
            row().gap(0.75 * rem)
        };
        card = card
            .shrink()
            .max_w(layout::PREVIEWMAX * rem)
            .radius(radius_md(rem));
        if !picture {
            card = card
                .corners([0., radius_md(rem), radius_md(rem), 0.])
                .fill(foreground().alpha(0.04))
                .hover_fill(foreground().alpha(layout::HOVERALPHA))
                .pl(3. + 0.75 * rem)
                .pr(2.25 * rem)
                .pt(if wide { 0.6 * rem } else { 0.5 * rem })
                .pb(0.55 * rem)
                .child(
                    el().w(3.)
                        .fill(blue().alpha(0.55))
                        .pin(Some(0.), Some(0.), None, Some(0.)),
                );
        }
        let mut playback = None;
        if let Some(photo) = photo {
            let width = shape["width"].as_f64()? as f32;
            let height = shape["height"].as_f64()? as f32;
            let image = if thumb {
                el().size(4.5 * rem, 4.5 * rem)
            } else {
                el().w(width).max_w_frac(1.).aspect_ratio(width / height)
            };
            let image = image.key(format!("card-image-{id}")).radius(if picture {
                radius_md(rem)
            } else {
                0.25 * rem
            });
            let (image, control) = self.preview_picture(id, url, photo, look, image, device);
            playback = control;
            card = if picture {
                card.child(image)
            } else if wide {
                card.child(image).child(words)
            } else {
                card.child(words).child(image)
            };
        } else {
            card = card.child(words);
        }
        let link = v["link"].as_str()?.to_owned();
        let viewable = picture && v["viewer"].is_object();
        let key = format!("preview-{id}");
        let open = matches!(self.overlay, Some(Overlay::Preview { id: target, point: None, .. }) if target == id);
        let site = site.to_owned();
        let target = site.clone();
        let keyboard = site.clone();
        let options = move |s: &mut Window| s.open_preview_menu(room, id, &target, None);
        let side = layout::PREVIEWBUTTON * rem;
        let inset = layout::PREVIEWINSET * rem;
        let outset = Some(-layout::MSGMENUOUTSET * rem);
        let mut button = chrome::button(
            &format!("{key}-trigger"),
            v["menuLabel"].as_str()?,
            &chrome::OPTIONS,
        )
        .size(side, side)
        .radius(radius_sm(rem))
        .child(
            el().pin(outset, outset, outset, outset)
                .cursor(Cursor::Pointer)
                .on_middle_press(|_: &mut Window| {})
                .on_press(options.clone())
                .focusable(false),
        )
        .pin(None, Some(inset), Some(inset), None)
        .on_key(move |s: &mut Window, event, _| {
            if event.key != Key::Down || event.mods != rune::Mods::default() {
                return false;
            }
            s.open_preview_menu(room, id, &keyboard, None);
            true
        })
        .on_middle_press(|_: &mut Window| {})
        .on_press(options);
        if picture {
            button = button.fill(bg().alpha(0.75));
        } else if open {
            button = button.fill(hover());
        }
        if !open {
            button = button.group_opacity(0., 1.);
        }
        let button = rune_kit_core::headless::Menu::new(key)
            .open(open)
            .wire_trigger(button);
        let (url, opened) = (url.to_owned(), link.clone());
        let press = move |card: El| {
            let link = opened;
            if viewable {
                let middle = link.clone();
                card.on_middle_press(move |s: &mut Window, tx: &mut Tx| {
                    open_web_link(s, &middle, tx)
                })
                .on_press(move |s: &mut Window, tx: &mut Tx| {
                    if tx.mods().is_empty() {
                        s.open_viewer(room, id, &url, tx)
                    } else {
                        open_web_link(s, &link, tx)
                    }
                })
            } else {
                card.pointer_buttons([rune::PointerButton::Middle])
                    .on_press(move |s: &mut Window, tx: &mut Tx| open_web_link(s, &link, tx))
            }
        };
        Some(
            row().w_full().py(0.15 * rem).child(
                row()
                    .key(format!("preview-group-{id}"))
                    .hover_group_pointer()
                    .on_secondary_press(move |s: &mut Window, point, _| {
                        s.open_preview_menu(room, id, &site, Some(point))
                    })
                    .shrink()
                    .child(press(
                        card.key(format!("card-{id}"))
                            .focus_ring(2., 2., ring())
                            .on_key_preview(|_: &mut Window, ev, tx| link_space("timeline", ev, tx))
                            .on_hover_change(move |s: &mut Window, over, _| {
                                s.hover_link(source, over.then_some(0))
                            })
                            .cursor(Cursor::Pointer)
                            .role("link")
                            .label(link.clone())
                            .focusable(true),
                    ))
                    .children(playback)
                    .child(button),
            ),
        )
    }
    /// The site icon of a network, or its tinted initial on `behind`, while network icons are on.
    pub fn network_mark(&self, network: u64, behind: Color) -> Option<El> {
        if self.chat.preferences["networkIcons"] == false {
            return None;
        }
        let n = self.chat.networks.iter().find(|n| n.id == network)?;
        let rem = self.rem();
        let icon = self.media.photo(&Picture::Icon(n.id, n.icon.clone()));
        Some(match icon {
            Some(p) => el().size(rem, rem).pixels_fit(p, rune::SurfaceFit::Fit),
            None => {
                let ink = nick_color(&n.name);
                row()
                    .size(rem, rem)
                    .center()
                    .radius(0.25 * rem)
                    .fill(mix(behind, ink, 0.18))
                    .child(label(&n.initial, 0.625 * rem, 650., ink))
            }
        })
    }
}

#[cfg(test)]
const QUARTER_TURN: &[u8] = b"MM\0*\0\0\0\x08\0\x01\x01\x12\0\x03\0\0\0\x01\0\x06\0\0\0\0\0\0";

/// A white picture of 40 by 20 that asks for a quarter turn.
#[cfg(test)]
pub(super) fn sideways() -> Vec<u8> {
    let mut jpeg = Vec::new();
    image::RgbImage::from_pixel(40, 20, image::Rgb([255; 3]))
        .write_to(
            &mut std::io::Cursor::new(&mut jpeg),
            image::ImageFormat::Jpeg,
        )
        .unwrap();
    let exif = [b"\xff\xe1\x00\x22Exif\0\0", QUARTER_TURN].concat();
    jpeg.splice(2..2, exif);
    jpeg
}

#[cfg(test)]
pub(super) fn sideways_webp() -> Vec<u8> {
    use image::ImageEncoder;
    let mut webp = Vec::new();
    let mut encoder = image::codecs::webp::WebPEncoder::new_lossless(&mut webp);
    encoder.set_exif_metadata(QUARTER_TURN.to_vec()).unwrap();
    encoder
        .write_image(&[255; 40 * 20 * 3], 40, 20, image::ExtendedColorType::Rgb8)
        .unwrap();
    webp
}

#[test]
fn a_photo_from_a_phone_stands_upright() {
    let photo = UprightReader::new(&sideways()).unwrap().decode().unwrap();
    assert_eq!((photo.width(), photo.height()), (20, 40));
}

#[test]
fn a_webp_photo_lies_as_it_does_in_a_browser() {
    use image::{ImageDecoder, metadata::Orientation};
    let webp = sideways_webp();
    let mut asks = image::codecs::webp::WebPDecoder::new(std::io::Cursor::new(&webp)).unwrap();
    assert_eq!(asks.orientation().unwrap(), Orientation::Rotate90);
    let photo = UprightReader::new(&webp).unwrap().decode().unwrap();
    assert_eq!((photo.width(), photo.height()), (40, 20));
}

#[test]
fn a_late_preview_after_hiding_does_not_block_undo() {
    let mut window = Window::default();
    let key = (3, "https://example.invalid/card".to_owned());
    window.chat.channels.push(blabbrr_core::Channel {
        id: 3,
        ..Default::default()
    });
    window.save_card(key.clone(), Value::Null);
    assert!(!window.media.cards.contains_key(&key));
    window.chat.channels[0].previews_shown = true;
    window.save_card(key.clone(), Value::Null);
    assert!(window.media.cards.contains_key(&key));
}

#[test]
fn pictures_keep_enough_pixels_for_a_sharp_card() {
    for (width, height, kept) in [(960, 1200, (448, 560)), (64, 64, (64, 64))] {
        let mut png = std::io::Cursor::new(Vec::new());
        image::RgbaImage::new(width, height)
            .write_to(&mut png, image::ImageFormat::Png)
            .unwrap();
        assert_eq!(decode(png.into_inner()).unwrap().size(), kept);
    }
}
