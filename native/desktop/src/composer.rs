use super::*;
use blabbrr_core::{AttachControl, Attached, Attachment, ComposerBody, ReplyBar, TransferControls};
use std::path::PathBuf;

fn chooses_reply(mods: rune::Mods, apple: bool, empty: bool) -> bool {
    mods.cmd
        && !mods.alt
        && !mods.shift
        && if apple {
            !mods.ctrl && empty
        } else {
            !mods.logo
        }
}

impl Window {
    fn composer_key(&mut self, ev: &KeyEvent, tx: &mut Tx) -> bool {
        if self.overlay.is_some() || self.screen != Screen::None {
            return false;
        }
        self.emoji_typed = self.draft.preedit().is_none()
            && !ev.mods.alt
            && !ev.mods.ctrl
            && !ev.mods.logo
            && !ev.mods.cmd
            && (matches!(&ev.key, Key::Text(text) if !text.is_empty())
                || (ev.key == Key::Enter && ev.mods.shift));
        if self.draft.preedit().is_some() {
            return false;
        }
        if ev.key == Key::Backspace
            && ev.mods == rune::Mods::default()
            && self.draft.focus == self.draft.anchor
            && self.edit_emoji(blabbrr_core::EmojiAction::Undo)
        {
            return true;
        }
        if self.steer_mention(ev, tx) {
            return true;
        }
        match ev.key {
            Key::Escape if self.reply.is_some() => self.clear_reply(),
            Key::Tab if ev.mods == rune::Mods::default() => {
                return self.complete(None, tx);
            }
            Key::Up | Key::Down
                if ev.mods == rune::Mods::default()
                    && self.draft.anchor == self.draft.focus
                    && self.draft.focus == self.draft.text.len() =>
            {
                let Some(text) = self.chat.recall(&self.draft.text, ev.key == Key::Up) else {
                    return false;
                };
                self.reset_completion();
                self.mentions.dismissed = self.chat.mention_trigger(&text, text.len());
                self.draft.replace_text_recorded(text);
            }
            Key::Up | Key::Down
                if chooses_reply(
                    ev.mods,
                    cfg!(target_os = "macos"),
                    self.draft.text.is_empty(),
                ) =>
            {
                if let Some(id) = self
                    .chat
                    .reply_target(self.reply.as_ref().map(|r| r.to), ev.key == Key::Up)
                {
                    self.start_reply(id, tx)
                } else if ev.key == Key::Down {
                    self.clear_reply()
                }
            }
            _ => return false,
        }
        true
    }
}

impl Window {
    pub(super) fn upload_dialog(&self, prompt: &blabbrr_core::UploadDialog, size: [f32; 2]) -> El {
        let rem = self.rem();
        let id = prompt.id;
        let dismiss = |s: &mut Window, tx: &mut Tx| {
            if let Some(prompt) = &s.chat.upload {
                s.answer_upload(prompt.id, false, tx);
            }
        };
        let mut dialog = self.alert_dialog(
            "upload-dialog",
            size,
            &prompt.title,
            &prompt.warning,
            dismiss,
        );
        for (index, detail) in prompt.details.iter().enumerate() {
            let line = |value: &str, weight, color| {
                text(value.to_owned())
                    .wrap()
                    .color(color)
                    .font(TextStyle::new(0.875 * rem, weight).lh(1.25 * rem))
            };
            let label = line(&detail.label, 500., foreground());
            let label = if prompt.details.len() == 3 {
                label.w(7. * rem).min_w(7. * rem)
            } else {
                label
            };
            let fields = row().gap(0.75 * rem);
            dialog = dialog.field(
                fields.w_full().child(label).child(
                    line(&detail.value, 400., dim())
                        .grow(1.)
                        .min_w(0.)
                        .wrap_anywhere()
                        .key(format!("upload-value-{index}")),
                ),
            );
        }
        for (index, route) in prompt.routes.iter().enumerate() {
            let mut title = row().w_full().center_y().gap(0.5 * rem).child(
                text(route.name.clone())
                    .min_w(0.)
                    .shrink()
                    .wrap_anywhere()
                    .color(foreground())
                    .font(TextStyle::new(0.875 * rem, 500.).lh(1.25 * rem)),
            );
            if let Some(selected) = &route.selected {
                title = title
                    .child(rune::icon(&chrome::CHECK, rem).color(primary()))
                    .child(
                        text(selected.clone())
                            .color(primary())
                            .font(TextStyle::new(0.875 * rem, 500.)),
                    );
            }
            let mut button = col()
                .w_full()
                .key(format!("upload-route-{index}"))
                .role("button")
                .label(
                    [
                        Some(&route.name),
                        route.selected.as_ref(),
                        Some(&route.detail),
                        route.address.as_ref(),
                    ]
                    .into_iter()
                    .flatten()
                    .map(String::as_str)
                    .collect::<Vec<_>>()
                    .join(" "),
                )
                .focusable(true)
                .cursor(Cursor::Pointer)
                .border(1., edge())
                .radius(radius_md(rem))
                .px(rem + 1.)
                .py(0.75 * rem + 1.)
                .hover_fill(hover())
                .child(title);
            for line in std::iter::once(&route.detail).chain(route.address.iter()) {
                button = button.child(
                    row().w_full().pl(rem).child(
                        text(line.clone())
                            .w_full()
                            .wrap_anywhere()
                            .color(dim())
                            .font(TextStyle::new(0.75 * rem, 400.).lh(rem)),
                    ),
                );
            }
            dialog = dialog.field(button.on_press(move |s: &mut Window, tx: &mut Tx| {
                s.chat.choose_route(id, index);
                tx.focus("composer", false);
            }));
        }
        if !prompt.choices.is_empty() {
            let mut choices = col().w_full().gap(0.5 * rem);
            for choice in &prompt.choices {
                let mode = choice.mode.clone();
                choices = choices.child(
                    settings::settings_button(
                        &format!("upload-{mode}"),
                        &choice.label,
                        id != 0 && mode == "optimized",
                        rem,
                    )
                    .w_full()
                    .on_press(move |s: &mut Window, tx: &mut Tx| {
                        s.chat.image_mode(id, Some(&mode));
                        tx.focus(
                            if s.chat.upload.is_some() {
                                "upload-cancel"
                            } else {
                                "composer"
                            },
                            false,
                        );
                    }),
                );
            }
            dialog = dialog.field(choices);
        }
        let cancel = settings::settings_button("upload-cancel", &prompt.cancel, false, rem)
            .on_mount(|_: &mut Window, tx| tx.focus("upload-cancel", false))
            .on_press(move |s: &mut Window, tx: &mut Tx| s.answer_upload(id, false, tx));
        let confirm = (!prompt.action.is_empty()).then(|| {
            settings::settings_button("upload-confirm", &prompt.action, true, rem)
                .on_press(move |s: &mut Window, tx: &mut Tx| s.answer_upload(id, true, tx))
        });
        let original = prompt.original.as_ref().map(|label| {
            settings::settings_button("upload-original", label, false, rem).on_press(
                move |s: &mut Window, tx: &mut Tx| {
                    s.chat.image_mode(id, Some("original"));
                    tx.focus("upload-cancel", false);
                },
            )
        });
        dialog.finish(cancel, original, confirm)
    }

    fn answer_upload(&mut self, id: u64, accept: bool, tx: &mut Tx) {
        if id == 0 {
            self.chat.attachment_menu(false);
            if accept {
                self.pick_files(tx);
            }
        } else {
            self.chat.answer_upload(id, accept);
        }
        tx.focus(
            if self.chat.upload.is_some() {
                "upload-cancel"
            } else {
                "composer"
            },
            false,
        );
    }

    fn takes_files(&self) -> Option<u64> {
        let room = self.chat.channel().filter(|c| c.kind != "server")?.id;
        matches!(
            self.chat.composer("", None)?.body,
            ComposerBody::Write { .. }
        )
        .then_some(room)
    }
    pub(super) fn drop_files(&mut self, paths: &[PathBuf]) {
        if let Some(room) = self.takes_files() {
            let files = paths.iter().cloned().map(Attachment::Path).collect();
            self.chat.attach(room, files, None);
        }
    }
    fn paste_files(&mut self, content: &rune::ClipboardContent) -> bool {
        let Some(room) = self.takes_files() else {
            return false;
        };
        let image = content.image().filter(|_| content.files().is_empty());
        if !self
            .chat
            .uploads_paste(content.text(), content.files(), image.is_some())
        {
            return false;
        }
        let files = if let Some(image) = image {
            vec![Attachment::Bytes {
                name: "image.png".into(),
                bytes: image.png().to_vec(),
            }]
        } else {
            content
                .files()
                .iter()
                .cloned()
                .map(Attachment::Path)
                .collect()
        };
        self.chat.attach(room, files, None);
        true
    }
    fn pick_files(&mut self, tx: &mut Tx) {
        let Some(room) = self.chat.active else {
            return;
        };
        let session = self.session;
        tx.open_files(
            rune::FileDialogOptions::default(),
            move |s: &mut Window, result, tx| s.picked_files(session, room, result, None, tx),
        );
    }
    fn picked_files(
        &mut self,
        session: u64,
        room: u64,
        result: rune::FileDialogFilesResult,
        retry: Option<u64>,
        tx: &mut Tx,
    ) {
        if self.session != session {
            return;
        }
        match result {
            Ok(Some(paths)) => self.chat.queue_files(
                room,
                paths.into_iter().map(Attachment::Path).collect(),
                retry,
                true,
            ),
            Ok(None) => {}
            Err(_) => self.chat.problem = "Couldn’t open the file chooser.".into(),
        }
        tx.focus("composer", false);
    }
    pub(super) fn place_link(&mut self, Attached { room, link }: Attached) {
        if self.chat.active == Some(room) {
            let start = self.draft.anchor.min(self.draft.focus);
            let Some(next) = self.chat.attach_link(&self.draft.text, Some(start), &link) else {
                return;
            };
            self.cycle = Value::Null;
            self.draft.replace_text_recorded(next.text);
            self.draft.focus = next.before.len();
            self.draft.anchor = self.draft.focus;
        } else {
            let draft = &mut self.drafts.entry(room).or_default().0;
            if let Some(next) = self.chat.attach_link(&draft.text, None, &link) {
                draft.replace_text(next.text);
            }
        }
    }
}

fn attach_button(control: &AttachControl, rem: f32) -> El {
    let setup = control.setup;
    row()
        .key("attach")
        .label(&control.label)
        .role("button")
        .help(&control.hint)
        .focusable(true)
        .cursor(Cursor::Pointer)
        .size(2.75 * rem, 2.75 * rem)
        .radius(radius_xl(rem))
        .center()
        .hover_group_pointer()
        .hover_fill(foreground().alpha(layout::HOVERALPHA))
        .press_fill(foreground().alpha(layout::PRESSALPHA))
        .press_scale(0.94)
        .child(
            rune::icon(&chrome::ATTACH, 18.)
                .color(dim())
                .group_color(foreground()),
        )
        .on_press(move |s: &mut Window, tx: &mut Tx| {
            if setup {
                s.show(Screen::Settings, tx);
                s.choose_section(Some(layout::Section::Uploads));
                tx.focus("destination-add", false);
                return;
            }
            s.chat.attachment_menu(true);
            tx.focus("upload-cancel", false);
        })
}

fn options(s: &Window, bar: &ReplyBar, rem: f32) -> El {
    let mut choices = chrome::radios("quote-options", &bar.label).h(2. * rem);
    for (i, choice) in bar.choices.iter().enumerate() {
        let mode = choice.mode;
        choices = choices.child(
            chrome::Segment::Quote
                .render(
                    &format!("quote-option-{i}"),
                    &choice.label,
                    s.quote == mode,
                    rem,
                    i,
                    bar.choices.len(),
                )
                .help(&choice.hint)
                .on_press(move |s: &mut Window, tx: &mut Tx| s.set_quote(mode, tx)),
        );
    }
    choices
}

fn reply_bar(
    s: &Window,
    bar: &ReplyBar,
    target: &PendingReply,
    blocked: Option<&str>,
    wide: bool,
    rem: f32,
) -> El {
    let text = row()
        .w_full()
        .gap(0.35 * rem)
        .child(settings::body_text(&bar.target, 0.875 * rem, 400., foreground()).shrink_by(0.))
        .child(
            settings::body_text(&target.nick, 0.875 * rem, 700., foreground())
                .key("reply-bar-nick")
                .min_w(0.)
                .truncate(),
        )
        .child(
            settings::body_text(&target.snippet, 0.875 * rem, 400., message_ink())
                .key("reply-bar-snippet")
                .flex_basis(0.)
                .min_w(0.)
                .grow(1.)
                .truncate(),
        );
    let mut plan = settings::body_text("", 0.75 * rem, 400., dim());
    if let Some(note) = &bar.plan {
        let text = format!("{}{}{}", note.before, note.prefix, note.after);
        let start = note.before.len();
        plan = settings::body_text(&text, 0.75 * rem, 400., dim()).spans(vec![
            rune::Span::new(start, start + note.prefix.len()).color(message_ink()),
        ]);
    }
    let main = col()
        .key("reply-main")
        .min_w(0.)
        .grow(1.)
        .child(text)
        .child(match blocked {
            Some(reason) => settings::body_text(reason, 0.8125 * rem, 400., foreground())
                .key("reply-blocked")
                .role("alert")
                .w_full()
                .wrap(),
            None => plan
                .key("reply-plan")
                .h(0.75 * rem * layout::LINEHEIGHT)
                .truncate(),
        });
    let close = chrome::button("cancel-reply", &bar.cancel, &chrome::CLOSE)
        .help(&bar.cancel_hint)
        .size(2.5 * rem, 2.5 * rem)
        .on_press(|s: &mut Window, tx: &mut Tx| {
            s.clear_reply();
            tx.focus("composer", false);
        });
    let mut top = row()
        .key("reply-top")
        .w_full()
        .center_y()
        .gap(0.6 * rem)
        .child(rune::icon(&chrome::ARROW, 15.).color(blue()))
        .child(main);
    if wide && blocked.is_none() {
        top = top.child(options(s, bar, rem));
    }
    let mut panel = col()
        .key("reply-bar")
        .w_full()
        .gap(0.35 * rem)
        .pl(0.7 * rem)
        .pr(0.25 * rem)
        .py(0.35 * rem)
        .radius(radius_xl(rem))
        .fill(primary().alpha(layout::WASHALPHA))
        .child(top.child(close));
    if !wide && blocked.is_none() {
        panel = panel.child(
            row()
                .w_full()
                .key("reply-options-row")
                .pl(15. + 0.6 * rem)
                .child(options(s, bar, rem)),
        );
    }
    panel
}

fn refusal(reason: &str, rem: f32) -> El {
    settings::body_text(reason, 0.8125 * rem, 400., danger_ink())
        .key("composer-error")
        .role("alert")
        .w_full()
        .wrap()
}

pub(super) fn view(s: &Window, width: f32, expanded: bool) -> El {
    let Some(panel_data) = s.chat.composer(
        &s.draft.text,
        s.reply.as_ref().map(|target| (target, s.prefix.as_str())),
    ) else {
        return col();
    };
    let rem = s.rem();
    let footer = |body: El| {
        body.w_full()
            .gap(0.4 * rem)
            .px(layout::GUTTER * rem)
            .pt(0.5 * rem)
            .pb(0.6 * rem)
    };
    let ComposerBody::Write {
        label,
        placeholder,
        hint,
        reply,
        blocked,
        attach,
    } = panel_data.body
    else {
        let key = if matches!(panel_data.body, ComposerBody::Connect) {
            "connect"
        } else {
            "rejoin"
        };
        let mut actions = row()
            .w_full()
            .center_y()
            .gap(0.75 * rem)
            .child(
                settings::body_text(
                    panel_data.note.as_deref().unwrap_or_default(),
                    0.8125 * rem,
                    400.,
                    dim(),
                )
                .key("connection-note")
                .min_w(0.)
                .wrap(),
            )
            .child(
                settings::settings_button(key, &panel_data.action, false, rem)
                    .disabled(panel_data.disabled)
                    .h(2. * rem)
                    .px(0.75 * rem + 1.)
                    .on_press(|s: &mut Window| s.chat.resume_conversation()),
            );
        let mut off = footer(col());
        let transfer = panel_data
            .transfer
            .zip(s.chat.active)
            .map(|(control, room)| upload_status(control, room, width, rem, key));
        if width - 2. * layout::GUTTER >= layout::REPLYWIDE {
            if let Some(status) = transfer {
                actions = actions
                    .child(el().w(1.).h(rem).fill(edge()))
                    .child(status.min_w(0.).flex_basis(0.).grow(1.));
            }
            off = off.child(actions);
        } else {
            off = off.child(actions);
            if let Some(status) = transfer {
                off = off.child(status);
            }
        }
        if let Some(reason) = panel_data.error {
            off = off.child(refusal(&reason, rem));
        }
        return off;
    };
    let disabled = panel_data.disabled;
    let send = row()
        .key("send")
        .label(panel_data.action)
        .role("button")
        .help(hint)
        .focusable(!disabled)
        .disabled(disabled)
        .cursor(if disabled {
            Cursor::Default
        } else {
            Cursor::Pointer
        })
        .size(2.75 * rem, 2.75 * rem)
        .radius(radius_xl(rem))
        .center()
        .fill(if disabled { panel() } else { primary() })
        .child(rune::icon(&chrome::SEND, 18.).color(if disabled {
            dim()
        } else {
            contrast_text(primary())
        }))
        .on_press(Window::submit);
    let editor = text_input(&s.draft, theme::chat_font().style(rem, 400.).lh(1.4 * rem))
        .key("composer")
        .on_key_preview(Window::composer_key)
        .label(label)
        .placeholder(placeholder, dim())
        .color(foreground())
        .w_full()
        .min_w(0.)
        .py(0.6 * rem + 1.)
        .px(0.8 * rem + 1.)
        .radius(radius_xl(rem))
        .fill(panel())
        .border(1., edge())
        .no_focus_ring()
        .autofocus()
        .on_edit(|s: &mut Window| &mut s.draft)
        .on_input_paste(|s: &mut Window, content, _| {
            s.emoji_typed = false;
            s.paste_files(content)
        })
        .on_input_change(move |s: &mut Window, tx| {
            s.chat.edited();
            if let Some(clean) = s.chat.guard_draft(&s.draft.text) {
                s.draft = TextEdit::new(clean);
            }
            let typed = std::mem::take(&mut s.emoji_typed);
            s.edit_emoji(if typed {
                blabbrr_core::EmojiAction::Input
            } else {
                blabbrr_core::EmojiAction::Paste
            });
            s.mentions.point = None;
            s.cycle = Value::Null;
            if s.mentions.dismissed.is_some()
                && s.chat.mention_trigger(&s.draft.text, s.draft.focus) != s.mentions.dismissed
            {
                s.mentions.dismissed = None;
            }
            if expanded {
                tx.scroll_to_instant("suggestions-list", 0., 0.);
            }
        })
        .on_submit(move |s: &mut Window, tx: &mut Tx| {
            if !disabled {
                s.submit(tx);
            }
        });
    let editor = if s.chat.channel().is_some_and(|c| c.kind != "server") {
        editor.role("combobox").expanded(expanded)
    } else {
        editor
    };
    let editor = rune::auto_grow(editor, 1, 7)
        .key("composer-scroll")
        .radius(radius_xl(rem))
        .focus_within_ring(2., 0., ring())
        .max_h(9. * rem)
        .grow(1.)
        .min_w(0.);
    let mut body = footer(col());
    let wide = width - 2. * layout::GUTTER >= layout::REPLYWIDE;
    if let (Some(bar), Some(target)) = (reply, &s.reply) {
        body = body.child(reply_bar(s, &bar, target, blocked.as_deref(), wide, rem));
    }
    let mut compose = row().key("compose-row").w_full().items_end().gap(rem * 0.5);
    if let Some(control) = &attach {
        compose = compose.child(attach_button(control, rem));
    }
    compose = compose.child(editor);
    if s.chat.channel().is_some_and(|c| c.kind != "server") {
        let button = chrome::button("emoji", "Choose emoji", &chrome::EMOJI)
            .size(2.75 * rem, 2.75 * rem)
            .radius(radius_xl(rem))
            .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Emoji, tx));
        compose = compose.child(if s.screen == Screen::Emoji {
            button.fill(hover())
        } else {
            button
        });
    }
    body = body.child(compose.child(send));
    if let Some(reason) = panel_data.error {
        body = body.child(refusal(&reason, rem));
    }
    if let Some(mode) = panel_data.r#override {
        body = body.child(
            row()
                .w_full()
                .items_center()
                .child(
                    settings::body_text(&mode.note, 0.8125 * rem, 400., blue())
                        .min_w(0.)
                        .wrap()
                        .role("status"),
                )
                .child(
                    settings::button_base("upload-clear-mode", &mode.cancel, blue(), rem)
                        .w(6. * rem)
                        .h(2. * rem)
                        .hover(hover())
                        .on_press(|s: &mut Window, tx: &mut Tx| {
                            s.chat.image_mode(0, None);
                            tx.focus("composer", false);
                        }),
                ),
        );
    }
    if let (Some(control), Some(room)) = (panel_data.transfer, s.chat.active) {
        body = body.child(upload_status(control, room, width, rem, "composer"));
    } else if let Some(note) = panel_data.note {
        body = body.child(
            settings::body_text(&note, 0.8125 * rem, 400., blue())
                .w_full()
                .wrap()
                .key("composer-note")
                .role("status"),
        );
    }
    body
}

fn upload_status(
    control: TransferControls,
    room: u64,
    width: f32,
    rem: f32,
    focus: &'static str,
) -> El {
    let width = width - 2. * layout::GUTTER;
    let ink = if control.attempt.is_some() {
        danger_ink()
    } else if focus == "connect" {
        dim()
    } else {
        blue()
    };
    let text = if width >= layout::REPLYWIDE {
        &control.note
    } else {
        control.compact.as_deref().unwrap_or(&control.note)
    };
    let gap = if control.attempt.is_some() { 0.5 } else { 0. };
    let choose = 6.;
    let buttons = 2. + gap + if control.retry.is_some() { choose } else { 0. };
    let message = settings::body_text(text, 0.8125 * rem, 400., ink)
        .min_w(0.)
        .wrap()
        .key("composer-note")
        .role("status")
        .max_w((width - buttons).max(0.) * rem)
        .mr(gap * rem);
    let mut status = row().w_full().center_y().child(message);
    if let (Some(retry), Some(attempt)) = (control.retry, control.attempt) {
        status = status.child(
            settings::button_base("upload-retry", &retry, blue(), rem)
                .px(0.)
                .size(choose * rem, 2. * rem)
                .shrink_by(0.)
                .hover(hover())
                .on_press(move |s: &mut Window, tx: &mut Tx| {
                    let session = s.session;
                    tx.open_file(
                        rune::FileDialogOptions::default(),
                        move |s: &mut Window, result, tx| {
                            let files = result.map(|path| path.map(|file| vec![file]));
                            s.picked_files(session, room, files, Some(attempt), tx)
                        },
                    );
                }),
        );
    }
    status.child(
        chrome::button("upload-stop", &control.stop, &chrome::CLOSE)
            .size(2. * rem, 2. * rem)
            .shrink_by(0.)
            .on_press(move |s: &mut Window, tx: &mut Tx| {
                s.chat.cancel_upload(room);
                tx.focus(focus, false);
            }),
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn command_arrows_stay_with_a_filled_message_box_on_macos() {
        let command = rune::Mods::CMD | rune::Mods::LOGO;
        let control = rune::Mods::CMD | rune::Mods::CTRL;
        assert!(chooses_reply(command, true, true));
        assert!(!chooses_reply(command, true, false));
        assert!(!chooses_reply(rune::Mods::CTRL, true, true));
        for empty in [false, true] {
            assert!(chooses_reply(control, false, empty));
            for mods in [
                rune::Mods::ALT,
                control | rune::Mods::ALT,
                control | rune::Mods::SHIFT,
                rune::Mods::LOGO,
            ] {
                assert!(!chooses_reply(mods, false, empty), "{mods:?}");
            }
        }
    }
}
