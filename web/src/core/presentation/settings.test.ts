import { expect, it } from "vitest"

import { buildRows } from "./rows"
import { statusExample } from "./settings"

it("shows one complete status example across midnight", () => {
  const midnight = new Date(2026, 11, 13).getTime()
  for (const seconds of [-1, 0, 40, 80, 95, 120, 160, 200, 240]) {
    const now = midnight + seconds * 1000
    const messages = statusExample(now)
    const grouped = buildRows(messages, null, null, "grouped")
    expect(grouped.map((row) => row.kind)).toEqual(["message", "activity", "message"])
    const row = grouped[1]
    expect(row?.kind === "activity" && row.activity.kind === "group" && row.activity.lines.length).toBe(4)
    expect(buildRows(messages, null, null, "each").map((row) => row.kind)).toEqual(["message", "activity", "activity", "activity", "activity", "message"])
    expect(buildRows(messages, null, null, "hidden").map((row) => row.kind)).toEqual(["message", "message"])
    expect(messages.every((message) => message.ts <= now)).toBe(true)
  }
})
