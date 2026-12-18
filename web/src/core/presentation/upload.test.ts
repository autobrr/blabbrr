import { expect, it } from "vitest"

import { insertLink, uploadDialog } from "./upload"

const link = "https://chat.example/uploads/k3wq9d2mzp7abc5x/cat.png"

it.each(["s3", "chibisafe", "zipline"])("names who controls expiry and sees the IP address for %s", service => {
  for (const browser of [false, true]) {
    const warning = uploadDialog({
      name: "cat.png", index: 1, total: 1,
      prompt: { kind: "external", id: 1, name: "Photos", service, browser, uploadBase: "https://storage.example/", readBase: "https://photos.example/" },
    })?.warning
    expect(warning?.match(/expiry/g)).toHaveLength(1)
    expect(warning).toContain(service === "s3"
      ? "The bucket owner controls expiry. The hosting service sets upload limits and sees your IP address."
      : "The service sets expiry and limits and sees your IP address.")
    expect(warning?.includes("Your browser may also reveal your chat host.")).toBe(browser)
  }
})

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
