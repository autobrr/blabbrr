import { describe, expect, it } from "vitest"

import {
  DEFAULT_IMAGE_POLICY,
  DEFAULT_MEDIA_LIMITS,
  clampQuality,
  detectContainer,
  detectHdrMarkers,
  fitWithinEdge,
  randomUploadName,
  validateContainerComplete,
  validateDimensions,
  validateInputSize,
  verifyEncodedBytes,
} from "./policy"

function ascii(text: string): number[] {
  return Array.from(text, (ch) => ch.charCodeAt(0))
}

function u32be(n: number): number[] {
  return [(n >>> 24) & 0xff, (n >>> 16) & 0xff, (n >>> 8) & 0xff, n & 0xff]
}

function u32le(n: number): number[] {
  return [n & 0xff, (n >>> 8) & 0xff, (n >>> 16) & 0xff, (n >>> 24) & 0xff]
}

function pngChunk(type: string, data: number[]): number[] {
  return [...u32be(data.length), ...ascii(type), ...data, 0, 0, 0, 0]
}

function pngBytes(chunks: [string, number[]][]): Uint8Array {
  const sig = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]
  return new Uint8Array([...sig, ...chunks.flatMap(([type, data]) => pngChunk(type, data))])
}

function webpBytes(chunks: [string, number[]][]): Uint8Array {
  const body = chunks.flatMap(([fourcc, data]) => {
    const pad = data.length & 1 ? [0] : []
    return [...ascii(fourcc), ...u32le(data.length), ...data, ...pad]
  })
  return new Uint8Array([...ascii("RIFF"), ...u32le(4 + body.length), ...ascii("WEBP"), ...body])
}

describe("core/media policy", () => {
  it("defaults match the upload specification", () => {
    expect(DEFAULT_IMAGE_POLICY.mode).toBe("optimized")
    expect(DEFAULT_IMAGE_POLICY.format).toBe("webp")
    expect(DEFAULT_IMAGE_POLICY.quality).toBe(85)
    expect(DEFAULT_IMAGE_POLICY.maxEdge).toBe(2048)
    expect(DEFAULT_IMAGE_POLICY.limits.concurrency).toBe(1)
  })

  it("fits large images within longest edge without enlargement", () => {
    expect(fitWithinEdge(4000, 3000, 2048)).toEqual({ width: 2048, height: 1536 })
    expect(fitWithinEdge(3000, 4000, 2048)).toEqual({ width: 1536, height: 2048 })
    expect(fitWithinEdge(800, 600, 2048)).toEqual({ width: 800, height: 600 })
    expect(fitWithinEdge(2048, 2048, 2048)).toEqual({ width: 2048, height: 2048 })
    expect(fitWithinEdge(4000, 3000, 0)).toEqual({ width: 4000, height: 3000 })
  })

  it("clamps quality into 1..100", () => {
    expect(clampQuality(85.4)).toBe(85)
    expect(clampQuality(0)).toBe(1)
    expect(clampQuality(140)).toBe(100)
    expect(clampQuality(Number.NaN)).toBe(85)
  })

  it("detects static and animated PNG, WebP, GIF, JPEG and HEIC containers", () => {
    const staticPng = pngBytes([
      ["IHDR", new Array<number>(13).fill(0)],
      ["IDAT", [1, 2]],
      ["IEND", []],
    ])
    expect(detectContainer(staticPng)).toEqual({ container: "png", animated: false })

    const apng = pngBytes([
      ["IHDR", new Array<number>(13).fill(0)],
      ["acTL", [0, 0, 0, 2, 0, 0, 0, 0]],
      ["IDAT", [1, 2]],
      ["IEND", []],
    ])
    expect(detectContainer(apng).animated).toBe(true)

    const lossyWebp = webpBytes([["VP8 ", [0, 1, 2, 3]]])
    expect(detectContainer(lossyWebp)).toEqual({ container: "webp", animated: false, webpChunk: "VP8 " })

    const animWebp = webpBytes([
      ["VP8X", [0x02, 0, 0, 0, 0, 0, 0, 0, 0, 0]],
      ["ANIM", [0, 0, 0, 0, 0, 0]],
    ])
    expect(detectContainer(animWebp).animated).toBe(true)

    const heic = new Uint8Array([0, 0, 0, 24, ...ascii("ftyp"), ...ascii("heic"), 0, 0, 0, 0, ...ascii("mif1"), ...ascii("heic")])
    expect(detectContainer(heic)).toEqual({ container: "heic", animated: false })

    const jpeg = new Uint8Array([0xff, 0xd8, 0xff, 0xe0, 0, 16])
    expect(detectContainer(jpeg)).toEqual({ container: "jpeg", animated: false })

    const gifStatic = new Uint8Array([...ascii("GIF89a"), 1, 0, 1, 0, 0, 0, 0, 0x2c, 0, 0, 0, 0, 1, 0, 1, 0, 0, 2, 0, 0x3b])
    expect(detectContainer(gifStatic)).toEqual({ container: "gif", animated: false })

    const gifAnim = new Uint8Array([
      ...ascii("GIF89a"),
      1, 0, 1, 0, 0, 0, 0,
      0x2c, 0, 0, 0, 0, 1, 0, 1, 0, 0, 2, 0,
      0x2c, 0, 0, 0, 0, 1, 0, 1, 0, 0, 2, 0,
      0x3b,
    ])
    expect(detectContainer(gifAnim).animated).toBe(true)
  })

  it("catches silent PNG substitution and lossless VP8L when lossy WebP is required", () => {
    const fakePng = pngBytes([["IHDR", new Array<number>(13).fill(0)], ["IEND", []]])
    const mismatch = verifyEncodedBytes(fakePng, "webp", true)
    expect(mismatch?.code).toBe("encoder-mismatch")

    const losslessWebp = webpBytes([["VP8L", [0x2f, 0, 0, 0]]])
    const losslessErr = verifyEncodedBytes(losslessWebp, "webp", true)
    expect(losslessErr?.code).toBe("encoder-mismatch")
    expect(verifyEncodedBytes(losslessWebp, "webp", false)).toBeNull()

    const vp8xLossy = webpBytes([
      ["VP8X", [0x20, 0, 0, 0, 0, 0, 0, 0, 0, 0]],
      ["ICCP", [1, 2, 3, 4]],
      ["VP8 ", [5, 6, 7, 8]],
    ])
    expect(verifyEncodedBytes(vp8xLossy, "webp", true)).toBeNull()
  })

  it("detects UltraHDR gain maps and PNG HDR cICP chunks", () => {
    const pqPng = pngBytes([
      ["IHDR", new Array<number>(13).fill(0)],
      ["cICP", [9, 16, 0, 1]],
      ["IDAT", [1]],
      ["IEND", []],
    ])
    expect(detectHdrMarkers(pqPng)).toMatchObject({ hasCicpHdr: true, transferCharacteristics: 16 })

    const uhdrJpeg = new Uint8Array([0xff, 0xd8, 0xff, 0xe1, 0, 40, ...ascii("http://ns.adobe.com/hdr-gain-map/1.0/")])
    expect(detectHdrMarkers(uhdrJpeg).hasGainMap).toBe(true)
  })

  it("enforces input size and decoded pixel limits", () => {
    expect(validateInputSize(0, DEFAULT_MEDIA_LIMITS)?.code).toBe("corrupt-input")
    expect(validateInputSize(DEFAULT_MEDIA_LIMITS.maxInputBytes + 1, DEFAULT_MEDIA_LIMITS)?.code).toBe("input-too-large")
    expect(validateDimensions(8000, 6000, DEFAULT_MEDIA_LIMITS)).toBeNull()
    expect(validateDimensions(20000, 100, DEFAULT_MEDIA_LIMITS)?.code).toBe("dimensions-too-large")
    expect(validateDimensions(10000, 6000, DEFAULT_MEDIA_LIMITS)?.code).toBe("pixels-too-large")
  })

  it("generates neutral random upload filenames", () => {
    const name = randomUploadName(".WebP", new Uint8Array([0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15]))
    expect(name).toMatch(/^[a-z2-7]{16}\.webp$/)
  })

  it("rejects truncated JPEG and PNG containers before decode", () => {
    const truncatedJpeg = new Uint8Array([0xff, 0xd8, 0xff, 0xe1, 0, 8, 0xff, 0xd9, 0, 0, 0xff, 0xda, 0, 4, 1, 2])
    expect(validateContainerComplete(truncatedJpeg, "jpeg")?.code).toBe("corrupt-input")

    const completeJpeg = new Uint8Array([0xff, 0xd8, 0xff, 0xda, 0, 4, 1, 2, 0xff, 0xd9])
    expect(validateContainerComplete(completeJpeg, "jpeg")).toBeNull()

    const truncatedPng = pngBytes([["IHDR", new Array<number>(13).fill(0)], ["IDAT", [1, 2, 3]]])
    expect(validateContainerComplete(truncatedPng, "png")?.code).toBe("corrupt-input")

    const completePng = pngBytes([["IHDR", new Array<number>(13).fill(0)], ["IDAT", [1, 2, 3]], ["IEND", []]])
    expect(validateContainerComplete(completePng, "png")).toBeNull()
  })
})
