use super::*;
use blabbrr_core::{ComposerBody, ReplyBar};

fn pending(s: &Window, mut footer: El) -> El {
    for p in &s.chat.pending {
        let status = match p.status.as_str() {
            "failed" => p.error.as_deref().unwrap_or("Send unconfirmed"),
            "waiting" => "Waiting to retry…",
            "sent" => "Sent",
            _ => "Sending…",
        };
        let mut pending = row()
            .key(format!("pending-{}", p.tag))
            .w_full()
            .center_y()
            .gap(10.)
            .child(
                label(format!("{status}  {}", p.text), 13., 450., dim())
                    .grow(1.)
                    .truncate(),
            );
        if p.status == "failed" || p.status == "waiting" {
            let edit = p.clone();
            let retry = p.tag.clone();
            let discard = p.tag.clone();
            pending = pending
                .child(
                    action(&format!("edit-{}", p.tag), "Edit")
                        .on_press(move |s: &mut Window, tx: &mut Tx| s.edit_pending(&edit, tx)),
                )
                .child(
                    action(&format!("retry-{}", p.tag), "Retry")
                        .on_press(move |s: &mut Window| s.chat.retry(&retry)),
                )
                .child(
                    action(&format!("discard-{}", p.tag), "Discard")
                        .on_press(move |s: &mut Window| s.chat.discard(&discard)),
                );
        }
        footer = footer.child(pending);
    }
    if s.away || s.chat.has_newer {
        let jump = if s.chat.unseen > 0 {
            format!("{} new · Jump to latest", s.chat.unseen)
        } else {
            "Jump to latest".into()
        };
        footer = footer.child(
            row()
                .w_full()
                .justify_end()
                .child(action("jump", &jump).on_press(Window::latest)),
        )
    }
    footer
}

fn options(s: &Window, bar: &ReplyBar, rem: f32) -> El {
    let spacing = if cfg!(target_os = "macos") {
        -0.016 * rem
    } else {
        -0.04 * rem
    };
    let mut choices = row()
        .key("quote-options")
        .role("radiogroup")
        .label(&bar.label)
        .h(2. * rem);
    for (i, choice) in bar.choices.iter().enumerate() {
        let mode = choice.mode;
        let selected = s.quote == mode;
        let left = if i == 0 { 0.375 * rem } else { 0. };
        let right = if i + 1 == bar.choices.len() {
            0.375 * rem
        } else {
            0.
        };
        choices = choices.child(
            row()
                .key(format!("quote-option-{i}"))
                .label(&choice.label)
                .help(&choice.hint)
                .role("radio")
                .focusable(true)
                .focus_selected(selected)
                .checked(selected)
                .cursor(Cursor::Pointer)
                .h_full()
                .px(0.75 * rem + 1.)
                .center()
                .corners([left, right, right, left])
                .border(1., edge())
                .fill(if selected { selection() } else { bg() })
                .hover(hover())
                .child(
                    label(
                        &choice.label,
                        0.875 * rem,
                        500.,
                        if selected {
                            selection_ink()
                        } else {
                            foreground()
                        },
                    )
                    .font(TextStyle::new(0.875 * rem, 500.).tracking(spacing)),
                )
                .on_press(move |s: &mut Window, tx: &mut Tx| s.set_quote(mode, tx)),
        );
    }
    choices
}

fn reply_bar(s: &Window, bar: &ReplyBar, target: &PendingReply, wide: bool, rem: f32) -> El {
    let text = row()
        .w_full()
        .gap(0.35 * rem)
        .child(settings::body_text(
            &bar.target,
            0.875 * rem,
            400.,
            foreground(),
        ))
        .child(
            settings::body_text(&target.nick, 0.875 * rem, 700., foreground())
                .min_w(0.)
                .truncate(),
        )
        .child(
            settings::body_text(&target.snippet, 0.875 * rem, 400., dim())
                .min_w(0.)
                .grow(1.)
                .truncate(),
        );
    let plan = if s.prefix.is_empty() {
        String::new()
    } else {
        format!("{} {} {}", bar.before, s.prefix, bar.after)
    };
    let main = col()
        .key("reply-main")
        .min_w(0.)
        .grow(1.)
        .child(text)
        .child(
            settings::body_text(&plan, 0.75 * rem, 400., dim())
                .key("reply-plan")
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
        .radius(12.)
        .fill(mix(bg(), primary(), 0.13))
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

pub(super) fn view(s: &Window, width: f32) -> El {
    let Some(panel_data) = s.chat.composer(&s.draft.text, s.reply.is_some()) else {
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
        .radius(12.)
        .center()
        .fill(if disabled { panel() } else { primary() })
        .child(rune::icon(&chrome::SEND, 18.).color(if disabled { dim() } else { primary_ink() }))
        .on_press(Window::submit);
    let has_error = panel_data.error.is_some();
    let editor = text_input(&s.draft, TextStyle::new(rem, 400.).lh(1.4 * rem))
        .key("composer")
        .label(label)
        .placeholder(placeholder, dim())
        .color(foreground())
        .w_full()
        .min_w(0.)
        .py(0.6 * rem + 1.)
        .px(0.8 * rem + 1.)
        .radius(12.)
        .fill(panel())
        .border(1., edge())
        .focus_border(blue())
        .autofocus()
        .on_edit(move |s: &mut Window| {
            if has_error {
                s.chat.edited();
            }
            s.reset_completion();
            &mut s.draft
        })
        .on_submit(Window::submit);
    let editor = rune::auto_grow(editor, 1, 7)
        .key("composer-scroll")
        .max_h(9. * rem)
        .grow(1.)
        .min_w(0.);
    let mut body = pending(s, footer(s.composer_tools()));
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
