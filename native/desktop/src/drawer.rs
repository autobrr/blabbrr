use super::*;

#[derive(Default, PartialEq, Clone, Copy, Debug)]
pub enum Screen {
    #[default]
    None,
    Channels,
    Jump,
    Search,
    Settings,
    Themes,
    Words,
    Password,
    Add,
    Setup,
    Soju,
    Network(u64),
    Remove(u64),
    Room(u64),
    Members(u64),
    Person(u64),
    Modes(u64),
    Message(u64),
    Preview(u64),
    Leave(u64),
}
impl Screen {
    fn title(self) -> &'static str {
        match self {
            Self::Channels => "Networks and channels",
            Self::Jump => "Jump to",
            Self::Search => "Search",
            Self::Settings => "Settings",
            Self::Themes => "Theme",
            Self::Words => "Mention words",
            Self::Password => "Change password",
            Self::Add | Self::Setup => "Add a network",
            Self::Soju => "Import from soju",
            Self::Network(_) => "Network settings",
            Self::Remove(_) => "Remove network?",
            Self::Room(_) => "Conversation",
            Self::Members(_) => "Members",
            Self::Person(_) => "Member",
            Self::Modes(_) => "Channel settings",
            Self::Message(_) => "Message",
            Self::Preview(_) => "Link preview",
            Self::Leave(_) => "Leave conversation?",
            Self::None => "",
        }
    }
}

pub fn string(value: &Value) -> &str {
    value.as_str().unwrap_or_default()
}
pub fn items(value: &Value) -> &[Value] {
    value.as_array().map_or(&[], Vec::as_slice)
}
pub fn hint(title: impl Into<String>) -> El {
    label(title, 13., 450., dim()).wrap()
}
pub fn heading(title: impl Into<String>) -> El {
    label(title, 14., 650., foreground()).wrap().pt(5.)
}
pub fn group() -> El {
    row().w_full().center_y().gap(7.)
}
pub fn stack() -> El {
    col().w_full().gap(10.)
}
pub fn nav(key: &str, title: &str, screen: Screen) -> El {
    action(key, title).on_press(move |s: &mut Window, tx: &mut Tx| s.show(screen, tx))
}
pub fn link(key: &str, title: &str, url: &str) -> El {
    let url = url.to_owned();
    action(key, title).on_press(move |_: &mut Window, tx: &mut Tx| {
        if url.starts_with("https://") || url.starts_with("http://") {
            let _ = tx.open_url(&url);
        }
    })
}

type Callback = fn(&mut Window, Value, &mut Tx);
#[derive(Default)]
pub struct Form {
    pub(super) fields: HashMap<String, TextEdit>,
    pub data: Value,
    pub selected: usize,
    pub deferred: Option<u64>,
    pub error: String,
    pub busy: Option<(u64, Callback)>,
}
impl Form {
    pub fn get(&self, key: &str) -> &str {
        self.fields.get(key).map_or("", |v| &v.text)
    }
    pub fn set(&mut self, key: &str, text: impl Into<String>) {
        self.fields.insert(key.into(), TextEdit::new(text));
    }
    pub fn on(&self, key: &str) -> bool {
        self.get(key) == "yes"
    }
    pub fn flip(&mut self, key: &str) {
        self.set(key, if self.on(key) { "" } else { "yes" })
    }
    pub fn toggle(&self, key: &str, title: &str) -> El {
        let key = key.to_owned();
        action(
            &key,
            &format!("{}  {title}", if self.on(&key) { "✓" } else { "○" }),
        )
        .on_press(move |s: &mut Window| s.form.flip(&key))
    }
    pub fn input(&self, key: &str, title: &str, secret: bool) -> El {
        let empty = TextEdit::default();
        let mut input = text_input(
            self.fields.get(key).unwrap_or(&empty),
            TextStyle::new(14., 400.),
        )
        .key(key.to_owned())
        .label(title.to_owned())
        .placeholder(title.to_owned(), dim())
        .color(foreground())
        .w_full()
        .h(38.)
        .px(10.)
        .py(10.)
        .radius(7.)
        .fill(panel())
        .border(1., edge())
        .focus_border(blue());
        if secret {
            input = input.secure()
        }
        let key = key.to_owned();
        input.on_edit(move |s: &mut Window| s.form.fields.entry(key.clone()).or_default())
    }
    pub fn field(&self, key: &str, title: &str, secret: bool) -> El {
        col()
            .w_full()
            .gap(4.)
            .child(hint(title))
            .child(self.input(key, title, secret))
    }
}

impl Window {
    pub fn fetch(&mut self, call: impl Into<blabbrr_core::Call>, then: Callback) {
        if self.form.busy.is_some() {
            return;
        }
        self.ticket += 1;
        self.form.error.clear();
        self.form.busy = Some((self.ticket, then));
        self.chat.request(self.ticket, call);
    }
    pub fn finish(&mut self, data: Value, tx: &mut Tx) {
        self.show(Screen::None, tx);
        self.chat.notice = string(&data["note"]).to_owned();
    }
    pub fn store(&mut self, data: Value, _: &mut Tx) {
        self.form.data = data
    }
    pub fn respond(&mut self, id: u64, result: Result<Value, String>, tx: &mut Tx) {
        if self.roster == Some(id) {
            self.roster = None;
            if let Ok(data) = result {
                self.members = data
            }
        } else if self.plan_id == Some(id) {
            self.plan_id = None;
            if let Ok(data) = result {
                self.prefix = string(&data["prefix"]).into()
            }
        } else if let Some((ticket, then)) = self.form.busy
            && id == ticket
        {
            self.form.busy = None;
            match result {
                Ok(data) => then(self, data, tx),
                Err(reason) => self.form.error = reason,
            }
        }
    }
    pub fn roster(&mut self) {
        if let Some(c) = self.chat.channel()
            && c.kind == "channel"
            && !c.closed
            && self.roster.is_none()
        {
            self.ticket += 1;
            self.roster = Some(self.ticket);
            self.chat.request(self.ticket, Call::Members(c.id));
        }
    }
    pub fn show(&mut self, screen: Screen, tx: &mut Tx) {
        self.screen = screen;
        self.form = Form::default();
        tx.instant();
        tx.scroll_to_instant("drawer", 0., 0.);
        match screen {
            Screen::None => {
                tx.focus("composer", false);
                self.read()
            }
            Screen::Search => {
                self.form
                    .set("place", string(&self.settings["searchPlace"]));
                tx.focus("filter", false);
            }
            Screen::Jump => tx.focus("filter", false),
            Screen::Members(_) => {
                self.roster();
                tx.focus("filter", false)
            }
            Screen::Modes(id) => self.fetch(Call::Settings(id), Self::load_modes),
            Screen::Add => {
                self.fetch(Call::Presets, Self::store);
                tx.focus("filter", false)
            }
            Screen::Network(id) => self.fetch(Call::Network(id), Self::load_network),
            Screen::Soju => self.form.set("tls", "yes"),
            Screen::Words => self.fetch(Call::Words, |s, v, _| {
                s.form.set(
                    "words",
                    items(&v["words"])
                        .iter()
                        .map(string)
                        .collect::<Vec<_>>()
                        .join(", "),
                )
            }),
            _ => {}
        }
    }
    pub fn dialog(&self, width: f32, height: f32) -> El {
        if self.screen == Screen::Channels {
            return chrome::sidebar(self)
                .key("channels-panel")
                .max_w(width)
                .h(height)
                .modal_tx(true, |s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx))
                .on_escape(|s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx));
        }
        let wide = matches!(
            self.screen,
            Screen::Search | Screen::Jump | Screen::Settings
        );
        let w = if self.screen == Screen::Jump {
            576.0f32
        } else if wide {
            704.
        } else {
            544.
        }
        .min(width - 28.);
        let h = match self.screen {
            Screen::Leave(_) | Screen::Remove(_) => 238.,
            Screen::Password => 332.,
            Screen::Jump => 504.,
            Screen::Message(_) => 360.,
            Screen::Add if !self.form.on("reveal") => 310.,
            _ => 672.0f32,
        }
        .min(height - 40.);
        let mut drawer = col()
            .w(w)
            .h(h)
            .fill(bg())
            .radius(9.)
            .border(1., edge())
            .role("dialog")
            .on_key_preview(move |s: &mut Window, ev: &KeyEvent, tx: &mut Tx| s.key(ev, tx, width))
            .label(self.screen.title())
            .modal_tx(true, |s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx))
            .on_escape(|s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx));
        if matches!(self.screen, Screen::Jump | Screen::Search) {
            drawer = drawer
                .child(self.search_bar())
                .child(el().w_full().h(1.).fill(edge()))
        } else {
            drawer = drawer
                .child(
                    group()
                        .h(52.)
                        .px(16.)
                        .child(label(self.screen.title(), 18., 650., foreground()))
                        .child(spacer())
                        .child(chrome::close()),
                )
                .child(el().w_full().h(1.).fill(edge()));
        }
        let body = match self.screen {
            Screen::Jump => self.palette(width),
            Screen::Search => self.search_view(),
            Screen::Settings | Screen::Themes | Screen::Words | Screen::Password => {
                self.settings_view(width)
            }
            Screen::Add | Screen::Setup | Screen::Soju | Screen::Network(_) | Screen::Remove(_) => {
                self.network_view()
            }
            _ => self.room_view(),
        };
        if !self.form.error.is_empty() {
            drawer = drawer.child(hint(&self.form.error).padding(12.))
        }
        if self.form.busy.is_some() {
            drawer = drawer.child(hint("Working…").padding(12.))
        }
        let mut dialog = drawer.child(
            col()
                .key("drawer")
                .w_full()
                .grow(1.)
                .min_h(0.)
                .scroll(ScrollSpec::default())
                .child(body.key("drawer-top").padding(
                    if matches!(self.screen, Screen::Search | Screen::Jump) {
                        8.
                    } else {
                        16.
                    },
                )),
        );
        if matches!(self.screen, Screen::Search | Screen::Jump) {
            dialog = dialog.child(el().w_full().h(1.).fill(edge())).child(
                hint("↑  ↓   move      Enter   open      Tab   where      Esc   close")
                    .padding(12.),
            )
        }
        el().key("backdrop")
            .pin(Some(0.), Some(0.), Some(0.), Some(0.))
            .center()
            .fill(Color::srgb(0).alpha(0.52))
            .child(dialog)
    }
    pub fn search(&mut self, more: bool) {
        self.form.deferred = None;
        if !more {
            self.form.busy = None;
            self.form.selected = 0;
        }
        let plan = self
            .chat
            .search_plan(self.form.get("filter"), self.form.get("place"), 0);
        let q = plan.asked;
        let scope = plan.inside;
        let before = if more {
            self.form.data["next"].as_u64()
        } else {
            self.form.data = Value::Null;
            None
        };
        if !q.is_empty() {
            self.fetch(Call::Search(q, scope, before), |s, mut v, _| {
                let mut hits = s.form.data["hits"]
                    .take()
                    .as_array()
                    .cloned()
                    .unwrap_or_default();
                hits.extend_from_slice(items(&v["hits"]));
                v["hits"] = json!(hits);
                s.form.data = v;
            })
        }
    }
    pub fn mentions(&mut self, tx: &mut Tx) {
        self.show(Screen::Search, tx);
        self.set_scope("mentions", tx)
    }
    fn set_scope(&mut self, place: &str, tx: &mut Tx) {
        if place != "mentions" {
            self.settings["searchPlace"] = json!(place);
            self.persist();
        }
        self.form.set("place", place);
        self.search(false);
        tx.focus("filter", false);
    }
    fn changed(&mut self, tx: &mut Tx) {
        self.form.selected = 0;
        tx.scroll_to_instant("drawer", 0., 0.);
        if self.screen != Screen::Search {
            return;
        }
        self.ticket += 1;
        self.form.data = Value::Null;
        self.form.busy = None;
        let id = self.ticket;
        self.form.deferred = Some(id);
        let session = self.session;
        if let Some(handle) = self.handle.clone() {
            std::thread::spawn(move || {
                std::thread::sleep(std::time::Duration::from_millis(
                    layout::SEARCHDELAYMS as u64,
                ));
                handle.update(move |s, _| {
                    if session == s.session && s.form.deferred == Some(id) {
                        s.search(false)
                    }
                });
            });
        }
    }
    pub fn search_key(&mut self, ev: &KeyEvent, tx: &mut Tx) -> bool {
        let results = items(&self.form.data["hits"])
            .iter()
            .filter_map(|v| Some((v["buffer"].as_u64()?, v["id"].as_u64()?)))
            .collect::<Vec<_>>();
        match ev.key {
            Key::Tab if self.screen == Screen::Search => {
                let plan = self.chat.search_plan(
                    "",
                    self.form.get("place"),
                    if ev.mods.shift { -1 } else { 1 },
                );
                self.set_scope(&plan.place, tx);
            }
            Key::Up | Key::Down if !results.is_empty() => {
                if ev.key == Key::Down
                    && self.form.selected + 1 == results.len()
                    && self.form.data["next"].is_number()
                    && self.form.busy.is_none()
                {
                    self.search(true);
                }
                self.form.selected = if ev.key == Key::Up {
                    self.form.selected.saturating_sub(1)
                } else {
                    (self.form.selected + 1).min(results.len() - 1)
                };
                tx.scroll_into_view(format!("hit-{}", results[self.form.selected].1));
            }
            Key::Enter => {
                if let Some(&(room, id)) = results.get(self.form.selected) {
                    self.jump(room, id, tx)
                } else {
                    self.search(false)
                }
            }
            _ => return false,
        }
        true
    }
    fn search_bar(&self) -> El {
        let f = &self.form;
        let input = f
            .input(
                "filter",
                if self.screen == Screen::Search {
                    "Search history"
                } else {
                    "Jump to a channel, or type what to do"
                },
                false,
            )
            .fill(bg())
            .border(0., bg())
            .focus_border(bg())
            .min_w(0.)
            .grow(1.)
            .px(0.)
            .on_input_change(Window::changed);
        let mut bar = col()
            .w_full()
            .child(
                group()
                    .h(55.)
                    .px(10.)
                    .child(
                        chrome::button("search-go", "Search", &chrome::FIND).on_press(
                            |s: &mut Window| {
                                if s.screen == Screen::Search {
                                    s.search(false)
                                }
                            },
                        ),
                    )
                    .child(input)
                    .child(chrome::close()),
            )
            .child(el().w_full().h(2.).fill(blue()));
        if self.screen == Screen::Search {
            let mut tabs = group().px(12.).h(50.);
            let plan = self.chat.search_plan("", f.get("place"), 0);
            for place in plan.places {
                let (key, name) = match place.as_str() {
                    "here" => ("scope", self.chat.channel().map_or("Here", |c| &c.name)),
                    "mentions" => ("mention-scope", "@  Mentions"),
                    _ => ("everywhere", "Everywhere"),
                };
                tabs = tabs.child(
                    action(key, name)
                        .fill(if plan.place == place { tint() } else { bg() })
                        .on_press(move |s: &mut Window, tx: &mut Tx| s.set_scope(&place, tx)),
                );
            }
            bar = bar.child(tabs.child(spacer()).child(hint("Tab   switches")));
            let filters: Vec<_> = items(&f.data["chips"])
                .iter()
                .filter_map(Value::as_str)
                .filter(|chip| plan.place != "mentions" || *chip != "mentions you")
                .collect();
            if !filters.is_empty() {
                let mut chips = group().px(12.).pb(8.);
                for v in filters {
                    chips = chips.child(
                        label(v, 13., 450., blue())
                            .px(9.)
                            .py(3.)
                            .radius(10.)
                            .fill(tint()),
                    )
                }
                bar = bar.child(chips)
            }
        }
        bar
    }
    fn search_view(&self) -> El {
        let f = &self.form;
        let mut list = col().w_full().gap(2.);

        if f.data.is_object() && items(&f.data["hits"]).is_empty() {
            list = list.child(hint("No matches"))
        } else if !f.data.is_object() {
            list =
                list.child(hint("from:  in:  before:  after:  has:link  is:mention").padding(12.))
        }
        let mut date = None;
        for (i, hit) in items(&f.data["hits"]).iter().enumerate() {
            let day = DateTime::from_timestamp_millis(hit["ts"].as_i64().unwrap_or_default())
                .map(|d| d.with_timezone(&Local).date_naive());
            if day != date
                && let Some(d) = day
            {
                date = day;
                let name = if d == Local::now().date_naive() {
                    "TODAY".into()
                } else {
                    d.format("%d %b %Y").to_string()
                };
                list = list.child(label(name, 11., 650., dim()).px(10.).py(6.))
            }
            list = list.child(self.hit(hit).fill(if f.selected == i {
                mix(bg(), blue(), 0.16)
            } else {
                bg()
            }))
        }
        if f.data["next"].is_number() {
            list =
                list.child(action("more", "More results").on_press(|s: &mut Window| s.search(true)))
        }
        list
    }
    pub fn hit(&self, hit: &Value) -> El {
        let id = hit["id"].as_u64().unwrap_or_default();
        let room = hit["buffer"].as_u64().unwrap_or_default();
        let name = self
            .chat
            .channels
            .iter()
            .find(|c| c.id == room)
            .map_or("", |c| &c.name);
        let date = DateTime::from_timestamp_millis(hit["ts"].as_i64().unwrap_or_default())
            .map(|v| v.with_timezone(&Local).format("%H:%M").to_string())
            .unwrap_or_default();
        let nick = string(&hit["nick"]);
        let mut pos = 0;
        let mut spans = Vec::new();
        for segment in items(&hit["segments"]) {
            let end = pos + string(&segment["text"]).len();
            if segment["hit"] == true {
                let mut part = rune::Span::new(pos, end);
                part.bg = Some(tint());
                part.weight = Some(700.);
                spans.push(part);
            }
            pos = end;
        }
        stack()
            .gap(4.)
            .key(format!("hit-{id}"))
            .role("button")
            .cursor(Cursor::Pointer)
            .padding(10.)
            .radius(8.)
            .hover(hover())
            .fill(bg())
            .child(
                group()
                    .child(label(nick, 13., 650., nick_color(nick)))
                    .child(hint(name))
                    .child(spacer())
                    .child(hint(date)),
            )
            .child(
                label(string(&hit["text"]), 15., 400., foreground())
                    .spans(spans)
                    .wrap(),
            )
            .on_press(move |s: &mut Window, tx: &mut Tx| s.jump(room, id, tx))
    }
}
