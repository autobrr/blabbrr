use super::*;
use blabbrr_core::Picture;
use rune::Pixels;

#[derive(Default)]
pub struct Media {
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
        self.chat.channel().is_some_and(|c| {
            c.kind != "server"
                && (c.previews == "on"
                    || (c.previews != "off"
                        && self.chat.preferences["linkPreviews"] == true
                        && !c.name.to_lowercase().contains("announce")))
        })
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
        self.media.cards.clear();
        self.media.requests.clear();
        self.version += 1;
    }
    pub fn card(&self, m: &Message) -> Option<El> {
        if !self.allowed_previews() {
            return None;
        }
        let url = self
            .chat
            .rows
            .iter()
            .find(|r| self.chat.lines[r.first].id == m.id)?
            .links
            .first()?;
        let v = self.media.cards.get(&(m.buffer, url.to_owned()))?;
        if !v.is_object() {
            return None;
        }
        let mut card = col().w_full().gap(5.).padding(9.).fill(panel()).radius(8.);
        if let Some(title) = v["title"].as_str() {
            card = card.child(heading(title))
        }
        if let Some(info) = v["description"].as_str() {
            card = card.child(hint(info))
        }
        if let Some(token) = v["picture"]["token"].as_str()
            && let Some(Some(pixels)) = self.media.photos.get(&Picture::Preview(token.into()))
        {
            card = card.child(
                el().w_full()
                    .h(172.)
                    .pixels_fit(pixels, rune::SurfaceFit::Fit),
            )
        }
        let url = url.to_owned();
        Some(
            card.child(hint(string(&v["site"])))
                .cursor(Cursor::Pointer)
                .on_press(move |_: &mut Window, tx: &mut Tx| {
                    let _ = tx.open_url(&url);
                }),
        )
    }
    pub fn icon(&self, n: &blabbrr_core::Network) -> Option<El> {
        let p = self
            .media
            .photos
            .get(&Picture::Icon(n.id, n.icon.clone()))?
            .as_ref()?;
        Some(el().size(20., 20.).pixels_fit(p, rune::SurfaceFit::Fit))
    }
}
