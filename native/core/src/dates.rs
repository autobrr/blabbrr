use chrono::{Datelike, Timelike};
use icu_calendar::Gregorian;
use icu_datetime::pattern::{DateTimePattern, FixedCalendarDateTimeNames};
use icu_datetime::{
    DateTimeFormatter, DateTimeFormatterPreferences, NoCalendarFormatter,
    fieldsets::{MDE, T, YMD, YMDE, YMDET},
    input::{Date, DateTime, Time},
    options::{Alignment, YearStyle},
    preferences::HourCycle,
};
use icu_locale_core::Locale;
use serde::Deserialize;
use std::{cell::RefCell, collections::HashMap};
use writeable::TryWriteable;

include!(concat!(env!("OUT_DIR"), "/dates.rs"));

struct Pattern {
    names: FixedCalendarDateTimeNames<Gregorian>,
    pattern: DateTimePattern,
}

impl Pattern {
    fn load(prefs: DateTimeFormatterPreferences, pattern: &str) -> Option<Self> {
        let pattern = pattern.parse().ok()?;
        let mut names = FixedCalendarDateTimeNames::<Gregorian>::try_new(prefs).ok()?;
        names.include_for_pattern(&pattern).ok()?;
        Some(Self { names, pattern })
    }

    fn format(&self, local: chrono::NaiveDateTime, time: Time) -> Option<String> {
        let date =
            Date::try_new_gregorian(local.year(), local.month() as u8, local.day() as u8).ok()?;
        self.names
            .with_pattern_unchecked(&self.pattern)
            .format(&DateTime { date, time })
            .try_write_to_string()
            .ok()
            .map(|text| text.into_owned())
    }
}

fn patterns(locale: &Locale, prefs: DateTimeFormatterPreferences) -> Vec<(DateFormat, Pattern)> {
    use DateFormat::*;
    if prefs.calendar_algorithm.is_some() {
        return Vec::new();
    }
    let formats: &[(DateFormat, &str)] = match locale.id.to_string().as_str() {
        "nb" | "nb-NO" | "nn" | "nn-NO" | "no" | "no-NO" => {
            &[(Weekday, "EEEE d. MMMM"), (Filter, "d.M.y")]
        }
        "de" | "de-DE" => &[(Checked, "d. MMM y"), (Filter, "d.M.y")],
        "da" | "da-DK" => &[
            (Full, "EEEE 'den' d. MMMM y 'kl'. HH.mm.ss"),
            (Filter, "d.M.y"),
        ],
        "ja" | "ja-JP" => &[(Checked, "y年M月d日"), (Filter, "y/M/d")],
        "ar-EG" => &[(Checked, "d MMM y")],
        _ => &[],
    };
    formats
        .iter()
        .filter_map(|(key, value)| Some((*key, Pattern::load(prefs, value)?)))
        .collect()
}

struct Calendar {
    timestamps: RefCell<HashMap<(DateFormat, chrono::NaiveDateTime), String>>,
    clock: NoCalendarFormatter<T>,
    full: DateTimeFormatter<YMDET>,
    weekday: DateTimeFormatter<MDE>,
    patterns: Vec<(DateFormat, Pattern)>,
    year: DateTimeFormatter<YMD>,
    checked: DateTimeFormatter<YMD>,
    filter: DateTimeFormatter<YMD>,
}

impl Calendar {
    fn new(locale: Locale) -> Result<Self, icu_datetime::DateTimeFormatterLoadError> {
        let prefs = DateTimeFormatterPreferences::from(&locale);
        let mut clock = prefs;
        clock.hour_cycle = Some(HourCycle::Clock24);
        Ok(Self {
            timestamps: RefCell::default(),
            clock: NoCalendarFormatter::try_new(clock, T::hm().with_alignment(Alignment::Column))?,
            full: DateTimeFormatter::try_new(prefs, YMDE::long().with_time_hms())?,
            weekday: DateTimeFormatter::try_new(prefs, MDE::long())?,
            patterns: patterns(&locale, prefs),
            year: DateTimeFormatter::try_new(prefs, YMD::long())?,
            checked: DateTimeFormatter::try_new(prefs, YMD::medium())?,
            filter: DateTimeFormatter::try_new(
                prefs,
                YMD::short().with_year_style(YearStyle::Full),
            )?,
        })
    }

    fn format(&self, style: DateFormat, ts: i64) -> String {
        let Some(local) = chrono::DateTime::from_timestamp_millis(ts)
            .map(|v| v.with_timezone(&chrono::Local).naive_local())
        else {
            return String::new();
        };
        if !matches!(style, DateFormat::Clock | DateFormat::Full) {
            return self.format_local(style, local);
        }
        let mut cache = self.timestamps.borrow_mut();
        if cache.len() >= 2048 {
            cache.clear();
        }
        cache
            .entry((style, local))
            .or_insert_with(|| self.format_local(style, local))
            .clone()
    }

    fn format_local(&self, style: DateFormat, local: chrono::NaiveDateTime) -> String {
        let Ok(date) = Date::try_new_iso(local.year(), local.month() as u8, local.day() as u8)
        else {
            return String::new();
        };
        let Ok(time) = Time::try_new(
            local.hour() as u8,
            local.minute() as u8,
            local.second() as u8,
            0,
        ) else {
            return String::new();
        };
        if let Some((_, pattern)) = self.patterns.iter().find(|(key, _)| key == &style)
            && let Some(text) = pattern.format(local, time)
        {
            return text;
        }
        match style {
            DateFormat::Clock => self.clock.format(&time).to_string(),
            DateFormat::Full => self.full.format(&DateTime { date, time }).to_string(),
            DateFormat::Weekday => self.weekday.format(&date).to_string(),
            DateFormat::Year => self.year.format(&date).to_string(),
            DateFormat::Checked => self.checked.format(&date).to_string(),
            DateFormat::Filter => self.filter.format(&date).to_string(),
        }
        .replace('\u{202f}', " ")
    }
}

thread_local! {
    static LOCAL: Calendar = {
        let locale = sys_locale::get_locale().and_then(|name| name.parse().ok());
        let fallback = || "en-US".parse::<Locale>().unwrap();
        Calendar::new(locale.unwrap_or_else(fallback))
            .or_else(|_| Calendar::new(fallback()))
            .expect("compiled calendar data includes English")
    };
}

pub fn clock_time(ts: i64) -> String {
    LOCAL.with(|cal| cal.format(DateFormat::Clock, ts))
}

pub fn full_time(ts: i64) -> String {
    LOCAL.with(|cal| cal.format(DateFormat::Full, ts))
}

/// Names the time zone of `chrono::Local`, which follows `TZ` first except on Windows.
pub(crate) fn time_zone() -> String {
    zone_from(std::env::var("TZ").ok().as_deref().filter(|_| cfg!(unix)))
}

fn zone_from(variable: Option<&str>) -> String {
    let system;
    let zone = match variable.map(|tz| tz.trim_start_matches(':')) {
        None | Some("localtime" | "/etc/localtime") => {
            system = iana_time_zone::get_timezone().unwrap_or_default();
            &system
        }
        Some("") => "UTC",
        Some(tz) => tz.strip_prefix("/usr/share/zoneinfo/").unwrap_or(tz),
    };
    // TZ may name a local file. Only send a zone name to the server.
    if zone.split('/').all(|part| {
        !part.is_empty()
            && part
                .bytes()
                .all(|b| b.is_ascii_alphanumeric() || b"_+-".contains(&b))
    }) {
        zone.to_owned()
    } else {
        String::new()
    }
}

pub(super) fn format_date(style: String, ts: i64) -> rquickjs::Result<String> {
    let key = serde::de::value::StrDeserializer::<serde::de::value::Error>::new(&style);
    let format = DateFormat::deserialize(key)
        .map_err(|_| rquickjs::Error::new_from_js("string", "DateFormat"))?;
    Ok(LOCAL.with(|cal| cal.format(format, ts)))
}

#[test]
fn the_time_zone_follows_the_variable_that_sets_the_clock() {
    for (variable, zone) in [
        ("Etc/GMT-12", "Etc/GMT-12"),
        (":Asia/Tokyo", "Asia/Tokyo"),
        ("", "UTC"),
        (":/usr/share/zoneinfo/America/New_York", "America/New_York"),
        ("/home/example/.local/clock", ""),
    ] {
        assert_eq!(zone_from(Some(variable)), zone);
    }
    assert_eq!(zone_from(Some(":/etc/localtime")), zone_from(None));
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies the browser calendar samples"]
fn matches_intl() {
    #[derive(Deserialize)]
    struct Cases {
        locales: Vec<String>,
        dates: Vec<String>,
    }
    let cases: Cases =
        serde_json::from_str(include_str!("../../../web/e2e/calendar.json")).unwrap();
    let locales = cases
        .locales
        .iter()
        .collect::<std::collections::HashSet<_>>();
    let dates = cases
        .dates
        .iter()
        .map(|date| {
            chrono::DateTime::parse_from_rfc3339(date)
                .unwrap()
                .naive_utc()
        })
        .collect::<Vec<_>>();
    assert!(
        locales.len() >= 10 && locales.len() == cases.locales.len(),
        "Missing or duplicate calendar locale"
    );
    assert!(
        dates.len() >= 14
            && dates.iter().collect::<std::collections::HashSet<_>>().len() == dates.len(),
        "Missing or duplicate calendar date"
    );
    let samples: Vec<(String, DateFormat, String, String)> =
        serde_json::from_str(&std::env::var("BLABBRR__DATES").unwrap()).unwrap();
    assert!(!samples.is_empty());
    assert_eq!(
        samples.len(),
        cases.locales.len() * DATE_FORMATS.len() * cases.dates.len(),
        "Incomplete calendar measurements"
    );
    let mut samples = samples.into_iter();
    for locale in cases.locales {
        let calendar = Calendar::new(locale.parse().unwrap()).unwrap();
        for &style in DATE_FORMATS {
            for (date, &local) in cases.dates.iter().zip(&dates) {
                let (language, format, instant, expected) = samples.next().unwrap();
                assert_eq!(
                    (&language, format, &instant),
                    (&locale, style, date),
                    "Unexpected calendar sample"
                );
                assert_eq!(
                    calendar.format_local(style, local),
                    expected,
                    "{locale} {style:?} {date}"
                );
            }
        }
    }
}
