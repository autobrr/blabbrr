use super::*;

pub const TOP_DIVIDER: [f32; 4] = [1., 0., 0., 0.];
pub const BOTTOM_DIVIDER: [f32; 4] = [0., 0., 1., 0.];

#[derive(Default, PartialEq, Clone, Copy, Debug)]
pub enum Screen {
    #[default]
    None,
    Channels,
    Jump,
    Emoji,
    Shortcuts,
    Quiet(Option<u64>),
    Chats,
    Search,
    Settings,
    Themes,
    Add,
    Setup,
    Soju,
    Operator,
    Network(u64),
    Remove(u64),
    Conversation {
        network: u64,
        private_chat: bool,
    },
    Room(u64),
    Topic(u64),
    Members {
        room: u64,
        placement: Placement,
    },
    Modes(u64),
    Message(u64),
    Preview(u64),
    Leave(u64),
}
impl Screen {
    fn title(self) -> &'static str {
        match self {
            Self::Channels => layout::GROUP_SIDEBAR,
            Self::Emoji => "Choose emoji",
            Self::Jump => layout::JUMP_TITLE,
            Self::Shortcuts => layout::SHORTCUTS_TITLE,
            Self::Quiet(None) => layout::QUIET_TITLE,
            Self::Quiet(Some(_)) => layout::TEMPORARY_MUTE,
            Self::Chats => layout::TOOL_MANAGEDIRECT,
            Self::Search => layout::TOOL_SEARCH,
            Self::Settings => layout::TOOL_SETTINGS,
            Self::Themes => layout::THEME_TITLE,
            Self::Add | Self::Setup => layout::TOOL_ADD,
            Self::Network(_) => "Network settings",
            Self::Conversation {
                private_chat: true, ..
            } => "Start a private chat",
            Self::Conversation {
                private_chat: false,
                ..
            } => "Join a channel",
            Self::Room(_) => "Conversation",
            Self::Topic(_) => "Topic",
            Self::Members { .. } => "Members",
            Self::Modes(_) => "Channel settings",
            Self::Message(_) => "Message",
            Self::Preview(_) => "Link preview",
            Self::Leave(_) => "Leave conversation?",
            Self::Operator | Self::Soju | Self::Remove(_) | Self::None => "",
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
pub fn link_space(scroller: &'static str, event: &KeyEvent, tx: &mut Tx) -> bool {
    if !matches!(&event.key, Key::Text(text) if text == " ") {
        return false;
    }
    tx.scroll_page(scroller, if event.mods.shift { -1 } else { 1 });
    true
}

pub fn open_web_link(_: &mut Window, url: &str, tx: &mut Tx) {
    if let Some((scheme, _)) = url.split_once("://")
        && (scheme.eq_ignore_ascii_case("http") || scheme.eq_ignore_ascii_case("https"))
    {
        let _ = tx.open_url(url);
    }
}

pub fn link(key: &str, title: &str, url: &str) -> El {
    let url = url.to_owned();
    action(key, title).on_press(move |s: &mut Window, tx: &mut Tx| open_web_link(s, &url, tx))
}

type Callback = fn(&mut Window, Value, &mut Tx);
#[derive(Clone, Copy)]
pub(super) enum Completion {
    Then(Callback),
    Removal(networks::Removal),
}

#[derive(Default)]
pub struct Form {
    pub(super) fields: HashMap<String, TextEdit>,
    pub data: Value,
    pub selected: usize,
    pub tracker: Option<usize>,
    pub trackers: blabbrr_core::Trackers,
    pub setup: Option<SetupDraft>,
    pub pins: Vec<String>,
    pub pin_base: Vec<String>,
    pub invite_keys: Vec<usize>,
    pub command_keys: Vec<usize>,
    pub command_options: Option<usize>,
    pub invite_base: Vec<String>,
    pub invite_revision: String,
    pub picker: appearance::Picker,
    section: Option<layout::Section>,
    pub font_trial: Option<String>,
    pub account: settings::AccountForm,
    pub destination: settings::DestinationEditor,
    pub switching: HashMap<u64, u64>,
    pub example_time: i64,
    pub jump_choice: String,
    pub deferred: Option<u64>,
    pub(super) search_load: search::Load,
    pub refresh_at: Option<f64>,
    pub error: String,
    pub(super) refused: bool,
    pub busy: Option<(u64, Completion)>,
}
impl Form {
    pub(super) fn section(&self) -> Option<layout::Section> {
        self.section
    }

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
    pub(super) fn filter(
        &self,
        title: &str,
        keys: impl Fn(&mut Window, &KeyEvent, &mut Tx) -> bool + 'static,
    ) -> El {
        self.input("filter", title, false)
            .on_key_preview(keys)
            .fill(bg())
            .border(0., bg())
            .focus_border(bg())
            .min_w(0.)
            .grow(1.)
            .px(0.)
    }

    pub fn input(&self, key: &str, title: &str, secret: bool) -> El {
        let empty = TextEdit::default();
        let mut input = text_input(
            self.fields.get(key).unwrap_or(&empty),
            TextStyle::new(14., 400.),
        )
        .single_line()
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
}

impl Window {
    pub(crate) fn check_mark(&self, on: bool) -> El {
        self.edged_check_mark(on, edge())
    }

    fn edged_check_mark(&self, on: bool, edge: Color) -> El {
        let rem = self.rem();
        let mut check = row()
            .size(rem, rem)
            .center()
            .radius(0.25 * rem)
            .border(1., edge)
            .fill(if on { blue() } else { bg() });
        if on {
            check = check.child(rune::icon(&chrome::CHECK, rem).color(bg()))
        }
        check
    }

    pub(crate) fn form_check(&self, key: &str, label: &str, on: bool) -> El {
        self.edged_form_check(key, label, on, edge(), false)
    }

    pub(crate) fn edged_form_check(
        &self,
        key: &str,
        label: &str,
        on: bool,
        edge: Color,
        disabled: bool,
    ) -> El {
        let rem = self.rem();
        let mark = self.edged_check_mark(on, edge).key(format!("mark-{key}"));
        group()
            .key(key.to_owned())
            .gap(0.6 * rem)
            .role("checkbox")
            .checked(on)
            .label(label)
            .focusable(true)
            .cursor(Cursor::Pointer)
            .disabled(disabled)
            .child(settings::dimmed(mark, disabled))
            .child(
                settings::body_text(label, 0.875 * rem, 500., foreground())
                    .font(TextStyle::new(0.875 * rem, 500.).lh(0.875 * rem))
                    .min_w(0.)
                    .wrap(),
            )
    }

    pub fn form_input(&self, key: &str, name: &str, small: bool) -> El {
        let rem = self.rem();
        let empty = TextEdit::default();
        let field = key.to_owned();
        text_input(
            self.form.fields.get(key).unwrap_or(&empty),
            TextStyle::new(if small { rem.max(16.) } else { 0.875 * rem }, 400.),
        )
        .single_line()
        .key(key.to_owned())
        .label(name.to_owned())
        .w_full()
        .h(2.25 * rem)
        .px(0.75 * rem + 1.)
        .py(0.5 * rem)
        .radius(0.375 * rem)
        .color(foreground())
        .fill(panel())
        .border(1., edge())
        .focus_border(blue())
        .on_edit(move |s: &mut Window| s.form.fields.entry(field.clone()).or_default())
    }
    pub fn fetch(&mut self, call: impl Into<blabbrr_core::Call>, then: Callback) {
        self.start_request(call, Completion::Then(then));
    }
    pub(super) fn start_request(&mut self, call: impl Into<blabbrr_core::Call>, then: Completion) {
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
        self.notices.note(string(&data["note"]), tx);
    }
    pub fn store(&mut self, data: Value, _: &mut Tx) {
        self.form.data = data
    }
    pub fn respond(&mut self, id: u64, result: Result<Value, String>, tx: &mut Tx) {
        if self.password_response(id, &result, tx) || self.counted(id, &result) {
            return;
        }
        if let Some((&network, _)) = self
            .form
            .switching
            .iter()
            .find(|&(_, &ticket)| ticket == id)
        {
            self.form.switching.remove(&network);
            if let Err(reason) = result {
                self.form.error = reason;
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
                Ok(data) => match then {
                    Completion::Then(callback) => callback(self, data, tx),
                    Completion::Removal(_) => self.finish(data, tx),
                },
                Err(reason)
                    if self.overlay.is_none()
                        && matches!(self.screen, Screen::None | Screen::Members { .. }) =>
                {
                    self.chat.problem = reason
                }
                Err(reason) => self.form.error = reason,
            }
        }
    }
    pub(super) fn choose_section(&mut self, section: Option<layout::Section>) {
        if self.form.section == section {
            return;
        }
        if self.form.section == Some(layout::Section::Notifications) {
            self.chat.ping(blabbrr_core::PingAction::Leave);
            self.form.fields.remove("ping-input");
        }
        if self.form.section == Some(layout::Section::Storage) {
            self.chat
                .storage(blabbrr_core::storage::StorageAction::Leave);
            for key in ["storage-search", "storage-days", "storage-count"] {
                self.form.fields.remove(key);
            }
        }
        if self.form.section == Some(layout::Section::Uploads) {
            self.close_destination();
        }
        self.form.account = settings::AccountForm::default();
        self.form.font_trial = None;
        self.form.section = section;
        if section == Some(layout::Section::Storage) {
            self.chat
                .storage(blabbrr_core::storage::StorageAction::Enter);
        }
        if section == Some(layout::Section::Notifications) {
            self.chat.ping(blabbrr_core::PingAction::Enter);
        }
    }

    pub fn show(&mut self, screen: Screen, tx: &mut Tx) {
        if self.switching_direct() {
            return;
        }
        if self.screen == Screen::Operator && self.chat.operator.is_some() {
            self.chat.cancel_operator();
        }
        if self.screen == Screen::Search && self.form.busy.is_some() {
            self.chat.stop_search();
        }
        if matches!(self.screen, Screen::Members { .. }) {
            self.people_filter.clear();
        }
        if matches!(self.screen, Screen::Modes(_)) {
            self.chat.watch_channel(None);
        }
        let from_topic = matches!(self.screen, Screen::Topic(id) if self.chat.active == Some(id) && self.chat.sidebar.topic.is_some());
        self.overlay = None;
        if self.form.picker.preview.is_some() {
            self.version += 1;
        }
        let previous = self.screen;
        let networks = self.form.section == Some(layout::Section::Networks);
        let alerts = self.form.section == Some(layout::Section::Notifications);
        let looks = self.form.section == Some(layout::Section::Appearance);
        let returning = (networks
            || alerts && self.screen == Screen::Quiet(None)
            || looks && self.screen == Screen::Themes)
            && self.screen != Screen::Settings
            && screen == Screen::None;
        let nested = matches!(
            screen,
            Screen::Add | Screen::Setup | Screen::Soju | Screen::Network(_) | Screen::Remove(_)
        );
        let screen = if returning { Screen::Settings } else { screen };
        self.choose_section(None);
        self.screen = screen;
        self.form = Form::default();
        if alerts && (returning || screen == Screen::Quiet(None)) {
            self.choose_section(Some(layout::Section::Notifications));
        } else if looks && (returning || screen == Screen::Themes) {
            self.choose_section(Some(layout::Section::Appearance));
        } else if returning || (networks && nested) {
            self.choose_section(Some(layout::Section::Networks));
        }
        tx.instant();
        if screen != Screen::Themes {
            tx.scroll_to_instant("drawer", 0., 0.);
        }
        match screen {
            Screen::None => {
                if let Screen::Remove(id) = previous
                    && self.chat.networks.iter().any(|network| network.id == id)
                {
                    tx.focus(format!("manage-{id}-trigger"), false);
                } else {
                    tx.focus(if from_topic { "topic-line" } else { "composer" }, false);
                }
                self.read()
            }
            Screen::Search => {
                self.form
                    .set("place", string(&self.settings["searchPlace"]));
                tx.focus("filter", false);
            }
            Screen::Settings => {
                if returning {
                    tx.focus("close", false);
                }
                self.check_device(tx);
                self.form.example_time = Local::now().timestamp_millis();
                self.chat.ping(blabbrr_core::PingAction::Refresh);
            }
            Screen::Emoji => tx.focus("filter", false),
            Screen::Themes => self.open_picker(tx),
            Screen::Jump => {
                self.first_choice(self.chat.palette("", None));
                tx.focus("filter", false)
            }
            Screen::Members { .. } => {
                self.people_filter.clear();
                tx.scroll_to_instant("people", 0., 0.);
                tx.focus(
                    if self.chat.people("").searchable {
                        "people-filter"
                    } else {
                        "close-people"
                    },
                    false,
                )
            }
            Screen::Operator => {
                if let Some(prompt) = &self.chat.operator {
                    self.form.set("operator-name", &prompt.name);
                    self.focus_operator(tx);
                }
            }
            Screen::Chats => {
                self.chat.manage_chats();
                tx.focus("close", false);
            }
            Screen::Conversation { .. } => tx.focus("conversation-name", false),
            Screen::Topic(_) => tx.focus("close", false),
            Screen::Modes(id) => {
                self.chat.watch_channel(Some(id));
                self.sync_modes(id, tx);
            }
            Screen::Add => self.fetch(Call::Presets, Self::load_trackers),
            Screen::Remove(_) => tx.focus("cancel", false),
            Screen::Network(id) => self.fetch(Call::Network(id), Self::load_network),
            Screen::Soju => self.open_soju(tx),
            _ => {}
        }
    }

    pub fn wheel_pane(&mut self, wheel: rune::WheelEvent, tx: &mut Tx) -> bool {
        use blabbrr_core::Pane;
        if self.overlay.is_some()
            || wheel.cancelled
            || wheel.mods.ctrl
            || wheel.dx.abs() <= wheel.dy.abs()
            || wheel.touch
        {
            return false;
        }
        let origin = match self.screen {
            Screen::None => Pane::Chat,
            Screen::Channels => Pane::Start,
            Screen::Members {
                placement: Placement::Pane,
                ..
            } => Pane::End,
            _ => return false,
        };
        let at = wheel.time.unwrap_or_else(|| tx.clock()) * 1000.;
        match self.chat.wheel_pane(origin, -wheel.dx, at) {
            Some(Pane::Start) => self.show(Screen::Channels, tx),
            Some(Pane::End) => {
                if let Some(room) = self.chat.active {
                    self.toggle_people(room, Placement::Pane, tx);
                }
            }
            Some(Pane::Chat) => self.close_pane(tx),
            None => tx.live_only(),
        }
        true
    }

    fn close_pane(&mut self, tx: &mut Tx) {
        match self.screen {
            Screen::Channels => {
                self.show(Screen::None, tx);
                tx.focus("channels", false);
            }
            Screen::Members { .. } => self.close_people(tx),
            _ => {}
        }
    }

    fn dismiss_side_panel(&mut self, people: Placement, tx: &mut Tx) {
        if let Some(menus::Overlay::Confirm {
            room,
            restore_header,
            ..
        }) = &mut self.overlay
            && Some(*room) == self.chat.active
        {
            *restore_header = matches!(
                self.screen,
                Screen::Members {
                    placement: Placement::Sheet,
                    ..
                }
            ) && matches!(people, Placement::Dock | Placement::Hidden);
            self.people_filter.clear();
            self.screen = Screen::None;
            tx.instant();
        } else if matches!(
            self.overlay,
            Some(menus::Overlay::Delete { .. } | menus::Overlay::Reset { .. })
        ) {
            self.people_filter.clear();
            self.screen = Screen::None;
            tx.instant();
        } else {
            self.show(Screen::None, tx);
        }
    }

    pub fn side_overlay(
        &self,
        width: f32,
        sides: layout::SidePanels,
        strip: bool,
    ) -> Option<(f32, El)> {
        let pane = (layout::PANEWIDTH * self.rem()).min(width * layout::PANELIMIT / 100.);
        let backdrop = row()
            .key("backdrop")
            .pin(Some(0.), Some(0.), Some(0.), Some(0.));
        let (offset, panel) = match self.screen {
            Screen::Channels if sides.channels == Placement::Pane => (
                pane,
                chrome::sidebar(self, !strip).key("channels-panel").w(pane),
            ),
            Screen::Members { room, placement }
                if self.chat.active == Some(room) && sides.people == placement =>
            {
                let members = |w| chrome::people(self, room, chrome::PeoplePanel::Overlay(w));
                if placement == Placement::Sheet {
                    let sheet = members((layout::PEOPLESHEET * self.rem()).min(width))
                        .role("dialog")
                        .label(self.screen.title())
                        .modal_tx(true, Self::close_people)
                        .on_escape(Self::close_people);
                    return Some((
                        0.,
                        backdrop
                            .justify_end()
                            .fill(Color::srgb(0).alpha(0.52))
                            .child(sheet),
                    ));
                }
                (-pane, members(pane))
            }
            Screen::Channels | Screen::Members { .. } => {
                let dismiss = el()
                    .key("dismiss-side-panel")
                    .on_mount(move |s: &mut Window, tx| s.dismiss_side_panel(sides.people, tx));
                return Some((0., dismiss));
            }
            _ => return None,
        };
        let surface = backdrop
            .fill(Color::srgb(0).alpha(0.45))
            .role("dialog")
            .label(self.screen.title())
            .modal_tx(false, Self::close_pane)
            .on_escape(Self::close_pane)
            .on_wheel(Self::wheel_pane);
        let back = el()
            .key("back-to-chat")
            .role("button")
            .label(layout::BACK_TO_CHAT)
            .grow(1.)
            .h_full()
            .on_press(Self::close_pane);
        let surface = if offset > 0. {
            surface.child(panel).child(back)
        } else {
            surface.child(back).child(panel)
        };
        Some((offset, surface))
    }

    pub fn dialog(&self, width: f32, height: f32, sides: layout::SidePanels) -> El {
        if self.screen == Screen::Emoji {
            return self.emoji_dialog(width, height, sides);
        }
        if let Screen::Remove(id) = self.screen {
            return self.removal_dialog(id, width, height);
        }
        if let Screen::Topic(room) = self.screen
            && let Some(topic) = &self.chat.sidebar.topic
        {
            return self.topic_dialog(room, topic, width, height);
        }
        let panel = match self.screen {
            Screen::Search => Some(layout::SEARCH),
            Screen::Settings => Some(layout::SETTINGS),
            Screen::Jump => Some(layout::PALETTE),
            Screen::Shortcuts => Some(layout::SHORTCUTS),
            Screen::Quiet(_) => Some(layout::QUIET),
            Screen::Setup | Screen::Soju | Screen::Add => Some(layout::SETUP),
            Screen::Chats => Some(layout::CHATS),
            Screen::Operator => Some(layout::OPERATOR),
            Screen::Conversation { .. } => Some(layout::CONVERSATION),
            Screen::Network(_) => Some(layout::EDIT_NETWORK),
            Screen::Modes(_) => Some(layout::CHANNEL),
            _ => None,
        };
        let rem = self.rem();
        let small = width < layout::SPLIT * 16.;
        let (w, h, top) = if let Some(panel) = panel {
            if small {
                let gap = if panel.drawer { 0.75 * rem } else { 0. };
                (width, height - gap, gap)
            } else {
                let [min, ratio, max] = layout::PANEL_GAP;
                let gap = (height * ratio / 100.).clamp(min * rem, max * rem);
                let content = match self.screen {
                    Screen::Jump => height,
                    _ => panel.height.unwrap_or(46.) * rem,
                };
                (
                    (panel.width * rem).min(width - 2. * rem),
                    content.min(height - 2. * gap),
                    gap,
                )
            }
        } else {
            let content = match self.screen {
                Screen::Leave(_) => 238.,
                Screen::Message(_) => 360.,
                _ => 672.0f32,
            };
            let h = content.min(height - 40.);
            ((34. * rem).min(width - 2. * rem), h, (height - h) * 0.5)
        };
        let editor = if let Screen::Network(id) = self.screen {
            self.network_editor(id)
        } else {
            None
        };
        let title = if let Some(prompt) = &self.chat.operator
            && self.screen == Screen::Operator
        {
            &prompt.title
        } else if let Some(editor) = &editor {
            &editor.title
        } else if matches!(self.screen, Screen::Modes(_))
            && !self.form.get("channel-title").is_empty()
        {
            self.form.get("channel-title")
        } else {
            self.screen.title()
        };
        let mut drawer = col()
            .key("panel-frame")
            .w(w)
            .fill(bg())
            .radius(if small { 0. } else { 9. })
            .border(if small { 0. } else { 1. }, edge())
            .role("dialog")
            .on_key_preview(Window::key)
            .label(title.to_owned())
            .modal_tx(true, |s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx))
            .on_escape(|s: &mut Window, tx: &mut Tx| s.show(Screen::None, tx));
        let backdrop = col()
            .key("backdrop")
            .pin(Some(0.), Some(0.), Some(0.), Some(0.))
            .items_center()
            .pt(top)
            .fill(Color::srgb(0).alpha(0.52));
        if self.screen == Screen::Add {
            let backdrop = if small {
                backdrop.justify_end()
            } else {
                backdrop
            };
            return backdrop.child(self.tracker_drawer(drawer.max_h(h), width, w, small));
        }
        if self.screen == Screen::Operator {
            let backdrop = if small {
                backdrop.justify_end()
            } else {
                backdrop
            };
            return backdrop.child(self.operator_drawer(drawer.max_h(h), small));
        }
        if let Screen::Conversation {
            network,
            private_chat,
        } = self.screen
        {
            let drawer = if small { drawer.h(h) } else { drawer.max_h(h) };
            return backdrop.child(self.conversation_drawer(drawer, network, private_chat, small));
        }
        if small && self.certificate_prompt() {
            return backdrop
                .justify_end()
                .child(self.soju_drawer(drawer.max_h(h), small));
        }
        if self.screen == Screen::Chats {
            let drawer = if small { drawer.h(h) } else { drawer.max_h(h) };
            return backdrop.child(self.chats_drawer(drawer, small));
        }
        if matches!(self.screen, Screen::Setup | Screen::Soju) {
            let drawer = if small { drawer.h(h) } else { drawer.max_h(h) };
            return backdrop.child(if self.screen == Screen::Soju {
                self.soju_drawer(drawer, small)
            } else {
                self.setup_drawer(drawer, small)
            });
        }
        drawer = drawer.h(h);
        if let Screen::Network(id) = self.screen {
            return backdrop.child(self.edit_drawer(drawer, id, editor, small));
        }
        if self.screen == Screen::Settings {
            return backdrop.child(self.settings_drawer(drawer, w, small));
        }
        if self.screen == Screen::Search {
            return backdrop.child(self.search_drawer(drawer, w, small));
        }
        if self.screen == Screen::Jump {
            return backdrop.child(self.palette(drawer, width, height, h, small));
        }
        drawer = drawer
            .child(
                group()
                    .h(52.)
                    .px(16.)
                    .child(
                        label(title, 18., 650., foreground())
                            .key("panel-title")
                            .truncate(),
                    )
                    .child(spacer())
                    .child(chrome::close()),
            )
            .child(el().w_full().h(1.).fill(edge()));
        let body = self.room_view(sides);
        if self.overlay.is_none() && !self.form.error.is_empty() {
            drawer = drawer.child(hint(&self.form.error).padding(12.))
        }
        if self.form.busy.is_some() {
            drawer = drawer.child(hint("Working…").padding(12.))
        }
        let dialog = drawer.child(
            col()
                .key("drawer")
                .w_full()
                .grow(1.)
                .min_h(0.)
                .scroll(ScrollSpec::default())
                .child(body.key("drawer-top").padding(16.)),
        );
        backdrop.child(dialog)
    }
}

pub(super) fn key_hints(
    font: Typeface,
    key: &str,
    hints: &[(&[&str], &str)],
    rem: f32,
    height: f32,
) -> El {
    let mut footer = group()
        .key(key)
        .gap(0.375 * rem)
        .h(height + 1.)
        .px(rem)
        .pt(1.)
        .border_sides(TOP_DIVIDER, edge());
    for &(keys, meaning) in hints {
        for key in keys {
            footer = footer.child(
                keycap(font, key, rem).transition_motion(rune::Anim::INSTANT, rune::Anim::INSTANT),
            );
        }
        footer = footer.child(
            font.label(meaning, 0.75 * rem, 400., dim())
                .pr(0.5 * rem)
                .transition_motion(rune::Anim::INSTANT, rune::Anim::INSTANT),
        );
    }
    footer
}

pub(super) fn keycap(font: Typeface, name: &str, rem: f32) -> El {
    let unit = layout::SPACING * rem;
    row()
        .center()
        .min_w(5. * unit)
        .h(5. * unit)
        .px(unit + 1.)
        .radius(radius_sm(rem))
        .fill(muted())
        .border(1., edge())
        .child(
            text(name.to_owned())
                .font(
                    font.style(layout::TEXTXS * rem, layout::MEDIUM)
                        .lh(4. * unit),
                )
                .color(dim())
                .transition_motion(rune::Anim::INSTANT, rune::Anim::INSTANT),
        )
}
