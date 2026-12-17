use super::*;
use blabbrr_core::Topic;

impl Window {
    pub fn topic_dialog(&self, room: u64, topic: &Topic, width: f32, height: f32) -> El {
        let rem = self.rem();
        let available = (width - 2. * rem).max(0.);
        let limit = if topic.motd {
            layout::MOTDWIDTH
        } else {
            layout::TOPICWIDTH
        };
        let w = if width < layout::SPLIT * 16. {
            available
        } else {
            available.min(limit * rem)
        };
        let mut header = col().w_full().gap(0.5 * rem).child(
            label(&topic.title, 1.125 * rem, 600., foreground())
                .font(TextStyle::new(1.125 * rem, 600.).lh(1.125 * rem))
                .key("topic-title")
                .pr(rem)
                .wrap(),
        );
        if !topic.credit.is_empty() {
            header = header.child(
                label(&topic.credit, 0.875 * rem, 400., dim())
                    .font(TextStyle::new(0.875 * rem, 400.).lh(1.25 * rem))
                    .key("topic-credit")
                    .wrap(),
            );
        }
        let (size, leading) = if topic.motd {
            (0.8125 * rem, 1.4)
        } else {
            (rem, 1.5)
        };
        let font = TextStyle::new(size, 400.).lh(size * leading);
        let body = self
            .rich_text(
                conversation::LinkSource::Topic,
                &topic.pieces,
                &topic.links,
                conversation::Lead::default(),
                if topic.motd { font.mono() } else { font },
                foreground(),
            )
            .line_height_mode(rune::LineHeightMode::TopAligned)
            .key("topic-full");
        let mut dialog = col()
            .key("panel-frame")
            .role("dialog")
            .label(&topic.title)
            .w(w)
            .max_h((height - 2. * rem).min(layout::TOPICHEIGHT * rem))
            .padding(1.5 * rem + 1.)
            .gap(rem)
            .radius(9.)
            .fill(bg())
            .border(1., edge())
            .modal_tx(true, |s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx))
            .on_escape(|s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx))
            .child(header)
            .child(
                col()
                    .w_full()
                    .min_h(0.)
                    .key("topic-body")
                    .scroll(ScrollSpec::default())
                    .child(body),
            );
        if let Some(edit) = &topic.edit {
            dialog = dialog.child(
                group().justify_end().child(
                    row()
                        .key("topic-settings")
                        .role("button")
                        .label(edit)
                        .focusable(true)
                        .center()
                        .gap(0.5 * rem)
                        .h(2. * rem)
                        .px(0.625 * rem)
                        .radius(7.)
                        .border(1., edge())
                        .hover(hover())
                        .cursor(Cursor::Pointer)
                        .child(rune::icon(&chrome::ROOM_SETTINGS, rem).color(foreground()))
                        .child(label(edit, 0.875 * rem, 500., foreground()))
                        .on_press(move |s: &mut Window, tx: &mut Tx| {
                            s.show(Screen::Modes(room), tx)
                        }),
                ),
            );
        }
        dialog = dialog.child(chrome::close().size(2. * rem, 2. * rem).pin(
            None,
            Some(0.5 * rem),
            Some(0.5 * rem),
            None,
        ));
        col()
            .key("backdrop")
            .pin(Some(0.), Some(0.), Some(0.), Some(0.))
            .center()
            .fill(Color::srgb(0).alpha(0.52))
            .child(dialog)
    }
}
