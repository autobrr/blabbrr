use crate::{
    Device, Error, Outcome, Pause, Platform, Registration, Result, auth,
    limits::{Counts, DAY, Kept},
};
use rusqlite::{Connection, OpenFlags, OptionalExtension, Transaction, params};
use serde_json::{Value, json};
use std::{
    collections::{BTreeMap, HashMap, VecDeque},
    fs,
    io::ErrorKind,
    net::IpAddr,
    os::unix::fs::{MetadataExt, OpenOptionsExt},
    path::Path,
    time::Duration,
};
use tokio::sync::{mpsc, oneshot};

fn connect(path: &Path, flags: OpenFlags) -> Result<Connection> {
    let path = std::path::absolute(path).map_err(|_| Error::Unavailable)?;
    let parent = path
        .parent()
        .ok_or(Error::Unavailable)?
        .canonicalize()
        .map_err(|_| Error::Unavailable)?;
    let path = parent.join(path.file_name().ok_or(Error::Unavailable)?);
    if flags.contains(OpenFlags::SQLITE_OPEN_CREATE)
        && let Err(e) = fs::OpenOptions::new()
            .write(true)
            .create_new(true)
            .mode(0o600)
            .open(&path)
        && e.kind() != ErrorKind::AlreadyExists
    {
        return Err(Error::Unavailable);
    }
    let meta = fs::symlink_metadata(&path).map_err(|_| Error::Unavailable)?;
    if !meta.is_file()
        || meta.uid() != rustix::process::geteuid().as_raw()
        || meta.mode() & 0o077 != 0
    {
        return Err(Error::Unavailable);
    }
    Ok(Connection::open_with_flags(
        path,
        (flags - OpenFlags::SQLITE_OPEN_CREATE) | OpenFlags::SQLITE_OPEN_NOFOLLOW,
    )?)
}

type Job = Box<dyn FnOnce(&mut Store) + Send>;

#[derive(Clone)]
pub struct Database(mpsc::Sender<Job>);

impl Database {
    pub fn open(path: &Path, now: u64) -> Result<Self> {
        let mut db = connect(
            path,
            OpenFlags::SQLITE_OPEN_READ_WRITE | OpenFlags::SQLITE_OPEN_CREATE,
        )?;
        db.busy_timeout(Duration::from_millis(500))?;
        db.execute_batch(include_str!("schema.sql"))?;
        prune(&mut db, now)?;
        let (tx, mut rx) = mpsc::channel::<Job>(1024);
        std::thread::Builder::new()
            .name("relay-store".into())
            .spawn(move || {
                let mut store = Store {
                    db,
                    pending: HashMap::new(),
                    unwritten: VecDeque::new(),
                    refused: BTreeMap::new(),
                    kept: Kept::default(),
                    kept_longer: Kept::default(),
                    next_prune: now + 3600,
                    next_count: now + 60,
                };
                while let Some(job) = rx.blocking_recv() {
                    job(&mut store);
                }
            })
            .map_err(|_| Error::Unavailable)?;
        Ok(Self(tx))
    }

    pub async fn run<T: Send + 'static>(
        &self,
        f: impl FnOnce(&mut Store) -> Result<T> + Send + 'static,
    ) -> Result<T> {
        let (tx, rx) = oneshot::channel();
        self.0
            .send(Box::new(move |db| {
                let _ = tx.send(f(db));
            }))
            .await
            .map_err(|_| Error::Unavailable)?;
        rx.await.map_err(|_| Error::Unavailable)?
    }
}

impl From<rusqlite::Error> for Error {
    fn from(_: rusqlite::Error) -> Self {
        Self::Unavailable
    }
}

pub struct Store {
    db: Connection,
    pending: HashMap<String, u64>,
    unwritten: VecDeque<Receipt>,
    refused: BTreeMap<u64, u64>,
    kept: Kept,
    kept_longer: Kept,
    next_prune: u64,
    next_count: u64,
}

pub struct Permit(Device);

impl Permit {
    pub fn device(&self) -> &Device {
        &self.0
    }
}

fn prune(db: &mut Connection, now: u64) -> Result<()> {
    let tx = db.transaction()?;
    tx.execute(
        "DELETE FROM devices WHERE (last_used IS NULL AND created <= ?1 - 86400)
        OR last_used <= ?1 / 86400 - 60",
        [now],
    )?;
    tx.execute(
        "DELETE FROM accounts WHERE blocked = 0 AND day < ?1 / 86400 - 1
        AND NOT EXISTS (SELECT 1 FROM devices WHERE devices.public_key = accounts.public_key)",
        [now],
    )?;
    tx.commit()?;
    Ok(())
}

fn account(tx: &Transaction<'_>, key: &str) -> Result<()> {
    tx.execute(
        "INSERT OR IGNORE INTO accounts(public_key) VALUES (?)",
        [key],
    )?;
    Ok(())
}

fn platform_for(name: &str) -> Result<Platform> {
    match name {
        "apple" => Ok(Platform::Apple),
        "google" => Ok(Platform::Google),
        _ => Err(Error::Unavailable),
    }
}

fn counts(db: &Connection, key: &str) -> Result<Counts> {
    db.prepare_cached("SELECT day, accepted, second, buckets FROM accounts WHERE public_key = ?")?
        .query_row([key], Counts::read)
        .optional()?
        .ok_or(Error::Missing)
}

impl Store {
    pub fn maintain(&mut self, now: u64) -> Result<()> {
        self.kept.expire(now);
        self.kept_longer.expire(now);
        while let Some(receipt) = self.unwritten.front() {
            receipt.write(&mut self.db)?;
            self.unwritten.pop_front();
        }
        if now >= self.next_prune {
            prune(&mut self.db, now)?;
            self.next_prune = now + 3600;
        }
        if now >= self.next_count {
            self.next_count = now + 60;
            let _retried_next_minute = self.write_refusals();
        }
        Ok(())
    }

    pub fn close(&mut self, now: u64) -> Result<()> {
        self.maintain(now)?;
        self.write_refusals()
    }

    fn write_refusals(&mut self) -> Result<()> {
        if self.refused.is_empty() {
            return Ok(());
        }
        let tx = self.db.transaction()?;
        for (day, count) in &self.refused {
            tx.prepare_cached(
                "INSERT INTO totals(day, refused) VALUES (?,?)
                ON CONFLICT(day) DO UPDATE SET refused = refused + excluded.refused",
            )?
            .execute(params![day, count])?;
        }
        tx.commit()?;
        self.refused.clear();
        Ok(())
    }

    pub fn register(&mut self, id: &str, hash: &[u8], body: Registration, now: u64) -> Result<()> {
        self.maintain(now)?;
        let tx = self.db.transaction()?;
        account(&tx, &body.public_key)?;
        tx.execute(
            "INSERT INTO devices (id, secret_hash, platform, token, public_key, created)
            VALUES (?,?,?,?,?,?)",
            params![
                id,
                hash,
                body.platform.name(),
                body.token,
                body.public_key,
                now
            ],
        )?;
        tx.commit()?;
        Ok(())
    }

    pub fn change(
        &mut self,
        id: &str,
        hash: &[u8],
        body: Option<Registration>,
        now: u64,
    ) -> Result<()> {
        self.maintain(now)?;
        let tx = self.db.transaction()?;
        let changed = match body {
            Some(update) => {
                account(&tx, &update.public_key)?;
                tx.execute(
                    "UPDATE devices SET token = ?, public_key = ?, revision = revision + (token != ?1 OR public_key != ?2)
                    WHERE id = ? AND secret_hash = ? AND platform = ?
                    AND (last_used IS NOT NULL OR created > ? - 86400)",
                    params![
                        update.token,
                        update.public_key,
                        id,
                        hash,
                        update.platform.name(),
                        now
                    ],
                )?
            }
            None => tx.execute(
                "DELETE FROM devices WHERE id = ? AND secret_hash = ?",
                params![id, hash],
            )?,
        };
        if changed != 1 {
            return Err(Error::Missing);
        }
        tx.commit()?;
        Ok(())
    }

    pub fn confirm(&mut self, id: &str, key: &str, source: IpAddr, now: u64) -> Result<()> {
        self.maintain(now)?;
        let day = now / DAY;
        let tx = self.db.transaction()?;
        let last_used: Option<u64> = tx
            .prepare_cached(
                "SELECT last_used FROM devices JOIN accounts USING(public_key)
                WHERE id = ?1 AND public_key = ?2 AND blocked = 0
                AND (last_used > ?3 / 86400 - 60 OR (last_used IS NULL AND created > ?3 - 86400))",
            )?
            .query_row(params![id, key, now], |row| row.get(0))
            .optional()?
            .ok_or(Error::Missing)?;
        if last_used >= Some(day) {
            return Ok(());
        }
        let kept = match last_used {
            None => &mut self.kept,
            Some(_) => &mut self.kept_longer,
        };
        kept.check(key, source)
            .map_err(|pause| Error::Limited(pause, now))?;
        tx.prepare_cached("UPDATE devices SET last_used = ? WHERE id = ?")?
            .execute(params![day, id])?;
        tx.commit()?;
        kept.add(key, source, now);
        Ok(())
    }

    pub fn status(&mut self, id: &str, hash: &[u8], now: u64) -> Result<(Platform, Option<Pause>)> {
        self.maintain(now)?;
        let (key, platform, blocked): (String, String, bool) = self
            .db
            .prepare_cached(
                "SELECT public_key, platform, blocked FROM devices JOIN accounts USING(public_key)
            WHERE id = ? AND secret_hash = ? AND (last_used IS NOT NULL OR created > ? - 86400)",
            )?
            .query_row(params![id, hash, now], |row| {
                Ok((row.get(0)?, row.get(1)?, row.get(2)?))
            })
            .optional()?
            .ok_or(Error::Missing)?;
        if blocked {
            return Err(Error::Forbidden);
        }
        let mut current = counts(&self.db, &key)?;
        current.advance(now);
        Ok((
            platform_for(&platform)?,
            current.pause(now, self.pending.get(&key).copied().unwrap_or(0)),
        ))
    }

    pub fn destination(&mut self, id: String, now: u64) -> Result<Device> {
        self.maintain(now)?;
        let (platform, token, key, revision, blocked): (String, String, String, i64, bool) = self
            .db
            .prepare_cached(
                "SELECT platform, token, public_key, revision, blocked
                FROM devices JOIN accounts USING(public_key) WHERE id = ?
                AND (last_used IS NOT NULL OR created > ? - 86400)",
            )?
            .query_row(params![id, now], |row| {
                Ok((
                    row.get(0)?,
                    row.get(1)?,
                    row.get(2)?,
                    row.get(3)?,
                    row.get(4)?,
                ))
            })
            .optional()?
            .ok_or(Error::Missing)?;
        if blocked {
            return Err(Error::Forbidden);
        }
        Ok(Device {
            id,
            token,
            key,
            revision,
            platform: platform_for(&platform)?,
        })
    }

    pub fn reserve(&mut self, verified: auth::Verified, now: u64) -> Result<Permit> {
        self.maintain(now)?;
        let target = verified.device();
        let mut current = self
            .db
            .prepare_cached(
                "SELECT day, accepted, second, buckets
            FROM devices JOIN accounts USING(public_key)
            WHERE id = ? AND revision = ? AND public_key = ? AND blocked = 0",
            )?
            .query_row(
                params![target.id, target.revision, target.key],
                Counts::read,
            )
            .optional()?
            .ok_or(Error::Forbidden)?;
        current.advance(now);
        let pending = self.pending.get(&target.key).copied().unwrap_or(0);
        if let Some(pause) = current.pause(now, pending) {
            *self.refused.entry(now / DAY).or_default() += 1;
            return Err(Error::Limited(pause, now));
        }
        *self.pending.entry(target.key.clone()).or_default() += 1;
        Ok(Permit(verified.into_device()))
    }

    pub fn finish(
        &mut self,
        permit: Permit,
        result: Outcome,
        now: u64,
        version: String,
        country: String,
    ) -> Result<Outcome> {
        let target = permit.0;
        if let Some(count) = self.pending.get_mut(&target.key) {
            *count -= 1;
            if *count == 0 {
                self.pending.remove(&target.key);
            }
        }
        let receipt = Receipt {
            key: target.key,
            id: target.id,
            revision: target.revision,
            outcome: result,
            at: now,
            version,
            country,
        };
        if self.unwritten.is_empty()
            && let Ok(answer) = receipt.write(&mut self.db)
        {
            return Ok(answer);
        }
        self.unwritten.push_back(receipt);
        if result == Outcome::Accepted {
            Ok(result)
        } else {
            Err(Error::Unavailable)
        }
    }
}

struct Receipt {
    key: String,
    id: String,
    revision: i64,
    outcome: Outcome,
    at: u64,
    version: String,
    country: String,
}

impl Receipt {
    fn write(&self, db: &mut Connection) -> Result<Outcome> {
        let tx = db.transaction()?;
        let now = self.at;
        let result = self.outcome;
        let mut day = now / DAY;
        let success = result == Outcome::Accepted;
        let mut answer = result;
        if success {
            let mut current = match counts(&tx, &self.key) {
                Err(Error::Missing) => {
                    account(&tx, &self.key)?;
                    counts(&tx, &self.key)?
                }
                current => current?,
            };
            let at = now.max(current.second);
            day = at / DAY;
            if current.accept(at) {
                tx.prepare_cached(
                    "INSERT INTO active VALUES (?,?,?,1)
                    ON CONFLICT(day, version, country) DO UPDATE SET accounts = accounts + 1",
                )?
                .execute(params![day, self.version, self.country])?;
            }
            tx.prepare_cached(
                "UPDATE accounts SET day = ?, accepted = ?, second = ?, buckets = ?
                WHERE public_key = ?",
            )?
            .execute(params![
                current.day,
                current.accepted,
                current.second,
                current.buckets,
                self.key
            ])?;
            tx.prepare_cached(
                "UPDATE devices SET last_used = ?1 WHERE id = ?2 AND revision = ?3
                AND (last_used IS NULL OR last_used < ?1)",
            )?
            .execute(params![day, self.id, self.revision])?;
        } else if result == Outcome::Gone
            && tx
                .prepare_cached("DELETE FROM devices WHERE id = ? AND revision = ?")?
                .execute(params![self.id, self.revision])?
                == 0
        {
            answer = Outcome::Failed;
        }
        tx.prepare_cached("INSERT INTO totals(day, accepted, failures) VALUES (?,?,?)
            ON CONFLICT(day) DO UPDATE SET accepted = accepted + excluded.accepted, failures = failures + excluded.failures")?
            .execute(params![day, success, !success])?;
        tx.commit()?;
        Ok(answer)
    }
}

pub fn set_blocked(path: &Path, public_key: &str, blocked: bool) -> Result<()> {
    auth::key(public_key).ok_or(Error::Invalid)?;
    let db = connect(path, OpenFlags::SQLITE_OPEN_READ_WRITE)?;
    db.execute(
        "INSERT INTO accounts(public_key, blocked) VALUES (?,?)
        ON CONFLICT(public_key) DO UPDATE SET blocked = excluded.blocked",
        params![public_key, blocked],
    )?;
    Ok(())
}

pub fn stats(path: &Path) -> Result<Value> {
    let db = connect(path, OpenFlags::SQLITE_OPEN_READ_ONLY)?;
    let phones: u64 = db.query_row("SELECT COUNT(*) FROM devices", [], |row| row.get(0))?;
    let daily = db.prepare("SELECT date(day*86400, 'unixepoch'),accepted,refused,failures FROM totals ORDER BY day")?
        .query_map([], |row| Ok(json!({"day":row.get::<_,String>(0)?, "accepted":row.get::<_,u64>(1)?,
            "refused":row.get::<_,u64>(2)?, "failures":row.get::<_,u64>(3)?})))?
        .collect::<rusqlite::Result<Vec<_>>>()?;
    let active = db.prepare("SELECT date(day*86400, 'unixepoch'),version,country,accounts FROM active ORDER BY day,version,country")?
        .query_map([], |row| Ok(json!({"day":row.get::<_,String>(0)?, "version":row.get::<_,String>(1)?,
            "country":row.get::<_,String>(2)?, "accounts":row.get::<_,u64>(3)?})))?
        .collect::<rusqlite::Result<Vec<_>>>()?;
    Ok(json!({"phones":phones, "daily":daily, "active":active}))
}
