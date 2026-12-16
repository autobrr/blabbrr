use super::*;
use blabbrr_core::TextLink;

pub(super) fn body_ink(m: &Message, quote: bool) -> Color {
    if m.kind == "action" || m.kind == "notice" {
        message_ink()
    } else if quote {
        foreground().alpha(layout::MSGQUOTEOPACITY)
    } else {
        foreground()
    }
}

impl Window {
    pub fn render_row(&self, i: usize, compact: bool) -> El {
        let item = &self.chat.rows[i];
        let first = item.first;
        let m = &self.chat.lines[first];
        let id = m.id;
        let room = m.buffer;
        let version = (
            self.session,
            self.chat.row_version(),
            i,
            compact,
            style_key(self.rem()),
            self.copied.contains_key(&id),
            self.expanded.contains(&id),
            self.chat.jumps.unread.as_ref().map(|jump| jump.id),
            (!item.links.is_empty()).then(|| {
                (
                    self.version,
                    self.chat.channel().is_some_and(|c| c.previews_shown),
                )
            }),
        );
        rune::memo(format!("msg-{id}"), version, || {
            let r = col()
                .w_full()
                .on_layout_tx(move |s: &mut Window, [_, y, _, height], tx| {
                    let offset = y - s.timeline_top;
                    if (i == 0 || offset <= 1.) && offset + height > 1. {
                        s.anchors.insert(room, (id, offset));
                    }
                    tx.live_only();
                });
            let r = self.dividers(r, item, m);
            r.child(match &item.activity {
                Some(activity) => self.activity(m, activity, compact),
                None => line(self, m, item, compact),
            })
        })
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
                Some(&reply.certainty),
            )
            .key(format!("reply-context-{}", m.id))
            .label(format!("{} {}", reply.nick, reply.snippet))
            .help(&reply.hint);
            let button = if reply.unavailable {
                button
            } else {
                button
                    .role("button")
                    .focusable(true)
                    .cursor(Cursor::Pointer)
                    .hover_group_pointer()
                    .hover_fill(foreground().alpha(layout::HOVERALPHA))
                    .press_fill(foreground().alpha(layout::PRESSALPHA))
                    .on_press(move |s: &mut Window, tx: &mut Tx| s.jump(room, id, tx))
            };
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
        let ink = body_ink(m, item.quote);
        let text = self
            .rich_text(
                LinkSource::Message(m.id),
                &item.pieces,
                &item.links,
                Lead {
                    author: action.then_some((&m.nick, item.mark.as_ref())),
                    tag: item.secrecy.as_ref(),
                },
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
        if self.reply.take().is_some() {
            self.chat.edited();
        }
        self.prefix.clear();
        self.plan_id = None;
    }
    pub fn start_reply(&mut self, id: u64, tx: &mut Tx) {
        if let Some(target) = self.chat.draft_reply(id) {
            self.chat.edited();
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
        if self.quote != mode {
            self.chat.edited();
            self.quote = mode;
        }
        self.prefix.clear();
        self.ticket += 1;
        self.plan_id = Some(self.ticket);
        self.chat
            .request(self.ticket, Call::Reply(target.to, self.quote));
        tx.focus("composer", false);
    }
    pub fn edit_pending(&mut self, p: &blabbrr_core::Pending, tx: &mut Tx) {
        self.chat.discard(&p.tag);
        self.chat.edited();
        self.draft.replace_text(p.text.clone());
        self.clear_reply();
        self.quote = p.quote;
        if let Some(reply) = &p.reply {
            self.restore_reply(reply.clone(), tx)
        } else {
            tx.focus("composer", false);
        }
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
        self.chat.edited();
        self.draft.replace_text_recorded(next.text);
        self.draft.focus = next.before.len();
        self.draft.anchor = self.draft.focus;
        tx.focus("composer", false);
        true
    }
    pub(super) fn panel_shortcut(&mut self, ev: &KeyEvent, tx: &mut Tx) -> bool {
        if self.chat.auth != Auth::Open || self.overlay.is_some() {
            return false;
        }
        if self.chat.full_window
            && tx.focused().is_none()
            && !ev.mods.cmd
            && matches!(ev.key, Key::PageUp | Key::PageDown)
        {
            return self.key(ev, tx);
        }
        if self.screen == Screen::None
            && ev.mods.alt
            && ev.mods.shift
            && !ev.mods.ctrl
            && !ev.mods.logo
            && matches!(ev.key, Key::Up | Key::Down)
        {
            self.move_unread(ev.key == Key::Up, tx);
            return true;
        }
        let Key::Command(key) = ev.key else {
            return false;
        };
        if ev.mods.alt || (ev.mods.shift && key != layout::SHORTCUTS_KEY) {
            return false;
        }
        let target = match key.to_ascii_uppercase() {
            layout::JUMP_KEY => Screen::Jump,
            layout::SHORTCUTS_KEY => Screen::Shortcuts,
            layout::SEARCH_KEY if self.screen != Screen::Search => Screen::Search,
            layout::SETTINGS_KEY => Screen::Settings,
            _ => return false,
        };
        self.show(
            if self.screen == target {
                Screen::None
            } else {
                target
            },
            tx,
        );
        true
    }

    pub fn key(&mut self, ev: &KeyEvent, tx: &mut Tx) -> bool {
        if self.overlay.is_some() {
            return false;
        }
        match ev.key {
            Key::Escape if self.screen == Screen::Add && self.form.tracker.take().is_some() => {}
            Key::Escape if self.screen != Screen::None => self.show(Screen::None, tx),
            _ if self.screen != Screen::None => return false,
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
            Key::PageUp | Key::PageDown => {
                let older = ev.key == Key::PageUp;
                self.paging.scroll(&mut self.chat, older);
                tx.scroll_page("timeline", if older { -1 } else { 1 });
            }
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

#[derive(Default, Clone, Copy)]
pub(super) struct Lead<'a> {
    pub author: Option<(&'a str, Option<&'a RoleMark>)>,
    pub tag: Option<&'a blabbrr_core::SecrecyTag>,
}

#[derive(Default)]
pub(super) struct Inline {
    pub body: String,
    pub spans: Vec<rune::Span>,
    pub links: Vec<Anchor>,
    pub strikes: Vec<(usize, usize, Option<Color>)>,
    pub tag: std::ops::Range<usize>,
    pub lead: usize,
}

pub(super) fn inline(
    tag: Option<&str>,
    pieces: &[blabbrr_core::Piece],
    links: &[TextLink],
    author: Option<(&str, Option<&RoleMark>)>,
    size: f32,
    ink: Color,
) -> Inline {
    let mut line = Inline::default();
    if let Some(tag) = tag {
        line.body.push('\u{a0}');
        line.tag = line.body.len()..line.body.len() + tag.len();
        line.body.push_str(tag);
        let mut span = rune::Span::new(line.tag.start, line.tag.end)
            .weight(500.)
            .color(dim());
        span.size = Some(layout::MSGTAG * size);
        span.bg = Some(muted());
        span.bg_pad = 4.;
        line.spans.push(span);
        line.body.push_str("  ");
        line.lead = line.body.len();
    }
    if let Some((name, mark)) = author {
        if let Some(mark) = mark {
            let start = line.body.len();
            line.body.push_str(&mark.symbol);
            line.spans.push(
                rune::Span::new(start, line.body.len())
                    .weight(650.)
                    .color(role_ink(mark)),
            );
        }
        let start = line.body.len();
        line.body.push_str(name);
        line.body.push(' ');
        line.spans
            .push(rune::Span::new(start, line.body.len()).weight(700.));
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
            span.italic = author.is_some() || look.italic;
            span.mono = look.mono;
            span.size = look.mono.then_some(layout::MSGMONO * size);
            span.weight = look.bold.then_some(700.);
            if matches!(link, Some(TextLink::Channel { .. })) {
                span.weight.get_or_insert(layout::MSGCHANNELWEIGHT);
                if span.bg.is_none() {
                    span.bg = Some(blue().alpha(layout::MSGCHANNELALPHA));
                    span.bg_pad = layout::MSGCHANNELPAD;
                }
            } else if link.is_some() && span.bg.is_none() {
                span.bg = Some(Color::TRANSPARENT);
                span.bg_pad = 4.;
            }
            if look.underline {
                span.underline = Some(span.color.unwrap_or(ink));
            }
            if look.strike {
                line.strikes
                    .push((pos, end, Some(span.color.unwrap_or(ink))));
            }
            if let Some(nick) = &piece.nick {
                span.color = Some(if nick.mine {
                    foreground()
                } else {
                    nick_color(&nick.name)
                });
            }
            line.spans.push(span);
        }
        if link.is_some() {
            line.links.push(Anchor {
                index: group[0].link as usize,
                bytes: start..line.body.len(),
            });
        }
    }
    line
}

#[derive(Clone, Copy, PartialEq)]
pub(super) enum LinkSource {
    Message(u64),
    Topic,
    Setup,
    Card(u64),
}

pub(super) struct Anchor {
    index: usize,
    bytes: std::ops::Range<usize>,
}

impl Anchor {
    pub(super) fn line(&self, font: TextStyle, hovered: bool) -> rune::TextDecoration {
        let thickness = if hovered {
            layout::MSGLINKHOVER
        } else {
            layout::MSGLINKTHICKNESS
        };
        underline(
            self.bytes.clone(),
            font,
            layout::MSGLINKOFFSET,
            thickness,
            blue(),
        )
    }
}

impl Window {
    pub(super) fn focus_link(
        &self,
        link: rune::Link,
        source: LinkSource,
        index: usize,
    ) -> rune::Link {
        let paint = rune::LinkPaint::new().ring(ring(), 2.);
        let link = link.focused(paint);
        if self.focused_link == Some((source, index)) {
            link.hover(paint)
        } else {
            link
        }
    }

    pub(super) fn link_keys(text: El, source: LinkSource, scroller: &'static str) -> El {
        text.on_key_preview(move |_: &mut Window, ev, tx| link_space(scroller, ev, tx))
            .on_link_focus(move |s: &mut Window, id, _, tx| {
                let next = id
                    .filter(|_| tx.focus_visible())
                    .and_then(|id| id.parse().ok())
                    .map(|i| (source, i));
                if s.focused_link != next {
                    s.focused_link = next;
                    s.version += 1;
                }
            })
    }

    pub(super) fn hover_link(&mut self, source: LinkSource, index: Option<usize>) {
        if index.is_none() && self.hovered_link.is_none_or(|(old, _)| old != source) {
            return;
        }
        let next = index.map(|i| (source, i));
        if self.hovered_link != next {
            self.hovered_link = next;
            self.version += 1;
        }
    }

    pub(super) fn rich_text(
        &self,
        source: LinkSource,
        pieces: &[blabbrr_core::Piece],
        links: &[TextLink],
        lead: Lead<'_>,
        font: TextStyle,
        ink: Color,
    ) -> El {
        let Lead { author, tag } = lead;
        let label = tag.map(|tag| tag.label.as_str());
        let line = inline(label, pieces, links, author, font.size, ink);
        let mut text = text(line.body)
            .font(font)
            .color(ink)
            .w_full()
            .wrap_anywhere()
            .selectable_text(true);
        if let Some(tag) = tag {
            text = text
                .text_help(line.tag.clone(), &tag.hint)
                .uncopied(0..line.lead)
                .a11y_replace(0..line.lead, format!("{} ", tag.label));
        }
        if let Some((_, Some(mark))) = author {
            text = text.text_help(line.lead..line.lead + mark.symbol.len(), &mark.title);
        }
        text = text.spans(line.spans).strikes(line.strikes);
        if line.links.is_empty() {
            return text;
        }
        for anchor in line.links {
            let i = anchor.index;
            let link = match &links[i] {
                TextLink::Url(url) => {
                    let hovered = self.hovered_link == Some((source, i));
                    text = text.text_decoration(anchor.line(font, hovered));
                    rune::Link::new(anchor.bytes, i.to_string()).href(url.as_str())
                }
                TextLink::Channel { .. } => rune::Link::new(anchor.bytes, i.to_string())
                    .hover(rune::LinkPaint::new().bg(blue().alpha(layout::MSGCHANNELHOVER))),
            };
            text = text.link(self.focus_link(link, source, i));
        }
        let targets = links.to_vec();
        let scroller = if source == LinkSource::Topic {
            "topic-body"
        } else {
            "timeline"
        };
        Self::link_keys(text, source, scroller)
            .on_link(move |s: &mut Window, id, tx| {
                let Some(target) = id.parse::<usize>().ok().and_then(|i| targets.get(i)) else {
                    return;
                };
                match target {
                    TextLink::Url(url) => open_web_link(s, url, tx),
                    TextLink::Channel { buffer, channel } => {
                        let previous = s.chat.active;
                        s.chat.follow_channel(*buffer, channel);
                        if previous != s.chat.active {
                            s.switch(previous, tx);
                        }
                    }
                }
            })
            .on_link_hover(move |s: &mut Window, id, _, _| {
                s.hover_link(source, id.and_then(|id| id.parse().ok()))
            })
    }
}
