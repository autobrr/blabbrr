use super::*;
use blabbrr_core::{ComposerBody, ReplyBar};

impl Window {
    fn composer_key(&mut self, ev: &KeyEvent, tx: &mut Tx) -> bool {
        if self.overlay.is_some() || self.screen != Screen::None {
            return false;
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
                self.mentions.dismissed = self.chat.mention_start(&text, text.len());
                self.draft.replace_text_recorded(text);
            }
            Key::Up | Key::Down if ev.mods.alt => {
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

fn reply_bar(s: &Window, bar: &ReplyBar, target: &PendingReply, wide: bool, rem: f32) -> El {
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
        .child(
            plan.key("reply-plan")
                .h(0.75 * rem * layout::LINEHEIGHT)
                .truncate(),
        );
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
    if wide {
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
    if !wide {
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
    let Some(panel_data) = s
        .chat
        .composer(&s.draft.text, s.reply.as_ref().map(|_| s.prefix.as_str()))
    else {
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
    } = panel_data.body
    else {
        let key = if matches!(panel_data.body, ComposerBody::Connect) {
            "connect"
        } else {
            "rejoin"
        };
        let mut off = footer(col()).child(
            row()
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
                    .key("composer-note")
                    .min_w(0.)
                    .wrap(),
                )
                .child(
                    settings::settings_button(key, &panel_data.action, false, rem)
                        .disabled(panel_data.disabled)
                        .h(2. * rem)
                        .px(0.75 * rem + 1.)
                        .on_press(|s: &mut Window| s.chat.resume_conversation()),
                ),
        );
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
    let editor = text_input(&s.draft, TextStyle::new(rem, 400.).lh(1.4 * rem))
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
        .on_input_change(move |s: &mut Window, tx| {
            s.chat.edited();
            s.cycle = Value::Null;
            if s.mentions.dismissed.is_some()
                && s.chat.mention_start(&s.draft.text, s.draft.focus).is_none()
            {
                s.mentions.dismissed = None;
            }
            if expanded {
                tx.scroll_to_instant("suggestions-list", 0., 0.);
            }
        })
        .on_submit(Window::submit);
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
    if let (Some(bar), Some(target)) = (reply, &s.reply) {
        body = body.child(reply_bar(
            s,
            &bar,
            target,
            width - 2. * layout::GUTTER >= layout::REPLYWIDE,
            rem,
        ));
    }
    body = body.child(
        row()
            .key("compose-row")
            .w_full()
            .items_end()
            .gap(rem * 0.5)
            .child(editor)
            .child(send),
    );
    if let Some(reason) = panel_data.error {
        body = body.child(refusal(&reason, rem));
    }
    if let Some(note) = panel_data.note {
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
