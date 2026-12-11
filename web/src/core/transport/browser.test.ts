import { describe, expect, it } from "vitest"

import { siteRoot } from "./browser"

describe("siteRoot", () => {
  it("is the folder that the page was opened in, without a trailing slash", () => {
    expect(siteRoot("https://chat.example/")).toBe("")
    expect(siteRoot("https://chat.example/?buffer=3&message=9")).toBe("")
    expect(siteRoot("https://chat.example/blabbrr/")).toBe("/blabbrr")
    expect(siteRoot("https://chat.example/irc/blabbrr/?buffer=3")).toBe("/irc/blabbrr")
    expect(siteRoot("https://chat.example/irc/blabbrr/index.html")).toBe("/irc/blabbrr")
  })
})
