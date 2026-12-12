use super::*;

pub(super) fn blank(busy: bool) -> El {
    el().key("stage-blank").grow(1.).w_full().busy(busy)
}

pub(super) fn banner(message: &str, rem: f32) -> El {
    col()
        .key("connection-status")
        .role("status")
        .label(message.to_owned())
        .w_full()
        .fill(mix(bg(), danger(), 0.16))
        .child(
            settings::body_text(message, 0.875 * rem, 400., foreground())
                .key("banner-text")
                .px(layout::GUTTER * rem)
                .py(layout::BANNERPAD * rem)
                .w_full()
                .wrap(),
        )
        .child(el().w_full().h(1.).fill(danger().alpha(0.4)))
}

pub(super) fn welcome(
    title: &str,
    description: &str,
    action: &str,
    width: f32,
    available: f32,
    rem: f32,
) -> El {
    let size = (1.2 * rem + 0.03 * width).clamp(1.9 * rem, 2.8 * rem);
    let title_spacing = if cfg!(target_os = "macos") {
        0.5 - 0.028 * size
    } else {
        0.002 * size
    };
    let spacing = if cfg!(target_os = "macos") {
        -0.012
    } else {
        -0.038
    };
    let tracking = if cfg!(target_os = "macos") {
        0.
    } else {
        -0.045
    };
    col().grow(1.).w_full().center().child(
        col()
            .key("welcome")
            .w(available.min(layout::WELCOMEWIDTH) * rem)
            .px(layout::GUTTER * rem)
            .gap(layout::WELCOMEGAP * rem)
            .child(
                text(title.to_owned())
                    .role("heading")
                    .key("welcome-title")
                    .font(
                        TextStyle::new(size, 800.)
                            .lh(1.05 * size)
                            .tracking(title_spacing),
                    )
                    .color(blue())
                    .self_start()
                    .wrap(),
            )
            .child(
                text(description.to_owned())
                    .color(mix(bg(), foreground(), layout::MSGDIM))
                    .font(
                        TextStyle::new(rem, 400.)
                            .lh(rem * layout::LINEHEIGHT)
                            .tracking(tracking * rem),
                    )
                    .key("welcome-description")
                    .w_full()
                    .wrap(),
            )
            .child(
                settings::button_base("welcome-add", action, primary_ink(), rem, spacing * rem)
                    .self_start()
                    .press_on_return()
                    .fill(primary())
                    .hover(primary().alpha(0.9))
                    .on_press(|s: &mut Window, tx: &mut Tx| s.show(Screen::Add, tx)),
            ),
    )
}
