use crate::Pause;
use rusqlite::Row;
use std::{
    collections::HashMap,
    net::{IpAddr, Ipv6Addr},
};

pub const DAY: u64 = 86_400;
const DAILY: u64 = 1_000;
const MINUTE: u64 = 60;
const HOUR: u64 = 3_600;
const KEPT: u32 = 500;
const KEPT_PER_SOURCE: u32 = 100;
const KEPT_PER_KEY: u32 = 20;

pub struct Counts {
    pub day: i64,
    pub accepted: u64,
    pub second: u64,
    pub buckets: [u8; 60],
}

impl Counts {
    pub fn read(row: &Row<'_>) -> rusqlite::Result<Self> {
        Ok(Self {
            day: row.get(0)?,
            accepted: row.get(1)?,
            second: row.get(2)?,
            buckets: row.get(3)?,
        })
    }

    pub fn advance(&mut self, now: u64) {
        let elapsed = now.saturating_sub(self.second).min(MINUTE) as usize;
        if elapsed > 0 {
            self.buckets.rotate_left(elapsed);
            self.buckets[60 - elapsed..].fill(0);
            self.second = now;
        }
    }

    pub fn pause(&self, now: u64, pending: u64) -> Option<Pause> {
        let now = now.max(self.second);
        let today = now / DAY;
        let accepted = if self.day == today as i64 {
            self.accepted
        } else {
            0
        };
        let mut recent: u64 = self.buckets.iter().map(|&count| u64::from(count)).sum();
        let mut pause = None;
        if accepted + pending >= DAILY {
            let until = if accepted >= DAILY {
                (today + 1) * DAY
            } else {
                now + 1
            };
            pause = Some(Pause {
                reason: "daily",
                until,
            });
        }
        if recent + pending >= MINUTE {
            let seconds = self
                .buckets
                .iter()
                .position(|&count| {
                    recent -= u64::from(count);
                    recent + pending < MINUTE
                })
                .map_or(1, |i| i as u64 + 1);
            let until = now + seconds;
            if pause.is_none_or(|p| until > p.until) {
                pause = Some(Pause {
                    reason: "minute",
                    until,
                });
            }
        }
        pause
    }

    pub fn accept(&mut self, now: u64) -> bool {
        self.advance(now);
        let day = (now / DAY) as i64;
        let first = self.day != day;
        if first {
            self.day = day;
            self.accepted = 0;
        }
        self.accepted += 1;
        self.buckets[59] += 1;
        first
    }
}

#[derive(Default)]
pub struct Kept {
    until: u64,
    total: u32,
    sources: HashMap<IpAddr, u32>,
    keys: HashMap<String, u32>,
}

impl Kept {
    pub fn expire(&mut self, now: u64) {
        if now >= self.until {
            *self = Self::default();
        }
    }

    pub fn check(&self, key: &str, source: IpAddr) -> Result<(), Pause> {
        let from_source = self.sources.get(&network(source)).copied();
        let for_key = self.keys.get(key).copied();
        if self.total >= KEPT
            || from_source >= Some(KEPT_PER_SOURCE)
            || for_key >= Some(KEPT_PER_KEY)
        {
            return Err(Pause {
                reason: "confirmations",
                until: self.until,
            });
        }
        Ok(())
    }

    pub fn add(&mut self, key: &str, source: IpAddr, now: u64) {
        if self.total == 0 {
            self.until = now + HOUR;
        }
        self.total += 1;
        *self.sources.entry(network(source)).or_default() += 1;
        *self.keys.entry(key.into()).or_default() += 1;
    }
}

fn network(source: IpAddr) -> IpAddr {
    match source.to_canonical() {
        IpAddr::V6(ip) => Ipv6Addr::from_bits(ip.to_bits() >> 64 << 64).into(),
        ip => ip,
    }
}
