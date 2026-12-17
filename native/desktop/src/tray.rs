//! Keeps blabbrr running behind a system tray icon after its window closes.

use super::*;
use rune::{CloseResponse, TrayError, TrayEvent, TrayIcon, TrayItem, TraySpec};

pub(super) const SETTING: &str = "tray";
const PLACE: &str = if cfg!(target_os = "macos") {
    "menu bar"
} else {
    "tray"
};

pub(super) trait Icon {
    fn set_menu(&self, menu: Vec<TrayItem>);
}

impl Icon for rune::Tray {
    fn set_menu(&self, menu: Vec<TrayItem>) {
        rune::Tray::set_menu(self, menu)
    }
}

#[derive(Default)]
pub(super) struct Tray {
    pub(super) icon: Option<Box<dyn Icon>>,
    /// Whether the desktop shows the icon. Without it a hidden window could not be reopened.
    pub(super) host: Option<bool>,
    /// The mute and notification state the icon's menu was last built from.
    menu: Option<(bool, bool)>,
}

pub(super) const TITLE: &str = "Closing the window";
pub(super) const QUIT: &str = "Quit blabbrr";

pub(super) fn keep() -> String {
    format!("Keep in the {PLACE}")
}

pub(super) fn hint(enabled: bool, host: Option<bool>) -> String {
    if enabled && host == Some(false) {
        format!("No {PLACE} is showing the icon, so closing the window quits blabbrr.")
    } else {
        format!(
            "Keep blabbrr running in the {PLACE} after its window closes. Click the icon to open it again."
        )
    }
}

pub(super) fn menu(muted: bool, alerts: bool) -> Vec<TrayItem> {
    vec![
        TrayItem::action("show", "Show blabbrr"),
        TrayItem::check("mute", settings::MUTE_SOUNDS, muted).enabled(alerts),
        TrayItem::Separator,
        TrayItem::action("quit", QUIT),
    ]
}

/// Closing hides the window only while signed in and the icon is there to bring it back.
pub(super) fn hides(enabled: bool, signed_in: bool, host: Option<bool>) -> bool {
    enabled && signed_in && host == Some(true)
}

fn install(handle: rune::AppHandle<Window>, menu: Vec<TrayItem>) -> Result<rune::Tray, TrayError> {
    let icon = TrayIcon::from_png_resized(ICON, 32)?
        .with_representation(TrayIcon::from_png_resized(ICON, 64)?);
    let spec = TraySpec::new("org.autobrr.blabbrr", "blabbrr", icon)
        .tooltip("blabbrr")
        .menu(menu);
    rune::Tray::new(spec, move |event| match event {
        TrayEvent::Activate { token: Some(token) } => handle.activate(token),
        TrayEvent::Activate { token: None } => handle.open(),
        TrayEvent::Menu(id) => handle.update(move |s, tx| s.tray_pick(&id, tx)),
        TrayEvent::HostChanged(shown) => handle.update(move |s, _| s.tray_host(shown)),
        _ => {}
    })
}

impl Window {
    pub(super) fn tray_enabled(&self) -> bool {
        self.settings[SETTING] == true
    }

    pub(super) fn close_requested(&mut self, _: &mut Tx) -> CloseResponse {
        let signed_in = self.chat.auth == Auth::Open;
        match &self.handle {
            Some(handle) if hides(self.tray_enabled(), signed_in, self.tray.host) => {
                handle.hide();
                CloseResponse::Defer
            }
            _ => CloseResponse::Close,
        }
    }

    /// Adds or removes the icon to match the saved choice.
    pub(super) fn sync_tray(&mut self) {
        if !self.tray_enabled() {
            self.tray = Tray::default();
        } else if self.tray.icon.is_none()
            && !cfg!(test)
            && let Some(handle) = self.handle.clone()
        {
            let (muted, alerts) = self.tray_menu();
            self.tray = match install(handle, menu(muted, alerts)) {
                Ok(icon) => Tray {
                    host: icon.host_shown(),
                    icon: Some(Box::new(icon)),
                    menu: Some((muted, alerts)),
                },
                Err(_) => Tray {
                    host: Some(false),
                    ..Default::default()
                },
            };
        }
    }

    fn tray_menu(&self) -> (bool, bool) {
        (
            self.settings["silent"] == true,
            self.device_state() == blabbrr_core::DeviceState::On,
        )
    }

    /// Runs after every turn, so the menu is current before it opens. The platforms build the
    /// popup from the last menu they were given and cannot wait for a refresh.
    pub(super) fn refresh_tray(&mut self) {
        let state = self.tray_menu();
        if let Some(icon) = &self.tray.icon
            && self.tray.menu != Some(state)
        {
            icon.set_menu(menu(state.0, state.1));
            self.tray.menu = Some(state);
        }
    }

    pub(super) fn set_tray(&mut self, on: bool) {
        self.settings[SETTING] = json!(on);
        self.version += 1;
        self.persist();
        self.sync_tray();
    }

    pub(super) fn tray_pick(&mut self, id: &str, tx: &mut Tx) {
        match id {
            "show" => {
                if let Some(handle) = &self.handle {
                    handle.open()
                }
            }
            "mute" => self.toggle_mute(),
            "quit" => tx.quit(),
            _ => {}
        }
    }

    /// Brings the window back when the icon disappears, so blabbrr stays reachable.
    pub(super) fn tray_host(&mut self, shown: bool) {
        if !self.tray_enabled() {
            return;
        }
        self.tray.host = Some(shown);
        self.version += 1;
        if !shown && let Some(handle) = &self.handle {
            handle.show()
        }
    }
}
