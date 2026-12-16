import { describe, expect, it } from "vitest"

import { inviteCommand, inviteDraft, inviteParts, inviteSegments, inviteTemplate, partValue, secretLabel, secretReferences, validSecretName } from "./invite"

const parts = inviteParts(["USERNAME", "IRCKEY"])
const typed = (values: Record<string, string>) => (part: (typeof parts)[number]) => partValue(part, values, "silt")

describe("an invite command split into the parts a person fills in", () => {
  it("names each part the way the tracker site does, and hides only the keys", () => {
    expect(inviteParts(["IRCKEY", "INVITEKEY", "USERNAME", "PASSKEY", "PID", "SITEUSERNAME"]).map(({ label, secret }) => [label, secret])).toEqual([
      ["IRC key", true],
      ["Invite key", true],
      ["Site username", false],
      ["Passkey", true],
      ["Passkey (PID)", true],
      ["Site username", false],
    ])
  })

  it("hides a part it does not know, since it may be a key", () => {
    expect(inviteParts(["RSSKEY"])).toEqual([{ token: "RSSKEY", name: "key_rsskey", label: "RSSKEY", secret: true, fromNick: false }])
  })

  it("starts the site username from the nick, until the person types their own", () => {
    const [username, key] = parts
    expect(partValue(username!, {}, "silt")).toBe("silt")
    expect(partValue(username!, { USERNAME: "s1lt" }, "silt")).toBe("s1lt")
    expect(partValue(username!, { USERNAME: "" }, "silt")).toBe("")
    expect(partValue(key!, {}, "silt")).toBe("")
  })

  it("builds the command from the template and the parts, keeping the rest of the words", () => {
    const segments = inviteSegments("Drone enter #red-announce USERNAME IRCKEY", parts, typed({ IRCKEY: " abc123 " }))
    expect(inviteCommand(segments)).toBe("Drone enter #red-announce silt abc123")
  })

  it("builds no command while a part is missing, so the bot never gets the word IRCKEY", () => {
    expect(inviteCommand(inviteSegments("Millie announce IRCKEY", parts, typed({})))).toBeNull()
    expect(inviteCommand(inviteSegments("Millie announce IRCKEY", parts, typed({ IRCKEY: "   " })))).toBeNull()
  })

  it("saves the keys apart from the command, under the names the server fills in", () => {
    const segments = inviteSegments("Drone enter #red-announce USERNAME IRCKEY", parts, typed({ IRCKEY: "abc123" }))
    expect(inviteTemplate(segments)).toEqual({ command: "Drone enter #red-announce silt ${secret:irc_key}", secrets: { irc_key: "abc123" } })
    expect(inviteTemplate(inviteSegments("Millie announce IRCKEY", parts, typed({})))).toBeNull()
    expect(secretReferences("bot ${secret:irc_key} ${secret:pid} ${secret:irc_key}")).toEqual(["irc_key", "pid"])
    expect(["irc_key", "Key", "1st", ""].map(validSecretName)).toEqual([true, false, false, false])
    expect([secretLabel("irc_key"), secretLabel("username"), secretLabel("other")]).toEqual(["IRC key", "username", "other"])
    for (const part of inviteParts(["IRCKEY", "INVITEKEY", "PASSKEY", "PID", "RSS-KEY"])) expect(validSecretName(part.name)).toBe(true)
  })

  it("marks each part in the template so the preview can show where it goes", () => {
    expect(inviteSegments("ENTER USERNAME IRCKEY #ptp-announce", parts, typed({ IRCKEY: "k" })).map((segment) => (segment.kind === "text" ? segment.text : `[${segment.part.token}=${segment.value}]`))).toEqual([
      "ENTER",
      " ",
      "[USERNAME=silt]",
      " ",
      "[IRCKEY=k]",
      " ",
      "#ptp-announce",
    ])
  })

  it("treats a template with nothing to fill in as the whole command", () => {
    expect(inviteCommand(inviteSegments("!invite", [], typed({})))).toBe("!invite")
  })

  it("carries what was filled in over to the whole command, and keeps the name of a part still missing", () => {
    expect(inviteDraft(inviteSegments("Drone enter #red-announce USERNAME IRCKEY", parts, typed({})))).toBe("Drone enter #red-announce silt IRCKEY")
    expect(inviteDraft(inviteSegments("Drone enter #red-announce USERNAME IRCKEY", parts, typed({ IRCKEY: "k" })))).toBe("Drone enter #red-announce silt k")
  })
})
