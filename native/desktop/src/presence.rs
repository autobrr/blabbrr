use super::*;
use rune::{AppHandle, PowerEvent};
use std::time::Duration;

const IDLE: Duration = Duration::from_secs(120);
const CHECK: Duration = Duration::from_secs(10);

#[derive(Default)]
pub(super) struct Presence {
    idle: Option<bool>,
    locked: bool,
    told: Option<&'static str>,
}

impl Presence {
    fn activity(&self, typed: bool) -> Option<&'static str> {
        match self.idle {
            _ if self.locked => Some("idle"),
            Some(true) => Some("idle"),
            Some(false) => Some("active"),
            None => typed.then_some("input"),
        }
    }
}

impl Window {
    pub(super) fn tell_presence(&mut self) {
        self.presence.told = None;
        self.update_presence(false);
    }

    pub(super) fn power_changed(&mut self, event: PowerEvent) {
        match event {
            PowerEvent::WillSleep | PowerEvent::DidWake { user: false } => {
                return self.tell_activity("idle");
            }
            PowerEvent::ScreenLocked | PowerEvent::SessionInactive => self.presence.locked = true,
            PowerEvent::ScreenUnlocked | PowerEvent::SessionActive => self.presence.locked = false,
            _ => {}
        }
        self.update_presence(false);
    }

    fn device_idle(&mut self, idle: Option<bool>) {
        self.presence.idle = idle;
        let typed = rune::last_input().is_some_and(|at| at.elapsed() < CHECK);
        self.update_presence(typed);
    }

    fn update_presence(&mut self, typed: bool) {
        if let Some(activity) = self.presence.activity(typed) {
            self.tell_activity(activity);
        }
    }

    fn tell_activity(&mut self, activity: &'static str) {
        if activity == "input" || self.presence.told != Some(activity) {
            self.presence.told = Some(activity);
            self.chat.note_activity(activity);
        }
    }
}

fn tell(handle: &AppHandle<Window>, idle: Option<bool>) {
    handle.update_if(move |s, _| {
        s.device_idle(idle);
        false
    });
}

pub(super) fn watch(handle: AppHandle<Window>) {
    std::thread::spawn(move || {
        #[cfg(target_os = "linux")]
        let _ = wayland::watch(&handle);
        let mut known = None;
        loop {
            let idle = rune::system_idle_time().map(|time| time >= IDLE);
            if idle.is_none() || idle != known {
                tell(&handle, idle);
            }
            known = idle;
            std::thread::sleep(CHECK);
        }
    });
}

#[cfg(target_os = "linux")]
mod wayland {
    use super::{IDLE, Window, tell};
    use rune::AppHandle;
    use wayland_client::{
        Connection, Dispatch, Proxy, QueueHandle, delegate_noop,
        globals::{GlobalListContents, registry_queue_init},
        protocol::{wl_registry, wl_seat::WlSeat},
    };
    use wayland_protocols::ext::idle_notify::v1::client::{
        ext_idle_notification_v1::{Event, ExtIdleNotificationV1},
        ext_idle_notifier_v1::ExtIdleNotifierV1,
    };

    struct Watcher(AppHandle<Window>);

    impl Dispatch<ExtIdleNotificationV1, ()> for Watcher {
        fn event(
            watcher: &mut Self,
            _: &ExtIdleNotificationV1,
            event: Event,
            (): &(),
            _: &Connection,
            _: &QueueHandle<Self>,
        ) {
            match event {
                Event::Idled => tell(&watcher.0, Some(true)),
                Event::Resumed => tell(&watcher.0, Some(false)),
                _ => {}
            }
        }
    }

    impl Dispatch<wl_registry::WlRegistry, GlobalListContents> for Watcher {
        fn event(
            _: &mut Self,
            _: &wl_registry::WlRegistry,
            _: wl_registry::Event,
            _: &GlobalListContents,
            _: &Connection,
            _: &QueueHandle<Self>,
        ) {
        }
    }

    delegate_noop!(Watcher: ExtIdleNotifierV1);
    delegate_noop!(Watcher: ignore WlSeat);

    pub(super) fn watch(handle: &AppHandle<Window>) -> Option<()> {
        if std::env::var_os("WAYLAND_SOCKET").is_some() {
            return None;
        }
        let connection = Connection::connect_to_env().ok()?;
        let (globals, mut queue) = registry_queue_init::<Watcher>(&connection).ok()?;
        let events = queue.handle();
        let notifier: ExtIdleNotifierV1 = globals.bind(&events, 1..=2, ()).ok()?;
        let seat: WlSeat = globals.bind(&events, 1..=1, ()).ok()?;
        let limit = IDLE.as_millis() as u32;
        if notifier.version() >= 2 {
            notifier.get_input_idle_notification(limit, &seat, &events, ());
        } else {
            notifier.get_idle_notification(limit, &seat, &events, ());
        }
        tell(handle, Some(false));
        let mut watcher = Watcher(handle.clone());
        loop {
            queue.blocking_dispatch(&mut watcher).ok()?;
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_locked_or_idle_device_is_idle_and_unknown_ones_count_typing() {
        let presence = |idle, locked| Presence {
            idle,
            locked,
            told: None,
        };
        for (idle, locked, typed, activity) in [
            (Some(false), false, false, Some("active")),
            (Some(true), false, true, Some("idle")),
            (Some(false), true, true, Some("idle")),
            (None, true, true, Some("idle")),
            (None, false, true, Some("input")),
            (None, false, false, None),
        ] {
            assert_eq!(presence(idle, locked).activity(typed), activity);
        }
    }

    #[test]
    fn waking_or_unlocking_makes_an_active_device_active_again() {
        let mut window = Window::default();
        window.device_idle(Some(false));
        assert_eq!(window.presence.told, Some("active"));
        window.power_changed(PowerEvent::WillSleep);
        assert_eq!(window.presence.told, Some("idle"));
        window.power_changed(PowerEvent::DidWake { user: false });
        assert_eq!(window.presence.told, Some("idle"));
        window.power_changed(PowerEvent::DidWake { user: true });
        assert_eq!(window.presence.told, Some("active"));
        window.power_changed(PowerEvent::ScreenLocked);
        window.power_changed(PowerEvent::DidWake { user: true });
        assert_eq!(window.presence.told, Some("idle"));
        window.power_changed(PowerEvent::ScreenUnlocked);
        assert_eq!(window.presence.told, Some("active"));
    }

    #[test]
    fn signing_out_keeps_what_is_known_about_the_device() {
        let mut window = Window::default();
        window.device_idle(Some(false));
        window.clear_local_session();
        window.tell_presence();
        assert_eq!(window.presence.told, Some("active"));
    }
}
