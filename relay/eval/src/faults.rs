use crate::{
    fixture::Account,
    provider::Mode,
    rig::{Driver, Rig},
    traffic::{self, Policy},
};
use anyhow::{Context, Result, ensure};
use blabbrr_relay::Platform::{self, Apple, Google};
use rusqlite::{Connection, ErrorCode};
use std::{
    fs,
    io::Write,
    sync::Arc,
    time::{Duration, Instant},
};
use tokio::time::{sleep, sleep_until};

fn mode(driver: &Driver, platform: Platform, mode: Mode) {
    driver.log.lock().unwrap().modes[platform as usize] = mode;
}

pub async fn providers(extended: bool) -> Result<()> {
    let mut rig = Rig::new().await?;
    let d = rig.driver.clone();
    let apple = rig.register(&Account::new(), Apple).await?;
    let google = rig.register(&Account::new(), Google).await?;
    for (platform, name, phone, peer) in [
        (Apple, "apple", &apple, &google),
        (Google, "google", &google, &apple),
    ] {
        for (fault, label) in [
            (Mode::Down, "503"),
            (Mode::Drop, "closed"),
            (Mode::Expired, "401"),
        ] {
            mode(&d, platform, fault);
            d.once(phone, 502).await?;
            d.once(peer, 201).await?;
            let (code, health) = rig.health().await?;
            ensure!(
                code == 503
                    && health[name]["failed"] == true
                    && health[name]["lastFailureSecondsAgo"].is_number()
            );
            let device_status = d.status(phone).await?.0;
            ensure!(d.status(peer).await?.0 == 200);
            mode(&d, platform, Mode::Ok);
            d.once(phone, 201).await?;
            ensure!(d.status(phone).await?.0 == 200);
            let (code, health) = rig.health().await?;
            ensure!(
                code == 200
                    && health[name]["failed"] == false
                    && health[name]["lastSuccessSecondsAgo"].is_number()
            );
            println!(
                "provider={name} reply={label} relay=502 peer=201 health=503 phone={device_status} recovery=201 health_after=200"
            );
        }
        mode(&d, platform, Mode::Down);
        d.once(phone, 502).await?;
        mode(&d, platform, Mode::Refused);
        d.once(phone, 502).await?;
        let failed = rig.health().await?.0;
        mode(&d, platform, Mode::Ok);
        d.once(phone, 201).await?;
        mode(&d, platform, Mode::Refused);
        d.once(phone, 502).await?;
        d.once(peer, 201).await?;
        let (code, health) = rig.health().await?;
        let device_status = d.status(phone).await?.0;
        ensure!(
            failed == 503 && code == 200 && health[name]["failed"] == false && device_status == 200,
            "a refused send changed health"
        );
        mode(&d, platform, Mode::Ok);
        d.once(phone, 201).await?;
        println!(
            "provider={name} reply=400 relay=502 health_while_failed={failed} health={code} phone={device_status} recovery=201"
        );
        mode(&d, platform, Mode::Slow(Duration::from_millis(120)));
        let (slow, other) = tokio::join!(d.once(phone, 201), d.once(peer, 201));
        let delay = slow?.elapsed;
        ensure!(delay >= Duration::from_millis(120));
        println!(
            "provider={name} delay_ms=120 relay=201 elapsed_ms={} peer_ms={}",
            delay.as_millis(),
            other?.elapsed.as_millis()
        );
        mode(&d, platform, Mode::Ok);
    }
    if extended {
        mode(&d, Apple, Mode::Slow(Duration::from_secs(9)));
        let (slow, other) = tokio::join!(d.once(&apple, 502), async {
            sleep(Duration::from_millis(250)).await;
            d.once(&google, 201).await
        });
        let delay = slow?.elapsed;
        ensure!(delay >= Duration::from_secs(8) && delay < Duration::from_secs(10));
        ensure!(rig.health().await?.0 == 503);
        mode(&d, Apple, Mode::Ok);
        d.once(&apple, 201).await?;
        println!(
            "provider=apple delay_ms=9000 relay=502 elapsed_ms={} peer_ms={} recovery=201",
            delay.as_millis(),
            other?.elapsed.as_millis()
        );
    }
    for (platform, phone) in [(Apple, &apple), (Google, &google)] {
        mode(&d, platform, Mode::Gone);
        d.once(phone, 410).await?;
        d.once(phone, 404).await?;
        ensure!(d.status(phone).await?.0 == 404);
        println!("provider={platform:?} gone=410 second=404 status=404");
    }
    rig.stop().await?;
    ensure!(rig.stats()?["phones"] == 0);
    Ok(())
}

pub async fn damage() -> Result<()> {
    let mut rig = Rig::new().await?;
    let phone = rig.register(&Account::new(), Apple).await?;
    rig.driver.once(&phone, 201).await?;
    rig.stop().await?;
    let db = rig.database();
    let wal = db.with_extension("sqlite-wal");
    let wal_bytes = fs::metadata(&wal).map_or(0, |m| m.len());
    if wal_bytes > 0 {
        let previous = fs::read(&db)?;
        fs::OpenOptions::new()
            .write(true)
            .open(&db)?
            .write_all(&[0; 16])?;
        let reopened = rig.start().await?;
        if reopened {
            rig.driver.once(&phone, 201).await?;
            rig.stop().await?;
        } else {
            fs::write(&db, previous)?;
        }
        println!("damage wal_bytes={wal_bytes} reopened_with_wal={reopened}");
    }
    Connection::open(&db)?.execute_batch("PRAGMA wal_checkpoint(TRUNCATE);")?;
    ensure!(fs::metadata(&wal).map_or(0, |m| m.len()) == 0);
    let clean = fs::read(&db)?;
    ensure!(clean.starts_with(b"SQLite format 3\0"));
    fs::OpenOptions::new()
        .write(true)
        .open(&db)?
        .write_all(&[0; 16])?;
    let damaged = fs::read(&db)?;
    ensure!(
        clean != damaged && !rig.start().await?,
        "damaged database accepted"
    );
    ensure!(fs::read(&db)? == damaged, "damaged file changed");
    fs::write(&db, clean)?;
    ensure!(rig.start().await?);
    rig.driver.once(&phone, 201).await?;
    rig.stop().await?;
    println!("damage header=invalid startup=rejected unchanged=true restored=201");
    Ok(())
}

pub async fn restart() -> Result<()> {
    let mut rig = Rig::new().await?;
    let phones = Arc::new(rig.phones(128).await?);
    let driver = rig.driver.clone();
    for platform in [Apple, Google] {
        mode(&driver, platform, Mode::Slow(Duration::from_millis(40)));
    }
    let start = Instant::now() + Duration::from_millis(100);
    let pressure = traffic::run(
        driver.clone(),
        phones,
        start,
        "restart",
        500,
        5,
        Policy::Restart,
    );
    let operation = async {
        sleep_until((start + Duration::from_secs(2)).into()).await;
        let pending = driver.log.lock().unwrap().in_flight();
        let stopped = Instant::now();
        rig.stop().await?;
        let drain = stopped.elapsed();
        sleep(Duration::from_secs(1)).await;
        ensure!(rig.start().await?);
        println!(
            "restart in_provider={pending} drain_ms={} total_gap_ms={}",
            drain.as_millis(),
            stopped.elapsed().as_millis()
        );
        ensure!(pending > 0);
        Ok::<_, anyhow::Error>(())
    };
    let (result, restarted) = tokio::join!(pressure, operation);
    restarted?;
    rig.stop().await?;
    let observed = driver.log.lock().unwrap().accepted();
    println!("restart delivered={observed}");
    result?.verify(Policy::Restart)?;
    ensure!(observed == 2500);
    Ok(())
}

pub async fn disk() -> Result<()> {
    let probe = Connection::open_in_memory()?;
    let pages: i64 = probe.query_row("PRAGMA max_page_count", [], |row| row.get(0))?;
    ensure!(
        pages == 96,
        "build this scenario with LIBSQLITE3_FLAGS=SQLITE_MAX_PAGE_COUNT=96"
    );
    let page_size: i64 = probe.query_row("PRAGMA page_size", [], |row| row.get(0))?;
    probe.execute("CREATE TABLE probe(data BLOB)", [])?;
    let err = probe
        .execute("INSERT INTO probe VALUES(zeroblob(?))", [pages * page_size])
        .unwrap_err();
    ensure!(err.sqlite_error_code() == Some(ErrorCode::DiskFull));
    let mut rig = Rig::new().await?;
    let mut phones = Vec::new();
    for _ in 0..1500 {
        let (code, phone) = rig.try_register(&Account::new(), Apple).await?;
        match phone {
            Some(phone) => phones.push(phone),
            None => {
                ensure!(code == 503);
                break;
            }
        }
    }
    ensure!(
        !phones.is_empty() && phones.len() < 1500,
        "expected a full database"
    );
    println!(
        "disk sqlite_full=true page_cap={pages} page_size={page_size} phones={} next_registration=503",
        phones.len()
    );
    let d = rig.driver.clone();
    let version = |i: usize| format!("blabbrr/1.0.{i} (linux amd64)");
    let mut queued = None;
    for (i, phone) in phones.iter().enumerate() {
        let topic = d.plan(phone);
        let reply = d.push_version(phone, topic, &version(i)).await;
        let receipt = d.log.lock().unwrap().receipt(topic);
        ensure!(
            reply.code == 201 && receipt.attempts == 1 && receipt.accepted == 1,
            "push {i} answered {} after {} provider attempts",
            reply.code,
            receipt.attempts
        );
        if rig.health().await?.0 != 200 {
            queued = Some(i);
            break;
        }
    }
    let queued = queued.context("counters never failed to save")?;
    let next = queued + 1;
    ensure!(phones.len() > next + 256, "too few phones to free space");
    let topic = d.plan(&phones[next]);
    let first = d.push_version(&phones[next], topic, &version(next)).await;
    let health = rig.health().await?.0;
    let status = d.status(&phones[next]).await?.0;
    sleep(Duration::from_secs(5)).await;
    let retry = d.push_version(&phones[next], topic, &version(next)).await;
    let attempts = d.log.lock().unwrap().receipt(topic).attempts;
    println!(
        "disk accepted_while_full={queued} reply=201 health={health} status={status} next=503 retry={} provider_attempts={attempts}",
        retry.code
    );
    ensure!(
        first.code == 503 && retry.code == 503 && attempts == 0 && health == 503 && status == 503,
        "relay did not refuse new work while storage was full"
    );
    let freed = Connection::open(rig.database())?;
    freed.busy_timeout(Duration::from_secs(5))?;
    let deleted = freed.execute(
        "DELETE FROM devices WHERE rowid > (SELECT max(rowid) - 256 FROM devices)",
        [],
    )?;
    let free: i64 = freed.query_row("PRAGMA freelist_count", [], |row| row.get(0))?;
    drop(freed);
    let (health, report) = rig.health().await?;
    let topic = d.plan(&phones[next]);
    let resumed = d.push_version(&phones[next], topic, &version(next)).await;
    let accepted = d.log.lock().unwrap().receipt(topic).accepted;
    println!(
        "disk freed_devices={deleted} free_pages={free} health={health} push={} provider_accepted={accepted}",
        resumed.code
    );
    ensure!(health == 200 && report["apple"]["failed"] == false);
    ensure!(resumed.code == 201 && accepted == 1);
    rig.stop().await?;
    let stats = rig.stats()?;
    let stored: u64 = stats["daily"]
        .as_array()
        .unwrap()
        .iter()
        .map(|day| day["accepted"].as_u64().unwrap())
        .sum();
    let saved = stats["active"]
        .as_array()
        .unwrap()
        .iter()
        .any(|row| row["version"] == format!("1.0.{queued}"));
    let delivered = d.log.lock().unwrap().accepted();
    let on_disk = Connection::open(rig.database())?;
    let used: i64 = on_disk.query_row("PRAGMA page_count", [], |row| row.get(0))?;
    let integrity: String = on_disk.query_row("PRAGMA quick_check", [], |row| row.get(0))?;
    println!(
        "disk pages={used} integrity_ok={} delivered={delivered} stored={stored} queued_version_saved={saved}",
        integrity == "ok"
    );
    ensure!(used <= pages && integrity == "ok");
    ensure!(
        delivered as u64 == stored && saved,
        "provider acceptances differ from recorded acceptances"
    );
    Ok(())
}
