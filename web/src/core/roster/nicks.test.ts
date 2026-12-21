import { describe, expect, it } from "vitest"

import { nickFinder, noNicks } from "./nicks"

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
