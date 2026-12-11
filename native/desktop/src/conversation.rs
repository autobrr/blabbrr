use super::*;

pub fn links(text: &str) -> impl Iterator<Item = (usize, &str)> {
    let mut pos = 0;
    text.split_whitespace().filter_map(move |word| {
        let url = word
            .trim_start_matches(['(', '<', '['])
            .trim_end_matches(['.', ',', '>', ')', ']', '!']);
        let offset = pos + text[pos..].find(url)?;
        pos = offset + url.len();
        (url.starts_with("https://") || url.starts_with("http://")).then_some((offset, url))
    })
}

fn activity(m: &Message) -> bool {
    matches!(m.kind.as_str(), "join" | "part" | "quit" | "nick" | "mode")
}

fn summary(messages: &[Message]) -> String {
    let mut parts = Vec::new();
    for (kind, verb) in [
        ("join", "joined"),
        ("part", "left"),
        ("nick", "changed nick"),
        ("mode", "mode change"),
    ] {
        let mut names = Vec::new();
        for m in messages
            .iter()
            .filter(|m| m.kind == kind || kind == "part" && m.kind == "quit")
        {
            if kind == "mode" || !names.contains(&m.nick.as_str()) {
                names.push(m.nick.as_str())
            }
        }
        if kind == "mode" && !names.is_empty() {
            parts.push(format!(
                "{} mode change{}",
                names.len(),
                if names.len() == 1 { "" } else { "s" }
            ));
            continue;
        }
        let label = match names.as_slice() {
            [] => continue,
            [one] => one.to_string(),
            [one, two] => format!("{one} and {two}"),
            [one, two, rest @ ..] => format!("{one}, {two} and {} more", rest.len()),
        };
        parts.push(format!("{label} {verb}"));
    }
    parts.join("; ")
}

impl Window {
    pub fn show_reply(&self, m: &Message) -> bool {
        m.reply.as_ref().is_some_and(|reply| {
            let pos = self.chat.lines.partition_point(|v| v.id < m.id);
            reply.body.is_some()
                || !self.chat.lines[..pos]
                    .iter()
                    .rev()
                    .filter(|v| !activity(v))
                    .take(3)
                    .any(|v| v.id == reply.to)
        })
    }
    pub fn same_run(&self, m: &Message) -> bool {
        let pos = self.chat.lines.partition_point(|v| v.id < m.id);
        if pos == 0 || m.kind != "message" || self.show_reply(m) {
            return false;
        }
        let prev = &self.chat.lines[pos - 1];
        let day =
            |ts| DateTime::from_timestamp_millis(ts).map(|d| d.with_timezone(&Local).date_naive());
        prev.kind == "message"
            && prev.nick == m.nick
            && prev.via == m.via
            && m.ts - prev.ts < 300000
            && day(m.ts) == day(prev.ts)
    }

    pub fn rebuild(&mut self) {
        let mode = string(&self.chat.preferences["statusMessages"]);
        let mut rows: Vec<(usize, usize)> = Vec::new();
        for (i, m) in self.chat.lines.iter().enumerate() {
            if activity(m) && Some(m.id) != self.chat.target && Some(m.id) != self.highlight {
                if mode == "hidden" {
                    continue;
                }
                if mode != "each"
                    && let Some((first, count)) = rows.last_mut()
                    && activity(&self.chat.lines[*first])
                {
                    *count += 1;
                    continue;
                }
            }
            rows.push((i, 1));
        }
        if self.rows != rows {
            self.rows = rows;
            self.version += 1
        }
    }
    pub fn render_row(&self, i: usize, compact: bool) -> El {
        let (first, count) = self.rows[i];
        let m = &self.chat.lines[first];
        let id = m.id;
        let date = |m: &Message| {
            DateTime::from_timestamp_millis(m.ts).map(|v| v.with_timezone(&Local).date_naive())
        };
        let mut r = col().w_full();
        if first > 0
            && date(&self.chat.lines[first - 1]) != date(m)
            && let Some(d) = date(m)
        {
            r = r.child(
                row()
                    .w_full()
                    .center()
                    .py(6.)
                    .child(hint(d.format("%A, %B %-d").to_string())),
            );
        }
        if let Some(marker) = self.unread_at
            && m.id > marker
            && (first == 0 || self.chat.lines[first - 1].id <= marker)
        {
            r = r.child(
                group()
                    .px(14.)
                    .py(4.)
                    .child(el().grow(1.).h(1.).fill(blue()))
                    .child(label("New messages", 12., 600., blue())),
            )
        }
        if activity(m) && self.chat.preferences["statusMessages"] != "each" {
            let expanded = self.expanded.contains(&id);
            r = r.child(
                row()
                    .w_full()
                    .pl(if compact { 10. } else { 222. })
                    .pr(14.)
                    .py(3.)
                    .child(
                        label(
                            format!(
                                "{}  {}",
                                if expanded { "⌄" } else { "▸" },
                                summary(&self.chat.lines[first..first + count])
                            ),
                            self.text_size(),
                            400.,
                            dim(),
                        )
                        .wrap()
                        .key(format!("group-{id}"))
                        .cursor(Cursor::Pointer)
                        .on_press(move |s: &mut Window| {
                            if !s.expanded.remove(&id) {
                                s.expanded.insert(id);
                            }
                            s.version += 1;
                        }),
                    ),
            );
            if !expanded {
                return r;
            }
        }
        for m in &self.chat.lines[first..first + count] {
            r = r.child(line(self, m, compact))
        }
        r
    }
    pub fn nick_label(&self, m: &Message) -> String {
        let role = match m.role.as_deref() {
            Some("op") => "@",
            Some("owner") => "~",
            Some("admin") => "&",
            Some("halfop") => "%",
            Some("voice") => "+",
            _ => "",
        };
        format!("{role}{}", m.nick)
    }
    pub fn message_text(&self, m: &Message, body: String, status: bool) -> El {
        let mut content = col().gap(3.);
        let room = m.buffer;
        let mut body = body;
        if let Some(reply) = &m.reply
            && self.show_reply(m)
        {
            let id = reply.to;
            content = content.child(
                label(
                    format!("↳ {}   {}", reply.nick, reply.snippet),
                    12.,
                    500.,
                    blue(),
                )
                .truncate()
                .cursor(Cursor::Pointer)
                .on_press(move |s: &mut Window, tx: &mut Tx| s.jump(room, id, tx)),
            );
            if let Some(text) = &reply.body {
                body = text.clone()
            }
        }
        let mut text = label(
            &body,
            self.text_size(),
            if m.kind == "action" { 550. } else { 400. },
            if status { dim() } else { foreground() },
        )
        .w_full()
        .wrap()
        .selectable(true);
        let mut pos = 0;
        let mut spans = Vec::new();
        for part in &m.style {
            let piece = string(&part["text"]);
            if !body[pos..].starts_with(piece) {
                break;
            }
            let end = pos + piece.len();
            let mut span = rune::Span::new(pos, end);
            span.color = theme::parse(string(&part["fg"]));
            span.bg = theme::parse(string(&part["bg"]));
            if part["reverse"] == true {
                (span.color, span.bg) = (
                    Some(span.bg.unwrap_or_else(bg)),
                    Some(span.color.unwrap_or_else(foreground)),
                )
            }
            span.italic = part["italic"] == true;
            span.mono = part["mono"] == true;
            if part["bold"] == true {
                span.weight = Some(700.)
            }
            if part["underline"] == true {
                span.underline = Some(span.color.unwrap_or_else(foreground))
            }
            if part["strike"] == true {
                text = text.strike(pos, end, span.color)
            }
            spans.push(span);
            pos = end;
        }
        for (start, url) in links(&body) {
            text = text.link(rune::Link::new(start..start + url.len(), url));
        }
        text = text
            .spans(spans)
            .on_link(move |s: &mut Window, url, tx| s.preview(room, url, tx));
        content = content.child(text);
        if let Some(card) = self.card(m) {
            content = content.child(card)
        }

        content
    }
    pub fn clear_reply(&mut self) {
        self.reply = None;
        self.quote.clear();
        self.prefix.clear();
        self.plan_id = None;
    }
    pub fn start_reply(&mut self, id: u64, quote: &str, tx: &mut Tx) {
        self.clear_reply();
        self.reply = Some(id);
        self.quote = quote.into();
        self.ticket += 1;
        self.plan_id = Some(self.ticket);
        self.chat
            .request(self.ticket, Call::Reply(id, quote.into()));
        self.show(Screen::None, tx);
    }
    pub fn edit_pending(&mut self, p: &blabbrr_core::Pending, tx: &mut Tx) {
        self.chat.discard(&p.tag);
        self.draft.replace_text(p.text.clone());
        self.clear_reply();
        if let Some(reply) = &p.reply {
            self.start_reply(reply.to, &p.quote, tx)
        }
        self.chat.dismiss();
    }
    fn candidates(&self, tab: bool) -> Vec<String> {
        let before = &self.draft.text[..self.draft.focus];
        let word = before.split_whitespace().next_back().unwrap_or_default();
        if word.is_empty() || before.ends_with(char::is_whitespace) {
            return Vec::new();
        }
        let prefix = word.trim_start_matches('@').to_lowercase();
        if word.starts_with('/') {
            return [
                "/join", "/part", "/me", "/query", "/msg", "/kick", "/kickban", "/ban", "/unban",
                "/quiet", "/unquiet", "/op", "/deop", "/voice", "/devoice", "/topic", "/mode",
                "/invite", "/quote",
            ]
            .into_iter()
            .filter(|v| v.starts_with(&prefix))
            .map(str::to_owned)
            .collect();
        }
        if !tab && !word.starts_with('@') {
            return Vec::new();
        }
        items(&self.members["members"])
            .iter()
            .map(|v| string(&v["nick"]))
            .filter(|v| v.to_lowercase().starts_with(&prefix))
            .map(str::to_owned)
            .collect()
    }
    fn complete(&mut self, nick: &str, tx: &mut Tx) {
        let pos = self.draft.focus;
        let before = &self.draft.text[..pos];
        let start = before
            .rfind(char::is_whitespace)
            .map_or(0, |i| i + before[i..].chars().next().unwrap().len_utf8());
        let suffix = if start == 0 && !nick.starts_with('/') {
            ": "
        } else {
            " "
        };
        let replacement = format!("{nick}{suffix}");
        self.draft.replace_text_recorded(format!(
            "{}{}{}",
            &before[..start],
            replacement,
            &self.draft.text[pos..]
        ));
        self.draft.focus = start + replacement.len();
        self.draft.anchor = self.draft.focus;
        tx.focus("composer", false);
    }
    pub fn composer_tools(&self) -> El {
        let mut body = col();
        if !self.chat.notice.is_empty() {
            body =
                body.child(group().child(hint(&self.chat.notice).grow(1.)).child(
                    action("dismiss", "Dismiss").on_press(|s: &mut Window| s.chat.dismiss()),
                ))
        }
        if let Some(id) = self.reply {
            let mut bar = group();
            if let Some(m) = self.chat.lines.iter().find(|m| m.id == id) {
                bar = bar.child(
                    label(format!("↳ {}   {}", m.nick, m.text), 13., 500., blue())
                        .grow(1.)
                        .min_w(0.)
                        .truncate(),
                );
            }
            let next = match self.quote.as_str() {
                "auto" => "always",
                "always" => "never",
                _ => "auto",
            };
            bar = bar
                .child(
                    action("quote", &format!("Quote · {}", self.quote))
                        .on_press(move |s: &mut Window, tx: &mut Tx| s.start_reply(id, next, tx)),
                )
                .child(action("cancel-reply", "Cancel").on_press(Window::clear_reply));
            body = body.child(bar);
            if !self.prefix.is_empty() {
                body = body.child(hint(&self.prefix))
            }
        }
        for (i, nick) in self.candidates(false).into_iter().take(4).enumerate() {
            body = body.child(
                action(&format!("complete-{i}"), &nick)
                    .on_press(move |s: &mut Window, tx: &mut Tx| s.complete(&nick, tx)),
            )
        }
        body
    }
    pub fn key(&mut self, ev: &KeyEvent, tx: &mut Tx) -> bool {
        if matches!(self.screen, Screen::Jump | Screen::Search) && self.search_key(ev, tx) {
            return true;
        }
        match ev.key {
            Key::Command('f') => {
                self.show(Screen::Search, tx);
                self.form.set("scope", "yes")
            }
            Key::Command('k') => self.show(Screen::Jump, tx),
            Key::Command(',') => self.show(Screen::Settings, tx),
            Key::Escape if self.screen != Screen::None => self.show(Screen::None, tx),
            Key::Escape if self.reply.is_some() => self.clear_reply(),
            _ if self.screen != Screen::None => return false,
            Key::Tab if self.draft.focused => {
                if let Some(nick) = self.candidates(true).first() {
                    self.complete(nick, tx)
                } else {
                    return false;
                }
            }
            Key::Up | Key::Down if ev.mods.alt => {
                let up = ev.key == Key::Up;
                let mut matches = self.chat.lines.iter().filter(|m| {
                    !activity(m)
                        && self
                            .reply
                            .is_none_or(|id| if up { m.id < id } else { m.id > id })
                });
                let target = if up {
                    matches.next_back()
                } else {
                    matches.next()
                };
                if let Some(m) = target {
                    self.start_reply(m.id, "auto", tx)
                } else {
                    self.clear_reply()
                }
            }
            Key::PageUp | Key::PageDown if ev.mods.cmd => {
                let rooms: Vec<_> = self
                    .chat
                    .channels
                    .iter()
                    .filter(|c| !c.closed && c.kind != "server")
                    .map(|c| c.id)
                    .collect();
                if let Some(i) = rooms
                    .iter()
                    .position(|room| Some(*room) == self.chat.active)
                {
                    let next = if ev.key == Key::PageUp {
                        i + rooms.len() - 1
                    } else {
                        i + 1
                    };
                    self.open(rooms[next % rooms.len()], tx);
                }
            }
            Key::PageUp => tx.scroll_page("timeline", -1),
            Key::PageDown => tx.scroll_page("timeline", 1),
            Key::End if ev.mods.cmd => self.latest(tx),
            _ => return false,
        }
        true
    }
}
