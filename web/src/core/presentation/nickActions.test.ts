import { expect, it } from "vitest"

import { nickActions } from "./nickActions"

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

it("offers to unignore only the person whose own entry is on the list", () => {
  const last = (nick: string, ignored?: string[]) => nickActions(nick, ignored).at(-1)
  for (const nick of ["Troll[a]", "troll{A}"]) {
    expect(last(nick, ["mira!*@*", "Troll[a]!*@*"])).toEqual({ command: "unignore", label: "Unignore", value: `/unignore ${nick}` })
  }
  for (const ignored of [undefined, [], ["troll2!*@*"], ["*!*@host.example"], ["troll*!*@*"], ["troll!*@host.example"]]) {
    expect(last("troll", ignored)).toEqual({ command: "ignore", label: "Ignore", value: "/ignore troll" })
  }
})
