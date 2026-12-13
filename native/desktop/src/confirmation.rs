use super::*;

pub(super) struct AlertDialog {
    frame: El,
    content: El,
    error: Option<El>,
    small: bool,
    busy: bool,
    rem: f32,
}

impl Window {
    pub(super) fn alert_dialog(
        &self,
        key: &'static str,
        [width, height]: [f32; 2],
        title: &str,
        warning: &str,
        dismiss: fn(&mut Window, &mut Tx),
    ) -> AlertDialog {
        let rem = self.rem();
        let small = width < layout::SPLIT * 16.;
        let available = width - 2. * rem;
        let paragraph = |key: &'static str, value: &str, ink| {
            text(value.to_owned())
                .key(key)
                .w_full()
                .wrap()
                .color(ink)
                .font(TextStyle::new(0.875 * rem, 400.).lh(1.25 * rem))
        };
        let mut content = col()
            .max_h(height - 2. * rem)
            .w_full()
            .gap(rem)
            .padding(1.5 * rem + 1.)
            .scroll(ScrollSpec::default())
            .child(
                text(title.to_owned())
                    .key("alert-title")
                    .w_full()
                    .wrap()
                    .color(foreground())
                    .font(TextStyle::new(1.125 * rem, 600.).lh(1.75 * rem)),
            );
        if !warning.is_empty() {
            content = content.child(paragraph("alert-warning", warning, dim()));
        }
        let frame = col()
            .key(key)
            .role("alertdialog")
            .label(title)
            .description(warning)
            .w(if small {
                available
            } else {
                available.min(28. * rem)
            })
            .radius(radius_lg(rem))
            .fill(bg())
            .border(1., edge())
            .on_layout_tx(move |_: &mut Window, _, tx| {
                if tx.focus_within(key)
                    && let Some(control) = tx.focused()
                {
                    tx.scroll_into_view_in(key, control.to_owned());
                }
            })
            .modal_tx(false, dismiss)
            .on_escape(dismiss);
        AlertDialog {
            frame,
            content,
            small,
            rem,
            busy: self.form.busy.is_some(),
            error: (!self.form.error.is_empty())
                .then(|| paragraph("alert-error", &self.form.error, danger()).role("alert")),
        }
    }
}

impl AlertDialog {
    pub(super) fn small(&self) -> bool {
        self.small
    }

    pub(super) fn field(mut self, field: El) -> Self {
        self.content = self.content.child(field);
        self
    }

    pub(super) fn finish(mut self, cancel: El, alternative: Option<El>, submit: Option<El>) -> El {
        if let Some(error) = self.error {
            self.content = self.content.child(error);
        }
        let buttons = [Some(cancel), alternative, submit];
        let count = buttons.iter().flatten().count();
        let mut footer = if self.small {
            col().h((count as f32 * 2.75 - 0.5) * self.rem)
        } else {
            row().justify_end().gap(0.5 * self.rem)
        }
        .w_full();
        for (i, mut button) in buttons.into_iter().flatten().enumerate() {
            if self.small {
                button = button.pin(Some(0.), None, Some(0.), Some(i as f32 * 2.75 * self.rem));
            }
            if self.busy {
                button = button.disabled(true).opacity(0.5);
            }
            footer = footer.child(button);
        }
        col()
            .key("alert-backdrop")
            .pin(Some(0.), Some(0.), Some(0.), Some(0.))
            .center()
            .fill(Color::srgb(0).alpha(0.5))
            .child(self.frame.child(self.content.child(footer)))
    }
}
