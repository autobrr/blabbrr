use crate::Pause;
use rusqlite::Row;

pub const DAY: u64 = 86_400;
const DAILY: u64 = 1_000;
const MINUTE: u64 = 60;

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
