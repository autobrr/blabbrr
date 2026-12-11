import { describe, expect, it } from "vitest"

import { textStored } from "./textBoot"

function page(): Document {
  return { documentElement: { dataset: {} } } as unknown as Document
}

describe("textStored", () => {
  it("sets a stored text size before the first paint and ignores anything else", () => {
    for (const [stored, want] of [
      ['"large"', "large"],
      ['"small"', "small"],
      ['"larger"', "larger"],
      ['"default"', undefined],
      ['"huge"', undefined],
      ["{", undefined],
      [null, undefined],
    ] as const) {
      const doc = page()
      textStored(doc, stored)
      expect(doc.documentElement.dataset.text).toBe(want)
    }
  })
})
