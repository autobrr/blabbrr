import { describe, expect, it } from "vitest"

import { commandSuggestions, conversationForm, isCommand, nickActions, recallable } from "./command"

it("keeps the channel key separate and never sends text when opening a private chat", () => {
  for (const [name, expected] of [[" room ", "#room"], ["#room", "#room"], ["&room", "&room"], ["+room", "+room"]] as const) {
    expect(conversationForm("Home", false, name, "pass", false).command).toBe(`/join ${expected} pass`)
    expect(conversationForm("Home", false, name, "", false).command).toBe(`/join ${expected}`)
  }
  for (const name of ["", " ", "two rooms", "one,two", "bad\nline", "#"]) {
    for (const dm of [true, false]) expect(conversationForm("Home", dm, name, "", false).command).toBeNull()
  }
  expect(conversationForm("Home", false, "room", "bad key", false).command).toBeNull()
  expect(conversationForm("Home", true, "  Rain  ", "ignored", false)).toMatchObject({ command: "/query Rain", keyLabel: null })
  expect(conversationForm("Home", true, "Rain", "", true).command).toBeNull()
})

it("addresses one nickname without adding message text", () => {
  expect(nickActions("Zeph_")).toEqual([
    { command: "mention", label: "Mention", value: "Zeph_" },
    { command: "message", label: "Message", value: "/query Zeph_" },
    { command: "search", label: "Search messages", value: "from:Zeph_" },
    { command: "whois", label: "Whois", value: "/whois Zeph_" },
    { command: "ignore", label: "Ignore", value: "/ignore Zeph_" },
  ])
  for (const name of ["", "a,b", "#channel", "one two", "one\nother", "*"]) expect(nickActions(name)).toEqual([])
})

it("suggests the network commands and only offers a bare whois in a private chat", () => {
  for (const verb of ["/nick", "/whois", "/away", "/back", "/ignore", "/unignore", "/list", "/notice"]) {
    expect(commandSuggestions(verb, "server").map(([name]) => name)).toEqual([verb])
  }
  expect(commandSuggestions("/Who", "channel")).toEqual([["/whois", "nick"]])
  expect(commandSuggestions("/Who", "query")).toEqual([["/whois", "[nick]"]])
  expect(recallable("/whois Zeph_", "channel")).toBe(true)
  expect(recallable("/notice NickServ identify test", "server")).toBe(false)
})

describe("isCommand", () => {
  it("runs slash commands and sends lines and actions as chat", () => {
    expect(isCommand("/join #help")).toBe(true)
    expect(isCommand("  /msg NickServ help")).toBe(true)
    expect(isCommand("/part")).toBe(true)
    expect(isCommand("/me waves")).toBe(false)
    expect(isCommand("/ME waves")).toBe(false)
    expect(isCommand("/me")).toBe(false)
    expect(isCommand("/mega is a word")).toBe(true)
    expect(isCommand("//join is how you type it")).toBe(false)
    expect(isCommand("hello /join")).toBe(false)
  })
})
