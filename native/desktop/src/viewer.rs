//! The picture viewer: a picture card opens it over the window, with the toolbar and menu that
//! web/src/core/presentation/viewer.ts describes. Rune's `ImageZoom` holds the zoom and pan.

use super::*;
use blabbrr_core::{CommandItem, ImageViewer, Picture, ViewerCommand};
use menus::Overlay;
use rune::{ClipboardImage, ClipboardOffer, Drag, FileDialogOptions, Pixels};
use rune_kit_core::{ImageZoom, Menu, MenuEntry, MenuItem, Placement, image_zoom::KEY};
use std::cell::Cell;
use std::sync::Arc;
use std::sync::atomic::{AtomicU64, Ordering};

pub const MENU: &str = "viewer-more";

pub struct Viewer {
    pub(super) id: media::CardId,
    pub(super) room: u64,
    pub(super) site: String,
    pub(super) link: String,
    pub(super) token: String,
    opening: u64,
    pub(super) info: ImageViewer,
    bytes: Option<Arc<[u8]>>,
    photo: Option<Pixels>,
    pub(super) zoom: ImageZoom,
    /// The body and the fitted picture from the last view, as `ImageZoom::measure` gave them.
    frame: Cell<([f32; 4], [f32; 2])>,
}

impl Viewer {
    /// The detail scale, relative to fit, that web/src/ui/viewer/zoom.ts names the same way.
    fn detail(&self) -> f32 {
        let fitted = self.frame.get().1[0];
        let actual = self.info.width as f32 / fitted.max(1.);
        if actual >= 1.5 { actual } else { 2. }
    }

    fn middle(&self) -> [f32; 2] {
        let body = self.frame.get().0;
        [body[2] / 2., body[3] / 2.]
    }
}

fn full_size(bytes: &[u8]) -> Option<Pixels> {
    let mut reader = media::UprightReader::new(bytes)?;
    let mut limits = image::Limits::default();
    limits.max_image_width = Some(16_384);
    limits.max_image_height = Some(16_384);
    limits.max_alloc = Some(512 << 20);
    reader.limits(limits);
    let photo = reader.decode().ok()?.into_rgba8();
    Some(Pixels::from_rgba(
        photo.width(),
        photo.height(),
        photo.into_raw(),
    ))
}

fn as_png(bytes: &[u8]) -> Option<ClipboardImage> {
    if let Some(image) = ClipboardImage::from_png(bytes.to_vec()) {
        return Some(image);
    }
    let decoded = media::UprightReader::new(bytes)?.decode().ok()?;
    let mut png = Vec::new();
    decoded
        .write_to(&mut std::io::Cursor::new(&mut png), image::ImageFormat::Png)
        .ok()?;
    ClipboardImage::from_png(png)
}

/// Whether the viewer opening that started a load is still the open one.
fn current(openings: &AtomicU64, opening: u64) -> bool {
    openings.load(Ordering::SeqCst) == opening
}

impl Window {
    pub(super) fn open_viewer(&mut self, room: u64, id: media::CardId, url: &str, tx: &mut Tx) {
        let Some(card) = self.media.card_data(room, url) else {
            return;
        };
        let (Ok(info), Some(token), Some(site), Some(link)) = (
            serde_json::from_value::<ImageViewer>(card["viewer"].clone()),
            card["picture"]["token"].as_str(),
            card["site"].as_str(),
            card["link"].as_str(),
        ) else {
            return;
        };
        let token = token.to_owned();
        let opening = self.viewer_openings.fetch_add(1, Ordering::SeqCst) + 1;
        self.overlay = None;
        self.viewer = Some(Viewer {
            id,
            room,
            site: site.to_owned(),
            link: link.to_owned(),
            token: token.clone(),
            opening,
            info,
            bytes: None,
            photo: None,
            zoom: ImageZoom::new(),
            frame: Cell::default(),
        });
        self.version += 1;
        tx.focus(KEY, false);
        let Some(handle) = self.handle.clone() else {
            return;
        };
        let session = self.session;
        let openings = Arc::clone(&self.viewer_openings);
        self.chat.picture(Picture::Preview(token), move |bytes| {
            if !current(&openings, opening) {
                return;
            }
            let photo = bytes.as_deref().and_then(full_size);
            let bytes: Option<Arc<[u8]>> = bytes.map(Into::into);
            handle.update(move |s, _| {
                if s.session != session {
                    return;
                }
                if let Some(viewer) = &mut s.viewer
                    && viewer.opening == opening
                {
                    viewer.bytes = bytes;
                    if photo.is_some() {
                        viewer.photo = photo;
                    }
                    s.version += 1;
                }
            });
        });
    }

    pub(super) fn close_viewer(&mut self) {
        if matches!(self.overlay, Some(Overlay::Viewer { .. })) {
            self.overlay = None;
        }
        if self.viewer.take().is_some() {
            self.viewer_openings.fetch_add(1, Ordering::SeqCst);
            self.version += 1;
        }
    }

    /// Closes the viewer when its chat closes or stops showing the card.
    pub(super) fn reconcile_viewer(&mut self) {
        if let Some(viewer) = &self.viewer
            && (self.chat.active != Some(viewer.room) || !self.show_card(&viewer.site))
        {
            self.close_viewer();
        }
    }

    pub(super) fn poll_viewer(&mut self, now: f64, tx: &mut Tx) -> bool {
        self.viewer
            .as_mut()
            .is_some_and(|viewer| viewer.zoom.poll(now, tx))
    }

    pub(super) fn viewer_command(&mut self, command: ViewerCommand, tx: &mut Tx) {
        if matches!(self.overlay, Some(Overlay::Viewer { .. })) {
            self.overlay = None;
            self.version += 1;
        }
        let Some(viewer) = &mut self.viewer else {
            return;
        };
        let notices = viewer.info.notices.clone();
        match command {
            ViewerCommand::Zoom => {
                let scale = if viewer.zoom.zoomed() {
                    1.
                } else {
                    viewer.detail()
                };
                let middle = viewer.middle();
                viewer.zoom.zoom_at(scale, middle, tx);
            }
            ViewerCommand::Fit => {
                let middle = viewer.middle();
                viewer.zoom.zoom_at(1., middle, tx);
            }
            ViewerCommand::Download => {
                let Some(bytes) = viewer.bytes.clone() else {
                    self.notices.note(&notices.save_failed, tx);
                    return;
                };
                let options = FileDialogOptions {
                    title: viewer.info.label.clone(),
                    file_name: Some(viewer.info.file.clone()),
                    ..Default::default()
                };
                tx.save_file(options, move |s: &mut Window, result, tx| match result {
                    Ok(Some(path)) => {
                        if std::fs::write(path, &bytes).is_err() {
                            s.notices.note(&notices.save_failed, tx);
                        }
                    }
                    Ok(None) => {}
                    Err(_) => s.notices.note(&notices.save_failed, tx),
                });
            }
            ViewerCommand::Browser => {
                let link = viewer.link.clone();
                open_web_link(self, &link, tx);
            }
            ViewerCommand::More => {
                self.overlay = Some(Overlay::Viewer { details: false });
                self.version += 1;
            }
            ViewerCommand::Close => self.close_viewer(),
            ViewerCommand::Image => {
                let Some(image) = viewer.bytes.as_deref().and_then(as_png) else {
                    self.notices.note(&notices.image_failed, tx);
                    return;
                };
                tx.copy_formats_then(
                    ClipboardOffer::new().image(&image),
                    move |s: &mut Window, result, tx| {
                        let note = if result.is_ok() {
                            &notices.image
                        } else {
                            &notices.image_failed
                        };
                        s.notices.note(note, tx);
                    },
                );
            }
            ViewerCommand::Link => {
                tx.copy_then(viewer.link.clone(), move |s: &mut Window, result, tx| {
                    let note = if result.is_ok() {
                        &notices.link
                    } else {
                        &notices.link_failed
                    };
                    s.notices.note(note, tx);
                });
            }
            ViewerCommand::Details => {}
        }
    }

    pub(super) fn viewer_menu(&self, menu: Menu, details: bool) -> Menu {
        let Some(viewer) = &self.viewer else {
            return menu;
        };
        let mut menu = menu.placement(Placement::BottomEnd).gutter(4.);
        for (index, group) in viewer.info.menu.iter().enumerate() {
            if index != 0 {
                menu = menu.separator();
            }
            for item in group {
                let command = item.command;
                let mut entry = MenuItem::new(item.label.clone())
                    .key(format!("viewer-action-{command:?}"))
                    .icon(chrome::viewer_icon(command));
                entry = if command == ViewerCommand::Details {
                    let lines = viewer
                        .info
                        .details
                        .iter()
                        .cloned()
                        .map(MenuEntry::Label)
                        .collect();
                    entry
                        .submenu(lines, details)
                        .on_submenu(|s: &mut Window, open| {
                            if let Some(Overlay::Viewer { details }) = &mut s.overlay {
                                *details = open;
                            }
                            s.version += 1;
                        })
                } else {
                    entry.on_select_tx(move |s: &mut Window, tx| s.viewer_command(command, tx))
                };
                menu = menu.item(entry);
            }
        }
        menu
    }

    pub(super) fn viewer_layer(&self, width: f32, height: f32) -> Option<El> {
        let viewer = self.viewer.as_ref()?;
        let rem = self.rem();
        let natural = [viewer.info.width as f32, viewer.info.height as f32];
        let (body, fitted) =
            viewer
                .zoom
                .measure([width, height], natural, layout::VIEWERBAND * rem);
        viewer.frame.set((body, fitted));
        let [x, y, w, h] = viewer.zoom.image_base_rect(body, fitted);
        let mut picture = el()
            .key("image-viewer-picture")
            .absolute(x, y)
            .size(w, h)
            .live_offset(viewer.zoom.pan_live())
            .radius(radius_md(rem))
            .fill(foreground().alpha(0.08))
            .instant_changes();
        let thumbnail = self.media.photo(&Picture::Preview(viewer.token.clone()));
        if let Some(photo) = viewer.photo.as_ref().or(thumbnail) {
            // An older server reports the size of a photo from a phone before it is turned.
            picture = picture.pixels_fit(photo, rune::SurfaceFit::Fit);
        }
        let mut stage = el()
            .key("image-preview-body")
            .absolute(body[0], body[1])
            .size(body[2], body[3])
            .on_drag(|s: &mut Window, d: &mut Drag, tx: &mut Tx| {
                if s.viewer.as_mut().is_some_and(|v| v.zoom.press(d, true, tx)) {
                    s.close_viewer();
                }
            })
            .on_wheel(|s: &mut Window, ev, tx| {
                s.viewer.as_mut().is_some_and(|v| v.zoom.wheel(ev, tx))
            })
            .on_magnify(|s: &mut Window, ev, tx| {
                s.viewer.as_mut().is_some_and(|v| v.zoom.magnify(ev, tx))
            })
            .child(picture);
        if viewer.zoom.zoomed() {
            stage = stage.cursor(if viewer.zoom.dragging() {
                Cursor::Grabbing
            } else {
                Cursor::Grab
            });
        }
        let side = layout::ICONBUTTON * rem;
        let tool = |item: &CommandItem<ViewerCommand>| {
            let command = item.command;
            let key = if command == ViewerCommand::More {
                format!("{MENU}-trigger")
            } else {
                format!("viewer-{command:?}")
            };
            chrome::button(&key, &item.label, chrome::viewer_icon(command))
                .size(side, side)
                .radius(radius_md(rem))
                .on_press(move |s: &mut Window, tx: &mut Tx| s.viewer_command(command, tx))
        };
        let group = |children: Vec<El>| {
            shadow_md(
                row()
                    .padding(layout::VIEWERPAD * rem + 1.)
                    .radius(radius_lg(rem))
                    .fill(popover())
                    .border(1., edge())
                    .children(children),
                rem,
            )
        };
        let open = matches!(self.overlay, Some(Overlay::Viewer { .. }));
        let tools = viewer
            .info
            .tools
            .iter()
            .map(|item| {
                let shown = if item.command == ViewerCommand::Zoom && viewer.zoom.zoomed() {
                    &viewer.info.zoomed
                } else {
                    item
                };
                let button = tool(shown);
                if item.command == ViewerCommand::More {
                    rune_kit_core::headless::Menu::new(MENU)
                        .open(open)
                        .wire_trigger(button)
                } else {
                    button
                }
            })
            .collect();
        let inset = layout::VIEWERINSET * rem;
        let toolbar = row()
            .key("image-viewer-tools")
            .role("toolbar")
            .label(viewer.info.label.clone())
            .gap(layout::VIEWERGAP * rem)
            .pin(None, Some(inset), Some(inset), None)
            .child(group(tools))
            .child(group(vec![tool(&viewer.info.close)]));
        Some(
            el().key(KEY)
                .role("dialog")
                .label(viewer.info.label.clone())
                .pin(Some(0.), Some(0.), Some(0.), Some(0.))
                .focusable(true)
                .no_focus_ring()
                .focus_return(format!("card-{}", viewer.id))
                .fill(Color::srgb(0).alpha(layout::VIEWERSCRIM))
                .modal_tx(false, |s: &mut Window, tx| match s.viewer.as_mut() {
                    Some(viewer) if viewer.zoom.owns_escape() => viewer.zoom.fit(tx),
                    _ => s.close_viewer(),
                })
                .on_drag(|s: &mut Window, d: &mut Drag, tx: &mut Tx| {
                    if s.viewer
                        .as_mut()
                        .is_some_and(|v| v.zoom.press(d, false, tx))
                    {
                        s.close_viewer();
                    }
                })
                .on_wheel(|_: &mut Window, _, _: &mut Tx| true)
                .on_key(|s: &mut Window, ev: &KeyEvent, tx: &mut Tx| {
                    let Some(viewer) = s.viewer.as_mut() else {
                        return false;
                    };
                    match viewer.zoom.key(ev, tx) {
                        Some(true) => {
                            s.close_viewer();
                            true
                        }
                        Some(false) => true,
                        None => false,
                    }
                })
                .child(stage)
                .child(toolbar),
        )
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const CARD: media::CardId = media::CardId {
        message: 9,
        link: 1,
    };
    const LINK: &str = "https://example.org/harbor.png";

    fn item(command: &str, label: &str) -> Value {
        json!({ "command": command, "label": label, "destructive": false })
    }

    fn card() -> Value {
        json!({
            "link": LINK,
            "site": "example.org",
            "kind": "image",
            "picture": { "token": "tok", "width": 800, "height": 500 },
            "viewer": {
                "label": "harbor.png from example.org",
                "file": "harbor.png",
                "width": 800,
                "height": 500,
                "tools": [item("zoom", "Zoom in"), item("download", "Download"), item("browser", "Open in browser"), item("more", "More")],
                "zoomed": item("fit", "Zoom out"),
                "close": item("close", "Close"),
                "menu": [[item("image", "Copy image"), item("link", "Copy link")], [item("details", "View details")]],
                "details": ["harbor.png", "7.4 KB", "800 × 500"],
                "notices": { "image": "Image copied.", "link": "Link copied.", "imageFailed": "x", "linkFailed": "x", "saveFailed": "x" },
            },
        })
    }

    fn opened() -> rune::Runtime<Window> {
        let mut rt = app().headless_runtime((1280., 800.), rune::Env::new(true, 1.));
        rt.update(|s, tx| {
            s.chat.channels.push(blabbrr_core::Channel {
                id: 3,
                previews_shown: true,
                ..Default::default()
            });
            s.save_card((3, LINK.to_owned()), card());
            s.open_viewer(3, CARD, LINK, tx);
        });
        rt
    }

    #[test]
    fn a_picture_card_opens_the_viewer_with_its_menu() {
        let mut rt = opened();
        let viewer = rt.state.viewer.as_ref().expect("the viewer opens");
        assert_eq!((viewer.id, viewer.link.as_str()), (CARD, LINK));
        assert_eq!(viewer.info.tools[3].command, ViewerCommand::More);
        rt.update(|s, tx| s.viewer_command(ViewerCommand::More, tx));
        assert!(matches!(
            rt.state.overlay,
            Some(Overlay::Viewer { details: false })
        ));
        rt.update(|s, tx| s.viewer_command(ViewerCommand::Close, tx));
        assert!(rt.state.viewer.is_none() && rt.state.overlay.is_none());
    }

    #[test]
    fn the_viewer_closes_once_its_chat_is_not_open() {
        let mut rt = opened();
        assert!(rt.state.viewer.is_some());
        rt.update(|s, _| s.load_media());
        assert!(rt.state.viewer.is_none());
    }

    #[test]
    fn a_load_from_an_earlier_opening_is_no_longer_wanted() {
        let mut rt = opened();
        let first = rt.state.viewer.as_ref().unwrap().opening;
        let openings = Arc::clone(&rt.state.viewer_openings);
        assert!(current(&openings, first));
        rt.update(|s, tx| {
            s.close_viewer();
            s.open_viewer(3, CARD, LINK, tx);
        });
        let second = rt.state.viewer.as_ref().unwrap().opening;
        assert!(!current(&openings, first) && current(&openings, second));
        rt.update(|s, _| s.close_viewer());
        assert!(!current(&openings, second));
    }

    #[test]
    fn zoom_doubles_a_small_picture_and_shows_a_large_one_at_its_own_size() {
        let rt = opened();
        let viewer = rt.state.viewer.as_ref().unwrap();
        viewer.frame.set(([36., 64., 1208., 672.], [800., 500.]));
        assert_eq!(viewer.detail(), 2.);
        viewer.frame.set(([36., 64., 1208., 672.], [200., 125.]));
        assert_eq!(viewer.detail(), 4.);
    }

    #[test]
    fn a_photo_from_a_phone_is_copied_upright() {
        let copied = as_png(&media::sideways()).unwrap();
        assert_eq!(copied.size(), (20, 40));
    }

    #[test]
    fn a_webp_photo_is_copied_as_it_is_shown() {
        let copied = as_png(&media::sideways_webp()).unwrap();
        assert_eq!(copied.size(), (40, 20));
    }
}
