use super::*;
use blabbrr_core::{Delivery, Pending, PendingCommand};

fn run(s: &mut Window, tag: &str, command: PendingCommand, tx: &mut Tx) {
    let Some(line) = s
        .chat
        .pending
        .iter()
        .find(|p| p.tag == tag && matches!(p.delivery, Delivery::Failed { .. }))
    else {
        return;
    };
    match command {
        PendingCommand::Retry => s.chat.retry(tag),
        PendingCommand::Edit => s.edit_pending(&line.clone(), tx),
        PendingCommand::Discard => s.chat.discard(tag),
    }
}

fn note(p: &Pending, rem: f32) -> Option<El> {
    let (message, actions, role, ink) = match &p.delivery {
        Delivery::Sent => return None,
        Delivery::Sending { note } | Delivery::Waiting { note } => (note, &[][..], "status", dim()),
        Delivery::Failed { note, actions } => (note, actions.as_slice(), "alert", danger_ink()),
    };
    let size = 0.8125 * rem;
    let style = |weight| {
        let spacing = match (cfg!(target_os = "macos"), weight > 500.) {
            (true, true) => 0.008,
            (true, false) => -0.008,
            (false, true) => -0.004,
            (false, false) => -0.024,
        };
        TextStyle::new(size, weight)
            .lh((size * layout::LINEHEIGHT).round())
            .tracking(spacing * rem)
    };
    let mut bar = row()
        .w_full()
        .flex_wrap()
        .gaps(0.25 * rem, 0.75 * rem)
        .child(
            text(message.clone())
                .font(style(400.))
                .color(ink)
                .key(format!("pending-note-{}", p.tag))
                .role(role)
                .wrap()
                .wrap_anywhere()
                .min_w(0.),
        );
    for (i, action) in actions.iter().enumerate() {
        let mut span = rune::Span::new(0, action.label.len());
        span.underline = Some(blue());
        let tag = p.tag.clone();
        let command = action.command;
        bar = bar.child(
            text(action.label.clone())
                .font(style(650.))
                .color(blue())
                .spans(vec![span])
                .key(format!("pending-action-{i}-{tag}"))
                .role("button")
                .label(action.label.clone())
                .cursor(Cursor::Pointer)
                .focusable(true)
                .press_on_return()
                .on_press(move |s: &mut Window, tx: &mut Tx| run(s, &tag, command, tx)),
        );
    }
    Some(bar)
}

fn reply_context(reply: &PendingReply, tag: &str, rem: f32) -> El {
    let size = 0.8125 * rem;
    col().w_full().py(2.).child(
        row()
            .w_full()
            .key(format!("pending-reply-{tag}"))
            .h((size * layout::LINEHEIGHT).round() + 2.)
            .fill(mix(bg(), foreground(), 0.04))
            .radius(4.)
            .center_y()
            .pr(0.5 * rem)
            .gap(0.35 * rem)
            .child(el().w(2.).h_full().fill(blue()))
            .child(rune::icon(&chrome::ARROW, 13.).color(blue()))
            .child(label(&reply.nick, size, 650., foreground()).truncate())
            .child(
                label(&reply.snippet, size, 400., dim())
                    .min_w(0.)
                    .truncate(),
            ),
    )
}

pub fn view(s: &Window, p: &Pending, compact: bool) -> El {
    let layout = TranscriptLine::new(s, compact, true);
    let size = layout.size;
    let tag = &p.tag;
    let author = row().min_w(0.).child(
        label(&p.nick, size, 700., foreground())
            .key(format!("pending-nick-{tag}"))
            .truncate(),
    );
    let mut body = col().key(format!("pending-body-{tag}")).min_w(0.);
    if let Some(reply) = &p.reply {
        body = body.child(reply_context(reply, tag, layout.rem));
    }
    let muted = matches!(
        p.delivery,
        Delivery::Sending { .. } | Delivery::Waiting { .. }
    );
    body = body.child(
        text(p.text.clone())
            .key(format!("pending-text-{tag}"))
            .font(TextStyle::new(size, 400.).lh((size * layout::LINEHEIGHT).round()))
            .color(foreground())
            .opacity(if muted { 0.62 } else { 1. })
            .selectable(true)
            .w_full()
            .wrap()
            .wrap_anywhere(),
    );
    if let Some(note) = note(p, layout.rem) {
        body = body.child(note.key(format!("pending-status-{tag}")));
    }
    let mut row = layout.render(p.ts, author, body);
    if matches!(p.delivery, Delivery::Failed { .. }) {
        row = row.child(
            el().key(format!("pending-marker-{tag}"))
                .pin(Some(0.), Some(0.), None, Some(0.))
                .w(3.)
                .fill(danger_ink()),
        );
    }
    row
}
