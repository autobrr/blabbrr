import { expect, it } from "vitest"

import type { SojuReview } from "@/protocol"

import { initial, panel, refused, request, step } from "./directMove"
import { sojuPicker } from "./soju"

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

it("keeps the normal import available and only offers the switch for networks with an id that still use soju", () => {
  const net = { name: "Lantern", nick: "silt", host: "irc.example.test", state: "connected", added: false }
  for (const added of [true, false]) {
    const picker = sojuPicker([{ ...net, added, id: "42" }], "silt", new Set(), false)
    expect(picker.names).toEqual(added ? [] : ["Lantern"])
    expect(picker.rows[0]?.move).toBe("Move to direct IRC")
  }
  expect(sojuPicker([net, { ...net, added: true, id: "42", direct: true }], "silt", new Set(), false).rows.map((n) => n.move)).toEqual(["", ""])
})

it("separates IRC registration from SASL, keys, confirmation and the original soju login", () => {
  const draft = initial(review)
  const { fields } = draft
  expect(panel(draft, false)).toMatchObject({ disabled: false, previous: "", next: "channels" })
  expect(() => request(draft)).toThrow()
  fields["direct-account"] = " alice "
  expect(panel(draft, false).disabled).toBe(true)
  fields["direct-password"] = " new "
  fields["direct-pass"] = " server "
  fields["password"] = "never forwarded"
  fields["direct-stage"] = panel(draft, false).next
  const channels = panel(draft, false)
  expect(channels.controls.filter((c) => c.kind === "check").map((c) => c.checked)).toEqual([true, false, false, false, false])
  expect(JSON.stringify(channels.controls)).toContain("whole list")
  expect(JSON.stringify(channels.controls)).toContain("Bot invite IRCKEY")
  fields["direct-address"] = "changed.test:6667"
  expect(JSON.stringify(panel(draft, false).controls)).not.toContain("Bot invite IRCKEY")
  fields["direct-extra"] = "#Help"
  expect(panel(draft, false).disabled).toBe(true)
  fields["direct-extra"] = "#extra, #more"
  fields["direct-join-#gone"] = "yes"
  fields["direct-keys"] = "yes"
  fields["direct-key-#gone"] = "key"
  fields["direct-key-#hidden"] = "never forwarded"
  fields["direct-invite-1"] = " Bot enter cake "
  fields["direct-stage"] = panel(draft, false).next
  fields["direct-backup"] = "yes"
  expect(() => request(draft)).toThrow()
  fields["direct-paused"] = "yes"
  expect(panel(draft, true).disabled).toBe(true)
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
  expect(panel(draft, false).disabled).toBe(true)
  draft.fields["direct-target"] = "2"
  for (let i = 0; i < 3; i++) {
    const next = panel(draft, false)
    expect(next.disabled).toBe(false)
    draft.fields["direct-stage"] = next.next
  }
  draft.fields["direct-backup"] = "yes"
  draft.fields["direct-paused"] = "yes"
  expect(request(draft)).toMatchObject({ target: 2, channels: [], inviteCommands: [], serverPassword: "", accountPassword: "" })
  draft.fields["direct-pass"] = "only for East"
  const back = step(draft, panel(draft, false).previous)
  expect(back.fields["direct-backup"]).toBe("")
  expect(back.fields["direct-paused"]).toBe("")
  const login = step(back, panel(back, false).previous)
  expect(login.fields["direct-pass"]).toBe("only for East")
  const pick = step(login, panel(login, false).previous)
  expect(pick).toEqual(initial(draft.review))
})

it("keeps the last invite editable when an earlier row is cleared", () => {
  const draft = step(initial(review), "channels")
  for (let i = 0; i < 32; i++) draft.fields[`direct-invite-${i}`] = `Bot invite ${i}`
  draft.fields["direct-invite-30"] = ""
  draft.fields["direct-invite-31"] = "incomplete"
  const form = panel(draft, false)
  expect(form.disabled).toBe(true)
  const invites = form.controls.filter((c) => c.key.startsWith("direct-invite-"))
  expect(invites).toHaveLength(32)
  expect(invites.at(-1)).toMatchObject({ label: "Invite command 32", key: "direct-invite-31" })
  draft.fields["direct-invite-31"] = ""
  expect(panel(draft, false).disabled).toBe(false)
})

it("requires a fresh confirmation for each refused certificate and forgets trust on Back", () => {
  const draft = step(initial(review), "confirm")
  const pin = "de".repeat(32)
  Object.assign(draft.fields, { "direct-backup": "yes", "direct-paused": "yes" })
  const failed = refused(draft, pin)
  expect(JSON.stringify(panel(failed, false).controls)).toContain(pin)
  expect(() => request(failed)).toThrow()
  const trust = step(failed, panel(failed, false).next)
  expect(JSON.stringify(panel(trust, false).controls)).toContain(pin)
  expect(panel(trust, false).action).toBe("Trust and retry")
  expect(request(trust).pins).toEqual([pin])
  const rotated = refused(trust, "aa".repeat(32))
  expect(() => request(rotated)).toThrow()
  expect(request(step(rotated, "trust")).pins).toEqual([pin, "aa".repeat(32)])
  const back = step(trust, "confirm")
  expect(request(back).pins).toBeUndefined()
})
