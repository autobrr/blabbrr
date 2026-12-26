import { renderToStaticMarkup } from "react-dom/server"
import { describe, expect, it } from "vitest"

import { nickFinder } from "@/core/roster"

import { quoteCut, shownText } from "@/core/presentation"
import { inkOn, messageText } from "./text"

const announce = [{ text: "NOW BROADCASTING!", fg: "#fc7f00", bold: true }, { text: " [ " }, { text: "https://tracker.test/t/1", fg: "#0000fc" }, { text: " ]" }]
const announceText = "NOW BROADCASTING! [ https://tracker.test/t/1 ]"

describe("a message shows the colours its sender gave it, with its links still working", () => {
  it("cuts plain text only around links, and leaves trailing punctuation out of the link", () => {
    const shown = shownText("see https://example.org/a, then", undefined)
    expect(shown.links).toEqual(["https://example.org/a"])
    expect(shown.pieces).toEqual([
      { text: "see ", look: null, link: -1, nick: null },
      { text: "https://example.org/a", look: null, link: 0, nick: null },
      { text: ", then", look: null, link: -1, nick: null },
    ])
  })

  it.each([
    ["https://en.wikipedia.org/wiki/Rust_(programming_language)", "https://en.wikipedia.org/wiki/Rust_(programming_language)"],
    ["(see https://en.wikipedia.org/wiki/Rust_(video_game)).", "https://en.wikipedia.org/wiki/Rust_(video_game)"],
    ["the docs (https://example.org/a) help", "https://example.org/a"],
    ["[docs](https://example.org/a)", "https://example.org/a"],
    ["<https://example.org/a>, or", "https://example.org/a"],
    ["“https://example.org/a”", "https://example.org/a"],
    ["From https://example.org/a:", "https://example.org/a"],
    ["Read https://example.org:8080/a:b first", "https://example.org:8080/a:b"],
    ["Link:https://example.org/a?b=[1]!", "https://example.org/a?b=[1]"],
    ["https://web.archive.org/web/2020/https://example.org/", "https://web.archive.org/web/2020/https://example.org/"],
  ])("finds the whole link in %s", (text, link) => {
    expect(shownText(text, undefined).links).toEqual([link])
  })

  it("does not start a link inside a word", () => {
    expect(shownText("xhttps://example.org https://", undefined).links).toEqual([])
  })

  it("keeps the look of each coloured part, and a link inside a coloured part keeps both", () => {
    const shown = shownText(announceText, announce)
    expect(shown.pieces).toEqual([
      { text: "NOW BROADCASTING!", look: { fg: "#fc7f00", bold: true }, link: -1, nick: null },
      { text: " [ ", look: null, link: -1, nick: null },
      { text: "https://tracker.test/t/1", look: { fg: "#0000fc" }, link: 0, nick: null },
      { text: " ]", look: null, link: -1, nick: null },
    ])
  })

  it("shows the colours of a reply from where its body starts", () => {
    const shown = shownText("silt: done", [{ text: "silt: " }, { text: "done", bold: true }], "done")
    expect(shown.pieces).toEqual([{ text: "done", look: { bold: true }, link: -1, nick: null }])
    const cut = shownText("silt: red text", [{ text: "silt: re", fg: "#ff0000" }, { text: "d text" }], "red text")
    expect(cut.pieces).toEqual([
      { text: "re", look: { fg: "#ff0000" }, link: -1, nick: null },
      { text: "d text", look: null, link: -1, nick: null },
    ])
  })

  it("falls back to plain text when the colours do not add up to the text", () => {
    const shown = shownText("hello world", [{ text: "hello", fg: "#ff0000" }])
    expect(shown.pieces).toEqual([{ text: "hello world", look: null, link: -1, nick: null }])
  })

  it("keeps one link whole when its sender coloured it in two parts", () => {
    const html = renderToStaticMarkup(<p>{messageText("go https://a.test/x", [{ text: "go " }, { text: "https://a.test/", fg: "#ff0000" }, { text: "x", fg: "#00fc00" }])}</p>)
    expect(html.match(/<a /g)).toHaveLength(1)
    expect(html).toContain('href="https://a.test/x"')
    expect(html).toMatch(/<a [^>]*><span class="irc" style="--irc-fg:#ff0000" data-fg="">https:\/\/a\.test\/<\/span><span class="irc" style="--irc-fg:#00fc00" data-fg="">x<\/span><\/a>/)
  })

  it("swaps the colours of reversed text, and writes on a background in whichever of black or white reads better", () => {
    const html = renderToStaticMarkup(
      <p>
        {messageText("ab", [
          { text: "a", fg: "#ffff00", reverse: true },
          { text: "b", bg: "#00007f" },
        ])}
      </p>,
    )
    expect(html).toContain('style="--irc-bg:#ffff00;--irc-on:#000000" data-bg="" data-reverse="">a<')
    expect(html).toContain('style="--irc-bg:#00007f;--irc-on:#ffffff" data-bg="">b<')
    expect([inkOn("#ffffff"), inkOn("#000000"), inkOn("#7f7f7f")]).toEqual(["#000000", "#ffffff", "#000000"])
  })
})

describe("a member's name in a message has the colour of their nick", () => {
  const members = nickFinder(["zeph", "bitowl"])

  it("cuts a member's name out of the text and says whose it is", () => {
    expect(shownText("ask ZEPH, not bitowls", undefined, undefined, members).pieces).toEqual([
      { text: "ask ", look: null, link: -1, nick: null },
      { text: "ZEPH", look: null, link: -1, nick: { name: "zeph", self: false } },
      { text: ", not bitowls", look: null, link: -1, nick: null },
    ])
  })

  it("leaves a name inside a link, or text its sender coloured, as it was", () => {
    expect(shownText("see https://x.test/zeph now", undefined, undefined, members).pieces.map((piece) => piece.nick)).toEqual([null, null, null])
    const red = shownText("zeph bitowl", [{ text: "zeph", fg: "#ff0000" }, { text: " " }, { text: "bitowl", bold: true }], undefined, members)
    expect(red.pieces.map((piece) => [piece.text, piece.nick?.name ?? null])).toEqual([
      ["zeph", null],
      [" ", null],
      ["bitowl", "bitowl"],
    ])
  })

  it("finds names only in the part of a reply that is shown", () => {
    expect(shownText("bitowl: ask zeph", undefined, "ask zeph", members).pieces).toEqual([
      { text: "ask ", look: null, link: -1, nick: null },
      { text: "zeph", look: null, link: -1, nick: { name: "zeph", self: false } },
    ])
  })

  it("marks your own name so it reads like your nick", () => {
    const html = renderToStaticMarkup(<p>{messageText("hi silt", undefined, undefined, nickFinder(["silt"], "silt"))}</p>)
    expect(html).toMatch(/<span class="nick-ref" data-self="" style="--hue:\d+">silt<\/span>/)
  })

  it("draws the name with the hue of that nick, inside any bold or italic", () => {
    const html = renderToStaticMarkup(<p>{messageText("hi zeph and *bitowl*", [{ text: "hi zeph and *" }, { text: "bitowl", bold: true }, { text: "*" }], undefined, members)}</p>)
    expect(html).toContain('<span class="nick-ref" style="--hue:')
    expect(html).toMatch(/hi <span class="nick-ref" style="--hue:\d+">zeph<\/span> and \*<span class="irc"[^>]*data-bold=""><span class="nick-ref" style="--hue:\d+">bitowl<\/span><\/span>\*/)
  })
})

describe("a line that starts with a quote mark reads as a quote", () => {
  it("needs the mark, a space and some words, so greentext and faces stay plain", () => {
    expect(quoteCut("> Nigeria was the most impacted")).toBe(2)
    expect(quoteCut(">   spaced out")).toBe(4)
    expect(quoteCut(">implying")).toBe(0)
    expect(quoteCut(">_<")).toBe(0)
    expect(quoteCut("> ")).toBe(0)
    expect(quoteCut("a > b")).toBe(0)
  })

  it("keeps the colours of the quoted words once the mark is cut away", () => {
    const full = "> bold words"
    const style = [{ text: "> " }, { text: "bold", bold: true }, { text: " words" }]
    const pieces = shownText(full, style, full.slice(quoteCut(full))).pieces
    expect(pieces.map((piece) => [piece.text, piece.look?.bold ?? false])).toEqual([
      ["bold", true],
      [" words", false],
    ])
  })
})
