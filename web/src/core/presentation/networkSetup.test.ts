import { expect, it } from "vitest"
import { preset } from "@/protocol"
import { initial, panel, request, startWhole } from "./networkSetup"
import { trackerWording } from "./wording"

const tracker = preset.parse({
  id: "example", name: "Example", network: "Sample", tls: true, address: "irc.example.test:6697",
  chat: ["#chat", "#help"], announce: ["#feed"],
  fields: [
    { name: "nick", label: "Nick", required: true },
    { name: "invite_command", label: "Chat invite", default: "Bot join USERNAME IRCKEY", fill: ["USERNAME", "IRCKEY"], required: true, secret: true },
    { name: "announce_invite", label: "Feed invite", default: "Bot feed USERNAME IRCKEY", fill: ["USERNAME", "IRCKEY"], secret: true },
  ],
})

it("keeps an explicitly empty whole command separate from filling in its parts", () => {
  const draft = initial(tracker)
  draft.fields["field-nick"] = "fox"
  draft.fields["token-IRCKEY"] = "  sample  "
  const command = startWhole(draft, "invite_command")
  expect(command.value).toBe("Bot join fox sample")
  draft.fields[command.key] = ""
  expect(panel(draft, false, String, trackerWording).invalid?.field).toBe(command.key)
  expect(request(draft).values).toEqual({ nick: "fox" })
  draft.fields[command.key] = "  Other invite fox  "
  expect(request(draft)).toMatchObject({ values: { nick: "fox", invite_command: "Other invite fox" }, secrets: {} })
})

it("includes the feed command only while joining the feed and preserves channel order", () => {
  const draft = initial(tracker)
  draft.fields["field-nick"] = "fox"
  draft.fields["token-USERNAME"] = "other"
  draft.fields["token-IRCKEY"] = "sample"
  draft.fields["setup-channels"] = " #chat, #help  ,,#test "
  const values = { nick: "fox", invite_command: "Bot join other ${secret:irc_key}" }
  draft.joinAnnounce = true
  expect(request(draft)).toEqual({
    preset: tracker.id, tls: true, address: tracker.address, channels: ["#chat", "#help", "#test"],
    joinAnnounce: true, values: { ...values, announce_invite: "Bot feed other ${secret:irc_key}" }, secrets: { irc_key: "sample" },
  })
  draft.joinAnnounce = false
  expect(request(draft).values).toEqual(values)
  expect(request(draft).secrets).toEqual({ irc_key: "sample" })
})

it("names another network only when the person types a name", () => {
  const custom = preset.parse({
    id: "custom", name: "Another network", network: "Any IRC server", tls: true, address: "",
    chat: [], announce: [], fields: [{ name: "nick", label: "Nick", required: true }],
  })
  const draft = initial(custom)
  draft.fields.address = "irc.example.test:6697"
  draft.fields["field-nick"] = "fox"
  expect(panel(draft, false, String, trackerWording).invalid).toBeUndefined()
  expect(request(draft)).not.toHaveProperty("name")
  draft.fields["setup-name"] = "  Friends  "
  expect(request(draft).name).toBe("Friends")
  const listed = initial(tracker)
  listed.fields["setup-name"] = "Friends"
  expect(request(listed)).not.toHaveProperty("name")
  const view = panel(listed, false, String, trackerWording)
  expect([...view.main, ...view.more].map(({ key }) => key)).not.toContain("setup-name")
})

it("asks for another network in the order people fill it in and never hides a typed fingerprint", () => {
  const draft = initial(preset.parse({
    id: "custom", name: "Another network", network: "Any IRC server", tls: true, address: "", chat: [], announce: [],
    fields: [
      { name: "nick", label: "Nick", required: true },
      { name: "auth.account", label: "Account" },
      { name: "auth.password", label: "Account password", secret: true },
      { name: "pass", label: "Server password", secret: true },
    ],
  }))
  draft.fields.address = "irc.example.test:6697"
  draft.fields["field-nick"] = "fox"
  const main = ["address", "tls", "field-nick", "setup-channels", "setup-name"]
  const signIn = ["field-auth.account", "field-auth.password", "field-pass"]
  const seen = () => {
    const { main, more, keepOpen, invalid } = panel(draft, false, String, trackerWording)
    return { main: main.map(({ key }) => key), more: more.map(({ key }) => key), keepOpen, invalid: invalid?.field }
  }
  expect(seen()).toEqual({ main, more: [...signIn, "pinText"], keepOpen: false, invalid: undefined })
  draft.tls = false
  expect(seen()).toEqual({ main, more: signIn, keepOpen: false, invalid: undefined })
  draft.fields.pinText = "ab".repeat(32)
  expect(seen()).toEqual({ main, more: [...signIn, "pinText"], keepOpen: true, invalid: "pinText" })
  draft.tls = true
  expect(seen()).toEqual({ main, more: [...signIn, "pinText"], keepOpen: true, invalid: undefined })
  draft.fields.pinText = "ab:cd"
  expect(seen()).toEqual({ main, more: [...signIn, "pinText"], keepOpen: true, invalid: "pinText" })
})

it("keeps the order of a network from the list", () => {
  const draft = initial(tracker)
  draft.fields.pinText = "ab".repeat(32)
  const view = panel(draft, false, String, trackerWording)
  expect(view.main.map(({ key }) => key)).toEqual(["field-nick", "setup-channels", "invite_command"])
  expect(view.more.map(({ key }) => key)).toEqual(["address", "tls", "pinText", "joinAnnounce"])
  expect(view.keepOpen).toBe(false)
})

it("validates every TLS fingerprint and sends the canonical set", () => {
  const draft = initial(tracker)
  draft.fields["field-nick"] = "fox"
  draft.fields["token-IRCKEY"] = "sample"
  draft.fields.pinText = "AB:CD"
  expect(panel(draft, false, String, trackerWording).invalid?.field).toBe("pinText")
  draft.fields.pinText = ["AB:".repeat(31) + "AB", "cd".repeat(32), "aB".repeat(32)].join(" ")
  expect(panel(draft, false, String, trackerWording).invalid).toBeUndefined()
  expect(request(draft).pins).toEqual(["ab".repeat(32), "cd".repeat(32)])
  draft.tls = false
  expect(panel(draft, false, String, trackerWording).invalid?.field).toBe("tls")
  expect(panel(draft, false, String, trackerWording).more.some(f => f.key === "pinText")).toBe(true)
  draft.fields.pinText = ""
  expect(panel(draft, false, String, trackerWording).invalid).toBeUndefined()
  expect(request(draft)).not.toHaveProperty("pins")
})
