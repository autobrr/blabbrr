import { expect, it } from "vitest"

import { paletteGroups, sections, trackerWording } from "@/core/presentation"

import { commandScore } from "../primitives"

const first = (query: string) => {
  const choice = paletteGroups(commandScore, [], [], null, query, false, null, trackerWording)[0]?.items[0]
  return choice?.target === "Settings" ? choice.section : null
}

it("opens every page of Settings by its name", () => {
  const pages = sections.filter(({ id }) => id !== "chat" && id !== "interface")
  expect(pages.map(({ title }) => first(title.toLowerCase()))).toEqual(pages.map(({ id }) => id))
})

it.each(["password", "change password", "sign out", "log out"])("opens Account for %s", (query) => {
  expect(first(query)).toBe("account")
})

it.each(["text size", "font", "chat font", "monospace"])("opens Appearance for %s", (query) => {
  expect(first(query)).toBe("appearance")
})

it("still finds the choice about a network's name", () => {
  expect(first("network name")).toBe("interface")
})
