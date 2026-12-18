import { expect, it } from "vitest"

import { emojiCatalog } from "@/core/emoji"
import { defaultPreferences, preferences } from "@/protocol"

import { createEmojiEditor, emojiPicker, emojiSuggestions } from "./emoji"

it("finds the same face by name, keyword, alias and typo, without duplicate sequences", () => {
  const find = (query: string) => emojiPicker(emojiCatalog, query, 0, [], 0).items
  expect(find("grinning cat").slice(0, 2).map(item => [item.glyph, item.code])).toEqual([["😺", "smiley_cat"], ["😸", "smile_cat"]])
  expect(find("awkward").map(item => item.glyph)).toContain("😬")
  expect(find("grimacng")[0]?.glyph).toBe("😬")
  for (const alias of ["+1", "thumbsup"]) expect(find(alias)[0]?.glyph).toBe("👍")
  const results = find("gri").map(item => item.glyph)
  expect(new Set(results).size).toBe(results.length)
  expect(results.slice(0, 8)).toContain("😬")
})

const prefs = { emojiTone: 3, emoticons: true }
const editor = () => {
  const edit = createEmojiEditor()
  return (text: string, action: "input" | "send" | "undo" | "paste" | "composition" = "input", enabled = true) =>
    edit(1, text, text.length, { kind: action }, { ...prefs, emoticons: enabled }, [], emojiCatalog)
}

it("replaces only an exact shortcode, and Backspace restores literal text for sending", () => {
  const edit = editor()
  for (const [code, glyph] of [["+1", "👍🏽"], ["thumbsup", "👍🏽"], ["Dancer", "💃🏽"], ["woman_technologist", "👩🏽‍💻"], ["heart", "❤️"]] as const) {
    const text = "👨‍👧‍👦 :" + code + ":"
    const result = "👨‍👧‍👦 " + glyph
    expect(edit(text)).toMatchObject({ text: result, caret: result.length })
    expect(edit(result, "undo")?.text).toBe(text)
    expect(edit(text, "send")).toBeNull()
  }
  expect(edit(":grimacng:")).toBeNull()
  expect(edit("/me :grimacing:")?.text).toBe("/me 😬")
})

it("keeps suggestions out of commands, URLs, times and code, and replaces only the active token", () => {
  const find = (text: string) => emojiSuggestions(emojiCatalog, text, text.length, [], 0)
  for (const text of [":", ":s", "12:30", "https://x/:sm", "/msg n :sm", "`code :sm", "hi:sm"]) expect(find(text)).toBeNull()
  expect(find("/me :+1")?.options[0]?.glyph).toBe("👍")
  expect(find(":grimacng")?.options[0]?.glyph).toBe("😬")
  expect(find(":sm")?.options).toHaveLength(8)
  const edit = createEmojiEditor()
  expect(edit(1, "a :grin! b", 5, { kind: "pick", base: "😬" }, prefs, [], emojiCatalog)).toMatchObject({ text: "a 😬! b", caret: 4 })
  expect(edit(1, ":gri👍🏽", 4, { kind: "pick", base: "😬" }, prefs, [], emojiCatalog)).toMatchObject({ text: "😬👍🏽", caret: 2 })
  expect(edit(1, "a b c", 3, { kind: "insert", base: "👩‍💻", start: 2 }, prefs, [], emojiCatalog)).toMatchObject({ text: "a 👩🏽‍💻 c", caret: 9 })
})

it("waits for a word boundary or Send and never scans pasted, composing or restored text on send", () => {
  const edit = editor()
  for (const [face, glyph] of [[":D", "😄"], [":)", "🙂"], [";)", "😉"], ["<3", "❤️"]] as const) {
    expect(edit(face)).toBeNull()
    expect(edit(face, "send")?.text).toBe(glyph)
    edit(face)
    expect(edit(face + " ")?.text).toBe(glyph + " ")
    expect(edit(glyph + " ", "undo")?.text).toBe(face + " ")
    expect(edit(face + " ", "send")).toBeNull()
  }
  for (const mode of ["paste", "composition"] as const) {
    expect(edit(":smile:", mode)).toBeNull()
    edit(":D", mode)
    expect(edit(":D ", "input")).toBeNull()
    edit(":D", mode)
    expect(edit(":D", "send")).toBeNull()
  }
  for (const text of ["https://example.test/:D", "use ` :D", "/msg n :D", ":Dancer"]) {
    edit(text)
    expect(edit(text, "send")).toBeNull()
  }
  edit(":D", "input", false)
  expect(edit(":D", "send", false)).toBeNull()
  expect(edit(":smile:", "input", false)?.text).toBe("😄")
})

it("uses recents only within a rank and follows the preferred tone", () => {
  expect(emojiPicker(emojiCatalog, "gri", 0, ["😬"], 0).items[0]?.glyph).toBe("😬")
  expect(emojiPicker(emojiCatalog, "grin", 0, ["😺"], 0).items[0]?.glyph).toBe("😁")
  expect(emojiPicker(emojiCatalog, "", 0, ["👍"], 5).items[0]?.glyph).toBe("👍🏿")
})

it("keeps typed faces literal if an older server cannot report the account choice", () => {
  const convert = (snapshot: unknown) => {
    const edit = createEmojiEditor()
    const settings = preferences.parse(snapshot)
    edit(1, ":D", 2, { kind: "input" }, settings, [])
    return edit(1, ":D", 2, { kind: "send" }, settings, [])?.text ?? ":D"
  }
  expect(convert(defaultPreferences)).toBe("😄")
  expect(convert({ revision: 123, statusMessages: "grouped" })).toBe(":D")
  expect(convert({ ...defaultPreferences, emoticons: false })).toBe(":D")
})

it("keeps suggestions and conversions outside matching backtick runs", () => {
  const edit = editor()
  for (const prefix of ["`` ", "`` a ` b ", "```\n`` "]) {
    const draft = prefix + ":sm"
    expect(emojiSuggestions(emojiCatalog, draft, draft.length, [], 0)).toBeNull()
    expect(edit(prefix + ":smile:")).toBeNull()
    edit(prefix + ":D")
    expect(edit(prefix + ":D", "send")).toBeNull()
  }
  expect(edit("`` ` `` :smile:")?.text).toBe("`` ` `` 😄")
})
