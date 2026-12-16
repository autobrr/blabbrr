import { describe, expect, it } from "vitest"

import { activeMention, insertMention, mentionAt, mentionPanel, rankMentions, steerMention } from "./mention"

describe("slash commands", () => {
  const panelFor = (text: string, kind: "channel" | "server" | "query" = "channel") =>
    mentionPanel({ kind, name: "test" }, mentionAt(text, text.length), [], [], "", false)

  it("sends a typed verb on Enter even when the catalog contains a longer match", () => {
    for (const text of ["/mo", "/wHo", "/op", "/oper", "/j", "/k", "/qu"]) {
      const panel = panelFor(text)!
      expect(steerMention(panel, 0, "Enter", true)).toBeNull()
      expect(steerMention(panel, 0, "Tab", true)).toEqual({ kind: "pick", nick: panel.options[0]?.nick })
    }
  })

  it("uses Enter to accept a command only after keyboard navigation", () => {
    const panel = panelFor("/wHo", "server")!
    const point = steerMention(panel, 0, "ArrowDown", true)
    if (point?.kind !== "point") throw new Error("Missing command selection")
    expect(steerMention(panel, 1, "Enter", true, point)).toEqual({ kind: "pick", nick: "/whois" })
    expect(steerMention(panel, 1, "Enter", true, { key: panel.key, index: 1 })).toBeNull()
    expect(steerMention(panelFor("/w")!, 1, "Enter", true, point)).toBeNull()
  })

  it("only completes the first word and keeps literal slashes and exact commands sendable", () => {
    for (const text of ["//", "//jo", "hey /jo", "/jo room", "/me waves", "https://", "/other", "/join ", "/jo\n"]) {
      expect(panelFor(text)).toBeNull()
    }
    const panel = panelFor("/Qu", "server")!
    expect(panel.label).toBe("Commands")
    expect(panel.options[0]).toMatchObject({ nick: "/query", activity: "nick [message]" })
    expect(steerMention(panel, 0, "Tab", true)).toEqual({ kind: "pick", nick: "/query" })
    expect(steerMention(panel, 0, "Enter", false)).toBeNull()
    expect(insertMention("/Qu", mentionAt("/Qu", 3)!, "/query")).toEqual({ text: "/query ", caret: 7 })
    expect(panelFor("/cl")).toBeNull()
    expect(panelFor("/cl", "query")?.options[0]?.nick).toBe("/close")
    const close = panelFor("/close", "query")!
    expect(steerMention(close, 0, "Enter", true)).toBeNull()
    expect(panelFor("/ban", "server")).toBeNull()
    expect(panelFor("/ban")?.options[0]?.nick).toBe("/ban")
    expect(panelFor("/", "server")?.options.some((entry) => entry.nick === "/join")).toBe(true)
  })
})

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

  it("keeps the first fifty in stable locale order even when the best matches arrive last", () => {
    const nicks = Array.from({ length: 120 }, (_, i) => "nick" + String(120 - i))
    nicks.push("nické", "nicke", "nickë", "nick01", "nick00")
    const speakers = ["nickë", "nick00", "nick62"]
    const order = [...speakers, ...nicks.filter((nick) => !speakers.includes(nick))
      .sort((a, b) => a.localeCompare(b, undefined, { sensitivity: "base" }))]
    const ranked = rankMentions("nick", nicks.map((nick) => ({ nick })), speakers, "")
    expect(ranked.hits.map(({ nick }) => nick)).toEqual(order.slice(0, 50))
    expect(ranked.total).toBe(nicks.length)
  })

  it("keeps the earlier of two equal matches at the cutoff", () => {
    const recent = Array.from({ length: 49 }, (_, index) => `nick${index}`)
    const names = ["nicke\u0301", "nické", ...recent]
    const ranked = rankMentions("nick", names.map((nick) => ({ nick })), recent, "")
    expect(ranked.total).toBe(51)
    expect(ranked.hits.at(-1)?.nick).toBe(names[0])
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

describe("mention picker", () => {
  const room = { kind: "channel", name: "#lounge" } as const
  const query = mentionAt("@mi", 3)
  const panel = mentionPanel(room, query, people, ["mira"], "silt", false)!

  it("shares the role, recent activity and original case of the match", () => {
    expect(panel.options[0]).toEqual({
      nick: "mira", mark: { title: "Operator", symbol: "@", accent: true }, activity: "talked lately",
      highlight: { before: "", text: "mi", after: "ra" },
    })
    expect(panel.options[1]?.highlight?.text).toBe("Mi")
    expect(panel.options[2]?.highlight).toEqual({ before: "com", text: "mi", after: "e" })
    expect(panel.note).toBeNull()
  })

  it("distinguishes loading, an empty room, a private chat, a missing match and a truncated list", () => {
    const all = mentionAt("@", 1)
    expect(mentionPanel(room, all, undefined, [], "", true)?.note).toBe("Finding the people here…")
    expect(mentionPanel(room, all, [], [], "", false)?.note).toBe("No one else is here.")
    expect(mentionPanel(room, query, [], [], "", false)?.note).toBe("No one here has “mi” in their nick.")
    expect(mentionPanel(room, all, undefined, ["me", "mira", "mira"], "me", true)?.options).toHaveLength(1)
    expect(mentionPanel({ kind: "query", name: "mira" }, all, people, [], "", false)?.options.map((o) => o.nick)).toEqual(["mira"])
    expect(mentionPanel({ kind: "server", name: "Simnet" }, all, people, [], "", false)).toBeNull()
    const many = Array.from({ length: 52 }, (_, i) => ({ nick: `user${i}` }))
    expect(mentionPanel(room, all, many, [], "", false)?.note).toBe("2 more nicks match. Type more letters to narrow it down.")
    expect(mentionPanel(room, all, many, [], "user1", false)?.note).toBe("1 more nick matches. Type more letters to narrow it down.")
  })

  it("wraps the selection, leaves modified keys alone and dismisses even an empty list", () => {
    const key = panel.key
    const last = panel.options.length - 1
    expect(activeMention(panel, { key, index: 10 })).toBe(last)
    expect(activeMention(panel, { key: "0:m", index: last })).toBe(0)
    expect(steerMention(panel, 0, "ArrowUp", true)).toEqual({ kind: "point", key, keyboard: true, index: last })
    expect(steerMention(panel, last, "ArrowDown", true)).toEqual({ kind: "point", key, keyboard: true, index: 0 })
    for (const input of ["Tab", "Enter"]) {
      expect(steerMention(panel, 0, input, true)).toEqual({ kind: "pick", nick: "mira" })
      expect(steerMention(panel, 0, input, false)).toBeNull()
    }
    const empty = mentionPanel(room, query, [], [], "", false)!
    expect(steerMention(empty, -1, "Escape", true)).toEqual({ kind: "dismiss", start: 0 })
    expect(steerMention(empty, -1, "Enter", true)).toBeNull()
  })
})
