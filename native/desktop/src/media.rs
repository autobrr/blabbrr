use super::*;
use blabbrr_core::Picture;
use rune::Pixels;

pub enum Undo {
    Site(String),
    Room(u64, String),
}

#[derive(Default)]
pub struct Media {
    undo: Option<(String, Undo)>,
    photos: HashMap<Picture, Option<Pixels>>,
    inflight: usize,
    cards: HashMap<(u64, String), Value>,
    requests: HashMap<u64, (u64, String)>,
    pub visible: std::ops::Range<usize>,
}
fn decode(bytes: Vec<u8>) -> Option<Pixels> {
    let mut reader = image::ImageReader::new(std::io::Cursor::new(bytes))
        .with_guessed_format()
        .ok()?;
    let mut limits = image::Limits::default();
    limits.max_image_width = Some(8192);
    limits.max_image_height = Some(8192);
    limits.max_alloc = Some(64 << 20);
    reader.limits(limits);
    let photo = reader.decode().ok()?.thumbnail(560, 360).into_rgba8();
    Some(Pixels::from_rgba(
        photo.width(),
        photo.height(),
        photo.into_raw(),
    ))
}
impl Window {
    pub fn change_preview(
        &mut self,
        change: impl Into<blabbrr_core::Call>,
        notice: String,
        undo: Undo,
        tx: &mut Tx,
    ) {
        self.media.undo = Some((notice, undo));
        self.apply_preview(change, tx);
    }
    fn apply_preview(&mut self, change: impl Into<blabbrr_core::Call>, tx: &mut Tx) {
        self.ticket += 1;
        self.chat.request(self.ticket, change);
        self.version += 1;
        self.load_media();
        self.show(Screen::None, tx);
    }
    pub fn preview_notice(&self) -> Option<El> {
        let (notice, _) = self.media.undo.as_ref()?;
        Some(
            group()
                .child(hint(notice).grow(1.))
                .child(
                    action("undo-preview", "Undo").on_press(|s: &mut Window, tx: &mut Tx| {
                        if let Some((_, undo)) = s.media.undo.take() {
                            match undo {
                                Undo::Site(host) => {
                                    s.apply_preview(s.chat.preview_site(&host, false), tx)
                                }
                                Undo::Room(room, before) => {
                                    s.apply_preview(Call::Previews(room, before), tx)
                                }
                            }
                        }
                    }),
                )
                .child(
                    action("dismiss-preview", "Dismiss").on_press(|s: &mut Window| {
                        s.media.undo = None;
                    }),
                ),
        )
    }
    fn fetch_photo(&mut self, key: Picture) {
        if self.media.photos.contains_key(&key) || self.media.inflight >= 3 {
            return;
        }
        let Some(handle) = self.handle.clone() else {
            return;
        };
        let session = self.session;
        self.media.inflight += 1;
        self.media.photos.insert(key.clone(), None);
        self.chat.picture(key.clone(), move |bytes| {
            let photo = bytes.and_then(decode);
            handle.update(move |s, _| {
                if s.session == session {
                    s.media.inflight -= 1;
                    s.media.photos.insert(key, photo);
                    s.version += 1;
                    s.load_media();
                }
            });
        });
    }
    fn allowed_previews(&self) -> bool {
        self.chat.channel().is_some_and(|c| c.previews_shown)
    }
    pub fn load_media(&mut self) {
        let mut needed = Vec::new();
        if self.chat.preferences["networkIcons"] != false {
            for n in &self.chat.networks {
                if !n.icon.is_empty() {
                    needed.push(Picture::Icon(n.id, n.icon.clone()))
                }
            }
        }
        let mut visible = Vec::new();
        if self.allowed_previews() {
            for index in self.media.visible.clone() {
                let Some(item) = self.chat.rows.get(index) else {
                    continue;
                };
                let m = &self.chat.lines[item.first];
                if let Some(url) = item.links.first() {
                    let key = (m.buffer, url.to_owned());
                    if let Some(v) = self.media.cards.get(&key) {
                        if let Some(token) = v["picture"]["token"].as_str() {
                            needed.push(Picture::Preview(token.into()))
                        }
                    } else if self.media.requests.len() < 3
                        && !self.media.requests.values().any(|k| *k == key)
                    {
                        self.ticket += 1;
                        self.media.requests.insert(self.ticket, key.clone());
                        self.chat
                            .request(self.ticket, Call::Preview(m.buffer, url.into()));
                    }
                    visible.push(key);
                }
            }
        }
        if self.media.cards.len() > 100 {
            self.media.cards.retain(|k, _| visible.contains(k))
        }
        if self.media.photos.len() > 50 {
            self.media.photos.retain(|k, _| needed.contains(k))
        }
        for key in needed {
            self.fetch_photo(key)
        }
    }
    pub fn media_response(&mut self, id: u64) -> Option<(u64, String)> {
        self.media.requests.remove(&id)
    }
    pub fn save_card(&mut self, key: (u64, String), data: Value) {
        self.media.cards.insert(key, data);
        self.version += 1;
        self.load_media()
    }
    pub fn invalidate_cards(&mut self) {
        self.media.cards.retain(|_, data| data.is_object());
        self.media.requests.clear();
        self.version += 1;
    }
    pub fn card(&self, m: &Message, item: &blabbrr_core::Row, size: f32) -> Option<El> {
        if !self.allowed_previews() {
            return None;
        }
        let url = item.links.first()?;
        let room = m.buffer;
        let id = m.id;
        let v = self.media.cards.get(&(room, url.to_owned()))?;
        let site = v["site"].as_str()?;
        if items(&self.chat.preferences["neverPreview"]).contains(&v["site"]) {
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
        let mut words = col().min_w(0.).gap(0.125 * rem).child(
            label(v["name"].as_str().unwrap_or(site), 0.75 * rem, 400., dim())
                .font(TextStyle::new(0.75 * rem, 400.).lh(leading))
                .wrap(),
        );
        if let Some(title) = v["title"].as_str() {
            words = words.child(
                label(title, size, 650., blue())
                    .key(format!("card-title-{id}"))
                    .font(TextStyle::new(size, 650.).lh(leading))
                    .wrap()
                    .max_lines(2),
            );
        }
        if let Some(info) = v["description"].as_str() {
            words = words.child(
                label(info, 0.8125 * rem, 400., dim())
                    .font(TextStyle::new(0.8125 * rem, 400.).lh(leading))
                    .wrap()
                    .max_lines(3),
            );
        }
        let mut card = if wide {
            col().gap(0.5 * rem)
        } else {
            row().gap(0.75 * rem)
        };
        card = card
            .min_w(0.)
            .max_w(layout::PREVIEWMAX * rem)
            .radius(0.375 * rem);
        if !picture {
            card = card
                .fill(foreground().alpha(0.04))
                .hover(foreground().alpha(0.06))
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
        if let Some(photo) = photo {
            let width = shape["width"].as_f64()? as f32;
            let height = shape["height"].as_f64()? as f32;
            let image = if thumb {
                el().size(4.5 * rem, 4.5 * rem)
            } else {
                el().w(width).h(height).max_w_frac(1.)
            };
            let image = image
                .key(format!("card-image-{id}"))
                .radius(if picture { 0.375 * rem } else { 0.25 * rem })
                .pixels_fit(
                    photo,
                    if thumb {
                        rune::SurfaceFit::Fill
                    } else {
                        rune::SurfaceFit::Fit
                    },
                );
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
        let menu = v.clone();
        let options = move |s: &mut Window, tx: &mut Tx| {
            s.show(Screen::Preview(room), tx);
            s.form.set("url", string(&menu["link"]));
            s.form.data = menu.clone();
        };
        let secondary = options.clone();
        let button = chrome::button(
            &format!("card-menu-{id}"),
            &format!("Options for the preview of {site}"),
            &chrome::OPTIONS,
        )
        .size(1.75 * rem, 1.75 * rem)
        .pin(None, Some(0.25 * rem), Some(0.25 * rem), None)
        .group_opacity(0., 1.)
        .on_press(options);
        Some(
            row()
                .w_full()
                .pt((0.3 * rem - 3.).max(0.))
                .pb(0.15 * rem)
                .child(
                    card.key(format!("card-{id}"))
                        .hover_group()
                        .cursor(Cursor::Pointer)
                        .role("link")
                        .label(link.clone())
                        .focusable(true)
                        .on_press(move |_: &mut Window, tx: &mut Tx| {
                            let _ = tx.open_url(&link);
                        })
                        .on_secondary_press(move |s: &mut Window, _, tx| secondary(s, tx))
                        .child(button),
                ),
        )
    }
    pub fn icon(&self, n: &blabbrr_core::Network) -> Option<El> {
        let p = self
            .media
            .photos
            .get(&Picture::Icon(n.id, n.icon.clone()))?
            .as_ref()?;
        Some(
            el().size(self.rem(), self.rem())
                .pixels_fit(p, rune::SurfaceFit::Fit),
        )
    }
}
