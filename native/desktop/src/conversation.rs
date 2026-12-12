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
        let mut content = col();
        if let Some(reply) = item.actions.as_ref().and_then(|a| a.context.as_ref()) {
            let room = m.buffer;
            let id = reply.to;
            let button = message::context(
                &reply.nick,
                &reply.snippet,
                self.rem(),
                reply.certainty == "addressed",
            )
            .key(format!("reply-context-{}", m.id))
            .role("button")
            .label(format!("{} {}", reply.nick, reply.snippet))
            .help(&reply.hint)
            .focusable(true)
            .press_on_return()
            .cursor(Cursor::Pointer)
            .hover(hover())
            .on_press(move |s: &mut Window, tx: &mut Tx| s.jump(room, id, tx));
            content = content.child(row().w_full().py(2.).child(button));
        }
        let action = m.kind == "action";
        if item.quote {
            let top = if item.lead {
                layout::MSGQUOTESTART * size
            } else {
                -1.
            };
            let radius = if item.lead { 2. } else { 0. };
            content = content.pl(layout::MSGQUOTEINDENT * self.rem()).child(
                el().key(format!("quote-{}", m.id))
                    .pin(Some(0.), Some(top), None, Some(-1.))
                    .w(layout::MSGQUOTEWIDTH)
                    .corners([radius, radius, 0., 0.])
                    .fill(foreground().alpha(layout::MSGQUOTERULE)),
            );
        }
        let ink = if action || m.kind == "notice" {
            mix(bg(), foreground(), layout::MSGDIM)
        } else if item.quote {
            foreground().alpha(layout::MSGQUOTEOPACITY)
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
        .w_full()
        .key(format!("text-{}", m.id));
        content = content.child(text);
        if let Some(card) = self.card(m, item, size) {
            content = content.child(card.mt(3.))
        }

        content
    }
    pub fn clear_reply(&mut self) {
        self.reply = None;
        self.prefix.clear();
        self.plan_id = None;
    }
    pub fn start_reply(&mut self, id: u64, tx: &mut Tx) {
        if let Some(target) = self.chat.draft_reply(id) {
            self.restore_reply(target, tx)
        }
    }
    pub fn restore_reply(&mut self, target: PendingReply, tx: &mut Tx) {
        self.reply = Some(target);
        self.set_quote(self.quote, tx);
        self.show(Screen::None, tx);
    }
    pub fn set_quote(&mut self, mode: QuoteMode, tx: &mut Tx) {
        let Some(target) = &self.reply else {
            return;
        };
        self.quote = mode;
        self.prefix.clear();
        self.ticket += 1;
        self.plan_id = Some(self.ticket);
        self.chat
            .request(self.ticket, Call::Reply(target.to, self.quote));
        tx.focus("composer", false);
    }
    pub fn edit_pending(&mut self, p: &blabbrr_core::Pending, tx: &mut Tx) {
        self.chat.discard(&p.tag);
        self.draft.replace_text(p.text.clone());
        self.clear_reply();
        self.quote = p.quote;
        if let Some(reply) = &p.reply {
            self.restore_reply(reply.clone(), tx)
        } else {
            tx.focus("composer", false);
        }
        self.chat.dismiss();
    }
    pub fn reset_completion(&mut self) {
        self.cycle = Value::Null;
        self.mentions = Default::default();
    }
    pub(super) fn complete(&mut self, nick: Option<&str>, tx: &mut Tx) -> bool {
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
        if self.screen == Screen::None && self.steer_mention(ev, tx) {
            return true;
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
            Key::Tab if self.draft.focused && ev.mods == rune::Mods::default() => {
                return self.complete(None, tx);
            }
            Key::Up | Key::Down if ev.mods.alt && self.draft.focused => {
                if let Some(id) = self
                    .chat
                    .reply_target(self.reply.as_ref().map(|r| r.to), ev.key == Key::Up)
                {
                    self.start_reply(id, tx)
                } else if ev.key == Key::Down {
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

fn readable(color: Color, background: bool) -> Color {
    let (low, high, chroma) = match (theme::is_light(), background) {
        (true, true) => (
            layout::MSGLIGHTLOW,
            layout::MSGLIGHTHIGH,
            layout::MSGLIGHTCHROMA,
        ),
        (false, true) => (
            layout::MSGDARKLOW,
            layout::MSGDARKHIGH,
            layout::MSGDARKCHROMA,
        ),
        (true, false) => (0., layout::MSGLIGHTINK, layout::MSGINKCHROMA),
        (false, false) => (layout::MSGDARKINK, 1., layout::MSGINKCHROMA),
    };
    let [l, a, b, alpha] = color.to_oklab();
    let scale = chroma / a.hypot(b).max(chroma);
    Color::from_oklab([l.clamp(low, high), a * scale, b * scale, alpha])
}

#[derive(Default)]
pub(super) struct Inline {
    pub body: String,
    pub spans: Vec<rune::Span>,
    pub links: Vec<rune::Link>,
    pub strikes: Vec<(usize, usize, Option<Color>)>,
}

pub(super) fn inline(
    pieces: &[blabbrr_core::Piece],
    links: &[String],
    author: Option<&str>,
    size: f32,
    ink: Color,
) -> Inline {
    let mut line = Inline::default();
    if let Some(name) = author {
        line.body.push_str(name);
        line.body.push(' ');
        line.spans
            .push(rune::Span::new(0, line.body.len()).weight(700.));
    }
    let plain = blabbrr_core::Look::default();
    for group in pieces.chunk_by(|a, b| a.link == b.link) {
        let start = line.body.len();
        let link = links.get(group[0].link as usize);
        for piece in group {
            let pos = line.body.len();
            line.body.push_str(&piece.text);
            let end = line.body.len();
            let look = piece.look.as_ref().unwrap_or(&plain);
            let mut span = rune::Span::new(pos, end);
            let fg = look.fg.as_deref().and_then(theme::parse);
            let background = look.bg.as_deref().and_then(theme::parse);
            if look.reverse && background.is_none() {
                span.color = Some(fg.unwrap_or_else(bg));
                span.bg = Some(foreground());
            } else {
                span.bg = background.map(|c| readable(c, true));
                span.color = fg
                    .map(|c| readable(c, false))
                    .or_else(|| link.map(|_| blue()));
            }
            if let Some(nick) = &piece.nick {
                span.color = Some(if nick.mine {
                    foreground()
                } else {
                    nick_color(&nick.name)
                });
            }
            span.italic = author.is_some() || look.italic;
            span.mono = look.mono;
            span.size = look.mono.then_some(layout::MSGMONO * size);
            span.weight = look.bold.then_some(700.);
            if link.is_some() {
                span.underline = Some(blue());
            } else if look.underline {
                span.underline = Some(span.color.unwrap_or(ink));
            }
            if look.strike {
                line.strikes.push((pos, end, span.color));
            }
            line.spans.push(span);
        }
        if let Some(url) = link {
            line.links
                .push(rune::Link::new(start..line.body.len(), url.as_str()));
        }
    }
    line
}

pub fn rich_text(
    pieces: &[blabbrr_core::Piece],
    links: &[String],
    author: Option<&str>,
    font: TextStyle,
    ink: Color,
) -> El {
    let line = inline(pieces, links, author, font.size, ink);
    let mut text = text(line.body)
        .font(font)
        .color(ink)
        .w_full()
        .wrap_anywhere()
        .selectable(true)
        .spans(line.spans)
        .strikes(line.strikes);
    for link in line.links {
        text = text.link(link);
    }
    text.on_link(|_: &mut Window, url, tx| {
        let _ = tx.open_url(url);
    })
}
