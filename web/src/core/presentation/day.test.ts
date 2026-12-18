import { expect, it } from "vitest"

import { calendar, dayBounds, startOfDay } from "./day"

it("keeps yesterday across New Year and labels older dates by local year", () => {
  const { dayLabel } = calendar((style) => style)
  const jan1 = new Date(2025, 0, 1, 0, 1).getTime()
  expect(dayLabel(jan1, jan1)).toBe("Today")
  expect(dayLabel(new Date(2024, 11, 31, 23, 59).getTime(), jan1)).toBe("Yesterday")
  expect(dayLabel(new Date(2024, 11, 30).getTime(), jan1)).toBe("year")
  expect(dayLabel(jan1, new Date(2025, 0, 3).getTime())).toBe("weekday")
})

it("uses local noon for a checked date and preserves an unknown day", () => {
  const { checkedDay } = calendar((style, ts) => [style, new Date(ts).getHours()].join(" "))
  expect(checkedDay("2024-02-29")).toBe("checked 12")
  expect(checkedDay("unknown")).toBe("unknown")
})

it("returns day bounds matching startOfDay across midnight and year boundaries", () => {
  const eve = new Date(2024, 11, 31, 23, 59, 59).getTime()
  const [start, end] = dayBounds(eve)
  expect(start).toBe(startOfDay(eve))
  expect(end).toBe(startOfDay(new Date(2025, 0, 1, 0, 0, 0).getTime()))
  expect(eve >= start && eve < end).toBe(true)
  expect(end >= start && end < end).toBe(false)
})
