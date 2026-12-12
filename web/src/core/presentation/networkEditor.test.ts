import { describe, expect, it } from "vitest"

import type { NetworkSettings } from "@/protocol"

import { change, initial, panel } from "./networkEditor"

const settings: NetworkSettings = {
  id: 1, name: "Local", nick: "guest", account: "guest", address: "irc.example.invalid:6697", tls: true,
  website: "", guessedWebsite: "example.invalid", connected: true, hasAccountPassword: true, hasServerPassword: true,
  inviteCommands: ["bot join a|b", "helper enter room"],
}

describe("editing a network", () => {
  it("keeps one command per row, including pipes, and ignores empty rows", () => {
    const draft = initial(settings)
    draft.invites.unshift({ key: 2, value: " " })
    draft.invites[1] = { key: 0, value: "  bot join a|b  " }
    expect(change(draft).inviteCommands).toEqual(settings.inviteCommands)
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
