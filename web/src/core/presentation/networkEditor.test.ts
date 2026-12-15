import { describe, expect, it } from "vitest"

import type { NetworkSettings } from "@/protocol"

import { change, initial, panel } from "./networkEditor"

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
  it("keeps a saved command by its id and never needs its text", () => {
    const draft = initial(current)
    expect(draft.invites.map(({ value }) => value)).toEqual(["bot join ${secret:irc_key}", "", ""])
    expect(change(draft)).toMatchObject({ invites: [{ id: "c1" , text: "bot join ${secret:irc_key}" }, { id: "c2" }, { id: "c4" }], inviteSecrets: {} })
    expect(change(draft).inviteCommands).toBeUndefined()
    const view = panel(current, draft, false)
    expect(view).toMatchObject({ action: "Save", invalid: null })
    expect(rows(view).map(({ masked, placeholder }) => [masked, placeholder])).toEqual([
      [false, ""],
      [true, "Saved and hidden. Type a new command to replace it."],
      [true, "blabbrr cannot read this command. Type it again."],
    ])
    expect(secrets(view)[0]?.placeholder).toBe("blabbrr cannot read the saved one. Type it again.")
  })

  it("replaces, removes and adds commands, and reconnects for each", () => {
    const draft = initial(current)
    draft.invites[1]!.value = "  helper enter room  "
    draft.invites.splice(2, 1)
    draft.invites.push({ key: 3, value: "other hello there" }, { key: 4, value: "  " })
    expect(change(draft).invites).toEqual([{ id: "c1", text: "bot join ${secret:irc_key}" }, { id: "c2", text: "helper enter room" }, { text: "other hello there" }])
    expect(panel(current, draft, false).action).toBe("Save and reconnect")
    expect(rows(panel(current, draft, false)).map(({ masked }) => masked)).toEqual([false, true, true, true])
    const reordered = initial(current)
    reordered.invites.reverse()
    expect(panel(current, reordered, false).action).toBe("Save and reconnect")
  })

  it("asks for each key a command names, and keeps, replaces or removes a saved one", () => {
    const draft = initial(current)
    const key = () => secrets(panel(current, draft, false)).find((field) => field.key === "secret-irc_key")!
    expect(key()).toMatchObject({ label: "IRC key", placeholder: "Saved. Type a new one to change it.", toggle: "Remove the saved one", disabled: false })
    expect(key().hint).toContain("${secret:irc_key} in invite command 1.")
    draft.secrets.irc_key = " fixture "
    expect(change(draft).inviteSecrets).toEqual({ irc_key: " fixture " })
    expect(panel(current, draft, false).action).toBe("Save and reconnect")
    draft.secrets.irc_key = null
    expect(change(draft).inviteSecrets).toEqual({ irc_key: null })
    expect(key()).toMatchObject({ placeholder: "Removed when you save", toggle: "Keep the saved one", disabled: true })
    draft.secrets.irc_key = ""
    expect(change(draft).inviteSecrets).toEqual({})
    expect(panel(current, draft, false).action).toBe("Save")

    draft.invites.push({ key: 3, value: "feed enter ${secret:irc_key} ${secret:pid}" })
    expect(key().hint).toContain("invite command 1 and 4.")
    expect(panel(current, draft, false).invalid).toMatchObject({ field: "secret-pid" })
    draft.secrets.pid = "fixture"
    expect(panel(current, draft, false).invalid).toBeNull()
    expect(change(draft).inviteSecrets).toEqual({ pid: "fixture" })
    draft.invites[3]!.value = "feed enter ${secret:Bad Name}"
    expect(panel(current, draft, false).invalid).toMatchObject({ field: "invite-3" })
    expect(change(draft).inviteSecrets).toEqual({})
  })

  it("sends whole commands to a server that knows nothing else, one per row, including pipes", () => {
    const draft = initial(settings)
    draft.invites.unshift({ key: 2, value: " " })
    draft.invites[1] = { key: 0, value: "  bot join a|b  " }
    expect(change(draft).inviteCommands).toEqual(settings.inviteCommands)
    expect(change(draft).invites).toBeUndefined()
    expect(panel(settings, draft, false).action).toBe("Save")
    draft.invites.reverse()
    expect(panel(settings, draft, false).action).toBe("Save and reconnect")
    expect(panel({ ...settings, connected: false }, draft, false).action).toBe("Save")
  })

  it("preserves, replaces or clears each password independently", () => {
    const draft = initial(settings)
    for (const key of ["serverPassword", "accountPassword"] as const) {
      expect(change(draft)[key]).toBeUndefined()
      draft[key] = "  fixture  "
      expect(change(draft)[key]).toBe("  fixture  ")
      expect(panel(settings, draft, false).action).toBe("Save and reconnect")
      draft[key] = null
      expect(change(draft)[key]).toBe("")
      expect(panel(settings, draft, false).action).toBe("Save and reconnect")
      draft[key] = ""
      expect(panel(settings, draft, false).action).toBe("Save")
    }
  })

  it("requires server and nick, trims text and saves a website without reconnecting", () => {
    const draft = { ...initial(settings), address: "", nick: "" }
    expect(panel(settings, draft, false).invalid?.field).toBe("address")
    draft.address = `  ${settings.address} `
    expect(panel(settings, draft, false).invalid?.field).toBe("nick")
    draft.nick = " guest "
    draft.website = " site.example.invalid "
    expect(change(draft)).toMatchObject({ address: settings.address, nick: settings.nick, website: "site.example.invalid" })
    expect(panel(settings, draft, false)).toMatchObject({ invalid: null, action: "Save" })
    expect(panel(settings, { ...draft, tls: false }, false).action).toBe("Save and reconnect")
    expect(panel(settings, draft, true).action).toBe("Saving")
  })
})
