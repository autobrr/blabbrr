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
  expect(commandSuggestions("/Whois", "channel")[0]?.[1]).toBe("nick")
  expect(commandSuggestions("/Whois", "query")[0]?.[1]).toBe("[nick]")
  expect(recallable("/whois Zeph_", "channel")).toBe(true)
  expect(recallable("/notice NickServ identify test", "server")).toBe(false)
})

it("lists server commands without requiring privileges or changing recall", () => {
  const general = "who whowas motd version time links admin ison".split(" ")
  const admin = "oper sajoin sapart samode kill wallops globops rehash stats trace kline unkline gline ungline zline unzline".split(" ")
  for (const room of ["channel", "query", "server"]) {
    for (const verb of [...general, ...admin]) {
      const match = commandSuggestions("/" + verb.toUpperCase(), room).find(([name]) => name === "/" + verb)
      expect(match?.[1]).toBeTruthy()
      expect(match?.[2]).toBeTruthy()
      if (admin.includes(verb)) expect(match?.[2]).toMatch(/IRC operator/)
      expect(recallable("/" + verb + " test", room)).toBe(false)
    }
  }
  expect(commandSuggestions("/kline", "server")[0]?.[2]).toContain("varies by server")
})

describe("isCommand", () => {
  it("runs slash commands and sends lines and actions as chat", () => {
    expect(isCommand("/join #help")).toBe(true)
    expect(isCommand("  /msg NickServ help")).toBe(true)
    expect(isCommand("\u0085/setkey cbc:secret")).toBe(true)
    expect(isCommand("/part")).toBe(true)
    expect(isCommand("/me waves")).toBe(false)
    expect(isCommand("/ME waves")).toBe(false)
    expect(isCommand("/me")).toBe(false)
    expect(isCommand("/mega is a word")).toBe(true)
    expect(isCommand("//join is how you type it")).toBe(false)
    expect(isCommand("hello /join")).toBe(false)
  })
})
