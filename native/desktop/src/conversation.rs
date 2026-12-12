use super::*;

impl Window {
    pub fn render_row(&self, i: usize, compact: bool) -> El {
        let item = &self.chat.rows[i];
        let first = item.first;
        let m = &self.chat.lines[first];
        let id = m.id;
        let date = |m: &Message| {
            DateTime::from_timestamp_millis(m.ts).map(|v| v.with_timezone(&Local).date_naive())
        };
        let room = m.buffer;
        let mut r = col()
            .w_full()
            .on_layout_tx(move |s: &mut Window, [_, y, _, height], tx| {
                let offset = y - s.timeline_top;
                if offset <= 1. && offset + height > 1. {
                    s.anchors.insert(room, (id, offset));
                }
                tx.live_only();
            });
        if item.day
            && let Some(d) = date(m)
        {
            r = r.child(
                row().w_full().center().py(6.).child(hint(
                    item.day_label
                        .clone()
                        .unwrap_or_else(|| d.format("%A, %B %-d").to_string()),
                )),
            );
        }
        if item.unread {
            r = r.child(
                group()
                    .px(14.)
                    .py(4.)
                    .child(el().grow(1.).h(1.).fill(blue()))
                    .child(label("New since you were last here", 12., 600., blue())),
            )
        }
        if let Some(summary) = &item.summary {
            let expanded = self.expanded.contains(&id);
            r = r.child(
                row()
                    .w_full()
                    .pl(if compact { 12. } else { self.indent() })
                    .pr(14.)
                    .py(3.)
                    .child(
                        label(
                            format!("{}  {}", if expanded { "⌄" } else { "▸" }, summary),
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
        if item.status.is_empty() {
            return r.child(line(self, m, item, compact));
        }
        for status in &item.status {
            r = r.child(
                label(status, self.text_size(), 400., dim())
                    .pl(if compact { 12. } else { self.indent() })
                    .pr(14.)
                    .py(3.)
                    .wrap()
                    .selectable(true),
            );
        }
        r
    }
    pub fn message_text(&self, m: &Message, item: &blabbrr_core::Row, size: f32) -> El {
        let mut content = col().gap(3.);
        let room = m.buffer;
        if let Some(reply) = &m.reply
            && item.show_reply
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
        }
        let action = m.kind == "action";
        let ink = if item.quote || action || m.kind == "notice" {
            dim()
        } else {
            foreground()
        };
        let text = rich_text(
            &item.pieces,
            &item.links,
            action.then_some(item.author.as_str()),
            TextStyle::new(size, 400.).lh((size * layout::LINEHEIGHT).round()),
            ink,
        )
        .key(format!("text-{}", m.id));
        content = content.child(text);
        if let Some(card) = self.card(m, item, size) {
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
    pub fn reset_completion(&mut self) {
        self.cycle = Value::Null;
        self.pointed = 0;
        self.dismissed = None;
    }
    fn candidates(&self) -> Vec<String> {
        if !self.draft.focused || self.dismissed.as_ref() == Some(&self.draft.text) {
            return Vec::new();
        }
        self.chat.mentions(&self.draft.text, self.draft.focus)
    }
    fn complete(&mut self, nick: Option<&str>, tx: &mut Tx) -> bool {
        let Some(next) = self
            .chat
            .complete(&self.draft.text, self.draft.focus, nick, &self.cycle)
        else {
            return false;
        };
        self.reset_completion();
        self.cycle = next.cycle;
        self.draft.replace_text_recorded(next.text);
        self.draft.focus = next.before.len();
        self.draft.anchor = self.draft.focus;
        tx.focus("composer", false);
        true
    }
    pub fn composer_tools(&self) -> El {
        let mut body = col();
        if let Some(bar) = self.preview_notice() {
            body = body.child(bar)
        }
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
        let matches = self.candidates();
        if !matches.is_empty() {
            let mut menu = col()
                .key("suggestions")
                .w_full()
                .max_h(192.)
                .scroll(ScrollSpec::default());
            for (i, nick) in matches.into_iter().enumerate() {
                menu = menu.child(
                    row()
                        .key(format!("complete-{i}"))
                        .w_full()
                        .px(10.)
                        .h(32.)
                        .center_y()
                        .radius(6.)
                        .fill(if i == self.pointed { tint() } else { bg() })
                        .hover(hover())
                        .cursor(Cursor::Pointer)
                        .child(label(&nick, 15., 600., nick_color(&nick)))
                        .on_press(move |s: &mut Window, tx: &mut Tx| {
                            s.complete(Some(&nick), tx);
                        }),
                );
            }
            body = body.child(menu);
        }
        body
    }
    pub fn key(&mut self, ev: &KeyEvent, tx: &mut Tx, width: f32) -> bool {
        if self.overlay.is_some() {
            return false;
        }
        if self.screen == Screen::Add && self.tracker_key(ev, tx) {
            return true;
        }
        if self.screen == Screen::Themes && self.appearance_key(ev, tx) {
            return true;
        }
        if self.screen == Screen::Jump && self.palette_key(ev, tx, width) {
            return true;
        }
        if self.screen == Screen::Search && self.search_key(ev, tx) {
            return true;
        }
        if self.screen == Screen::None
            && !ev.mods.alt
            && matches!(
                ev.key,
                Key::Up | Key::Down | Key::Escape | Key::Enter | Key::Tab
            )
        {
            let list = self.candidates();
            if !list.is_empty() {
                let n = list.len();
                match ev.key {
                    Key::Up | Key::Down => {
                        self.pointed =
                            (self.pointed + if ev.key == Key::Down { 1 } else { n - 1 }) % n;
                        tx.scroll_into_view(format!("complete-{}", self.pointed));
                    }
                    Key::Escape => self.dismissed = Some(self.draft.text.clone()),
                    _ => return self.complete(Some(&list[self.pointed.min(n - 1)]), tx),
                }
                return true;
            }
        }
        match ev.key {
            Key::Command('f') if self.screen != Screen::Search => self.show(Screen::Search, tx),
            Key::Command('k') => self.show(
                if self.screen == Screen::Jump {
                    Screen::None
                } else {
                    Screen::Jump
                },
                tx,
            ),
            Key::Command(',') => self.show(
                if self.screen == Screen::Settings {
                    Screen::None
                } else {
                    Screen::Settings
                },
                tx,
            ),
            Key::Escape if self.screen != Screen::None => self.show(Screen::None, tx),
            Key::Escape if self.reply.is_some() => self.clear_reply(),
            _ if self.screen != Screen::None => return false,
            Key::Tab if self.draft.focused && !ev.mods.shift => return self.complete(None, tx),
            Key::Up | Key::Down if ev.mods.alt && self.draft.focused => {
                if let Some(id) = self.chat.reply_target(self.reply, ev.key == Key::Up) {
                    self.start_reply(id, "auto", tx)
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

pub fn rich_text(
    pieces: &[blabbrr_core::Piece],
    links: &[String],
    author: Option<&str>,
    font: TextStyle,
    ink: Color,
) -> El {
    let mut body = author.map(|name| format!("{name} ")).unwrap_or_default();
    let mut pos = body.len();
    let mut spans = Vec::new();
    if author.is_some() {
        let mut name = rune::Span::new(0, pos);
        name.weight = Some(700.);
        spans.push(name);
    }
    body.extend(pieces.iter().map(|p| p.text.as_str()));
    let mut text = text(body)
        .font(font)
        .color(ink)
        .w_full()
        .wrap()
        .selectable(true);
    for piece in pieces {
        let part = &piece.look;
        let end = pos + piece.text.len();
        if let Some(link) = links.get(piece.link as usize) {
            text = text.link(rune::Link::new(pos..end, link.as_str()))
        }
        let mut span = rune::Span::new(pos, end);
        span.color = theme::parse(string(&part["fg"]));
        if let Some(nick) = piece.nick["name"].as_str() {
            span.color = Some(if piece.nick["self"] == true {
                foreground()
            } else {
                nick_color(nick)
            });
            span.weight = Some(600.);
        }
        span.bg = theme::parse(string(&part["bg"]));
        if part["reverse"] == true {
            (span.color, span.bg) = (
                Some(span.bg.unwrap_or_else(bg)),
                Some(span.color.unwrap_or_else(foreground)),
            )
        }
        span.italic = author.is_some() || part["italic"] == true;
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
    text.spans(spans).on_link(|_: &mut Window, url, tx| {
        let _ = tx.open_url(url);
    })
}
