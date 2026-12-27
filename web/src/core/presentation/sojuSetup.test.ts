import { describe, expect, it } from "vitest"

import type { SojuJob, SojuMove, SojuOffer } from "@/protocol"

import { initial, panel, request, submit, tryAgain, type Control, type Draft, type Status } from "./sojuSetup"
import { trackerWording } from "./wording"

type Room = SojuOffer["channels"][number]
const room = (name: string, change: Partial<Room> = {}): Room => ({ name, state: "joined", detached: false, hidden: false, join: true, inviteOnly: false, key: "none", checked: true, ...change })
const offer = (change: Partial<SojuOffer> = {}): SojuOffer => ({
  soju: "1", state: "connected", network: 0, name: "Harbor", address: "irc.harbor.test:6697", tls: true, nick: "silt", username: "", realname: "",
  login: "none", paused: false, history: "available", complete: true, templates: [], channels: [room("#dock")], ...change,
})
const job: SojuJob = { network: 5, state: "done", chats: 0, chatsFetched: 0, fetched: 0, added: 0, present: 0 }
const status = (change: Partial<Status> = {}): Status => ({ jobs: new Map(), moves: new Map(), bringsHistory: true, ...change })
const moveOf = (change: Partial<SojuMove>) => new Map([[5, { network: 5, state: "failed" as const, channels: [], ...change }]])
const view = (draft: Draft, now = status(), working = false) => panel(draft, now, working, trackerWording)
const moving = (...offers: SojuOffer[]) => {
  const draft = initial(offers)
  draft.fields["soju-way"] = "move"
  return draft
}
const row = (draft: Draft, index = 0, now?: Status) => {
  const found = view(draft, now).rows[index]
  if (!found) throw new Error("no row")
  return found
}
const controls = (draft: Draft, index = 0): Control[] => {
  const { controls, sections } = row(draft, index)
  return [...controls, ...sections.flatMap((section) => section.controls)]
}
const control = (draft: Draft, key: string) => controls(draft).find((entry) => entry.key === "soju-0-" + key)
const moved = (draft: Draft) => {
  const asked = request(draft, status())
  if (asked.kind !== "move") throw new Error(asked.kind)
  return asked.networks
}

describe("the choice of networks", () => {
  const five = [
    offer(), offer({ soju: "2", name: "Lantern", network: 5 }), offer({ soju: "3", name: "Meadow", network: 6, direct: true }),
    offer({ soju: "4", name: "Shore", through: "bouncer.test:6697" }), offer({ soju: "5", name: "Reef" }),
  ]

  it("ticks exactly the networks that the button counts, on both sides of the choice", () => {
    const draft = initial(five)
    for (const [way, names, action] of [["keep", ["Harbor", "Reef"], "Import 2 networks"], ["move", ["Harbor", "Lantern", "Reef"], "Move 3 networks"]] as const) {
      draft.fields["soju-way"] = way
      const shown = view(draft)
      expect(shown.rows.filter((entry) => entry.checked).map((entry) => entry.name)).toEqual(names)
      expect(shown.rows.filter((entry) => entry.selectable).map((entry) => entry.name)).toEqual(names)
      expect(shown).toMatchObject({ action, disabled: false })
    }
    expect(request(draft, status())).toMatchObject({ networks: [{ soju: "1", network: 0 }, { soju: "2", network: 5 }, { soju: "5", network: 0 }] })
    draft.fields["soju-0-pick"] = draft.fields["soju-1-pick"] = ""
    expect(view(draft).action).toBe("Move 1 network")
    draft.fields["soju-4-pick"] = ""
    expect(view(draft)).toMatchObject({ action: "Move networks", disabled: true, issue: null })
    draft.fields["soju-way"] = "keep"
    expect(view(draft)).toMatchObject({ action: "Import networks", disabled: true })
  })

  it("keeps soju by default and says why a network cannot be picked", () => {
    const draft = initial(five)
    expect(view(draft).ways?.choices).toMatchObject([{ label: "Keep using soju", checked: true }, { label: "Move to blabbrr", checked: false }])
    expect(view(draft).rows.map((entry) => entry.status)).toEqual([
      "", "Already using soju in blabbrr", "Connected directly in blabbrr", "Already using soju in blabbrr through bouncer.test:6697", "",
    ])
    draft.fields["soju-way"] = "move"
    const active = row(draft, 1, status({ moves: moveOf({ state: "pausing" }) }))
    expect(active).toMatchObject({ checked: false, selectable: false, status: "Pausing in soju", controls: [], sections: [] })
    expect(row(draft, 1, status({ moves: moveOf({ state: "failed" }) })).selectable).toBe(true)
  })

  it("starts with one of the connections that share a network in soju", () => {
    const draft = moving(offer({ network: 5, name: "North" }), offer({ network: 6, name: "North again" }))
    expect(view(draft).rows.map((entry) => entry.checked)).toEqual([true, false])
  })

  it("tells the server, the channels, TLS and the IRC account", () => {
    expect(row(initial([offer({ login: "password", account: "silt" })])).detail).toBe("irc.harbor.test:6697 · 1 channel · TLS · IRC account silt")
    expect(row(initial([offer({ tls: false, channels: [room("#a"), room("#b"), room("#gone", { state: "parted", join: false })] })])).detail).toBe("irc.harbor.test:6697 · 2 channels · No TLS")
    expect(row(initial([offer({ complete: false, channels: [] })])).detail).toBe("irc.harbor.test:6697 · TLS")
  })

  it("names the account in one place, beside its password until the details open", () => {
    const draft = moving(offer({ login: "password", account: "silt" }))
    expect(row(draft).detail).toContain("IRC account silt")
    expect(row(draft).controls.map((entry) => entry.key)).toEqual(["soju-0-password"])
    draft.fields["soju-0-connection"] = "yes"
    expect(row(draft).detail).not.toContain("silt")
    draft.fields["soju-0-account"] = "willow"
    draft.fields["soju-0-connection"] = ""
    expect(row(draft).detail).toContain("IRC account willow")
    const unnamed = moving(offer({ login: "password" }))
    expect(row(unnamed).controls.map((entry) => entry.key)).toEqual(["soju-0-account", "soju-0-password"])
    unnamed.fields["soju-0-account"] = "willow"
    expect(row(unnamed).detail).not.toContain("willow")
  })

  it("explains the IRC passwords once, and only while a password can be typed", () => {
    const draft = initial([offer({ login: "password", account: "silt" }), offer({ soju: "2", login: "password" }), offer({ soju: "3" })])
    expect(view(draft).passwordHint).toBe("")
    draft.fields["soju-way"] = "move"
    expect(view(draft).passwordHint).toContain("Use each network’s IRC password.")
    draft.fields["soju-0-pick"] = draft.fields["soju-1-pick"] = ""
    expect(view(draft).passwordHint).toBe("")
    draft.fields["soju-2-connection"] = "yes"
    expect(view(draft).passwordHint).not.toBe("")
  })

  it("explains an account without networks", () => {
    expect(view(initial([]))).toMatchObject({ hint: "soju has no networks for this account.", disabled: true, ways: null, history: null, rows: [], another: "Use another soju login", close: "Close" })
    expect(view(initial([offer({ direct: true })]))).toMatchObject({ disabled: true, close: "" })
  })
})

describe("old messages", () => {
  it("brings them by default, and explains a server that has none", () => {
    const draft = initial([offer()])
    expect(view(draft).history).toMatchObject({ label: "Bring old messages", checked: true })
    expect(view(draft, status({ bringsHistory: false })).history).toBeNull()
    expect(view(initial([offer({ history: "memory" })]))).toMatchObject({ history: null, historyNote: "Old messages aren’t available. This soju server keeps them only in memory." })
    draft.fields["soju-history"] = ""
    expect(view(draft).history?.hint).toBe("")
    draft.fields["soju-way"] = "move"
    expect(view(draft).history?.hint).toContain("may still appear")
  })

  it("does not offer to bring them again where they already arrived", () => {
    const again = tryAgain(offer({ network: 5 }), undefined, undefined)
    const after = (change: Partial<SojuJob>) => view(again, status({ jobs: new Map([[5, { ...job, ...change }]]) }))
    expect(after({ state: "done" })).toMatchObject({ history: null, historyNote: "blabbrr already has the old messages." })
    expect(after({ state: "failed" }).history).toMatchObject({ checked: true })
    expect(after({ state: "unknown" }).history).not.toBeNull()
    const besideOffline = moving(offer({ network: 5 }), offer({ soju: "2", network: 6, history: "offline" }))
    expect(view(besideOffline, status({ jobs: new Map([[5, { ...job, state: "done" }]]) }))).toMatchObject({ history: null, historyNote: "" })
    const both = moving(offer({ network: 5 }), offer({ soju: "2" }))
    expect(view(both, status({ jobs: new Map([[5, { ...job, state: "done" }]]) })).history).toMatchObject({ checked: true })
  })

  it("offers them only for a network that can still get them, and import-soju only for one that needs it", () => {
    const get = (change: Partial<SojuOffer>, now?: Status) => row(initial([offer({ network: 5, ...change })]), 0, now)
    expect(get({}).get).toBe("Get old messages")
    expect(get({}, status({ jobs: new Map([[5, { ...job, state: "failed" }]]) })).get).not.toBe("")
    for (const state of ["waiting", "fetching", "adding", "done", "unavailable", "unknown"] as const) {
      expect(get({}, status({ jobs: new Map([[5, { ...job, state }]]) })).get).toBe("")
    }
    expect(get({ network: 0 }).get).toBe("")
    expect(get({}, status({ bringsHistory: false }))).toMatchObject({ get: "", note: "" })
    expect(get({ history: "offline" }).note).toContain("blabbrr import-soju")
    expect(get({ history: "offline" }).get).toBe("")
    expect(get({ history: "offline" }, status({ jobs: new Map([[5, { ...job, state: "unavailable" }]]) }))).toMatchObject({ note: get({ history: "offline" }).note, get: "" })
    for (const change of [{}, { network: 0, history: "offline" }, { history: "memory" }, { history: "offline", direct: true }] as const) expect(get(change).note).toBe("")
  })
})

describe("what a move still needs", () => {
  it("names the network, the field and the section of the first thing that is missing", () => {
    const draft = moving(offer(), offer({ soju: "2", name: "Lantern", login: "password", account: "silt" }))
    expect(view(draft).issue).toEqual({ field: "soju-1-password", section: "", note: "Enter the IRC password, or clear the IRC account.", reason: "Lantern: Enter the IRC password, or clear the IRC account." })
    draft.fields["soju-1-password"] = " spaced "
    expect(view(draft).issue).toBeNull()
    expect(moved(draft)[1]).toMatchObject({ account: "silt", accountPassword: " spaced " })
    draft.fields["soju-0-address"] = " "
    expect(view(draft).issue).toMatchObject({ field: "soju-0-address", section: "soju-0-connection" })
    draft.fields["soju-0-pick"] = ""
    expect(view(draft).issue).toBeNull()
  })

  it("asks for an account and a password where soju signs in with a certificate", () => {
    const draft = moving(offer({ login: "certificate" }))
    expect(control(draft, "certificate-login")).toMatchObject({ kind: "hint" })
    expect(view(draft).issue).toMatchObject({ field: "soju-0-account" })
    draft.fields["soju-0-account"] = "silt"
    expect(view(draft).issue).toMatchObject({ field: "soju-0-password" })
    draft.fields["soju-0-password"] = "x"
    expect(view(draft).issue).toBeNull()
  })

  it("asks for an invite, a key or consent, and never takes the consent for granted", () => {
    const locked = offer({ channels: [room("#open"), room("#invited", { inviteOnly: true }), room("#locked", { key: "unknown" }), room("#sealed", { key: "known" })] })
    const draft = moving(locked)
    expect(row(draft).sections[1]?.open).toBe(true)
    expect(control(draft, "without-#invited")).toMatchObject({ label: "Move even if I can’t join #invited", checked: false, hint: "", nested: true })
    expect(control(draft, "join-#invited")).toMatchObject({ hint: "Invite only" })
    expect(control(draft, "invite-0")).toMatchObject({ placeholder: "ChanServ INVITE #help", hint: "Enter the bot’s nick and message. blabbrr sends this after each sign-in." })
    expect(control(draft, "join-#sealed")).toMatchObject({ hint: "soju has the key" })
    expect(control(draft, "key-#sealed")).toBeUndefined()
    expect(control(draft, "key-#locked")).toMatchObject({ kind: "input", secret: true, nested: true })
    expect(view(draft).issue).toMatchObject({ field: "soju-0-without-#invited", section: "soju-0-channels" })
    draft.fields["soju-0-invite-0"] = "Bot enter sesame"
    expect(control(draft, "without-#invited")).toBeUndefined()
    expect(view(draft).issue).toMatchObject({ field: "soju-0-key-#locked" })
    draft.fields["soju-0-without-#locked"] = "yes"
    expect(view(draft).issue).toBeNull()
    expect(moved(draft)[0]).toMatchObject({
      inviteCommands: ["Bot enter sesame"], channels: [{ name: "#open" }, { name: "#invited" }, { name: "#locked", without: true }, { name: "#sealed" }],
    })
    draft.fields["soju-0-key-#locked"] = "anchor"
    expect(moved(draft)[0]?.channels[2]).toMatchObject({ key: "anchor" })
    draft.fields["soju-0-join-#locked"] = draft.fields["soju-0-join-#invited"] = ""
    expect(moved(draft)[0]?.channels.map((entry) => entry.name)).toEqual(["#open", "#sealed"])
    expect(control(draft, "invite-0")).toMatchObject({ hint: expect.stringContaining("Optional. ") as string })
  })

  it("points to the key of an invite-only channel once its invite command is there", () => {
    const draft = moving(offer({ channels: [room("#vault", { inviteOnly: true, key: "unknown" })] }))
    expect(view(draft).issue).toMatchObject({ field: "soju-0-without-#vault", note: "#vault needs an invite command, or your OK to move without it." })
    draft.fields["soju-0-invite-0"] = "Bot enter sesame"
    expect(view(draft).issue).toMatchObject({ field: "soju-0-key-#vault", note: "#vault needs its key, or your OK to move without it." })
    draft.fields["soju-0-key-#vault"] = "anchor"
    expect(view(draft).issue).toBeNull()
  })

  it("keeps a key that is hidden again out of the request", () => {
    const draft = moving(offer({ complete: false, channels: [room("#dock", { checked: false })] }))
    expect(control(draft, "incomplete")).toBeDefined()
    draft.fields["soju-0-extra"] = "#pier, #quay"
    draft.fields["soju-0-keys"] = "yes"
    draft.fields["soju-0-key-#pier"] = "rope"
    expect(moved(draft)[0]?.channels).toEqual([{ name: "#dock" }, { name: "#pier", key: "rope" }, { name: "#quay" }])
    draft.fields["soju-0-keys"] = ""
    expect(moved(draft)[0]?.channels[1]).toEqual({ name: "#pier" })
    draft.fields["soju-0-extra"] = "#DOCK"
    expect(view(draft).issue).toMatchObject({ field: "soju-0-extra" })
    draft.fields["soju-0-extra"] = "dock"
    expect(view(draft).issue).toMatchObject({ field: "soju-0-extra" })
    draft.fields["soju-0-extra"] = ""
    draft.fields["soju-0-invite-0"] = "Bot"
    expect(view(draft).issue).toMatchObject({ field: "soju-0-invite-0" })
  })

  it("shows invite examples only in the clients that carry them, and only for the address they belong to", () => {
    const draft = moving(offer({ templates: ["Bot invite IRCKEY"] }))
    expect(control(draft, "templates")).toBeDefined()
    expect(panel(draft, status(), false, { ...trackerWording, invites: undefined }).rows[0]?.sections[1]?.controls.some((entry) => entry.key.endsWith("templates"))).toBe(false)
    draft.fields["soju-0-address"] = "other.test:6697"
    expect(control(draft, "templates")).toBeUndefined()
  })
})

describe("trying again", () => {
  const { soju: _soju, state: _state, ...plan } = offer({ network: 5, login: "password", account: "silt", channels: [room("#dock"), room("#pier")] })
  const attempt = { address: "irc.typed.test:6697", tls: true, nick: "typed", username: "", realname: "", account: "typed", oldMessages: false, channels: ["#dock", "#extra"] }

  it("moves one network from what was typed before, and asks for its credentials again", () => {
    const pin = "ab".repeat(32)
    const now = status({ moves: moveOf({ reason: "The certificate is not trusted.", untrusted: pin }) })
    const draft = tryAgain(plan, now.moves.get(5), attempt)
    const shown = view(draft, now)
    expect(shown).toMatchObject({ action: "Move 1 network", ways: null, another: "", back: "Back", hint: "The certificate is not trusted.", failed: true })
    expect(shown.rows).toMatchObject([{ choice: false, checked: true, name: "Harbor" }])
    expect(shown.history?.checked).toBe(false)
    expect(shown.issue).toMatchObject({ field: "soju-0-password" })
    expect(control(draft, "untrusted")).toMatchObject({ kind: "certificate" })
    expect(control(draft, "trust")).toMatchObject({ checked: false })
    draft.fields["soju-0-password"] = "again"
    const move = { network: 5, address: "irc.typed.test:6697", tls: true, nick: "typed", username: "", realname: "", account: "typed", accountPassword: "again", serverPassword: "", inviteCommands: [], channels: [{ name: "#dock" }, { name: "#extra" }], oldMessages: false }
    expect(request(draft, now)).toEqual({ kind: "again", move })
    draft.fields["soju-0-trust"] = "yes"
    expect(request(draft, now)).toEqual({ kind: "again", move: { ...move, pins: [pin] } })
    draft.fields["soju-0-tls"] = ""
    expect(control(draft, "trust")).toBeUndefined()
    expect(request(draft, now)).toEqual({ kind: "again", move: { ...move, tls: false } })
  })

  it("drops the reason once the old messages it was about have arrived", () => {
    const reason = "The network did not move because its old messages did not all arrive. This network is disconnected."
    const after = (change: Partial<SojuJob>, move: Partial<SojuMove> = {}) =>
      view(tryAgain(plan, undefined, undefined), status({ moves: moveOf({ reason, ...move }), jobs: new Map([[5, { ...job, ...change }]]) }))
    expect(after({ state: "done" })).toMatchObject({ hint: "", failed: false, historyNote: "blabbrr already has the old messages." })
    expect(after({ state: "done", partial: true })).toMatchObject({ hint: "The move stopped while blabbrr was getting old messages.", failed: true, historyNote: "" })
    expect(after({ state: "failed" })).toMatchObject({ hint: reason, failed: true })
    expect(after({ state: "done" }, { reason: "The nick is taken." })).toMatchObject({ hint: "The nick is taken.", failed: true })
    expect(after({ state: "done" }, { paused: true })).toMatchObject({ hint: reason, failed: true })
  })

  it("starts from soju when nothing was typed since blabbrr started", () => {
    const draft = tryAgain(plan, undefined, undefined)
    draft.fields["soju-0-password"] = "x"
    expect(request(draft, status())).toMatchObject({ move: { address: "irc.harbor.test:6697", nick: "silt", channels: [{ name: "#dock" }, { name: "#pier" }], oldMessages: true } })
  })
})

it("sends each choice through its own door and leaves a note only when there is nothing to follow", async () => {
  const calls: unknown[] = []
  const doors = {
    importSoju: (login: string, names: readonly string[], history?: true) => { calls.push([login, names, history]); return Promise.resolve(names.length) },
    moveFromSoju: (login: string, networks: readonly unknown[]) => { calls.push([login, networks.length]); return Promise.resolve() },
    startMove: ({ network }: { network: number }) => { calls.push(network); return Promise.resolve() },
  }
  const draft = moving(offer())
  expect(await submit({ kind: "import", names: ["Harbor"], history: true }, "login", doors)).toEqual({ note: "" })
  expect(await submit({ kind: "import", names: ["Harbor"], history: false }, "login", doors)).toEqual({ note: "Imported 1 network" })
  expect(await submit(request(draft, status()), "login", doors)).toEqual({ note: "" })
  expect(await submit(request(tryAgain(offer({ network: 5 }), undefined, undefined), status()), "login", doors)).toEqual({ note: "" })
  expect(calls).toEqual([["login", ["Harbor"], true], ["login", ["Harbor"], undefined], ["login", 1], 5])
})
