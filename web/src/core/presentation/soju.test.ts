import { describe, expect, it } from "vitest"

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
  expect(rows[2]?.detail).toBe("Added 1 old message")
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
  expect(rows[0]?.notes).toEqual(["Added 12 old messages"])
  expect(rows[1]?.notes).toContain("#dock: You need an invite.")
  expect(rows[2]).toMatchObject({ failed: true, moves: true, retry: "Retry move", get: "Get old messages", notes: ["Old messages: Stopped.", "Move: The IRC password was not accepted."] })
  expect(rows.map((row) => row.mark)).toEqual(["done", "warning", "failed", "active", "waiting"])
  expect(rows.map((row) => row.trouble)).toEqual([false, false, true, false, false])
  expect(rows.map((row) => row.retry !== "")).toEqual([false, false, true, false, false])
  expect(summary).toBe("2 networks moved. 1 network didn’t move. 2 networks left.")
  expect(hint).toContain("You can close this")
  const finished = (...states: SojuMove["state"][]) => sojuProgress(new Map(), movesOf(...states.map((state) => ({ state }))), networks, trackerWording).summary
  expect(finished("moved", "moved", "failed", "moved", "moved")).toBe("4 networks moved. 1 network didn’t move.")
  expect(finished("moved")).toBe("1 network moved.")
  expect(finished("failed", "failed")).toBe("2 networks didn’t move.")
  expect(finished("waiting")).toBe("Preparing to move 1 network.")
  expect(finished("waiting", "waiting", "waiting", "waiting", "waiting")).toBe("Preparing to move 5 networks.")
  expect(finished("waiting", "checking")).toBe("Moving 2 networks.")
  expect(finished("waiting", "unknown")).toBe("Moving 1 network.")
  expect(finished("moved", "waiting")).toBe("1 network moved. 1 network left.")
  expect(finished("failed", "returning", "unknown")).toBe("1 network didn’t move. 1 network left.")
  expect(finished("unknown")).toBe("")
  expect(finished("moved", "unknown", "failed")).toBe("1 network moved. 1 network didn’t move.")
})

describe("old messages of a network whose move failed", () => {
  const refused = "The IRC server refused the account name or password."
  const shown = (job: Partial<SojuJob>, move: Partial<SojuMove> = {}) => {
    const panel = sojuProgress(jobsOf(job), movesOf({ state: "failed", reason: refused, ...move }), networks, trackerWording)
    const row = panel.rows[0]
    if (!row) throw new Error("no row")
    return { ...row, hint: panel.hint, summary: panel.summary }
  }

  it("shows how far they are and what arrived, and keeps the failed move and its retry", () => {
    for (const [job, note] of [[{ state: "waiting" }, "Waiting for its turn"], [{ state: "fetching", chats: 3, chatsFetched: 1 }, "Getting chats, 2 of 3"], [{ state: "adding", fetched: 9_020, added: 20 }, "Adding messages, 20 of 9,020"]] as const) {
      const row = shown(job)
      expect(row).toMatchObject({ detail: "Still using soju", notes: [refused, note], failed: true, retry: "Try again", moves: true, get: "", summary: "1 network didn’t move." })
      expect(row.hint).toContain("You can close this")
    }
    const done = shown({ state: "done", added: 9_020, partial: true })
    expect(done).toMatchObject({ detail: "Still using soju", notes: [refused, "Added 9,020 old messages", "Some old messages may be missing."], retry: "Try again", get: "" })
    expect(done.hint).toContain("Search")
  })

  it("offers them again beside the move when both failed", () => {
    const row = shown({ state: "failed", reason: "This network is disconnected. Connect it and try again." })
    expect(row).toMatchObject({ notes: ["Old messages: This network is disconnected. Connect it and try again.", `Move: ${refused}`], retry: "Retry move", moves: true, get: "Get old messages", hint: "" })
    expect(shown({ state: "unavailable", reason: "soju has none saved." })).toMatchObject({ notes: [refused, "soju has none saved."], get: "" })
  })

  it("gives the reason once when they are why the move failed", () => {
    const reason = "The connection to soju dropped. Progress is saved."
    const row = shown({ state: "failed", reason }, { reason: "The network did not move because its old messages did not all arrive. " + reason })
    expect(row).toMatchObject({ notes: [`Old messages: ${reason}`, "Move: The network did not move because its old messages did not all arrive."], retry: "Retry move", get: "Get old messages" })
    expect(shown({ state: "failed", reason }, { reason })).toMatchObject({ notes: [reason], retry: "Retry move", get: "Get old messages" })
  })

  it("still names the channels to fix when old messages failed too", () => {
    const channels = [{ name: "#attic", needs: "invite" }, { name: "#dock", needs: "key" }] as const
    const row = shown({ state: "failed", reason: "Disconnected." }, { channels: [...channels] })
    expect(row.notes).toEqual(["Old messages: Disconnected.", `Move: ${refused}`, "#attic: Invite only", "#dock: Wrong or missing key"])
  })

  it("tells the earlier move from what happened to them since", () => {
    const old = "The network did not move because its old messages did not all arrive. The connection to soju dropped. Progress is saved."
    const stopped = "The move stopped while blabbrr was getting old messages."
    const arrived = "The old messages arrived. Try the move again."
    for (const [job, notes] of [
      [{ state: "done", added: 1_200 }, [arrived, "Added 1,200 old messages"]],
      [{ state: "done", present: 40 }, [arrived, "No older messages to add"]],
      [{ state: "done", added: 1_200, partial: true }, [stopped, "Added 1,200 old messages", "Some old messages may be missing."]],
      [{ state: "fetching", chats: 3, chatsFetched: 1 }, [stopped, "Getting chats, 2 of 3"]],
      [{ state: "unavailable", reason: "soju has none saved." }, [stopped, "soju has none saved."]],
      [{ state: "failed", reason: "This network is disconnected." }, ["Old messages: This network is disconnected.", `Move: ${old}`]],
    ] as const) expect(shown(job, { reason: old })).toMatchObject({ detail: "Still using soju", notes, failed: true, moves: true })
    expect(shown({ state: "done", added: 1_200 }, { reason: old })).toMatchObject({ retry: "Try again", get: "" })
    for (const side of [{ paused: true }, { paused: true, refusedResume: true }]) {
      expect(shown({ state: "done", added: 1_200 }, { reason: old, ...side }).notes).toEqual([old, "Added 1,200 old messages"])
    }
  })

  it("offers nothing for them while the network moves or after it left soju", () => {
    for (const state of ["waiting", "checking", "returning", "moved", "unknown"] as const) {
      expect(shown({ state: "failed", reason: "Stopped." }, { state, reason: "" })).toMatchObject({ retry: "", get: "" })
    }
  })
})

describe("the channels that stopped a move", () => {
  const key = "This channel has a key that soju does not share."
  const invite = "This channel lets in only people with an invite."
  const why = "Some channels would keep you out."
  const room = (name: string, reason = key) => ({ name, reason })
  const many = ["#one", "#two", "#three", "#four", "#five", "#six", "#seven"].map((name) => room(name))

  it.each([
    ["one channel", [room("#den")], ["#den: " + key]],
    ["two with the same reason", [room("#den"), room("#vip")], ["#den, #vip: These channels have a key that soju does not share."]],
    ["two that need an invite", [room("#den", invite), room("#vip", invite)], ["#den, #vip: These channels let in only people with an invite."]],
    ["two with different reasons", [room("#den"), room("#vip", invite)], ["#den: " + key, "#vip: " + invite]],
    ["a shared reason next to another", [room("#den"), room("#ops", invite), room("#vip")], ["#den, #vip: These channels have a key that soju does not share.", "#ops: " + invite]],
    ["a long list", many, ["#one, #two, #three, #four, #five and 2 more: These channels have a key that soju does not share."]],
  ])("are named: %s", (_, channels, named) => {
    const notes = (jobs: SojuJobs) => sojuProgress(jobs, movesOf({ state: "failed", reason: why, channels }), networks, trackerWording).rows[0]?.notes
    expect(notes(new Map())).toEqual([why, ...named])
    expect(notes(jobsOf({ state: "failed", reason: "Disconnected." }))).toEqual(["Old messages: Disconnected.", "Move: " + why, ...named])
  })
})

it("counts old messages that failed apart from the moves", () => {
  const summary = (jobs: SojuJobs, moves: SojuMoves) => sojuProgress(jobs, moves, networks, trackerWording).summary
  expect(summary(jobsOf({ state: "failed" }), new Map())).toBe("Couldn’t get old messages for 1 network.")
  expect(summary(jobsOf({}, { state: "failed" }, { state: "failed" }), movesOf({ state: "moved" }))).toBe("1 network moved. Couldn’t get old messages for 2 networks.")
  expect(summary(jobsOf({ state: "failed" }), movesOf({ state: "failed" }))).toBe("1 network didn’t move.")
  expect(summary(jobsOf({ state: "unknown" }), new Map())).toBe("")
})

it("gives one reason for channels that share it, and marks the network without offering a retry", () => {
  const shown = (...channels: SojuMove["channels"]) => sojuProgress(new Map(), movesOf({ state: "moved", channels }), networks, trackerWording).rows[0]
  expect(shown({ name: "#attic", reason: "You need an invite." })).toMatchObject({ detail: "Moved. Couldn’t join #attic.", notes: ["You need an invite."], mark: "warning", trouble: false, failed: false, retry: "" })
  expect(shown({ name: "#attic", reason: "You need an invite." }, { name: "#dock", reason: "You need an invite." })?.notes).toEqual(["You need an invite."])
  expect(shown({ name: "#attic", reason: "You need an invite." }, { name: "#dock", reason: "You are banned." })?.notes).toEqual(["#attic: You need an invite.", "#dock: You are banned."])
  expect(shown()).toMatchObject({ detail: "Connected directly in blabbrr", mark: "done", trouble: false })
})

it("says what a channel needs in plain words, and keeps what else the server said", () => {
  const notes = (...channels: SojuMove["channels"]) => sojuProgress(new Map(), movesOf({ state: "moved", channels }), networks, trackerWording).rows[0]?.notes
  for (const [mode, text] of [["i", "Invite only"], ["k", "Wrong or missing key"], ["b", "You are banned"], ["l", "The channel is full"]]) {
    expect(notes({ name: "#attic", reason: `Cannot join channel (+${mode})` })).toEqual([text])
  }
  expect(notes({ name: "#attic", needs: "invite" })).toEqual(["Invite only"])
  expect(notes({ name: "#attic", reason: "Cannot join channel (+i)", needs: "invite" }, { name: "#dock", needs: "key" })).toEqual(["#attic: Invite only", "#dock: Wrong or missing key"])
  for (const reason of ["Cannot join channel (+z)", "Cannot join channel (+i) - ask Willow for an invite", "Apply on the website first."]) expect(notes({ name: "#attic", reason, needs: "invite" })).toEqual([reason])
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
