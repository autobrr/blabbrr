use super::*;
use blabbrr_core::{DeviceState, Notification};
use rune_notify::Permission;

pub(super) type Answer = Box<dyn FnOnce(Permission) + Send>;

pub(super) trait Device {
    fn permission(&self, ask: bool, answer: Answer);
    fn post(&self, session: &str, silent: bool, alert: Notification);
}

pub(super) struct System;

impl Device for System {
    fn permission(&self, ask: bool, answer: Answer) {
        if ask {
            rune_notify::request_permission(answer);
        } else {
            rune_notify::permission(answer);
        }
    }

    fn post(&self, session: &str, silent: bool, alert: Notification) {
        let note = rune_notify::Notification::new(format!("room-{}", alert.buffer), alert.title)
            .body(&alert.body)
            .info("session", session)
            .info("room", alert.buffer.to_string())
            .info("id", alert.message.to_string())
            .sound(!silent);
        rune_notify::post(&note);
    }
}

const RETRY_INTERVAL: f64 = 5.;
const WAIT_LIMIT: f64 = 30.;

struct Waiting {
    alert: Notification,
    expires: f64,
}

struct Retry {
    prompting: bool,
    due: f64,
    end: f64,
}

#[derive(Default)]
pub(super) struct Alerts {
    permission: Option<Permission>,
    check: u64,
    request: Option<u64>,
    retry: Option<Retry>,
    waiting: HashMap<u64, Waiting>,
    launch: Option<(u64, u64)>,
    pub(super) opening: Option<(u64, u64, u64)>,
    pub(super) delivery: Option<u64>,
}

impl Window {
    pub(super) fn reset_notification_session(&mut self) {
        self.alerts.launch = None;
        self.alerts.opening = None;
        self.alerts.delivery = None;
        self.alerts.waiting.clear();
        self.settings["notificationSession"] = json!(uuid::Uuid::new_v4().to_string());
    }

    pub(super) fn restore_notification(&mut self) {
        if let Some((room, id)) = self.alerts.launch.take() {
            self.chat
                .apply(json!({"op":"notification","room":room,"id":id}));
        }
    }

    pub(super) fn open_notification(&mut self, session: &str, room: u64, id: u64) {
        if self.settings["notificationSession"] != session || self.signing_out.is_some() {
            return;
        }
        if self.chat.auth != Auth::Open {
            self.alerts.launch = Some((room, id));
            return;
        }
        self.ticket += 1;
        self.alerts.opening = Some((self.ticket, room, id));
        self.chat.request(self.ticket, Call::CheckSession);
    }

    pub(super) fn notification_response(
        &mut self,
        ticket: u64,
        allowed: bool,
        tx: &mut Tx,
    ) -> bool {
        let active = allowed && self.signing_out.is_none() && self.chat.auth == Auth::Open;
        if let Some((_, room, id)) = self
            .alerts
            .opening
            .take_if(|(pending, _, _)| *pending == ticket)
        {
            if active {
                self.receive(
                    Event::Input(json!({"op":"notification","room":room,"id":id}).into()),
                    tx,
                );
            }
            return true;
        }
        if self.alerts.delivery != Some(ticket) {
            return false;
        }
        self.alerts.delivery = None;
        let waiting = std::mem::take(&mut self.alerts.waiting);
        if active
            && self.device_state() == DeviceState::On
            && let Some(device) = &self.device
        {
            for Waiting { alert, expires } in waiting.into_values() {
                if tx.clock() < expires && self.needs_alert(&alert) {
                    device.post(
                        string(&self.settings["notificationSession"]),
                        self.settings["silent"] == true,
                        alert,
                    );
                }
            }
        }
        true
    }

    pub(super) fn device_state(&self) -> DeviceState {
        if self
            .alerts
            .retry
            .as_ref()
            .is_some_and(|retry| retry.prompting)
        {
            return DeviceState::Enabling;
        }
        match self.alerts.permission {
            None => DeviceState::Checking,
            Some(Permission::Denied) => DeviceState::Blocked,
            Some(Permission::NotDetermined) => DeviceState::Off,
            Some(p) if p.is_allowed() => {
                if self.settings["notifications"] == true {
                    DeviceState::On
                } else {
                    DeviceState::Off
                }
            }
            _ => DeviceState::Unavailable,
        }
    }

    pub(super) fn refresh_permission(&mut self) {
        self.alerts.check += 1;
        self.query_permission(false);
    }

    pub(super) fn check_device(&mut self, tx: &mut Tx) {
        if self.alerts.retry.is_none() {
            self.retry_permission(tx, false);
        }
        self.refresh_permission();
    }

    fn retry_permission(&mut self, tx: &mut Tx, prompting: bool) {
        let due = tx.clock() + RETRY_INTERVAL;
        self.alerts.retry = Some(Retry {
            prompting,
            due,
            end: tx.clock() + WAIT_LIMIT,
        });
        tx.wake_at(due);
    }

    fn query_permission(&mut self, ask: bool) {
        let id = self.alerts.check;
        let Some(device) = &self.device else {
            self.permission_result(Permission::Allowed, id, 0.);
            return;
        };
        let waiting_for_answer = !ask && self.alerts.request.is_some();
        let prompting = !ask && self.device_state() == DeviceState::Enabling;
        let session = self.session;
        let handle = self.handle.clone().unwrap();
        device.permission(
            ask,
            Box::new(move |status| {
                if (waiting_for_answer && status == Permission::NotDetermined)
                    || (prompting && status == Permission::Unavailable)
                {
                    return;
                }
                handle.update(move |s, tx| {
                    let current = if ask {
                        s.alerts.request == Some(id)
                    } else {
                        s.alerts.check == id
                    };
                    if current && session == s.session {
                        s.permission_result(status, id, tx.clock());
                    }
                });
            }),
        );
    }

    fn permission_result(&mut self, status: Permission, id: u64, now: f64) {
        if self.alerts.check == id {
            self.alerts.check += 1;
        }
        self.alerts.permission = Some(status);
        self.alerts.retry = None;
        if self.alerts.request.take().is_some() && status.is_allowed() {
            self.enable_alerts(true);
        }
        let mut waiting = std::mem::take(&mut self.alerts.waiting);
        self.alerts.delivery = None;
        if self.signing_out.is_some()
            || self.chat.auth != Auth::Open
            || self.device_state() != DeviceState::On
        {
            return;
        }
        waiting.retain(|_, entry| entry.expires > now && self.needs_alert(&entry.alert));
        if !waiting.is_empty() {
            self.alerts.waiting = waiting;
            self.ticket += 1;
            self.alerts.delivery = Some(self.ticket);
            self.chat.request(self.ticket, Call::CheckSession);
        }
    }

    fn enable_alerts(&mut self, on: bool) {
        if !on {
            self.alerts.delivery = None;
            self.alerts.waiting.clear();
            self.alerts.retry = None;
            self.alerts.check += 1;
        }
        self.settings["notifications"] = json!(on);
        self.version += 1;
        self.persist();
    }

    pub(super) fn poll_permission(&mut self, now: f64, tx: &mut Tx) -> bool {
        let Some(request) = self.alerts.retry.as_mut() else {
            return false;
        };
        if now >= request.end {
            self.alerts.retry = None;
            self.alerts.waiting.retain(|_, note| note.expires > now);
            self.alerts
                .permission
                .get_or_insert(Permission::Unavailable);
            if !self.alerts.waiting.is_empty() {
                self.retry_permission(tx, false);
            }
            self.refresh_permission();
            return true;
        }
        if request.due <= now {
            request.due = (now + RETRY_INTERVAL).min(request.end);
            tx.wake_at(request.due);
            self.query_permission(false);
        } else {
            tx.wake_at(request.due);
        }
        false
    }

    pub(super) fn toggle_device(&mut self, tx: &mut Tx) {
        match self.device_state() {
            DeviceState::On => self.enable_alerts(false),
            DeviceState::Off => {
                self.alerts.check += 1;
                self.alerts.request = Some(self.alerts.check);
                self.retry_permission(tx, true);
                self.query_permission(true);
            }
            _ => {}
        }
    }

    pub(super) fn needs_alert(&self, alert: &Notification) -> bool {
        let room = alert.buffer;
        let reading = self.attending()
            && self.following_live()
            && self.chat.active == Some(room)
            && self.screen == Screen::None;
        !reading
            && !self.chat.alerts_paused()
            && self
                .chat
                .channels
                .iter()
                .any(|c| c.id == room && !c.muted && !c.closed && c.read_up_to < alert.message)
    }

    pub(super) fn notify(&mut self, alert: Notification, tx: &mut Tx) {
        if self.signing_out.is_some()
            || self.chat.auth != Auth::Open
            || self.device.is_none()
            || self.settings["notifications"] != true
            || !self.needs_alert(&alert)
        {
            return;
        }
        let checking = !self.alerts.waiting.is_empty();
        if self
            .alerts
            .waiting
            .get(&alert.buffer)
            .is_none_or(|old| old.alert.message < alert.message)
        {
            self.alerts.waiting.insert(
                alert.buffer,
                Waiting {
                    alert,
                    expires: tx.clock() + WAIT_LIMIT,
                },
            );
        }
        if !checking {
            self.check_device(tx);
        }
    }
}
