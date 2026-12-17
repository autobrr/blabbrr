import largeMdat from "./large-mdat.test.heic?inline"
import wideIloc from "./wide-iloc.test.heic?inline"
import grid from "./grid.test.heic?inline"
import mirror from "./mirror.test.heic?inline"
import gainmap from "./gainmap.test.heic?inline"
import pq from "./pq.test.heic?inline"
import { expect, it } from "vitest"
import { imageJob, inspect, originalMedia } from "./index"

const settings = { imageFormat: "webp", imageEdge: 2048, imageQuality: 85 } as const
const fixture = (name: string) => Buffer.from(name.split(",")[1]!, "base64")

it("selects HEIC stills by brand and warns on sequences and AVIF even without a filename", () => {
  for (const brand of ["heic", "msf1", "hevc", "avif", "avis"]) {
    const header = [...Buffer.from("\x00\x00\x00\x14ftypmif1\0\0\0\0" + brand)]
    const file = { name: "file", file: null, size: 512, header }
    expect(originalMedia(file)).toBe(true)
    expect(imageJob(file, "optimized", settings)).toEqual(brand === "heic" ? { format: "webp", quality: 85, edge: 2048 } : null)
  }
})

it("plans an upright HEIC still and scales only the SDR primary of a gain map", () => {
  expect(inspect(fixture(mirror), 2048)).toMatchObject({ width: 384, height: 512 })
  expect(inspect(fixture(gainmap), 512)).toMatchObject({ x: 512, y: 384 })
  expect(() => inspect(fixture(pq), 0)).toThrow()
})

it("checks grid output, tile budgets and sequence boxes before decoding", () => {
  const bytes = fixture(grid)
  expect(inspect(bytes, 0)).toMatchObject({ width: 256, height: 192 })
  const oversized = Buffer.from(bytes)
  oversized.writeUInt16BE(65535, bytes.indexOf("idat") + 8)
  expect(() => inspect(oversized, 0)).toThrow()
  const tiles = Buffer.from(bytes)
  const tile = bytes.lastIndexOf("ispe")
  tiles.writeUInt32BE(6000, tile + 8)
  tiles.writeUInt32BE(6000, tile + 12)
  expect(() => inspect(tiles, 0)).toThrow()
  const movie = Buffer.concat([bytes, Buffer.from("\0\0\0\x08moov")])
  expect(() => inspect(movie, 0)).toThrow()
})

it("accepts HDR color on a discarded auxiliary image but refuses it on the primary", () => {
  const bytes = fixture(gainmap)
  const color = bytes.indexOf("auxC")
  bytes.write("colrnclx", color)
  bytes.writeUInt16BE(9, color + 8)
  bytes.writeUInt16BE(16, color + 10)
  expect(inspect(bytes, 0)).toMatchObject({ width: 1024, height: 768 })
  bytes.writeUInt16BE(2, bytes.indexOf("pitm") + 8)
  expect(() => inspect(bytes, 0)).toThrow()
})

it("reads Apple-style large media boxes and 64-bit item locations", () => {
  for (const name of [largeMdat, wideIloc]) {
    const bytes = fixture(name)
    expect(inspect(bytes, 128)).toMatchObject({ width: 256, height: 64, x: 128, y: 32 })
    bytes.writeUInt32BE(0, bytes.indexOf("ipma") - 4)
    expect(inspect(bytes, 0)).toMatchObject({ width: 256, height: 64 })
  }
})

it("recognizes extended file type boxes without treating the size as a brand", () => {
  const bytes = fixture(largeMdat)
  const header = Buffer.concat([bytes.subarray(0, 8), Buffer.alloc(8), bytes.subarray(8)])
  header.writeUInt32BE(1, 0)
  header.writeBigUInt64BE(BigInt(bytes.readUInt32BE() + 8), 8)
  const base = header.indexOf("iloc") + 16
  header.writeUInt32BE(header.readUInt32BE(base) + 8, base)
  const file = { name: "file", file: null, size: header.length, header: [...header] }
  expect(originalMedia(file)).toBe(true)
  expect(imageJob(file, "resolution", settings)?.format).toBe("png")
  expect(inspect(header, 0)).toMatchObject({ width: 256, height: 64 })
})

it("rejects incomplete, undersized and overrunning large boxes and item locations", () => {
  const bytes = fixture(wideIloc)
  const mdat = bytes.indexOf("mdat") - 4
  expect(() => inspect(bytes.subarray(0, mdat + 15), 0)).toThrow()
  const size = BigInt(bytes.length - mdat)
  for (const length of [0n, 15n, size + 1n, 2n ** 32n + size, 2n ** 53n + size]) {
    const copy = Buffer.from(bytes)
    copy.writeBigUInt64BE(length, mdat + 8)
    expect(() => inspect(copy, 0)).toThrow()
  }
  const nested = Buffer.from(bytes)
  const handler = nested.indexOf("hdlr") - 4
  nested.writeUInt32BE(1, handler)
  nested.writeBigUInt64BE(BigInt(mdat - handler + 1), handler + 8)
  expect(() => inspect(nested, 0)).toThrow()
  for (const field of [16, 26, 34]) {
    const copy = Buffer.from(bytes)
    copy.writeUInt32BE(1, copy.indexOf("iloc") + field)
    expect(() => inspect(copy, 0)).toThrow()
  }
})
