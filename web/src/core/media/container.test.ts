import { describe, expect, it } from "vitest"

import { checkProfile, inspect } from "./container"
import displayP3 from "./display-p3.test.png?inline"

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

  it("accepts Display P3 screenshots with an ICC profile and rejects unsupported PNG color tags", () => {
    const bytes = Buffer.from(displayP3.split(",")[1]!, "base64")
    const color = bytes.indexOf("cICP") + 4
    const icc = bytes.indexOf("iCCP") - 4
    const next = icc + 12 + bytes.readUInt32BE(icc)
    expect(bytes.readUInt32BE(color)).toBe(0x0c0d0001)
    expect(inspect(bytes, 2048)).toMatchObject({ width: 640, height: 480, profile: [bytes.indexOf(0, icc + 8) + 2, next - 4] })
    const bare = Buffer.concat([bytes.subarray(0, icc), bytes.subarray(next)])
    expect(() => inspect(bare, 2048)).toThrow()
    bare.writeUInt32BE(0x010d0001, color)
    expect(inspect(bare, 2048).profile).toBeUndefined()
    for (const tag of [0x0c100001, 0x0c120001, 0x0c0d0000, 0x0c0d0101, 0x090d0001]) {
      bytes.writeUInt32BE(tag, color)
      expect(() => inspect(bytes, 2048)).toThrow()
    }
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
