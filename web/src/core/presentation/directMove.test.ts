import { expect, it } from "vitest"

import type { SojuReview } from "@/protocol"

import { initial, networksOf, panel, refused, request, step } from "./directMove"
import { panel as picker, request as asked } from "./sojuSetup"
import { trackerWording } from "./wording"

const room = { name: "#help", state: "joined", join: true, hidden: false, detached: false } as const
const review: SojuReview = {
  token: "one", name: "Lantern", username: "user", realname: "Real", address: "example.test:6697", tls: true, nick: "silt",
  complete: false, templates: ["Bot invite IRCKEY"],
  targets: [{
    id: 0, name: "Lantern", channels: [room,
      { ...room, name: "#gone", state: "parted", join: false, detached: true },
      { ...room, name: "#hidden", hidden: true, join: false },
      { ...room, name: "#history", state: "history", join: false },
    ]
  }],
}

it("lists the networks of a server that cannot preview them, and leads to its own way of moving one", () => {
  const draft = networksOf([
    { id: "7", name: "Harbor", host: "irc.harbor.test", nick: "silt", state: "disconnected", added: false },
    { id: "8", name: "Lantern", host: "irc.lantern.test", nick: "silt", state: "connected", added: true, network: 5, history: "available" },
    { name: "Meadow", host: "irc.meadow.test", nick: "silt", state: "connected", added: false },
  ])
  const status = (bringsHistory = true) => ({ jobs: new Map(), moves: new Map(), bringsHistory })
  const shown = picker(draft, status(), false, trackerWording)
  expect(shown).toMatchObject({ ways: null, action: "Import 2 networks" })
  expect(shown.rows.map(({ detail, status, get, review }) => ({ detail, status, get, review }))).toEqual([
    { detail: "irc.harbor.test", status: "soju is not connected to it right now", get: "", review: { id: "7", label: "Move to direct IRC" } },
    { detail: "irc.lantern.test", status: "Already using soju in blabbrr", get: "Get old messages", review: { id: "8", label: "Move to direct IRC" } },
    { detail: "irc.meadow.test", status: "", get: "", review: null },
  ])
  expect(asked(draft, status())).toEqual({ kind: "import", names: ["Harbor", "Meadow"], history: true })
  expect(asked(draft, status(false))).toEqual({ kind: "import", names: ["Harbor", "Meadow"], history: false })
})

it("separates IRC registration from SASL, keys, confirmation and the original soju login", () => {
  const draft = initial(review)
  const { fields } = draft
  expect(panel(draft, false, trackerWording)).toMatchObject({ disabled: false, previous: "", next: "channels" })
  expect(() => request(draft)).toThrow()
  fields["direct-account"] = " alice "
  expect(panel(draft, false, trackerWording).disabled).toBe(true)
  fields["direct-password"] = " new "
  fields["direct-pass"] = " server "
  fields["password"] = "never forwarded"
  fields["direct-stage"] = panel(draft, false, trackerWording).next
  const channels = panel(draft, false, trackerWording)
  expect(channels.controls.filter((c) => c.kind === "check").map((c) => c.checked)).toEqual([true, false, false, false, false])
  expect(JSON.stringify(channels.controls)).toContain("whole list")
  expect(JSON.stringify(channels.controls)).toContain("Bot invite IRCKEY")
  fields["direct-address"] = "changed.test:6667"
  expect(JSON.stringify(panel(draft, false, trackerWording).controls)).not.toContain("Bot invite IRCKEY")
  fields["direct-extra"] = "#Help"
  expect(panel(draft, false, trackerWording).disabled).toBe(true)
  fields["direct-extra"] = "#extra, #more"
  fields["direct-join-#gone"] = "yes"
  fields["direct-keys"] = "yes"
  fields["direct-key-#gone"] = "key"
  fields["direct-key-#hidden"] = "never forwarded"
  fields["direct-invite-1"] = " Bot enter cake "
  fields["direct-stage"] = panel(draft, false, trackerWording).next
  fields["direct-backup"] = "yes"
  expect(() => request(draft)).toThrow()
  fields["direct-paused"] = "yes"
  expect(panel(draft, true, trackerWording).disabled).toBe(true)
  expect(request(draft)).toEqual({
    token: "one", target: 0, address: "changed.test:6667", nick: "silt", username: "user", realname: "Real", tls: true,
    account: "alice", accountPassword: " new ", serverPassword: " server ", backedUp: true, paused: true, inviteCommands: ["Bot enter cake"],
    channels: [{ name: "#help", key: "" }, { name: "#gone", key: "key" }, { name: "#extra", key: "" }, { name: "#more", key: "" }],
  })
  fields["direct-keys"] = ""
  expect(request(draft).channels.every((channel) => !channel.key)).toBe(true)
})

it("requires a choice for multiple matches and takes channels only from the chosen connection", () => {
  const draft = initial({ ...review, targets: [{ id: 1, name: "West", channels: [room] }, { id: 2, name: "East", channels: [] }] })
  expect(panel(draft, false, trackerWording).disabled).toBe(true)
  draft.fields["direct-target"] = "2"
  for (let i = 0; i < 3; i++) {
    const next = panel(draft, false, trackerWording)
    expect(next.disabled).toBe(false)
    draft.fields["direct-stage"] = next.next
  }
  draft.fields["direct-backup"] = "yes"
  draft.fields["direct-paused"] = "yes"
  expect(request(draft)).toMatchObject({ target: 2, channels: [], inviteCommands: [], serverPassword: "", accountPassword: "" })
  draft.fields["direct-pass"] = "only for East"
  const back = step(draft, panel(draft, false, trackerWording).previous)
  expect(back.fields["direct-backup"]).toBe("")
  expect(back.fields["direct-paused"]).toBe("")
  const login = step(back, panel(back, false, trackerWording).previous)
  expect(login.fields["direct-pass"]).toBe("only for East")
  const pick = step(login, panel(login, false, trackerWording).previous)
  expect(pick).toEqual(initial(draft.review))
})

it("keeps the last invite editable when an earlier row is cleared", () => {
  const draft = step(initial(review), "channels")
  for (let i = 0; i < 32; i++) draft.fields[`direct-invite-${i}`] = `Bot invite ${i}`
  draft.fields["direct-invite-30"] = ""
  draft.fields["direct-invite-31"] = "incomplete"
  const form = panel(draft, false, trackerWording)
  expect(form.disabled).toBe(true)
  const invites = form.controls.filter((c) => c.key.startsWith("direct-invite-"))
  expect(invites).toHaveLength(32)
  expect(invites.at(-1)).toMatchObject({ label: "Invite command 32", key: "direct-invite-31" })
  draft.fields["direct-invite-31"] = ""
  expect(panel(draft, false, trackerWording).disabled).toBe(false)
})

it("requires a fresh confirmation for each refused certificate and forgets trust on Back", () => {
  const draft = step(initial(review), "confirm")
  const pin = "de".repeat(32)
  Object.assign(draft.fields, { "direct-backup": "yes", "direct-paused": "yes" })
  const failed = refused(draft, pin)
  expect(JSON.stringify(panel(failed, false, trackerWording).controls)).toContain(pin)
  expect(() => request(failed)).toThrow()
  const trust = step(failed, panel(failed, false, trackerWording).next)
  expect(JSON.stringify(panel(trust, false, trackerWording).controls)).toContain(pin)
  expect(panel(trust, false, trackerWording).action).toBe("Trust and retry")
  expect(request(trust).pins).toEqual([pin])
  const rotated = refused(trust, "aa".repeat(32))
  expect(() => request(rotated)).toThrow()
  expect(request(step(rotated, "trust")).pins).toEqual([pin, "aa".repeat(32)])
  const back = step(trust, "confirm")
  expect(request(back).pins).toBeUndefined()
})
