import { describe, expect, it } from "vitest"

import type { MembersChanged } from "@/protocol"

import { ChannelNames, nickFinder, noNicks } from "./nicks"

const marked = (text: string, nicks: readonly string[]) =>
  nickFinder(nicks)(text).map((hit) => `${text.slice(hit.from, hit.to)}=${hit.nick}`)

describe("a name in a message is found when that person is in the channel", () => {
  it("finds each member named in the text, in any case, and says who it is", () => {
    expect(marked("ZEPH and coppercomet: look", ["zeph", "CopperComet", "bitowl"])).toEqual(["ZEPH=zeph", "coppercomet=CopperComet"])
  })

  it("leaves a name alone when it is only part of a longer word", () => {
    expect(marked("bitowls unite, re-bitowl and bitowl_ too", ["bitowl"])).toEqual([])
  })

  it("finds a name next to punctuation, a role symbol, or inside brackets and backticks", () => {
    expect(marked("@zeph, (zeph) [zeph] `zeph` zeph's zeph:", ["zeph"])).toEqual(["zeph=zeph", "zeph=zeph", "zeph=zeph", "zeph=zeph", "zeph=zeph", "zeph=zeph"])
  })

  it("keeps the brackets that belong to a nick", () => {
    expect(marked("ask [afk] or {afk}", ["[afk]"])).toEqual(["[afk]=[afk]", "{afk}=[afk]"])
  })

  it("treats the IRC lookalike letters as the same name", () => {
    expect(marked("thanks silt{away}^", ["silt[away]~"])).toEqual(["silt{away}^=silt[away]~"])
  })

  it("only colors names with at least two UTF-16 code units", () => {
    expect(marked("a ø 林 𐐀 [𐐀]", ["a", "ø", "林", "𐐀"])).toEqual(["𐐀=𐐀", "𐐀=𐐀"])
  })

  it("says which name is your own", () => {
    expect(nickFinder(["zeph", "Silt"], "silt")("silt and zeph").map((hit) => hit.self)).toEqual([true, false])
  })

  it("finds nothing for people who are not in the channel", () => {
    expect(marked("zeph said hi", ["orbitmoth"])).toEqual([])
    expect(noNicks("zeph")).toEqual([])
    expect(nickFinder([])("zeph")).toEqual([])
  })
})

describe("the names in a channel follow everyone who joins, leaves or changes nick", () => {
  const nick = (person: number) => `Guest${String(person)}`
  const key = (person: number) => `guest${String(person)}`
  const everyone = Array.from({ length: 1_500 }, (_, person) => person)

  it("keeps up with a split and leaves earlier names as they were", () => {
    const listed = everyone.slice(0, 1_000)
    const before = ChannelNames.listed(listed.map(person => ({ nick: nick(person) })), [])
    const present = new Set(listed)
    let names = before
    const change = (event: Omit<MembersChanged, "buffer">) => { names = names.changed({ buffer: 1, ...event }) }
    const check = () => {
      for (const person of everyone) expect(names.get(key(person))).toBe(present.has(person) ? nick(person) : undefined)
    }
    for (const person of listed.slice(200, 900)) {
      change({ removed: nick(person) })
      present.delete(person)
    }
    check()
    for (const person of listed.slice(200, 550)) {
      change({ added: nick(person) })
      present.add(person)
    }
    for (const person of listed.slice(0, 150)) {
      change({ removed: nick(person), added: nick(person + 1_000) })
      present.delete(person)
      present.add(person + 1_000)
    }
    check()
    for (const person of listed.slice(0, 150)) {
      change({ removed: nick(person + 1_000) })
      present.delete(person + 1_000)
    }
    check()
    expect(names.complete).toBe(true)
    for (const person of everyone) expect(before.get(key(person))).toBe(person < 1_000 ? nick(person) : undefined)
  })

  it("adds the names on a history page to the changes that came first", () => {
    let names = new ChannelNames()
    for (const person of everyone.slice(0, 100)) names = names.changed({ buffer: 1, added: nick(person) })
    names = names.changed({ buffer: 1, removed: nick(3) }).changed({ buffer: 1, removed: nick(500) })
    names = names.withPage([nick(500), nick(600), nick(700)], new Set([nick(700)]))
    expect([3, 4, 500, 600, 700].map(person => names.get(key(person)))).toEqual([undefined, nick(4), nick(500), nick(600), undefined])
  })
})
