use super::*;
use blabbrr_core::{PreviewExceptions, PreviewTarget};

pub(super) fn chip_list(name: &str, rem: f32) -> El {
    row()
        .role("list")
        .label(name)
        .w_full()
        .flex_wrap()
        .gap(0.375 * rem)
}

pub(super) fn chip(rem: f32) -> El {
    row()
        .max_w_frac(1.)
        .role("listitem")
        .center_y()
        .h(2. * rem)
        .radius(rem)
}

pub(super) fn removable_chip(rem: f32) -> El {
    chip(rem)
        .min_w(0.)
        .pl(0.75 * rem)
        .pr(0.25 * rem)
        .gap(0.125 * rem)
        .fill(foreground().alpha(0.08))
}

pub(super) fn remove_button(name: &str, rem: f32) -> El {
    row()
        .role("button")
        .label(name)
        .focusable(true)
        .cursor(Cursor::Pointer)
        .size(1.5 * rem, 1.5 * rem)
        .center()
        .radius(rem)
        .hover(hover())
        .child(rune::icon(&chrome::CLOSE, 14.).color(dim()))
}

pub(super) fn preview_exceptions(group: &PreviewExceptions, rem: f32) -> El {
    let mut list = chip_list(&group.title, rem);
    for item in &group.items {
        let mut chip = removable_chip(rem);
        let mut name = label(&item.name, 0.875 * rem, 600., foreground())
            .min_w(0.)
            .truncate();
        let remove = remove_button(&item.remove, rem).help(&group.help);
        let remove = match &item.target {
            PreviewTarget::Site => {
                let host = item.name.clone();
                remove
                    .key(format!("restore-{host}"))
                    .on_press(move |s: &mut Window| {
                        s.fetch(s.chat.preview_site(&host, false), Window::preferences)
                    })
            }
            PreviewTarget::Chat {
                buffer,
                icon,
                network,
                description,
            } => {
                let id = *buffer;
                name = name.help(network);
                chip = chip
                    .pl(0.625 * rem)
                    .gap(0.25 * rem)
                    .label(format!("{}{description}", item.name))
                    .child(rune::icon(chrome::room_icon(*icon), 13.).color(foreground()));
                remove
                    .key(format!("default-preview-{id}"))
                    .on_press(move |s: &mut Window| {
                        s.fetch(Call::Previews(id, String::new()), Window::preferences)
                    })
            }
        };
        list = list.child(chip.child(name).child(remove));
    }
    col()
        .role("region")
        .label(&group.title)
        .w_full()
        .pt(0.875 * rem)
        .gap(0.375 * rem)
        .child(body_text(&group.title, 0.8125 * rem, 600., dim()))
        .child(list)
}
