import { describe, expect, it } from "vitest"

import { insertMention, mentionAt, rankMentions } from "./mention"

describe("mentionAt", () => {
  it("finds the @ word the caret is in", () => {
    expect(mentionAt("@mi", 3)).toEqual({ start: 0, end: 3, stem: "mi" })
    expect(mentionAt("hey @mi there", 7)).toEqual({ start: 4, end: 7, stem: "mi" })
    expect(mentionAt("hey @mira there", 6)).toEqual({ start: 4, end: 9, stem: "m" })
    expect(mentionAt("hey @", 5)).toEqual({ start: 4, end: 5, stem: "" })
  })

  it("ignores an @ inside a word, a finished word and a caret before the @", () => {
    expect(mentionAt("mail me@home.test", 17)).toBeNull()
    expect(mentionAt("@mira hi", 8)).toBeNull()
    expect(mentionAt("hey @mi", 4)).toBeNull()
    expect(mentionAt("", 0)).toBeNull()
    expect(mentionAt("no at here", 5)).toBeNull()
  })
})

const people = [{ nick: "mira", role: "op" as const }, { nick: "Mike" }, { nick: "little_lark" }, { nick: "commie" }, { nick: "silt" }, { nick: "MIRA" }, { nick: "zed" }]

describe("rankMentions", () => {
  it("puts nicks that start with the letters first, then a word inside the nick, then any match", () => {
    expect(rankMentions("mi", people, [], "silt").hits.map((hit) => hit.nick)).toEqual(["Mike", "mira", "commie"])
    expect(rankMentions("lark", people, [], "silt").hits.map((hit) => hit.nick)).toEqual(["little_lark"])
    expect(rankMentions("ar", people, [], "silt").hits.map((hit) => hit.nick)).toEqual(["little_lark"])
  })

  it("puts people who spoke lately ahead of the rest of their group and marks them", () => {
    const ranked = rankMentions("mi", people, ["commie", "mira", "zed", "mira"], "silt")
    expect(ranked.hits.map((hit) => [hit.nick, hit.active])).toEqual([
      ["mira", true],
      ["Mike", false],
      ["commie", true],
    ])
  })

  it("leaves you out and lists each nick once whatever its case", () => {
    const ranked = rankMentions("", people, [], "SILT")
    expect(ranked.hits.map((hit) => hit.nick)).toEqual(["commie", "little_lark", "Mike", "mira", "zed"])
    expect(ranked.total).toBe(5)
  })

  it("says where the letters matched", () => {
    expect(rankMentions("LAR", people, [], "silt").hits[0]?.match).toEqual({ start: 7, end: 10 })
    expect(rankMentions("", people, [], "silt").hits[0]?.match).toBeNull()
  })

  it("shows a handful of a crowd and counts the rest", () => {
    const crowd = Array.from({ length: 3000 }, (_, index) => ({ nick: `user${index}` }))
    const ranked = rankMentions("user", crowd, ["user2999"], "silt")
    expect(ranked.hits).toHaveLength(50)
    expect(ranked.total).toBe(3000)
    expect(ranked.hits[0]?.nick).toBe("user2999")
  })

  it("finds nobody for letters no nick has", () => {
    expect(rankMentions("xyz", people, [], "silt")).toEqual({ hits: [], total: 0 })
    expect(rankMentions("mi", [], [], "silt")).toEqual({ hits: [], total: 0 })
  })
})

describe("insertMention", () => {
  it("addresses the nick at the start of the line, without the @", () => {
    expect(insertMention("@mi", { start: 0, end: 3, stem: "mi" }, "mira")).toEqual({ text: "mira: ", caret: 6 })
  })

  it("puts a plain nick in the middle of a line and keeps what follows", () => {
    expect(insertMention("hey @mi", { start: 4, end: 7, stem: "mi" }, "mira")).toEqual({ text: "hey mira ", caret: 9 })
    expect(insertMention("hey @mira there", { start: 4, end: 9, stem: "m" }, "Mike")).toEqual({ text: "hey Mike there", caret: 9 })
  })
})
