import { describe, expect, it } from "vitest"

import { checkProfile, cleanJpeg, cleanWebp, inspect } from "./container"
import displayP3 from "./display-p3.test.png?inline"

describe("still image inspection", () => {
  it("removes Safari Exif and Photoshop segments without changing the JPEG scans or JFIF header", () => {
    const jfif = [255, 224, 0, 16, ...Buffer.from("JFIF\0"), 1, 1, 0, 0, 1, 0, 1, 0, 0]
    const exif = [255, 225, 0, 76, ...Buffer.from("Exif\0\0MM"), 0, 42, 0, 0, 0, 8,
      0, 1, 0x87, 0x69, 0, 4, 0, 0, 0, 1, 0, 0, 0, 26, 0, 0, 0, 0,
      0, 3, 0xa0, 1, 0, 3, 0, 0, 0, 1, 0, 1, 0, 0,
      0xa0, 2, 0, 4, 0, 0, 0, 1, 0, 0, 0, 3,
      0xa0, 3, 0, 4, 0, 0, 0, 1, 0, 0, 0, 2, 0, 0, 0, 0]
    const photoshop = [255, 237, 0, 56, ...Buffer.from("Photoshop 3.0\x008BIM"), 4, 4, ...new Uint8Array(34)]
    const first = [255, 194, 0, 8, 8, 0, 2, 0, 3, 1, 255, 218, 0, 2, 255, 0, 225, 255, 208, 42]
    const last = [255, 218, 0, 2, 13, 255, 0, 254, 255, 217]
    const comment = [255, 254, 0, 6, 1, 255, 217, 2]
    const jpeg = Uint8Array.of(255, 216, ...jfif, ...exif, ...photoshop, ...first, ...comment, ...last)
    expect(cleanJpeg(jpeg.buffer, 3, 2)).toEqual(Uint8Array.of(255, 216, ...jfif, ...first, ...last))
  })

  it("drops all non-JFIF APP segments and still rejects malformed JPEG output", () => {
    const apps = Array.from({ length: 16 }, (_, i) => [255, 224 + i, 0, 4, 1, 2]).flat()
    const frame = [255, 192, 0, 8, 8, 0, 2, 0, 3, 1, 255, 218, 0, 2, 42, 255, 217]
    const jpeg = Uint8Array.of(255, 216, ...apps, ...frame)
    expect(() => cleanJpeg(jpeg.slice(0, -1).buffer, 3, 2)).toThrow()
    expect(() => cleanJpeg(jpeg.slice().buffer, 2, 3)).toThrow()
    expect(() => cleanJpeg(Uint8Array.of(...jpeg, 0).buffer, 3, 2)).toThrow()
    expect(cleanJpeg(jpeg.buffer, 3, 2)).toEqual(Uint8Array.of(255, 216, ...frame))
  })

  it("keeps the padded alpha and VP8 chunks when removing WebP metadata", () => {
    const header = [...Buffer.from("RIFF"), 0, 0, 0, 0, ...Buffer.from("WEBPVP8X"), 10, 0, 0, 0, 0x10, 0, 0, 0, 2, 0, 0, 1, 0, 0]
    const alpha = [...Buffer.from("ALPH"), 3, 0, 0, 0, 1, 2, 3, 0]
    const frame = [...Buffer.from("VP8 "), 10, 0, 0, 0, 0, 0, 0, 0x9d, 1, 42, 3, 0, 2, 0]
    const exif = [...Buffer.from("EXIF"), 1, 0, 0, 0, 42, 0]
    const xmp = [...Buffer.from("XMP "), 2, 0, 0, 0, 1, 2]
    const webp = Uint8Array.of(...header, ...alpha, ...frame, ...exif, ...xmp)
    webp[4] = webp.length - 8
    webp[20] = 0x1c
    const expected = Uint8Array.of(...header, ...alpha, ...frame)
    expected[4] = expected.length - 8
    expect(cleanWebp(webp.buffer, 3, 2)).toEqual(expected)
  })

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
