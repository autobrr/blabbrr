import { describe, expect, it } from "vitest"

import { highlight } from "./highlight"

describe("highlight", () => {
  it("marks every occurrence of every term whatever the case", () => {
    expect(highlight("Freeleech on the free tier", ["free", "TIER"], [])).toEqual([
      { text: "Free", hit: true },
      { text: "leech on the ", hit: false },
      { text: "free", hit: true },
      { text: " ", hit: false },
      { text: "tier", hit: true },
    ])
  })

  it("merges terms that overlap", () => {
    expect(highlight("ratio", ["rat", "atio"], [])).toEqual([{ text: "ratio", hit: true }])
  })

  it("marks nothing when there are no terms, only blank terms or no text", () => {
    expect(highlight("ratio", [], [])).toEqual([{ text: "ratio", hit: false }])
    expect(highlight("ratio", [""], [])).toEqual([{ text: "ratio", hit: false }])
    expect(highlight("ratio", [], [""])).toEqual([{ text: "ratio", hit: false }])
    expect(highlight("", ["x"], [])).toEqual([])
  })

  it("marks quoted words only where they stand alone", () => {
    expect(highlight("Hardlinks? A hard link, hard-linked", [], ["hard"])).toEqual([
      { text: "Hardlinks? A ", hit: false },
      { text: "hard", hit: true },
      { text: " link, ", hit: false },
      { text: "hard", hit: true },
      { text: "-linked", hit: false },
    ])
    expect(highlight("save_path and save", [], ["save"])).toEqual([
      { text: "save_path and ", hit: false },
      { text: "save", hit: true },
    ])
    expect(highlight("smörgås, Café", [], ["smör", "café"])).toEqual([
      { text: "smörgås, ", hit: false },
      { text: "Café", hit: true },
    ])
  })

  it("marks a quoted phrase with symbols as it is written", () => {
    expect(highlight("try c++ (or go) at 50%", [], ["c++", "(or go)", "50%"])).toEqual([
      { text: "try ", hit: false },
      { text: "c++", hit: true },
      { text: " ", hit: false },
      { text: "(or go)", hit: true },
      { text: " at ", hit: false },
      { text: "50%", hit: true },
    ])
  })

  it("mixes quoted words with plain terms", () => {
    expect(highlight("hardlinks and a hard link", ["links"], ["hard"])).toEqual([
      { text: "hard", hit: false },
      { text: "links", hit: true },
      { text: " and a ", hit: false },
      { text: "hard", hit: true },
      { text: " link", hit: false },
    ])
  })

  it("gives back the whole text in order", () => {
    const text = "aXbxAxB"
    expect(
      highlight(text, ["x", "b"], [])
        .map((segment) => segment.text)
        .join(""),
    ).toBe(text)
  })
})
