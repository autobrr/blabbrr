import { expect, it } from "vitest"

import type { SojuJob } from "@/protocol"

import { initialSojuLogin, sojuLogin, sojuPicker, sojuProgress, startsWithProgress, type SojuJobs } from "./soju"
import { trackerWording } from "./wording"

const network = { name: "Harbor", state: "connected", nick: "silt", host: "irc.example.test", added: false }

it("starts with TLS and masks only the password", () => {
  expect(initialSojuLogin.tls).toBe(true)
  const form = sojuLogin(false, trackerWording)
  expect(form.fields.filter((field) => field.kind === "input" && field.secret).map((field) => field.key)).toEqual(["password"])
  expect(sojuLogin(true, trackerWording)).toMatchObject({ action: "Asking soju", disabled: true })
})

it("only submits checked networks that have yet to be added", () => {
  const existing = { ...network, name: "Lantern", added: true }
  const rows = [existing, network]
  const skipped = new Set(["Lantern"])
  const choose = sojuPicker(rows, "silt", skipped, false, trackerWording)
  expect(choose.names).toEqual(["Harbor"])
  expect(choose.rows[0]).toMatchObject({ checked: true, added: true })
  expect(sojuPicker(rows, "silt", skipped, true, trackerWording)).toMatchObject({ disabled: true, action: "Importing" })
  skipped.add("Harbor")
  expect(sojuPicker(rows, "silt", skipped, false, trackerWording)).toMatchObject({ disabled: true, names: [] })
  expect(sojuPicker([], "silt", skipped, false, trackerWording)).toMatchObject({ disabled: true, hint: "soju has no networks for this user yet." })
  expect(sojuPicker([existing], "silt", skipped, false, trackerWording)).toMatchObject({ disabled: true, hint: "blabbrr already has every network that soju has." })
})

const job = { network: 1, state: "waiting", chats: 0, chatsFetched: 0, fetched: 0, added: 0, present: 0 } as const
const jobsOf = (...jobs: Partial<SojuJob>[]): SojuJobs => new Map(jobs.map((change, index) => [index + 1, { ...job, network: index + 1, ...change }]))

it("offers old messages only where they can still come, and only to a server that knows the feature", () => {
  const added = { ...network, name: "Lantern", added: true, network: 1, history: "available" as const }
  const pick = (row: Parameters<typeof sojuPicker>[0][number], jobs: SojuJobs | null) => sojuPicker([row, network], "silt", new Set(), false, trackerWording, jobs)
  expect(pick(added, new Map()).rows[0]).toMatchObject({ network: 1, get: "Get old messages" })
  expect(pick(added, new Map()).history).not.toBeNull()
  expect(sojuPicker([added], "silt", new Set(), false, trackerWording, new Map()).history).toBeNull()
  expect(pick(added, null)).toMatchObject({ history: null, rows: [{ get: "" }, { get: "" }] })
  expect(pick(added, jobsOf({ state: "failed" })).rows[0]?.get).not.toBe("")
  for (const state of ["waiting", "fetching", "adding", "done", "unavailable", "unknown"] as const) expect(pick(added, jobsOf({ state })).rows[0]?.get).toBe("")
  const older = pick({ ...added, history: "offline" }, new Map()).rows[0]
  expect(older).toMatchObject({ get: "" })
  expect(older?.detail).toContain("blabbrr import-soju")
})

it("tells how far each network is and offers a retry only after a failure", () => {
  const networks = ["Harbor", "Lantern", "Meadow", "Shore", "Reef", "Cove"].map((name, index) => ({ id: index + 1, name }))
  const jobs = jobsOf(
    { state: "fetching", chats: 1200, chatsFetched: 41 }, { state: "adding", fetched: 45_000, added: 11_000, present: 1_000 },
    { state: "done", added: 1, partial: true }, { state: "failed", reason: "The connection to soju was lost." },
    { state: "unavailable", reason: "soju does not keep old messages for this network." },
  )
  const { rows, hint } = sojuProgress(jobs, networks, trackerWording)
  expect(rows.map((row) => row.name)).toEqual(["Harbor", "Lantern", "Meadow", "Shore", "Reef"])
  expect(rows[0]?.detail).toContain("42 of 1,200")
  expect(rows[1]?.detail).toContain("12,000 of 45,000")
  expect(rows[2]?.detail).toContain("1 message ")
  expect(rows[2]?.note).not.toBe("")
  expect(rows[3]?.detail).toBe("The connection to soju was lost.")
  expect(rows.map((row) => row.retry !== "")).toEqual([false, false, false, true, false])
  expect(hint).toContain("server is fetching")
  const hintFor = (...states: Parameters<typeof jobsOf>) => sojuProgress(jobsOf(...states), networks, trackerWording).hint
  expect(hintFor({ state: "failed" }, { state: "done", added: 1 })).toContain("Search")
  for (const nothing of [{ state: "done" }, { state: "failed" }, { state: "unavailable" }] as const) expect(hintFor(nothing)).toBe("")
})

it("opens on the progress while something runs or failed", () => {
  expect(startsWithProgress(new Map())).toBe(false)
  expect(startsWithProgress(jobsOf({ state: "done" }, { state: "unavailable" }))).toBe(false)
  expect(startsWithProgress(jobsOf({ state: "done" }, { state: "adding" }))).toBe(true)
  expect(startsWithProgress(jobsOf({ state: "failed" }))).toBe(true)
})
