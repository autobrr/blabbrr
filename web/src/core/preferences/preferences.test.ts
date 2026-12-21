import { describe, expect, it } from "vitest"

import { defaultPreferences, preferences, type Preferences } from "@/protocol"

import { answered, asked, emptyBook, heard, replaced, shown } from "./preferences"

const at = (revision: number, statusMessages: Preferences["statusMessages"]): Preferences => ({ ...defaultPreferences, revision, statusMessages })

describe("preferences", () => {
  it("shows all counts when the server has no supported badge choice", () => {
    for (const unreadBadges of [undefined, false, null, "none"]) {
      expect(preferences.parse({ unreadBadges, networkIcons: false })).toMatchObject({ unreadBadges: "all", networkIcons: false })
    }
    expect(preferences.parse({ unreadBadges: "mentions" }).unreadBadges).toBe("mentions")
  })

  it("restores all counts and explains when an older server ignores the badge choice", () => {
    const pending = asked(emptyBook, { unreadBadges: "mentions" })
    expect(shown(pending.book).unreadBadges).toBe("mentions")
    const result = answered(pending.book, { saved: defaultPreferences })
    expect(shown(result.book).unreadBadges).toBe("all")
    expect(result.book.problem).toContain("badge")
  })

  it("reports an older server ignoring GIF playback and restores the saved choice", () => {
    const pending = asked(emptyBook, { gifPlayback: "hover-or-tap" })
    expect(shown(pending.book).gifPlayback).toBe("hover-or-tap")
    const result = answered(pending.book, { saved: defaultPreferences })
    expect(shown(result.book).gifPlayback).toBe("automatic")
    expect(result.book.problem).toContain("server")
  })

  it("warns when an older server ignores emoji preferences", () => {
    for (const change of [{ emoticons: false }, { emojiTone: 3 }] as const) {
      const result = answered(asked(emptyBook, change).book, { saved: defaultPreferences })
      expect(result.book.problem).toContain("emoji")
    }
  })

  it("explains when an older server ignores the image choices but saves other edits", () => {
    const pending = asked(emptyBook, { imageFormat: "jpeg", statusMessages: "each" })
    const result = answered(pending.book, { saved: at(1, "each") })
    expect(shown(result.book)).toEqual(at(1, "each"))
    expect(result.book.problem).toContain("server")
  })

  it("does not report a superseded image choice when the older server matches the queued choice", () => {
    const jpeg = asked(emptyBook, { imageFormat: "jpeg" })
    const webp = asked(jpeg.book, { imageFormat: "webp" })
    const first = answered(webp.book, { saved: defaultPreferences })
    expect(first.send).toEqual({ imageFormat: "webp" })
    const last = answered(first.book, { saved: defaultPreferences })
    expect(shown(last.book).imageFormat).toBe("webp")
    expect(last.book.problem).toBeNull()
  })

  it("keeps the warning for another unsaved image choice after the queued format succeeds", () => {
    const jpeg = asked(emptyBook, { imageFormat: "jpeg", imageEdge: 1024 })
    const webp = asked(jpeg.book, { imageFormat: "webp" })
    const first = answered(webp.book, { saved: defaultPreferences })
    const last = answered(first.book, { saved: defaultPreferences })
    expect(last.book.problem).toContain("server")
  })

  it("shows a change at once and sends it", () => {
    const step = asked(emptyBook, { statusMessages: "hidden" })
    expect(step.send).toEqual({ statusMessages: "hidden" })
    expect(shown(step.book)).toEqual(at(0, "hidden"))
  })

  it("sends one change at a time and folds the rest into the next request", () => {
    const first = asked(emptyBook, { statusMessages: "hidden" })
    const second = asked(first.book, { statusMessages: "each" })
    const third = asked(second.book, { statusMessages: "grouped" })
    expect([second.send, third.send]).toEqual([null, null])
    expect(shown(third.book).statusMessages).toBe("grouped")

    const done = answered(third.book, { saved: at(1, "hidden") })
    expect(done.send).toEqual({ statusMessages: "grouped" })
    expect(shown(done.book)).toEqual(at(1, "grouped"))

    const last = answered(done.book, { saved: at(2, "grouped") })
    expect(last.send).toBeNull()
    expect(last.book).toEqual({ saved: at(2, "grouped"), sending: null, queued: null, problem: null })
  })

  it("takes back a change the server refused and says why", () => {
    const step = asked(replaced(emptyBook, at(4, "each")), { statusMessages: "hidden" })
    const failed = answered(step.book, { problem: "Not saved." })
    expect(failed.send).toBeNull()
    expect(shown(failed.book)).toEqual(at(4, "each"))
    expect(failed.book.problem).toBe("Not saved.")
    expect(asked(failed.book, { statusMessages: "grouped" }).book.problem).toBeNull()
  })

  it("keeps the newest saved preferences, whatever order the answers come in", () => {
    const sent = asked(emptyBook, { statusMessages: "hidden" })
    const fromElsewhere = heard(sent.book, at(2, "each"))
    const late = answered(fromElsewhere, { saved: at(1, "hidden") })
    expect(shown(late.book)).toEqual(at(2, "each"))
    expect(heard(late.book, at(2, "grouped")).saved).toEqual(at(2, "each"))
  })

  it("trusts a fresh snapshot even when its revision is older", () => {
    expect(replaced(replaced(emptyBook, at(7, "hidden")), at(1, "each")).saved).toEqual(at(1, "each"))
  })
})
