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
    let style = |weight| history::note_style(rem, weight);
    let mut bar = row()
        .w_full()
        .flex_wrap()
        .gaps(0.25 * rem, layout::MSGEDGEGAP * rem)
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
                .on_press(move |s: &mut Window, tx: &mut Tx| run(s, &tag, command, tx)),
        );
    }
    Some(bar)
}

pub fn view(s: &Window, p: &Pending, compact: bool) -> El {
    let layout = TranscriptLine::new(s, compact, true);
    let size = layout.size;
    let tag = &p.tag;
    let author = row().min_w(0.).child(
        label(&p.nick, size, 700., foreground())
            .font(layout.style(size, 700.))
            .key(format!("pending-nick-{tag}"))
            .selectable_text(true)
            .truncate(),
    );
    let mut body = col().key(format!("pending-body-{tag}")).min_w(0.);
    if let Some(reply) = &p.reply {
        body = body.child(
            col().w_full().py(2.).child(
                message::context(&reply.nick, &reply.snippet, layout.rem, None)
                    .key(format!("pending-reply-{tag}"))
                    .w_full(),
            ),
        );
    }
    let muted = matches!(
        p.delivery,
        Delivery::Sending { .. } | Delivery::Waiting { .. }
    );
    body = body.child(
        text(p.text.clone())
            .key(format!("pending-text-{tag}"))
            .font(
                theme::chat_font()
                    .style(size, 400.)
                    .lh((size * layout::LINEHEIGHT).round()),
            )
            .color(foreground())
            .opacity(if muted { 0.62 } else { 1. })
            .selectable_text(true)
            .w_full()
            .wrap()
            .wrap_anywhere(),
    );
    if let Some(note) = note(p, layout.rem) {
        body = body.child(note.key(format!("pending-status-{tag}")));
    }
    let time = label(
        blabbrr_core::clock_time(p.ts),
        0.75 * layout.rem,
        400.,
        dim(),
    );
    let time = time
        .key(format!("pending-time-{tag}"))
        .selectable_text(true);
    let mut row =
        message::hover_row(layout.render(time, author, body)).key(format!("pending-row-{tag}"));
    if matches!(p.delivery, Delivery::Failed { .. }) {
        row = row.child(
            el().key(format!("pending-marker-{tag}"))
                .pin(Some(0.), Some(0.), None, Some(0.))
                .w(3.)
                .fill(danger_ink()),
        );
    }
    col().w_full().child(row)
}
