use crate::{fixture::Account, rig::Rig};
use anyhow::{Result, ensure};
use blabbrr_relay::Platform::{Apple, Google};
use serde_json::Value;
use std::time::{Duration, SystemTime, UNIX_EPOCH};
use tokio::time::sleep;

fn now() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap()
        .as_secs()
}

pub async fn run(daily: bool) -> Result<()> {
    ensure!(
        !daily || now() % 86400 < 86400 - 1100,
        "run daily limits away from UTC midnight"
    );
    let mut rig = Rig::new().await?;
    let a = Account::new();
    let b = Account::new();
    let phones = [
        rig.register(&a, Apple).await?,
        rig.register(&a, Google).await?,
    ];
    let peer = rig.register(&b, Google).await?;
    let d = rig.driver.clone();
    let mut wrong = phones[0].clone();
    wrong.auth = b.auth.clone();
    d.once(&wrong, 403).await?;
    let mut accepted = 0;
    let rounds = if daily { 17 } else { 1 };
    for round in 0..rounds {
        if round != 0 {
            sleep(Duration::from_secs(61)).await;
        }
        for phone in &phones {
            let (code, value) = d.status(phone).await?;
            ensure!(
                code == 200 && value["pause"].is_null(),
                "pause failed to clear"
            );
        }
        let count = if round == 16 { 40 } else { 60 };
        for i in 0..count {
            d.once(&phones[i % 2], 201).await?;
        }
        accepted += count;
        let before = now();
        let refused = d.once(&phones[round % 2], 429).await?;
        let after = now();
        let pause: Value = serde_json::from_slice(&refused.body)?;
        let reason = if round == 16 { "daily" } else { "minute" };
        ensure!(pause["reason"] == reason);
        let until = pause["until"].as_u64().unwrap_or(0);
        let retry = refused.retry_after.unwrap_or(0);
        ensure!(retry > 0 && (before + retry..=after + retry).contains(&until));
        if round == 16 {
            ensure!(until == (after / 86400 + 1) * 86400);
        } else {
            ensure!(retry <= 60);
        }
        for phone in &phones {
            let (status, value) = d.status(phone).await?;
            ensure!(
                status == 200 && value["pause"] == pause,
                "phone pause mismatch"
            );
        }
        let (status, value) = d.status(&peer).await?;
        ensure!(status == 200 && value["pause"].is_null());
        d.once(&peer, 201).await?;
        println!(
            "limits accepted_a={accepted} accepted_b={} paused={reason} retry_seconds={retry}",
            round + 1
        );
    }
    rig.stop().await?;
    let stats = rig.stats()?;
    if stats["daily"].as_array().is_some_and(|v| v.len() == 1) {
        ensure!(stats["active"][0]["accounts"] == 2);
        ensure!(stats["daily"][0]["accepted"] == accepted + rounds);
        ensure!(stats["daily"][0]["refused"] == rounds);
    }
    ensure!(d.log.lock().unwrap().accepted() == accepted + rounds);
    Ok(())
}

pub async fn bindings() -> Result<()> {
    let mut rig = Rig::new().await?;
    let a = Account::new();
    let b = Account::new();
    let keep = rig.register(&a, Apple).await?;
    let old = rig.register(&a, Google).await?;
    let peer = rig.register(&b, Google).await?;
    let d = &rig.driver;
    for _ in 0..59 {
        d.once(&keep, 201).await?;
        d.once(&peer, 201).await?;
    }
    let new = d.rebind(&old, &b).await?;
    d.once(&old, 403).await?;
    d.once(&new, 201).await?;
    d.once(&peer, 429).await?;
    d.once(&keep, 201).await?;
    d.once(&keep, 429).await?;
    let back = d.rebind(&new, &a).await?;
    d.once(&new, 403).await?;
    d.once(&back, 429).await?;
    rig.stop().await?;
    println!("rebind stale=403 accepted_a=60 accepted_b=60 both_paused=true");
    Ok(())
}
