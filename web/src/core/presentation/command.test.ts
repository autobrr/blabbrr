import { describe, expect, it } from "vitest"

import { conversationForm, isCommand, nickActions } from "./command"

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
  ])
  for (const name of ["", "a,b", "#channel", "one two", "one\nother", "*"]) expect(nickActions(name)).toEqual([])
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
