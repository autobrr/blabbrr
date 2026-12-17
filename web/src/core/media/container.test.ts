import { describe, expect, it } from "vitest"

import { checkProfile, inspect } from "./container"

describe("still image inspection", () => {
  it("allows stuffed bytes at the start of a JPEG scan and stops at the primary image", () => {
    const bytes = Uint8Array.of(255, 216, 255, 194, 0, 8, 8, 0, 2, 0, 3, 1, 255, 218, 0, 2, 255, 0, 255, 217, 1, 2)
    expect(inspect(bytes, 2048)).toMatchObject({ x: 3, y: 2, end: 20 })
    expect(() => inspect(bytes.subarray(0, 18), 2048)).toThrow()
  })

  it("keeps scanning past JPEG restart markers with fill bytes", () => {
    const header = [255, 216, 255, 194, 0, 8, 8, 0, 2, 0, 3, 1, 255, 218, 0, 2]
    for (const fill of [[], [255], [255, 255]]) {
      const bytes = Uint8Array.of(...header, 0xaa, 255, ...fill, 0xd0, 0x12, 0x34, 255, 217)
      expect(inspect(bytes, 2048)).toMatchObject({ end: bytes.length })
      expect(() => inspect(bytes.subarray(0, -2), 2048)).toThrow()
    }
    expect(() => inspect(Uint8Array.of(...header, 255, 255, 217), 2048)).toThrow()
  })

  it("rejects HDR transfer functions in embedded color profiles", () => {
    const profile = new Uint8Array(156)
    const view = new DataView(profile.buffer)
    view.setUint32(36, 0x61637370)
    view.setUint32(128, 1)
    view.setUint32(132, 0x63696370)
    view.setUint32(136, 144)
    view.setUint32(140, 12)
    view.setUint32(144, 0x63696370)
    profile[153] = 13
    expect(() => checkProfile(profile)).not.toThrow()
    for (const transfer of [16, 18]) {
      profile[153] = transfer
      expect(() => checkProfile(profile)).toThrow()
    }
  })
})
