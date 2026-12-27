use super::*;
use blabbrr_core::{
    SojuBody, SojuCheck, SojuControl, SojuDraft, SojuField, SojuItem, SojuPanel, SojuPicker,
    SojuProgress, SojuRow, SojuSection, SojuWays,
};
use settings::{body_text, settings_button};
use setup::{disclosure, explanation};

const DRAFT: &str = "soju-";

impl Window {
    pub(crate) fn soju_panel(&self) -> Option<SojuPanel> {
        if self.form.data["progress"].is_boolean() {
            return self.chat.soju_progress();
        }
        self.chat
            .soju_panel(self.soju_draft().as_ref(), self.form.busy.is_some())
    }

    fn soju_draft(&self) -> Option<SojuDraft> {
        let draft = &self.form.data["draft"];
        Some(SojuDraft {
            source: draft["source"].as_str()?.to_owned(),
            offers: draft["offers"].clone(),
            fields: self
                .form
                .fields
                .iter()
                .filter(|(key, _)| key.starts_with(DRAFT))
                .map(|(key, edit)| (key.clone(), edit.text.clone()))
                .collect(),
        })
    }

    pub(crate) fn open_soju(&mut self, tx: &mut Tx) {
        if let Some(SojuPanel {
            body: SojuBody::Progress { starts: true, .. },
            ..
        }) = self.chat.soju_progress()
        {
            self.soju_progress(tx);
            return;
        }
        self.start_soju_login(tx);
    }

    fn start_soju_login(&mut self, tx: &mut Tx) {
        if let Some(SojuPanel {
            body: SojuBody::Login { tls: true, .. },
            ..
        }) = self.soju_panel()
            && !self.form.fields.contains_key("tls")
        {
            self.form.set("tls", "yes");
        }
        tx.focus("address", false);
    }

    fn soju_login(&self) -> SojuLogin {
        let form = &self.form;
        SojuLogin {
            address: form.get("address").to_owned(),
            username: form.get("username").to_owned(),
            password: form.get("password").to_owned(),
            tls: form.on("tls"),
        }
    }

    pub(super) fn submit_soju(&mut self, tx: &mut Tx) {
        if self.form.data["review"].is_object() {
            self.submit_direct(tx);
            return;
        }
        let Some(panel) = self.soju_panel() else {
            return;
        };
        if panel.disabled {
            return;
        }
        match panel.body {
            SojuBody::Login { fields, .. } => {
                for field in fields {
                    if let SojuField::Input(input) = field
                        && input.required
                        && self.form.get(&input.key).is_empty()
                    {
                        tx.focus(input.key.clone(), false);
                        tx.scroll_into_view(input.key);
                        return;
                    }
                }
                self.form.data = serde_json::json!({"asked": self.form.get("address").trim()});
                self.fetch(Call::Soju(self.soju_login()), Self::found_soju);
            }
            SojuBody::Picker(picker) => {
                if let Some(issue) = picker.issue {
                    if !issue.section.is_empty() {
                        self.form.set(&issue.section, "yes");
                    }
                    self.form.error = issue.reason;
                    tx.focus(issue.field.clone(), false);
                    tx.scroll_into_view(issue.field);
                    return;
                }
                let Some(draft) = self.soju_draft() else {
                    return;
                };
                self.fetch(
                    Call::SubmitSoju(self.soju_login(), draft),
                    |s, result, tx| {
                        if result["note"].is_string() {
                            s.finish(result, tx);
                        } else {
                            s.soju_progress(tx);
                        }
                    },
                );
            }
            SojuBody::Progress { .. } => self.show(Screen::None, tx),
        }
    }

    pub(super) fn soju_progress(&mut self, tx: &mut Tx) {
        self.form.error.clear();
        self.form.fields.remove("password");
        self.form.fields.retain(|key, _| !key.starts_with(DRAFT));
        self.form.data = serde_json::json!({"progress": true});
        tx.scroll_to_instant("drawer", 0., 0.);
        tx.focus("close-progress", false);
    }

    fn found_soju(&mut self, mut data: Value, tx: &mut Tx) {
        let Ok(draft) = serde_json::from_value::<SojuDraft>(data["draft"].take()) else {
            self.form.error = "Could not read the soju networks.".into();
            return;
        };
        if let Some(password) = self.form.fields.get_mut("password") {
            password.set_revealed(false);
        }
        self.form.fields.retain(|key, _| !key.starts_with(DRAFT));
        for (key, value) in draft.fields {
            self.form.set(&key, value);
        }
        self.form.data =
            serde_json::json!({"draft": {"source": draft.source, "offers": draft.offers}});
        tx.scroll_to_instant("drawer", 0., 0.);
        if let Some(SojuPanel {
            body: SojuBody::Picker(picker),
            ..
        }) = self.soju_panel()
        {
            let first = picker
                .rows
                .into_iter()
                .find(|row| row.choice && row.selectable);
            tx.focus(first.map_or("back".into(), |row| row.key), false);
        }
    }

    fn another_login(&mut self, tx: &mut Tx) {
        self.form.data = Value::Null;
        self.form.error.clear();
        self.form.fields.remove("password");
        self.form.fields.retain(|key, _| !key.starts_with(DRAFT));
        tx.scroll_to_instant("drawer", 0., 0.);
        self.start_soju_login(tx);
    }

    pub(super) fn edited_soju(&mut self) {
        self.form.error.clear();
        if let Some(asked) = self.form.data["asked"].as_str()
            && asked != self.form.get("address").trim()
        {
            self.form.data = Value::Null;
            self.form.fields.remove("password");
        }
    }

    fn set_soju(&mut self, key: &str, value: &str) {
        self.form.error.clear();
        self.form.set(key, value);
    }

    pub(crate) fn soju_drawer(&self, drawer: El, small: bool) -> El {
        if self.form.data["review"].is_object() {
            return self.direct_drawer(drawer, small);
        }
        let Some(panel) = self.soju_panel() else {
            return drawer.child(chrome::close());
        };
        let rem = self.rem();
        let drawer = self.network_header(
            drawer.label(&panel.title),
            "soju-header",
            &panel.title,
            small,
            Some(&panel.back),
        );
        let mut body = stack().key("drawer-top").padding(rem).gap(0.75 * rem);
        if let SojuBody::Progress { summary, .. } = &panel.body
            && !summary.is_empty()
        {
            body = body.child(
                body_text(summary, 0.875 * rem, 650., foreground())
                    .key("soju-summary")
                    .role("status")
                    .w_full()
                    .wrap(),
            );
        }
        if !panel.hint.is_empty() {
            let ink = if panel.failed { danger_ink() } else { dim() };
            body = body.child(note("soju-hint", &panel.hint, ink, rem));
        }
        let busy = self.form.busy.is_some();
        let key = match panel.body {
            SojuBody::Login { fields, .. } => {
                for field in fields {
                    body = body.child(match field {
                        SojuField::Input(input) => self.setup_input(input, small, busy),
                        SojuField::Check { key, label } => self
                            .form_check(&key, &label, self.form.on(&key))
                            .disabled(busy)
                            .on_press(move |s: &mut Window| {
                                s.form.error.clear();
                                s.form.flip(&key);
                            }),
                    });
                }
                "discover"
            }
            SojuBody::Picker(picker) => {
                let SojuPicker {
                    rows,
                    list,
                    another,
                    ways,
                    history,
                    history_note,
                    password_hint,
                    ..
                } = *picker;
                if let Some(ways) = ways {
                    let hint = note(&format!("hint-{}", ways.key), &ways.hint, dim(), rem);
                    body = body.child(soju_ways(ways, busy, rem)).child(hint);
                }
                if let Some(history) = history {
                    body = body.child(self.soju_check(history, busy));
                }
                if !history_note.is_empty() {
                    body = body.child(note("soju-history-note", &history_note, dim(), rem));
                }
                if !password_hint.is_empty() {
                    body = body.child(note("soju-password-hint", &password_hint, dim(), rem));
                }
                if !rows.is_empty() {
                    let rows = rows.into_iter().map(|row| self.soju_row(row, small, busy));
                    body = body.child(listed(&list, rows, rem));
                }
                if !another.is_empty() {
                    body = body.child(another_link(&another, busy, rem));
                }
                "import"
            }
            SojuBody::Progress {
                list,
                rows,
                another,
                ..
            } => {
                let rows = rows.iter().map(|job| soju_job(job, busy, rem));
                body = body
                    .child(listed(&list, rows, rem))
                    .child(another_link(&another, busy, rem));
                "close-progress"
            }
        };
        let submit = settings_button(key, &panel.action, true, rem)
            .disabled(panel.disabled)
            .on_press(Self::submit_soju);
        self.network_form(drawer, body, submit, "soju", small)
    }

    fn soju_check(&self, check: SojuCheck, busy: bool) -> El {
        let rem = self.rem();
        let SojuCheck {
            key,
            label,
            hint,
            checked,
        } = check;
        let mut choice = col().w_full().gap(0.4 * rem);
        let mut mark = self.form_check(&key, &label, checked).disabled(busy);
        if !hint.is_empty() {
            mark = mark.description(&hint);
        }
        let target = key.clone();
        choice =
            choice.child(mark.on_press(move |s: &mut Window| {
                s.set_soju(&target, if checked { "" } else { "yes" })
            }));
        if !hint.is_empty() {
            let hint = explanation(&hint, 0.7 * rem).key(format!("hint-{key}"));
            choice = choice.child(under_check(hint, rem));
        }
        if key.ends_with("-trust") {
            choice = choice.pb(0.5 * rem);
        }
        choice
    }

    fn soju_control(&self, item: SojuItem, small: bool, busy: bool) -> El {
        let rem = self.rem();
        let control = match item.control {
            SojuControl::Input(input) => self.setup_input(input, small, busy),
            SojuControl::Check(check) => self.soju_check(check, busy),
            SojuControl::Hint { key, text } => note(&key, &text, dim(), rem),
            SojuControl::Certificate { key, text } => {
                certificate_notice(&text, rem, 0.875 * rem, dim()).key(key)
            }
        };
        if item.nested {
            under_check(control, rem)
        } else {
            control
        }
    }

    fn soju_section(&self, section: SojuSection, network: &str, small: bool, busy: bool) -> El {
        let rem = self.rem();
        let SojuSection {
            key,
            label,
            open,
            controls,
        } = section;
        let target = key.clone();
        let summary = disclosure(&key, &label, open, rem)
            .label(format!("{label} · {network}"))
            .cursor(Cursor::Pointer)
            .on_press(move |s: &mut Window| s.set_soju(&target, if open { "" } else { "yes" }));
        let mut body = stack()
            .w_full()
            .gap(0.75 * rem)
            .child(row().w_full().child(summary));
        if open {
            for control in controls {
                body = body.child(self.soju_control(control, small, busy));
            }
        }
        body
    }

    fn soju_row(&self, network: SojuRow, small: bool, busy: bool) -> El {
        let rem = self.rem();
        let SojuRow {
            key, name, checked, ..
        } = network;
        let mut info = col()
            .grow(1.)
            .min_w(0.)
            .gap(0.1 * rem)
            .child(body_text(&name, 0.9375 * rem, 650., foreground()).wrap());
        for (part, text) in [
            ("detail", &network.detail),
            ("status", &network.status),
            ("note", &network.note),
        ] {
            if !text.is_empty() {
                info = info.child(
                    body_text(text, 0.8125 * rem, 400., dim())
                        .key(format!("{part}-{key}"))
                        .wrap(),
                );
            }
        }
        let mut choice = row().w_full().px(0.8 * rem).py(0.7 * rem).gap(0.75 * rem);
        if network.choice {
            let disabled = busy || !network.selectable;
            let mark = self.check_mark(checked).key(format!("check-{key}"));
            let target = key.clone();
            choice = choice
                .key(key.clone())
                .role("checkbox")
                .label(&name)
                .checked(checked)
                .disabled(disabled)
                .focusable(!disabled)
                .cursor(if disabled {
                    Cursor::Default
                } else {
                    Cursor::Pointer
                })
                .child(
                    col()
                        .pt((0.9375 * layout::LINEHEIGHT - 1.) * rem / 2.)
                        .child(mark),
                )
                .on_press(move |s: &mut Window| {
                    s.set_soju(&target, if checked { "" } else { "yes" })
                });
        }
        let mut item = col().w_full().child(choice.child(info));
        let mut links = Vec::new();
        if !network.get.is_empty() {
            links.push(old_messages_link(
                network.network,
                &network.get,
                &name,
                busy,
                rem,
            ));
        }
        if let Some(review) = network.review {
            let title = name.clone();
            links.push(
                editor::edit_link(
                    &format!("move-soju-{}", review.id),
                    &review.label,
                    false,
                    rem,
                )
                .label(format!("{} · {name}", review.label))
                .disabled(busy)
                .on_press(move |s: &mut Window| {
                    s.fetch(
                        Call::ReviewSoju(s.soju_login(), review.id.clone(), title.clone()),
                        Self::review_direct,
                    );
                }),
            );
        }
        if !links.is_empty() {
            item = item.child(
                group()
                    .w_full()
                    .pl(2.55 * rem)
                    .pr(0.8 * rem)
                    .pb(0.7 * rem)
                    .gap(1.25 * rem)
                    .flex_wrap()
                    .children(links),
            );
        }
        if network.controls.is_empty() && network.sections.is_empty() {
            return item;
        }
        let mut details = stack()
            .key(format!("setup-{key}"))
            .role("group")
            .label(&name)
            .w_full()
            .gap(0.75 * rem)
            .px(0.8 * rem)
            .pt(0.1 * rem)
            .pb(0.8 * rem);
        for control in network.controls {
            details = details.child(self.soju_control(control, small, busy));
        }
        for section in network.sections {
            details = details.child(self.soju_section(section, &name, small, busy));
        }
        item.child(details)
    }
}

fn under_check(child: El, rem: f32) -> El {
    col().w_full().pl(1.5 * rem).child(child)
}

fn note(key: &str, value: &str, ink: Color, rem: f32) -> El {
    body_text(value, 0.875 * rem, 400., ink)
        .key(key.to_owned())
        .w_full()
        .wrap()
}

fn listed(name: &str, rows: impl Iterator<Item = El>, rem: f32) -> El {
    let mut list = col()
        .key("soju-list")
        .role("list")
        .label(name)
        .w_full()
        .padding(1.)
        .border(1., edge())
        .radius(0.375 * rem);
    for (i, row) in rows.enumerate() {
        if i > 0 {
            list = list.child(el().w_full().h(1.).fill(edge()));
        }
        list = list.child(row);
    }
    list
}

fn another_link(name: &str, busy: bool, rem: f32) -> El {
    group().key("soju-back").child(
        editor::edit_link("another-login", name, false, rem)
            .disabled(busy)
            .on_press(Window::another_login),
    )
}

fn soju_ways(ways: SojuWays, busy: bool, rem: f32) -> El {
    let SojuWays {
        key,
        label,
        hint,
        choices,
    } = ways;
    let count = choices.len();
    let mut options = chrome::radios(&key, &label)
        .description(&hint)
        .w_full()
        .h(9. * layout::SPACING * rem);
    for (i, way) in choices.into_iter().enumerate() {
        let target = key.clone();
        options = options.child(
            chrome::Segment::Preference
                .render(
                    &format!("{key}-{}", way.value),
                    &way.label,
                    way.checked,
                    rem,
                    i,
                    count,
                )
                .disabled(busy)
                .on_press(move |s: &mut Window| s.set_soju(&target, &way.value)),
        );
    }
    options
}

fn old_messages_link(id: u64, label: &str, name: &str, busy: bool, rem: f32) -> El {
    editor::edit_link(&format!("old-messages-{id}"), label, false, rem)
        .label(format!("{label} · {name}"))
        .disabled(busy)
        .on_press(move |s: &mut Window| {
            s.fetch(Call::OldMessages(id), |s, _, tx| s.soju_progress(tx))
        })
}

fn soju_job(job: &SojuProgress, busy: bool, rem: f32) -> El {
    let id = job.network;
    let ink = if job.trouble { danger_ink() } else { dim() };
    let mut row = col()
        .key(format!("job-{id}"))
        .w_full()
        .px(0.8 * rem)
        .py(0.7 * rem)
        .gap(0.1 * rem)
        .child(body_text(&job.name, 0.9375 * rem, 650., foreground()).wrap())
        .child(
            body_text(&job.detail, 0.8125 * rem, 400., ink)
                .key(format!("job-detail-{id}"))
                .wrap(),
        );
    for (i, line) in job.notes.iter().enumerate() {
        row = row.child(
            body_text(line, 0.8125 * rem, 400., dim())
                .key(format!("job-note-{id}-{i}"))
                .wrap(),
        );
    }
    let row = col().w_full().child(row);
    if job.retry.is_empty() {
        return row;
    }
    let link = if job.moves {
        editor::edit_link(&format!("retry-move-{id}"), &job.retry, false, rem)
            .label(format!("{} · {}", job.retry, job.name))
            .disabled(busy)
            .on_press(move |s: &mut Window| s.fetch(Call::RetrySoju(id), Window::found_soju))
    } else {
        old_messages_link(id, &job.retry, &job.name, busy, rem)
    };
    let mut links = Vec::new();
    if !job.get.is_empty() {
        links.push(old_messages_link(id, &job.get, &job.name, busy, rem));
    }
    links.push(link);
    row.child(
        group()
            .px(0.8 * rem)
            .pb(0.7 * rem)
            .gap(1.25 * rem)
            .flex_wrap()
            .children(links),
    )
}
