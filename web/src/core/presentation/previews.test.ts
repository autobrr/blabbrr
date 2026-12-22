import { describe, expect, it } from "vitest"

import { defaultPreferences, type LinkPreview } from "@/protocol"

import { canLoadPreviews, choiceFor, hiddenSite, previewExceptions, previewOptions, previewsShown, shapeOf, usualFor, withoutSite, withSite } from "./previews"

const on = { linkPreviews: true }
const off = { linkPreviews: false }
const chat = (name: string, previews?: "on" | "off") => ({ kind: "channel" as const, name, previews })

describe("previewsShown", () => {
  it("follows the setting in a chat with no choice of its own", () => {
    expect(previewsShown(on, chat("#lounge"))).toBe(true)
    expect(previewsShown(off, chat("#lounge"))).toBe(false)
    expect(previewsShown(on, { kind: "query", name: "zeph" })).toBe(true)
  })

  it("leaves announce channels and server messages plain unless a channel chose otherwise", () => {
    expect(previewsShown(on, chat("#Tracker-Announce"))).toBe(false)
    expect(previewsShown(on, chat("#announce", "on"))).toBe(true)
    expect(previewsShown(on, { kind: "server", name: "Simnet", previews: "on" })).toBe(false)
    expect(previewsShown(on, undefined)).toBe(false)
  })

  it("lets a chat's own choice win over the setting", () => {
    expect(previewsShown(off, chat("#news", "on"))).toBe(true)
    expect(previewsShown(on, chat("#news", "off"))).toBe(false)
  })
})

it("keeps a chat plain when it has a choice this client cannot read, and never offers to put that choice back", () => {
  const room = { ...chat("#news"), id: 3, network: 1, muted: false, closed: false, readUpTo: 0, newest: 0, unread: 0, mentions: 0, previews: "unknown" as const }
  const state = { preferences: on, savedPreferences: on, pendingPreviews: new Map() }
  expect(canLoadPreviews(state, room)).toBe(false)
  expect(previewOptions(on, room, "trail.test")).toBeNull()
  expect(previewExceptions([], [room], [])).toEqual([])
  expect(canLoadPreviews(state, { ...room, previews: undefined })).toBe(true)
})

describe("choiceFor", () => {
  it("stores a choice only where it differs from the usual for that chat", () => {
    expect(choiceFor(on, chat("#lounge"), false)).toBe("off")
    expect(choiceFor(on, chat("#lounge", "off"), true)).toBeUndefined()
    expect(choiceFor(on, chat("#announce"), true)).toBe("on")
    expect(choiceFor(off, chat("#lounge"), true)).toBe("on")
    expect(choiceFor(off, chat("#lounge", "on"), false)).toBeUndefined()
    expect(usualFor(on, chat("#announce"))).toBe(false)
  })
})

describe("the hidden sites", () => {
  it("hides only cards for the excluded site, even when two pictures share a host", () => {
    const preferences = { ...defaultPreferences, neverPreview: ["quiet.test"] }
    const sites = ["quiet.test", "pic.test", "quiet.test", "pic.test"]
    const cards = sites.map((site, i) => ({ link: `https://${site}/${i}`, site, kind: "image" as const }))
    expect(cards.filter(card => !hiddenSite(preferences, card))).toEqual([cards[1], cards[3]])
  })

  it("adds a site once, in order, and takes it out again", () => {
    expect(withSite(["youtube.com"], "example.org")).toEqual(["example.org", "youtube.com"])
    const same = ["example.org"]
    expect(withSite(same, "example.org")).toBe(same)
    expect(withoutSite(["example.org", "youtube.com"], "youtube.com")).toEqual(["example.org"])
  })
})

describe("shapeOf", () => {
  const page = (picture?: { width: number; height: number }): LinkPreview => ({
    link: "https://example.com/a",
    site: "example.com",
    kind: "page",
    title: "A",
    picture: picture === undefined ? undefined : { token: "t", animated: false, ...picture },
  })

  it("leaves room for playback and the menu on a tiny GIF", () => {
    const preview: LinkPreview = { ...page(), kind: "image", picture: { token: "tiny", width: 40, height: 30, animated: true } }
    expect(shapeOf(preview)).toEqual({ look: "picture", width: 96, height: 60 })
  })

  it("puts a wide picture above the words, a small one beside them, and a link to a picture on its own", () => {
    expect(shapeOf(page())).toEqual({ look: "words", width: 0, height: 0 })
    expect(shapeOf(page({ width: 1200, height: 630 }))).toEqual({ look: "wide", width: 360, height: 189 })
    expect(shapeOf(page({ width: 300, height: 300 }))).toEqual({ look: "thumb", width: 72, height: 72 })
    expect(shapeOf(page({ width: 500, height: 450 }))).toEqual({ look: "thumb", width: 72, height: 72 })
    expect(shapeOf({ ...page({ width: 800, height: 1600 }), kind: "image" })).toEqual({ look: "picture", width: 140, height: 280 })
    expect(shapeOf({ ...page({ width: 40, height: 30 }), kind: "image" })).toEqual({ look: "picture", width: 40, height: 30 })
  })
})
