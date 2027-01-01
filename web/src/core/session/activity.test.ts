import { beforeEach, expect, it, vi } from "vitest"

import { ApiError } from "../transport"
import { createActivity } from "./activity"

const minute = 60_000

function rig(answer: () => Promise<void> = () => Promise.resolve()) {
  const reports: [string, boolean][] = []
  const activity = createActivity({
    report: (connection, active) => {
      reports.push([connection, active])
      return answer()
    },
    later: (run, delay) => {
      const timer = setTimeout(run, delay)
      return () => clearTimeout(timer)
    },
    now: () => Date.now(),
  })
  return { activity, taken: () => reports.splice(0) }
}

beforeEach(() => {
  vi.useFakeTimers()
  return () => vi.useRealTimers()
})

it("reports input at once, renews every minute and goes idle two minutes after the last input", async () => {
  const { activity, taken } = rig()
  activity.connect("a")
  expect(taken()).toEqual([])
  activity.note("input")
  expect(taken()).toEqual([["a", true]])
  await vi.advanceTimersByTimeAsync(minute)
  activity.note("input")
  expect(taken()).toEqual([["a", true]])
  await vi.advanceTimersByTimeAsync(2 * minute - 1)
  expect(taken()).toEqual([["a", true]])
  await vi.advanceTimersByTimeAsync(1)
  expect(taken().at(-1)).toEqual(["a", false])
  await vi.advanceTimersByTimeAsync(10 * minute)
  expect(taken()).toEqual([])
})

it("keeps a device active until it says it is idle", async () => {
  const { activity, taken } = rig()
  activity.connect("a")
  activity.note("active")
  await vi.advanceTimersByTimeAsync(10 * minute)
  expect(taken()).toHaveLength(11)
  activity.note("idle")
  expect(taken()).toEqual([["a", false]])
})

it("tells each new connection and nothing while there is none", async () => {
  const { activity, taken } = rig()
  activity.note("active")
  await vi.advanceTimersByTimeAsync(5 * minute)
  expect(taken()).toEqual([])
  activity.connect("a")
  await vi.advanceTimersByTimeAsync(0)
  activity.connect(null)
  await vi.advanceTimersByTimeAsync(5 * minute)
  activity.connect("b")
  expect(taken()).toEqual([["a", true], ["b", true]])
})

it("stops after the server closed the connection and tries again after other failures", async () => {
  for (const [status, more] of [[404, 0], [500, 2]] as const) {
    const { activity, taken } = rig(() => Promise.reject(new ApiError("rejected", "no", status)))
    activity.connect("a")
    activity.note("active")
    expect(taken()).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(2 * minute)
    expect(taken()).toHaveLength(more)
  }
})

it("repeats a failed idle report until it arrives or the server stops counting the device as active", async () => {
  let failures = 2
  const { activity, taken } = rig(() => failures-- > 0 ? Promise.reject(new ApiError("offline", "no")) : Promise.resolve())
  activity.connect("a")
  failures = 0
  activity.note("active")
  await vi.advanceTimersByTimeAsync(0)
  failures = 2
  activity.note("idle")
  await vi.advanceTimersByTimeAsync(minute)
  expect(taken()).toEqual([["a", true], ["a", false], ["a", false], ["a", false]])

  failures = 0
  activity.note("active")
  await vi.advanceTimersByTimeAsync(0)
  failures = Infinity
  activity.note("idle")
  await vi.advanceTimersByTimeAsync(3 * minute)
  expect(taken().length).toBeGreaterThan(5)
  await vi.advanceTimersByTimeAsync(10 * minute)
  expect(taken()).toEqual([])
})

it("sends the newest state after an answer that was slow", async () => {
  const first = Promise.withResolvers<undefined>()
  const { activity, taken } = rig(() => first.promise)
  activity.connect("a")
  activity.note("active")
  activity.note("idle")
  expect(taken()).toEqual([["a", true]])
  first.resolve(undefined)
  await vi.advanceTimersByTimeAsync(0)
  expect(taken()).toEqual([["a", false]])
})
