use super::*;
use blabbrr_core::{SetupControl, SetupInput, SetupPanel, SetupSegment};
use editor::edit_link;
use settings::{body_text, settings_button};

impl Window {
    pub(super) fn choose(&mut self, preset: Value, tx: &mut Tx) {
        let Some(draft) = self.chat.initial_setup(&preset) else {
            return;
        };
        self.show(Screen::Setup, tx);
        for (key, value) in &draft.fields {
            self.form.set(key, value);
        }
        self.form.setup = Some(draft);
        self.sync_setup();
    }

    pub(crate) fn setup_panel(&self) -> Option<SetupPanel> {
        self.chat
            .setup_panel(self.form.setup.as_ref()?, self.form.busy.is_some())
    }

    fn sync_setup(&mut self) {
        let Some(panel) = self.setup_panel() else {
            return;
        };
        let Some(draft) = &self.form.setup else {
            return;
        };
        if self.form.refused
            && panel
                .invalid
                .as_ref()
                .is_none_or(|field| field.reason != self.form.error)
        {
            self.form.refused = false;
            self.form.error.clear();
        }
        for item in panel.main.into_iter().chain(panel.more) {
            if let SetupControl::Invite { inputs, .. } = item {
                for field in inputs {
                    if !draft.fields.contains_key(&field.key)
                        && self.form.get(&field.key) != field.fallback
                    {
                        self.form
                            .fields
                            .insert(field.key, TextEdit::new(field.fallback));
                    }
                }
            }
        }
    }

    pub(super) fn update_setup(&mut self, key: &str) {
        let value = self.form.get(key).to_owned();
        if let Some(draft) = &mut self.form.setup {
            draft.fields.insert(key.to_owned(), value);
            self.sync_setup();
        }
    }

    fn switch_command(&mut self, key: &str, whole: bool) {
        let Some(draft) = &mut self.form.setup else {
            return;
        };
        if whole {
            let Some(command) = self.chat.setup_command(draft, key) else {
                return;
            };
            self.form
                .fields
                .insert(command.key.clone(), TextEdit::new(command.value.clone()));
            draft.fields.insert(command.key, command.value);
        } else {
            draft.fields.remove(key);
            self.form.fields.remove(key);
        }
        self.sync_setup();
    }

    pub(super) fn create(&mut self, tx: &mut Tx) {
        if self.form.busy.is_some() {
            return;
        }
        let Some(panel) = self.setup_panel() else {
            return;
        };
        if let Some(missing) = panel.invalid {
            self.form.error = missing.reason;
            self.form.refused = true;
            tx.focus(missing.field.clone(), false);
            tx.scroll_into_view(missing.field);
            return;
        }
        self.form.refused = false;
        if let Some(draft) = &self.form.setup {
            self.fetch(Call::Create(draft.clone()), Self::finish);
        }
    }

    pub fn setup_drawer(&self, drawer: El, small: bool) -> El {
        let Some(panel) = self.setup_panel() else {
            return drawer.child(chrome::close());
        };
        let rem = self.rem();
        let drawer = self.network_header(
            drawer.label(&panel.title),
            "setup-header",
            &panel.title,
            small,
            Some(&panel.back),
        );
        let mut body = stack()
            .key("drawer-top")
            .padding(rem)
            .gap(0.75 * rem)
            .child(explanation(&panel.hint, 0.875 * rem).key("setup-hint"));
        for control in panel.main {
            body = body.child(self.setup_control(control, small));
        }
        let more = panel.keep_open || self.form.on("more");
        let mut summary =
            disclosure("more", &panel.summary, more, rem).aria_disabled(panel.keep_open);
        if !panel.keep_open {
            summary = summary
                .cursor(Cursor::Pointer)
                .on_press(|s: &mut Window| s.form.flip("more"));
        }
        body =
            body.child(
                row()
                    .w_full()
                    .child(summary)
                    .pb(if more { 1.5 * rem } else { 0.75 * rem }),
            );
        if more {
            for control in panel.more {
                body = body.child(self.setup_control(control, small));
            }
        }
        let save = settings_button("create", &panel.action, true, rem).on_press(Self::create);
        self.network_form(drawer, body, save, "setup", small)
    }

    fn setup_control(&self, field: SetupControl, small: bool) -> El {
        let rem = self.rem();
        match field {
            SetupControl::Input(field) => self.setup_input(field, small, false),
            SetupControl::Check { key, label } => {
                let on = self
                    .form
                    .setup
                    .as_ref()
                    .is_some_and(|draft| key.checked(draft));
                self.form_check(key.name(), &label, on)
                    .on_press(move |s: &mut Window| {
                        if let Some(draft) = &mut s.form.setup {
                            key.toggle(draft);
                            s.sync_setup();
                        }
                    })
            }
            SetupControl::Invite {
                key,
                label,
                hint,
                preview,
                inputs,
                whole,
            } => {
                let mut group_box = stack()
                    .key(format!("invite-{key}"))
                    .role("group")
                    .label(&label)
                    .gap(0.6 * rem)
                    .child(body_text(&label, 0.875 * rem, 650., foreground()).pb(0.25 * rem));
                if let Some(hint) = hint {
                    group_box = group_box.child(explanation(&hint, 0.7 * rem));
                }
                group_box = group_box.child(command_preview(&key, preview, rem));
                for input in inputs {
                    group_box = group_box.child(self.setup_input(input, small, false));
                }
                group_box.child(
                    group().child(
                        edit_link(&format!("start-whole-{key}"), &whole, false, rem)
                            .on_press(move |s: &mut Window| s.switch_command(&key, true)),
                    ),
                )
            }
        }
    }

    pub(super) fn setup_input(&self, field: SetupInput, small: bool, disabled: bool) -> El {
        let rem = self.rem();
        let key = field.key.clone();
        let target = key.clone();
        let mut body = stack()
            .key(format!("setup-field-{key}"))
            .gap(0.25 * rem)
            .child(
                label(&field.label, 0.875 * rem, 500., foreground())
                    .font(TextStyle::new(0.875 * rem, 500.).lh(0.875 * rem))
                    .key(format!("setup-label-{key}"))
                    .w_full()
                    .on_press(move |_: &mut Window, tx: &mut Tx| tx.focus(target.clone(), false))
                    .tab_index(-1),
            )
            .child(self.network_input(
                &key,
                &field.label,
                &field.placeholder,
                field.secret,
                disabled,
                small,
            ));
        if let Some(problem) = self.soju_problem(&key) {
            body = body.child(problem_note(&key, problem, rem));
        }
        if let Some(hint) = &field.hint {
            body = body.child(explanation(hint, 0.7 * rem));
        }
        if let (Some(host), Some(address)) = (field.link_host(), field.link) {
            let prefix = format!("{} ", layout::NETWORK_FIND);
            let message = format!("{prefix}{host}.");
            let mut span = rune::Span::new(prefix.len(), prefix.len() + host.len());
            span.color = Some(blue());
            span.underline = Some(blue());
            span.bg = Some(Color::TRANSPARENT);
            span.bg_pad = 4.;
            let source = conversation::LinkSource::Setup;
            let link = rune::Link::new(prefix.len()..prefix.len() + host.len(), "0")
                .href(address.as_str());
            let text = explanation(&message, 0.7 * rem)
                .key(format!("help-{key}"))
                .link(self.focus_link(link, source, 0))
                .spans(vec![span])
                .on_link(move |s: &mut Window, _, tx| open_web_link(s, &address, tx));
            body = body.child(Self::link_keys(text, source, "drawer"));
        }
        if let Some(parts) = field.parts {
            body = body.child(
                group().child(
                    edit_link(&format!("parts-{key}"), &parts, false, rem)
                        .on_press(move |s: &mut Window| s.switch_command(&key, false)),
                ),
            );
        }
        body
    }
}

pub(super) fn disclosure(key: &str, name: &str, open: bool, rem: f32) -> El {
    row()
        .center_y()
        .key(key.to_owned())
        .role("button")
        .label(name)
        .focusable(true)
        .expanded(open)
        .gap(0.1875 * rem)
        .child(
            rune::icon(
                if open { &chrome::DOWN } else { &chrome::RIGHT },
                0.75 * rem,
            )
            .color(blue()),
        )
        .child(body_text(name, 0.875 * rem, 400., blue()))
}

pub(super) fn problem_note(key: &str, problem: &str, rem: f32) -> El {
    explanation(problem, 0.7 * rem)
        .color(danger_ink())
        .key(format!("problem-{key}"))
}

pub(super) fn explanation(value: &str, size: f32) -> El {
    body_text(value, size, 400., dim())
        .font(TextStyle::new(size, 400.).lh(size * layout::LINEHEIGHT))
        .w_full()
        .wrap()
}

fn command_preview(key: &str, preview: Vec<SetupSegment>, rem: f32) -> El {
    let mut message = String::new();
    let mut spans = Vec::new();
    for segment in preview {
        let start = message.len();
        message.push_str(&segment.text);
        if segment.marked {
            let mut span = rune::Span::new(start, message.len());
            span.bg = Some(blue().alpha(0.18));
            span.italic = segment.empty;
            if segment.empty {
                span.color = Some(dim());
            }
            spans.push(span);
        }
    }
    col()
        .key(format!("preview-{key}"))
        .w_full()
        .px(0.7 * rem)
        .py(0.5 * rem)
        .radius(0.375 * rem)
        .fill(panel())
        .child(
            text(message)
                .key(format!("command-{key}"))
                .color(foreground())
                .w_full()
                .wrap()
                .font(
                    TextStyle::new(0.875 * rem, 400.)
                        .mono()
                        .lh(0.875 * rem * layout::LINEHEIGHT
                            + if cfg!(target_os = "macos") { 0. } else { 1. }),
                )
                .spans(spans),
        )
}
