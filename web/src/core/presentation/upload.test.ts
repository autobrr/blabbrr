import { expect, it } from "vitest"

import { insertLink } from "./upload"

const link = "https://chat.example/uploads/k3wq9d2mzp7abc5x/cat.png"

it("puts a link at the caret with a space on each side that lacks one", () => {
  expect(insertLink("", 0, link)).toEqual({ text: `${link} `, caret: link.length + 1 })
  expect(insertLink("look", 4, link)).toEqual({ text: `look ${link} `, caret: link.length + 6 })
  expect(insertLink("look ", 5, link)).toEqual({ text: `look ${link} `, caret: link.length + 6 })
  expect(insertLink("look\n", 5, link)).toEqual({ text: `look\n${link} `, caret: link.length + 6 })
  expect(insertLink("look at this", 4, link)).toEqual({ text: `look ${link} at this`, caret: link.length + 5 })
  expect(insertLink("lookat", 4, link)).toEqual({ text: `look ${link} at`, caret: link.length + 6 })
  expect(insertLink("at this", 0, link)).toEqual({ text: `${link} at this`, caret: link.length + 1 })
})

it("treats a caret outside the text as its nearest end", () => {
  expect(insertLink("ab", -3, link).text).toBe(`${link} ab`)
  expect(insertLink("ab", 99, link).text).toBe(`ab ${link} `)
  expect(insertLink("ab", 1.7, link).text).toBe(`a ${link} b`)
  expect(insertLink("ab", Number.NaN, link).text).toBe(`${link} ab`)
})
