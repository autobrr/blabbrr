import { describe, expect, it } from "vitest"

import type { Member } from "@/protocol"

import { memberList, roleMark, rosterView, sameNick } from "./roster"

const channel: Member[] = [
  { nick: "zed", role: "voice" },
  { nick: "Boss", role: "owner" },
  { nick: "plain" },
  { nick: "alpha", role: "op" },
  { nick: "Half", role: "halfop" },
  { nick: "[away]" },
  { nick: "Admin", role: "admin" },
  { nick: "Beta", role: "op" },
]

const titles = (members: readonly Member[], query = "") => rosterView(members, query).groups.map((group) => [group.title, group.members.map((member) => member.nick)])

describe("the member list", () => {
  it("groups people by role from owner down, with names in order inside each group", () => {
    expect(titles(channel)).toEqual([
      ["Owners", ["Boss"]],
      ["Admins", ["Admin"]],
      ["Operators", ["alpha", "Beta"]],
      ["Half-operators", ["Half"]],
      ["Voiced", ["zed"]],
      ["Everyone else", ["plain", "[away]"]],
    ])
    expect(rosterView(channel, "")).toMatchObject({ total: 8, shown: 8 })
  })

  it("calls everyone Members when nobody holds a role", () => {
    expect(titles([{ nick: "b" }, { nick: "a" }])).toEqual([["Members", ["a", "b"]]])
  })

  it("finds people by any part of the name, in any case, and counts what it hides", () => {
    expect(titles(channel, " A ")).toEqual([
      ["Admins", ["Admin"]],
      ["Operators", ["alpha", "Beta"]],
      ["Half-operators", ["Half"]],
      ["Everyone else", ["plain", "[away]"]],
    ])
    expect(rosterView(channel, "{AWAY}")).toMatchObject({ total: 8, shown: 1 })
    expect(rosterView(channel, "nobody")).toEqual({ groups: [], total: 8, shown: 0 })
  })

  it("knows a nick in either case is the same person, as IRC folds it", () => {
    expect(sameNick("Silt[m]", "silt{M}")).toBe(true)
    expect(sameNick("silt", "silt_")).toBe(false)
  })

  it("marks each role with the symbol IRC uses and a name for it", () => {
    expect(roleMark("op")).toEqual({ symbol: "@", title: "Operator", accent: true })
    expect(roleMark("voice")).toEqual({ symbol: "+", title: "Voiced", accent: false })
    expect(roleMark("owner")?.symbol).toBe("~")
    expect(roleMark(undefined)).toBeNull()
  })
})

describe("member list", () => {
  const people = Array.from({ length: 13 }, (_, i) => ({ nick: "guest" + String(i) }))

  it("shows search above twelve people and keeps an active filter editable when people leave", () => {
    const small = people.slice(0, 12)
    expect(memberList(small, "", "#room").searchable).toBe(false)
    expect(memberList(people, "", "#room").searchable).toBe(true)
    expect(memberList(small, "guest11", "#room")).toMatchObject({ searchable: true, summary: "1 of 12 people" })
  })
})
