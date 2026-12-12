use chrono::{Datelike, Timelike};
use icu_datetime::{
    DateTimeFormatter, DateTimeFormatterPreferences, NoCalendarFormatter,
    fieldsets::{E, MD, MDE, T, YMD, YMDE, YMDET},
    input::{Date, DateTime, Time},
    options::{Alignment, YearStyle},
    preferences::HourCycle,
};
use icu_locale_core::Locale;
use serde::Deserialize;

include!(concat!(env!("OUT_DIR"), "/dates.rs"));

struct Calendar {
    clock: NoCalendarFormatter<T>,
    full: DateTimeFormatter<YMDET>,
    weekday: DateTimeFormatter<MDE>,
    norwegian: Option<(DateTimeFormatter<E>, DateTimeFormatter<MD>)>,
    year: DateTimeFormatter<YMD>,
    checked: DateTimeFormatter<YMD>,
    filter: DateTimeFormatter<YMD>,
}

impl Calendar {
    fn new(locale: Locale) -> Result<Self, icu_datetime::DateTimeFormatterLoadError> {
        let norwegian = matches!(locale.id.language.as_str(), "nb" | "nn" | "no");
        let prefs = DateTimeFormatterPreferences::from(locale);
        let mut clock = prefs;
        clock.hour_cycle = Some(HourCycle::Clock24);
        Ok(Self {
            clock: NoCalendarFormatter::try_new(clock, T::hm().with_alignment(Alignment::Column))?,
            full: DateTimeFormatter::try_new(prefs, YMDE::long().with_time_hms())?,
            weekday: DateTimeFormatter::try_new(prefs, MDE::long())?,
            // ICU4X drops the ordinal dot in the combined Norwegian weekday pattern.
            norwegian: if norwegian {
                Some((
                    DateTimeFormatter::try_new(prefs, E::long())?,
                    DateTimeFormatter::try_new(prefs, MD::long())?,
                ))
            } else {
                None
            },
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
        self.format_local(style, local)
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
        match style {
            DateFormat::Clock => self.clock.format(&time).to_string(),
            DateFormat::Full => self.full.format(&DateTime { date, time }).to_string(),
            DateFormat::Weekday => match &self.norwegian {
                Some((weekday, day)) => format!("{} {}", weekday.format(&date), day.format(&date)),
                None => self.weekday.format(&date).to_string(),
            },
            DateFormat::Year => self.year.format(&date).to_string(),
            DateFormat::Checked => self.checked.format(&date).to_string(),
            DateFormat::Filter if self.norwegian.is_some() => {
                local.format("%-d.%-m.%Y").to_string()
            }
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

pub(super) fn format_date(style: String, ts: i64) -> rquickjs::Result<String> {
    let key = serde::de::value::StrDeserializer::<serde::de::value::Error>::new(&style);
    let format = DateFormat::deserialize(key)
        .map_err(|_| rquickjs::Error::new_from_js("string", "DateFormat"))?;
    Ok(LOCAL.with(|cal| cal.format(format, ts)))
}

#[test]
#[ignore = "web/e2e/activity.mjs supplies the browser calendar samples"]
fn matches_intl() {
    let samples: Vec<(String, DateFormat, i64, String)> =
        serde_json::from_str(&std::env::var("BLABBRR_DATES").unwrap()).unwrap();
    for (locale, style, ts, expected) in samples {
        let calendar = Calendar::new(locale.parse().unwrap()).unwrap();
        let local = chrono::DateTime::from_timestamp_millis(ts)
            .unwrap()
            .naive_utc();
        assert_eq!(
            calendar.format_local(style, local),
            expected,
            "{locale} {local}"
        );
    }
}
