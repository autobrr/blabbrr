import { calendar, dateFormats, type DateFormat } from "@/core/presentation"

const dates = new Map<DateFormat, Intl.DateTimeFormat>()
export const { clockTime, fullTime, dayLabel, filterDate, checkedDay } = calendar((style, ts) => {
  let formatter = dates.get(style)
  if (!formatter) {
    formatter = new Intl.DateTimeFormat(undefined, dateFormats[style])
    dates.set(style, formatter)
  }
  return formatter.format(ts)
})
