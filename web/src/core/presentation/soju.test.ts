import { expect, it } from "vitest"

import type { SojuJob, SojuMove } from "@/protocol"

import { initialSojuLogin, sojuLogin, sojuProgress, startsWithProgress, type SojuJobs, type SojuMoves } from "./soju"
import { trackerWording } from "./wording"

it("starts with TLS and masks only the password", () => {
  expect(initialSojuLogin.tls).toBe(true)
  const form = sojuLogin(false, trackerWording)
  expect(form.fields.filter((field) => field.kind === "input" && field.secret).map((field) => field.key)).toEqual(["password"])
  expect(sojuLogin(true, trackerWording)).toMatchObject({ action: "Asking soju", disabled: true })
})

const job = { network: 1, state: "waiting", chats: 0, chatsFetched: 0, fetched: 0, added: 0, present: 0 } as const
const jobsOf = (...jobs: Partial<SojuJob>[]): SojuJobs => new Map(jobs.map((change, index) => [index + 1, { ...job, network: index + 1, ...change }]))

const movesOf = (...moves: Partial<SojuMove>[]): SojuMoves => new Map(moves.map((change, index) => [index + 1, { network: index + 1, state: "waiting", channels: [], ...change }]))
const networks = ["Harbor", "Lantern", "Meadow", "Shore", "Reef", "Cove"].map((name, index) => ({ id: index + 1, name }))

it("tells how far each network is and offers a retry only after a failure", () => {
  const jobs = jobsOf(
    { state: "fetching", chats: 1200, chatsFetched: 41 }, { state: "adding", fetched: 45_000, added: 11_000, present: 1_000 },
    { state: "done", added: 1, partial: true }, { state: "failed", reason: "The connection to soju was lost." },
    { state: "unavailable", reason: "soju does not keep old messages for this network." },
  )
  const { rows, hint } = sojuProgress(jobs, new Map(), networks, trackerWording)
  expect(rows.map((row) => row.name)).toEqual(["Harbor", "Lantern", "Meadow", "Shore", "Reef"])
  expect(rows[0]?.detail).toContain("42 of 1,200")
  expect(rows[1]?.detail).toContain("12,000 of 45,000")
  expect(rows[2]?.detail).toContain("1 message ")
  expect(rows[2]?.notes).toHaveLength(1)
  expect(rows[3]?.detail).toBe("The connection to soju was lost.")
  expect(rows.map((row) => row.retry !== "")).toEqual([false, false, false, true, false])
  expect(hint).toContain("You can close this")
  const hintFor = (...states: Parameters<typeof jobsOf>) => sojuProgress(jobsOf(...states), new Map(), networks, trackerWording).hint
  expect(hintFor({ state: "failed" }, { state: "done", added: 1 })).toContain("Search")
  for (const nothing of [{ state: "done" }, { state: "failed" }, { state: "unavailable" }] as const) expect(hintFor(nothing)).toBe("")
})

it("follows five moves where the third fails, and counts what really happened", () => {
  const { rows, summary, hint } = sojuProgress(jobsOf({ state: "done", added: 12 }, {}, { state: "failed", reason: "Stopped." }, { state: "fetching", chats: 3, chatsFetched: 1 }), movesOf(
    { state: "moved" }, { state: "moved", channels: [{ name: "#dock", reason: "You need an invite." }, { name: "#pier" }] },
    { state: "failed", reason: "The IRC password was not accepted." }, { state: "fetching" }, { state: "waiting" },
  ), networks, trackerWording)
  expect(rows.map((row) => row.detail)).toEqual([
    "Connected directly in blabbrr", "Moved. Couldn’t join #dock, #pier.", "Still using soju", "Getting chats, 2 of 3", "Waiting for its turn",
  ])
  expect(rows[0]?.notes).toEqual(["Done, 12 messages added"])
  expect(rows[1]?.notes).toContain("#dock: You need an invite.")
  expect(rows[2]).toMatchObject({ failed: true, moves: true, retry: "Try again", notes: ["The IRC password was not accepted."] })
  expect(rows.map((row) => row.retry !== "")).toEqual([false, false, true, false, false])
  expect(summary).toBe("2 networks moved. 1 needs attention.")
  expect(hint).toContain("You can close this")
  const finished = (...states: SojuMove["state"][]) => sojuProgress(new Map(), movesOf(...states.map((state) => ({ state }))), networks, trackerWording).summary
  expect(finished("moved", "moved", "failed", "moved", "moved")).toBe("4 networks moved. 1 needs attention.")
  expect(finished("moved")).toBe("1 network moved.")
  expect(finished("failed", "failed")).toBe("2 networks need attention.")
  expect(finished("waiting")).toBe("")
})

it("tells which side a failed network is on", () => {
  const detail = (move: Partial<SojuMove>) => sojuProgress(new Map(), movesOf({ state: "failed", ...move }), networks, trackerWording).rows[0]?.detail
  expect(detail({})).toBe("Still using soju")
  expect(detail({ paused: true })).toBe("Still paused in soju")
  expect(detail({ paused: true, refusedResume: true })).toBe("Couldn’t reconnect in soju")
})

it("opens on the progress while something runs or failed", () => {
  const starts = (...states: Parameters<typeof jobsOf>) => startsWithProgress(jobsOf(...states), new Map())
  expect(starts()).toBe(false)
  expect(starts({ state: "done" }, { state: "unavailable" })).toBe(false)
  expect(starts({ state: "done" }, { state: "adding" })).toBe(true)
  expect(starts({ state: "failed" })).toBe(true)
  for (const state of ["waiting", "returning", "failed"] as const) expect(startsWithProgress(new Map(), movesOf({ state }))).toBe(true)
  for (const state of ["moved", "unknown"] as const) expect(startsWithProgress(new Map(), movesOf({ state }))).toBe(false)
})

it("starts over once a network moved without the old messages that failed", () => {
  expect(startsWithProgress(jobsOf({ state: "failed" }), movesOf({ state: "moved" }))).toBe(false)
  expect(startsWithProgress(jobsOf({ state: "failed" }), movesOf({ state: "failed" }))).toBe(true)
  expect(startsWithProgress(jobsOf({ state: "adding" }), movesOf({ state: "moved" }))).toBe(true)
  expect(startsWithProgress(jobsOf({ state: "failed" }, { state: "failed" }), movesOf({ state: "moved" }))).toBe(true)
})
