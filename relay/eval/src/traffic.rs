use crate::rig::{Driver, Phone, Rig};
use anyhow::{Context, Result, ensure};
use serde_json::Value;
use std::{
    collections::BTreeMap,
    sync::Arc,
    thread,
    time::{Duration, Instant},
};
use tokio::{
    process::Command,
    sync::{Semaphore, mpsc},
    task,
    time::{sleep, sleep_until, timeout},
};

#[derive(Clone, Copy, PartialEq)]
pub enum Policy {
    Normal,
    Flood,
    Restart,
}

struct Sample {
    topic: usize,
    initial: u16,
    failure: Option<&'static str>,
    final_code: u16,
    pause_ok: bool,
    start: Instant,
    finish: Instant,
    due: Instant,
    retry_delay: Option<Duration>,
}

async fn send(driver: Driver, phone: &Phone, due: Instant, policy: Policy) -> Sample {
    let topic = driver.plan(phone);
    let start = Instant::now();
    let reply = driver.push(phone, topic).await;
    let mut final_code = reply.code;
    let mut retry_delay = None;
    if policy == Policy::Restart && matches!(reply.code, 0 | 502 | 503) {
        let failed = Instant::now();
        sleep(Duration::from_secs(5)).await;
        retry_delay = Some(failed.elapsed());
        final_code = driver.push(phone, topic).await.code;
    }
    let finish = Instant::now();
    let pause_ok = policy != Policy::Flood
        || (matches!(reply.retry_after, Some(1..=60))
            && serde_json::from_slice::<Value>(&reply.body).is_ok_and(|v| v["reason"] == "minute"));
    Sample {
        topic,
        initial: reply.code,
        failure: reply.failure,
        final_code,
        pause_ok,
        start,
        finish,
        due,
        retry_delay,
    }
}

fn percentile(values: &[u64], percent: usize) -> u64 {
    values[(values.len() * percent).div_ceil(100) - 1]
}

fn flat(samples: &[u64]) -> bool {
    const WARMUP: usize = 30;
    const WINDOW: usize = 300;
    const GROWTH_KIB: u64 = 16 * 1024;
    if samples.len() < WARMUP + 2 * WINDOW {
        return true;
    }
    let median = |window: &[u64]| {
        let mut window = window.to_vec();
        window.sort_unstable();
        percentile(&window, 50)
    };
    median(&samples[samples.len() - WINDOW..])
        <= median(&samples[WARMUP..WARMUP + WINDOW]) + GROWTH_KIB
}

#[derive(Default)]
pub struct Results {
    codes: BTreeMap<u16, usize>,
    initial: BTreeMap<u16, usize>,
    no_response: BTreeMap<&'static str, usize>,
    elapsed: Vec<u64>,
    scheduled: Vec<u64>,
    lag: Vec<u64>,
    retries: Vec<u64>,
    missing: usize,
    duplicates: usize,
    invalid: usize,
    started_late: usize,
    completed_late: usize,
    first: Option<Instant>,
    last: Option<Instant>,
    last_reply: Option<Instant>,
    dropped: usize,
}

impl Results {
    fn add(&mut self, sample: &Sample, driver: &Driver, end: Instant, policy: Policy) {
        let receipt = driver.log.lock().unwrap().receipt(sample.topic);
        self.first = Some(self.first.map_or(sample.start, |t| t.min(sample.start)));
        self.last = Some(self.last.map_or(sample.start, |t| t.max(sample.start)));
        self.last_reply = Some(
            self.last_reply
                .map_or(sample.finish, |t| t.max(sample.finish)),
        );
        self.started_late += usize::from(sample.start >= end);
        self.completed_late += usize::from(sample.finish >= end);
        *self.initial.entry(sample.initial).or_default() += 1;
        if let Some(failure) = sample.failure {
            *self.no_response.entry(failure).or_default() += 1;
        }
        *self.codes.entry(sample.final_code).or_default() += 1;
        if let Some(delay) = sample.retry_delay {
            self.retries.push(delay.as_micros() as u64);
        }
        self.elapsed
            .push((sample.finish - sample.start).as_micros() as u64);
        self.scheduled
            .push((sample.finish - sample.due).as_micros() as u64);
        self.lag
            .push((sample.start - sample.due).as_micros() as u64);
        if policy == Policy::Flood {
            self.invalid += usize::from(receipt.attempts != 0 || !sample.pause_ok);
        } else {
            self.missing += usize::from(receipt.accepted == 0);
            self.duplicates += receipt.accepted.saturating_sub(1) as usize;
        }
    }

    pub fn p99(&self) -> u64 {
        percentile(&self.elapsed, 99)
    }

    fn report(&mut self, label: &str, start: Instant, offers: usize) -> Result<()> {
        self.elapsed.sort_unstable();
        self.scheduled.sort_unstable();
        self.lag.sort_unstable();
        self.dropped = offers - self.elapsed.len();
        let span = self.last.context("no requests started")? - self.first.unwrap();
        let complete = self.last_reply.unwrap() - start;
        let rate = (self.elapsed.len() - 1) as f64 / span.as_secs_f64();
        println!(
            "{label} offered={offers} starts={} unsent={} started_after_window={} finished_after_window={} start_rate={rate:.2}/s completion_s={:.3} initial={:?} no_response={:?} final={:?} missing={} duplicates={} invalid={} latency_us p50={} p95={} p99={} max={} scheduled_p99={} start_lag_p99={} start_lag_max={}",
            self.elapsed.len(),
            self.dropped,
            self.started_late,
            self.completed_late,
            complete.as_secs_f64(),
            self.initial,
            self.no_response,
            self.codes,
            self.missing,
            self.duplicates,
            self.invalid,
            percentile(&self.elapsed, 50),
            percentile(&self.elapsed, 95),
            self.p99(),
            self.elapsed.last().unwrap(),
            percentile(&self.scheduled, 99),
            percentile(&self.lag, 99),
            self.lag.last().unwrap()
        );
        if !self.retries.is_empty() {
            println!(
                "{label} retries={} retry_delay_us min={} max={}",
                self.retries.len(),
                self.retries.iter().min().unwrap(),
                self.retries.iter().max().unwrap()
            );
        }
        Ok(())
    }

    pub fn verify(&self, policy: Policy) -> Result<()> {
        let expected = if policy == Policy::Flood { 429 } else { 201 };
        ensure!(
            self.dropped == 0 && self.codes.get(&expected) == Some(&self.elapsed.len()),
            "unexpected HTTP results"
        );
        ensure!(
            self.missing == 0 && self.duplicates == 0 && self.invalid == 0,
            "provider delivery mismatch"
        );
        if policy == Policy::Restart {
            ensure!(
                !self.retries.is_empty() && self.retries.iter().all(|&x| x >= 5_000_000),
                "restart did not exercise retry"
            );
        }
        Ok(())
    }
}

pub async fn run(
    driver: Driver,
    phones: Arc<Vec<Phone>>,
    start: Instant,
    label: &'static str,
    rate: usize,
    seconds: usize,
    policy: Policy,
) -> Result<Results> {
    let count = rate * seconds;
    let end = start + Duration::from_secs(seconds as u64);
    let (tx, mut rx) = mpsc::channel(4096);
    let sender = driver.clone();
    let pacer = task::spawn_blocking(move || {
        let limit = Arc::new(Semaphore::new(if policy == Policy::Restart {
            2048
        } else {
            512
        }));
        for i in 0..count {
            let due = start + Duration::from_nanos(i as u64 * 1_000_000_000 / rate as u64);
            if let Some(wait) = due.checked_duration_since(Instant::now()) {
                thread::sleep(wait);
            }
            let Ok(permit) = limit.clone().try_acquire_owned() else {
                continue;
            };
            let (tx, driver, phones) = (tx.clone(), sender.clone(), phones.clone());
            tokio::spawn(async move {
                let sample = send(driver, &phones[i % phones.len()], due, policy).await;
                drop(permit);
                let _ = tx.send(sample).await;
            });
        }
    });
    let mut result = Results::default();
    let mut first_ten = (seconds > 600).then(Results::default);
    let mut ten_passed = seconds <= 600;
    let cutoff = start + Duration::from_secs(600);
    while let Some(sample) = rx.recv().await {
        if sample.due < cutoff
            && let Some(slice) = &mut first_ten
        {
            slice.add(&sample, &driver, cutoff, policy);
            if slice.elapsed.len() == 600 * rate {
                slice.report("first_10_minutes", start, 600 * rate)?;
                ten_passed = slice.verify(policy).is_ok() && slice.p99() < 50_000;
                first_ten = None;
            }
        }
        result.add(&sample, &driver, end, policy);
        if seconds >= 600 && result.elapsed.len().is_multiple_of(60 * rate) {
            let mut block = result.elapsed[result.elapsed.len() - 60 * rate..].to_vec();
            block.sort_unstable();
            println!(
                "responses={} codes={:?} no_response={:?} last_batch_p99_us={} missing={} duplicates={}",
                result.elapsed.len(),
                result.codes,
                result.no_response,
                percentile(&block, 99),
                result.missing,
                result.duplicates
            );
        }
    }
    pacer.await?;
    if let Some(mut slice) = first_ten {
        slice.report("first_10_minutes", start, 600 * rate)?;
    }
    result.report(label, start, count)?;
    ensure!(ten_passed, "first 10 minutes did not meet target");
    ensure!(
        driver.log.lock().unwrap().unexpected == 0,
        "unexpected provider requests"
    );
    Ok(result)
}

async fn rss(pid: u32) -> Result<u64> {
    let output = timeout(
        Duration::from_secs(3),
        Command::new("ps")
            .args(["-p", &pid.to_string(), "-o", "rss="])
            .kill_on_drop(true)
            .output(),
    )
    .await??;
    ensure!(output.status.success(), "cannot sample child RSS");
    let kib: u64 = std::str::from_utf8(&output.stdout)?.trim().parse()?;
    ensure!(kib > 0);
    Ok(kib)
}

async fn memory(pid: u32, start: Instant, seconds: usize) -> Result<Vec<u64>> {
    let mut values = Vec::new();
    for second in (0..seconds).step_by(2) {
        sleep_until((start + Duration::from_secs(second as u64)).into()).await;
        values.push(rss(pid).await?);
        if values.len() % 30 == 0 {
            let mut minute = values[values.len() - 30..].to_vec();
            minute.sort_unstable();
            println!(
                "minute={} rss_kib min={} median={} max={}",
                values.len() / 30,
                minute[0],
                percentile(&minute, 50),
                minute[29]
            );
        }
    }
    println!(
        "rss_kib samples={} first={} last={} min={} peak={}",
        values.len(),
        values[0],
        values.last().unwrap(),
        values.iter().min().unwrap(),
        values.iter().max().unwrap()
    );
    Ok(values)
}

pub async fn load(seconds: usize) -> Result<()> {
    let mut rig = Rig::new().await?;
    let accounts = if seconds < 60 { 64 } else { 2048 };
    let phones = Arc::new(rig.phones(accounts).await?);
    println!("load accounts={accounts} rate=500 seconds={seconds}");
    let start = Instant::now() + Duration::from_millis(100);
    let (result, samples) = tokio::join!(
        run(
            rig.driver.clone(),
            phones,
            start,
            "load",
            500,
            seconds,
            Policy::Normal
        ),
        memory(rig.pid(), start, seconds)
    );
    rig.stop().await?;
    let stats = rig.stats()?;
    let stored: u64 = stats["daily"]
        .as_array()
        .unwrap()
        .iter()
        .map(|v| v["accepted"].as_u64().unwrap())
        .sum();
    let delivered = rig.driver.log.lock().unwrap().accepted();
    println!("observed delivered={delivered} stored={stored} accounts={accounts}");
    let result = result?;
    result.verify(Policy::Normal)?;
    ensure!(
        stored == delivered as u64 && delivered == 500 * seconds,
        "acceptance count mismatch"
    );
    ensure!(result.p99() < 50_000, "p99 reached 50 ms");
    let samples = samples?;
    ensure!(
        samples.iter().max().unwrap() * 1024 < 64_000_000,
        "RSS reached 64 MB"
    );
    ensure!(flat(&samples), "RSS grew by more than 16 MiB over the run");
    Ok(())
}

pub async fn fairness() -> Result<()> {
    let mut rig = Rig::new().await?;
    let peers = Arc::new(rig.phones(1024).await?);
    let d = rig.driver.clone();
    let flood = d.separate_pool()?;
    for round in 1..=3 {
        let heavy = Arc::new(rig.phones(1).await?);
        for _ in 0..60 {
            d.once(&heavy[0], 201).await?;
        }
        let start = || Instant::now() + Duration::from_millis(100);
        println!("pair={round}");
        let before = run(
            d.clone(),
            peers.clone(),
            start(),
            "baseline",
            500,
            10,
            Policy::Normal,
        )
        .await?;
        let at = start();
        let (peers_result, flood_result) = tokio::join!(
            run(
                d.clone(),
                peers.clone(),
                at,
                "peers",
                500,
                10,
                Policy::Normal
            ),
            run(flood.clone(), heavy, at, "flood", 10_000, 10, Policy::Flood)
        );
        let during = peers_result?;
        println!(
            "pair={round} peer_p99_delta_us={}",
            during.p99() as i64 - before.p99() as i64
        );
        before.verify(Policy::Normal)?;
        during.verify(Policy::Normal)?;
        flood_result?.verify(Policy::Flood)?;
        ensure!(
            during.p99() < 50_000,
            "the flood pushed the other accounts' p99 to 50 ms"
        );
    }
    rig.stop().await?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn p99_is_nearest_rank_even_on_small_samples() {
        let values: Vec<_> = (1..=101).collect();
        assert_eq!(percentile(&values[..1], 99), 1);
        assert_eq!(percentile(&values[..100], 99), 99);
        assert_eq!(percentile(&values, 99), 100);
    }

    #[test]
    fn memory_is_flat_when_only_bursts_rise() {
        let steady: Vec<u64> = (0..1800).map(|i| 14_000 + i % 7 * 100).collect();
        assert!(flat(&steady));
        let mut bursts = steady.clone();
        for i in (0..1800).step_by(97) {
            bursts[i] = 42_000;
        }
        assert!(flat(&bursts));
        let leak: Vec<u64> = (0..1800).map(|i| 14_000 + i as u64 * 20).collect();
        assert!(!flat(&leak));
        assert!(flat(&leak[..60]));
    }

    #[test]
    fn equal_totals_do_not_hide_loss_or_unsent_offers() {
        let mut results = Results {
            elapsed: vec![1, 2],
            codes: BTreeMap::from([(201, 2)]),
            ..Results::default()
        };
        assert!(results.verify(Policy::Normal).is_ok());
        results.missing = 1;
        results.duplicates = 1;
        assert!(results.verify(Policy::Normal).is_err());
        results.missing = 0;
        results.duplicates = 0;
        results.dropped = 1;
        assert!(results.verify(Policy::Normal).is_err());
    }
}
