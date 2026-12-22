import { describe, expect, it } from "vitest"

import type { NetworkSettings } from "@/protocol"

import { change, initial, panel } from "./networkEditor"
import { trackerWording } from "./wording"

const settings: NetworkSettings = {
  id: 1, name: "Local", nick: "guest", account: "guest", address: "irc.example.invalid:6697", tls: true,
  website: "", guessedWebsite: "example.invalid", connected: true, hasAccountPassword: true, hasServerPassword: true,
  inviteCommands: ["bot join a|b", "helper enter room"], inviteSecrets: [],
}

const current: NetworkSettings = {
  ...settings, inviteCommands: [], accountPasswordState: "unreadable",
  invites: [{ id: "c1", template: "bot join ${secret:irc_key}", state: "none" }, { id: "c2", state: "saved" }, { id: "c4", state: "unreadable" }],
  inviteSecrets: [{ name: "irc_key", state: "saved", usedBy: ["c1"] }],
}

const secrets = (view: ReturnType<typeof panel>) => view.fields.flatMap((field) => (field.kind === "secret" ? [field] : []))
const rows = (view: ReturnType<typeof panel>) => view.fields.flatMap((field) => (field.kind === "invites" ? field.rows : []))

describe("editing a network", () => {
  it("points to a slash command before asking for any keys in it", () => {
    for (const network of [current, settings]) {
      const draft = initial(network)
      draft.invites = [{ key: 4, value: "Gate invite /room" }, { key: 7, value: "  /msg Gate login ${secret:token}" }]
      const view = panel(network, draft, false, trackerWording)
      expect(view.invalid?.field).toBe("invite-7")
      expect(view.invalid?.reason).toContain("Invite command 2")
      expect(view.invalid?.reason).toContain("without /msg")
      expect(view.invalid?.reason).not.toContain("login")
    }
  })

  it("renames a network without reconnecting and requires a name", () => {
    const draft = initial(current)
    expect(panel(current, draft, false, trackerWording).fields[0]).toMatchObject({ kind: "text", key: "name", label: "Name", required: true })
    draft.name = "  Friends  "
    expect(change(draft).name).toBe("Friends")
    expect(panel(current, draft, false, trackerWording)).toMatchObject({ action: "Save", invalid: null })
    draft.name = "  "
    expect(panel(current, draft, false, trackerWording).invalid?.field).toBe("name")
  })

  it("keeps a saved command by its id and never needs its text", () => {
    const draft = initial(current)
    expect(draft.invites.map(({ value }) => value)).toEqual(["bot join ${secret:irc_key}", "", ""])
    expect(change(draft)).toMatchObject({ invites: [{ id: "c1" , text: "bot join ${secret:irc_key}" }, { id: "c2" }, { id: "c4" }], inviteSecrets: {} })
    expect(change(draft).inviteCommands).toBeUndefined()
    const view = panel(current, draft, false, trackerWording)
    expect(view).toMatchObject({ action: "Save", invalid: null })
    expect(rows(view).map(({ masked, placeholder }) => [masked, placeholder])).toEqual([
      [false, ""],
      [true, "Saved. Type to replace."],
      [true, "Unreadable. Retype it."],
    ])
    expect(secrets(view)[0]?.placeholder).toBe("Unreadable. Retype it.")
  })

  it("keeps the original key revision and flags unfinished references", () => {
    const draft = initial({ ...current, inviteRevision: "first" })
    draft.secrets.irc_key = null
    expect(change(draft).inviteRevision).toBe("first")
    draft.invites[0]!.value += " ${secret:unfinished"
    expect(panel(current, draft, false, trackerWording).invalid?.field).toBe("invite-0")
  })

  it("replaces, removes and adds commands, and reconnects for each", () => {
    const draft = initial(current)
    draft.invites[1]!.value = "  helper enter room  "
    draft.invites.splice(2, 1)
    draft.invites.push({ key: 3, value: "other hello there" }, { key: 4, value: "  " })
    expect(change(draft).invites).toEqual([{ id: "c1", text: "bot join ${secret:irc_key}" }, { id: "c2", text: "helper enter room" }, { text: "other hello there" }])
    expect(panel(current, draft, false, trackerWording).action).toBe("Save and reconnect")
    expect(rows(panel(current, draft, false, trackerWording)).map(({ masked }) => masked)).toEqual([false, true, true, true])
    const reordered = initial(current)
    reordered.invites.reverse()
    expect(panel(current, reordered, false, trackerWording).action).toBe("Save and reconnect")
  })

  it("asks for each key a command names, and keeps, replaces or removes a saved one", () => {
    const draft = initial(current)
    const key = () => secrets(panel(current, draft, false, trackerWording)).find((field) => field.key === "secret-irc_key")!
    expect(key()).toMatchObject({ label: "IRC key", placeholder: "Saved. Type to replace.", toggle: "Remove saved IRC key", disabled: false })
    expect(key().hint).toContain("${secret:irc_key} in invite command 1.")
    draft.secrets.irc_key = " fixture "
    expect(change(draft).inviteSecrets).toEqual({ irc_key: " fixture " })
    expect(panel(current, draft, false, trackerWording).action).toBe("Save and reconnect")
    draft.secrets.irc_key = null
    expect(change(draft).inviteSecrets).toEqual({ irc_key: null })
    expect(key()).toMatchObject({ placeholder: "Removed when you save", toggle: "Keep saved IRC key", disabled: true })
    draft.secrets.irc_key = ""
    expect(change(draft).inviteSecrets).toEqual({})
    expect(panel(current, draft, false, trackerWording).action).toBe("Save")

    draft.invites.push({ key: 3, value: "feed enter ${secret:irc_key} ${secret:pid}" })
    expect(key().hint).toContain("invite command 1 and 4.")
    expect(panel(current, draft, false, trackerWording).invalid).toMatchObject({ field: "secret-pid" })
    draft.secrets.pid = "fixture"
    expect(panel(current, draft, false, trackerWording).invalid).toBeNull()
    expect(change(draft).inviteSecrets).toEqual({ pid: "fixture" })
    draft.invites[3]!.value = "feed enter ${secret:Bad Name}"
    expect(panel(current, draft, false, trackerWording).invalid).toMatchObject({ field: "invite-3" })
    expect(change(draft).inviteSecrets).toEqual({})
  })

  it("checks a key named constructor using only the owner's entries", () => {
    const draft = initial(current)
    draft.invites[0]!.value = "bot join ${secret:constructor}"
    expect(panel(current, draft, false, trackerWording).invalid?.field).toBe("secret-constructor")
    draft.secrets["constructor"] = "   "
    expect(panel(current, draft, false, trackerWording).invalid?.field).toBe("secret-constructor")
    draft.secrets["constructor"] = "disposable"
    expect(panel(current, draft, false, trackerWording).invalid).toBeNull()
    expect(change(draft).inviteSecrets).toEqual({ constructor: "disposable" })
  })

  it("retains explicit removals but drops unused typed keys", () => {
    const draft = initial(current)
    draft.secrets = { irc_key: null, unused: "disposable" }
    draft.invites.shift()
    expect(change(draft).inviteSecrets).toEqual({ irc_key: null })
  })

  it("identifies pending one-time commands and their key even after reordering", () => {
    const settings = { ...current, invites: [
      ...current.invites!,
      { id: "c5", template: "bot link ${secret:irc_key}", state: "none" as const, once: true },
      { id: "c6", state: "unreadable" as const, once: true },
    ] }
    const draft = initial(settings)
    draft.invites.shift()
    const view = panel(settings, draft, false, trackerWording)
    const group = view.fields.find((field) => field.kind === "invites")!
    expect(group.hint).toContain("Commands 3 and 4 run once")
    expect(rows(view)[3]).toMatchObject({ masked: true, placeholder: "Unreadable. Retype it." })
    expect(secrets(view).find((field) => field.key === "secret-irc_key")?.hint).toContain("invite command 3.")
    expect(change(draft).inviteBase).toEqual(["c1", "c2", "c4", "c5", "c6"])
    draft.invites.pop()
    expect(panel(settings, draft, false, trackerWording).fields.find((field) => field.kind === "invites")?.hint).toContain("Command 3 runs once")
  })

  it("sends whole commands to a server that knows nothing else, one per row, including pipes", () => {
    const draft = initial(settings)
    draft.invites.unshift({ key: 2, value: " " })
    draft.invites[1] = { key: 0, value: "  bot join a|b  " }
    expect(change(draft).inviteCommands).toEqual(settings.inviteCommands)
    expect(change(draft).invites).toBeUndefined()
    expect(panel(settings, draft, false, trackerWording).action).toBe("Save")
    draft.invites.reverse()
    expect(panel(settings, draft, false, trackerWording).action).toBe("Save and reconnect")
    expect(panel({ ...settings, connected: false }, draft, false, trackerWording).action).toBe("Save")
  })

  it("preserves, replaces or clears each password independently", () => {
    const draft = initial(settings)
    for (const key of ["serverPassword", "accountPassword"] as const) {
      expect(change(draft)[key]).toBeUndefined()
      draft[key] = "  fixture  "
      expect(change(draft)[key]).toBe("  fixture  ")
      expect(panel(settings, draft, false, trackerWording).action).toBe("Save and reconnect")
      draft[key] = null
      expect(change(draft)[key]).toBe("")
      expect(panel(settings, draft, false, trackerWording).action).toBe("Save and reconnect")
      draft[key] = ""
      expect(panel(settings, draft, false, trackerWording).action).toBe("Save")
    }
  })

  it("requires server and nick, trims text and saves a website without reconnecting", () => {
    const draft = { ...initial(settings), address: "", nick: "" }
    expect(panel(settings, draft, false, trackerWording).invalid?.field).toBe("address")
    draft.address = `  ${settings.address} `
    expect(panel(settings, draft, false, trackerWording).invalid?.field).toBe("nick")
    draft.nick = " guest "
    draft.website = " site.example.invalid "
    expect(change(draft)).toMatchObject({ address: settings.address, nick: settings.nick, website: "site.example.invalid" })
    expect(panel(settings, draft, false, trackerWording)).toMatchObject({ invalid: null, action: "Save" })
    expect(panel(settings, { ...draft, tls: false }, false, trackerWording).action).toBe("Save and reconnect")
    expect(panel(settings, draft, true, trackerWording).action).toBe("Saving")
  })
})

describe("On connect", () => {
  const network: NetworkSettings = { ...current, onConnect: { enabled: false, saveOperator: false, operator: "none", secrets: {}, revision: "v1", rows: [] } }
  it("keeps literal operator passwords and unsupported commands out of a save", () => {
    const draft = initial(network)
    draft.connectEnabled = true
    for (const value of ["/quote OPER", "/oper alex disposable-key", "/sajoin #chat", "/mode #room +i", "/msg Gate ${secret:oper_password}", "/msg Gate \nQUIT", "/msg Gate ${secret:missing}", "/msg Gate " + "🙂".repeat(126)]) {
      draft.commands = [{ key: 5, value }]
      const view = panel(network, draft, false, trackerWording)
      expect(view.invalid?.reason).toContain("step 1")
      expect(JSON.stringify(view)).not.toContain("disposable-key")
    }
  })

  it("requires separate consent and preserves the message and order without exposing values in the panel", () => {
    const draft = initial(network)
    draft.connectEnabled = true
    draft.commands = ["/mode +R", "/msg Gate login  ${secret:key}  ", "/oper alex ${secret:oper_password}", "/sajoin #chat", "/sajoin guest #two"].map((value, key) => ({ key, value }))
    draft.connectSecrets = { key: "disposable-bot", oper_password: "disposable-password" }
    expect(panel(network, draft, false, trackerWording).invalid?.field).toBe("saveOperator")
    expect(change(draft).onConnect?.operatorPassword).toBeUndefined()
    draft.saveOperator = true
    const view = panel(network, draft, false, trackerWording)
    expect(view).toMatchObject({ invalid: null, action: "Save and reconnect" })
    expect(JSON.stringify(view)).not.toContain("disposable-")
    expect(change(draft).onConnect).toEqual({ revision: "v1", enabled: true, saveOperator: true, operatorPassword: "disposable-password", secrets: { key: "disposable-bot" }, rows: draft.commands.map(({ value }) => ({ text: value })) })
    draft.connectSecrets.key = "x".repeat(505)
    expect(panel(network, draft, false, trackerWording).invalid?.reason).toContain("step 2")
  })
})

it("asks again for the exact new destination and leaves saved values out of the request", () => {
  const network: NetworkSettings = { ...current, onConnect: { enabled: true, saveOperator: true, operator: "saved", revision: "v2", secrets: {},
    rows: [{ id: "bot", state: "saved" }, { id: "auth", template: "/oper alex ${secret:oper_password}", state: "none" }],
  } }
  const draft = initial(network)
  expect(panel(network, draft, false, trackerWording)).toMatchObject({ action: "Save", invalid: null })
  draft.address = "different.invalid:6697"
  expect(panel(network, draft, false, trackerWording).invalid?.field).toBe("confirmDestination")
  draft.confirmDestination = true
  const view = panel(network, draft, false, trackerWording)
  expect(view.invalid).toBeNull()
  expect(view.clears).toMatchObject({ address: "confirmDestination", tls: "confirmDestination", saveOperator: "connect-oper_password" })
  const plan = change(draft).onConnect
  expect(plan?.destination).toEqual({ address: draft.address, tls: true, account: draft.account, nick: draft.nick })
  expect(plan?.operatorPassword).toBeUndefined()
  expect(plan?.rows[0]).toEqual({ id: "bot" })
})

it("places password consent under its field and removes the password when consent is withdrawn", () => {
  const network: NetworkSettings = { ...current, onConnect: { enabled: true, saveOperator: true, operator: "saved", revision: "v3", secrets: {},
    rows: [{ id: "auth", template: "/oper alex ${secret:oper_password}", state: "none" }],
  } }
  const draft = initial(network)
  const { fields } = panel(network, draft, false, trackerWording)
  const index = fields.findIndex((f) => f.key === "connect-oper_password")
  expect(fields[index]).toMatchObject({ toggle: "Remove saved IRC operator password", consent: "saveOperator" })
  expect(fields[index + 1]?.key).toBe("saveOperator")
  draft.saveOperator = false
  expect(panel(network, draft, false, trackerWording).fields[index]).toMatchObject({ disabled: true, toggle: "Keep saved IRC operator password" })
  expect(panel(network, draft, false, trackerWording).invalid?.field).toBe("saveOperator")
  draft.connectEnabled = false
  expect(change(draft).onConnect).toMatchObject({ saveOperator: false })
})

it("requires fresh consent before saved commands follow a changed bouncer login", () => {
  const network: NetworkSettings = { ...current, account: "alice/one", onConnect: { enabled: true, saveOperator: true, operator: "saved", revision: "v4", secrets: {},
    rows: [{ id: "auth", template: "/oper alex ${secret:oper_password}", state: "none" }],
  } }
  for (const edit of [{ account: "alice/two" }, { serverPassword: "alice/two:disposable" }, { accountPassword: null }, { nick: "alice/two" }]) {
    const draft = { ...initial(network), ...edit }
    expect(panel(network, draft, false, trackerWording).invalid?.field).toBe("confirmDestination")
    draft.confirmDestination = true
    expect(panel(network, draft, false, trackerWording).invalid).toBeNull()
    expect(change(draft).onConnect?.destination).toMatchObject({ account: draft.account, nick: draft.nick })
    expect(panel(network, draft, false, trackerWording).clears).toMatchObject({ account: "confirmDestination", serverPassword: "confirmDestination", nick: "confirmDestination", accountPassword: "confirmDestination" })
  }
})

it("never includes a presented fingerprint without confirming it for the original server", () => {
  const pin = "de".repeat(32)
  const saved = "ab".repeat(32)
  const network = { ...current, pins: [saved], untrusted: pin }
  const draft = initial(network)
  const view = panel(network, draft, false, trackerWording)
  const confirmation = view.fields.find(f => f.key === "trustCertificate")
  expect(confirmation?.kind).toBe("check")
  expect(confirmation && "hint" in confirmation && confirmation.hint).toContain(pin)
  expect(change(draft)).toMatchObject({ pins: [saved] })
  expect(change(draft).trust).toBeUndefined()
  draft.trustCertificate = true
  expect(change(draft).trust).toBe(pin)
  expect(panel(network, draft, false, trackerWording).action).toBe("Trust and reconnect")
  draft.address = "different.test:6697"
  expect(change(draft).trust).toBeUndefined()
  draft.pins = []
  draft.pinText = "ff".repeat(32)
  expect(change(draft)).toMatchObject({ pinBase: [saved], pins: ["ff".repeat(32)] })
  draft.pinText = "aa:bb"
  expect(panel(network, draft, false, trackerWording).invalid?.field).toBe("pinText")
})
