import { boxHeader, heifBrand } from "./bmff"
import { limits } from "./policy"
import { checkProfile, dimensions, requireImage, tag } from "./validation"

type Box = { kind: string; data: DataView }

function slice(view: DataView, start: number, length = view.byteLength - start) {
  requireImage(start >= 0 && length >= 0 && start + length <= view.byteLength)
  return new DataView(view.buffer, view.byteOffset + start, length)
}

function boxes(view: DataView, at = 0) {
  const result: Box[] = []
  while (at < view.byteLength) {
    const box = boxHeader(view, at)
    requireImage(!!box && result.length < 2048)
    const kind = tag(view, at + 4)
    const header = box.header + (kind === "uuid" ? 16 : 0)
    result.push({ kind, data: slice(view, at + header, box.size - header) })
    at += box.size
  }
  return result
}

function one(list: Box[], kind: string) {
  const matches = list.filter(box => box.kind === kind)
  requireImage(matches.length === 1 && !!matches[0])
  return matches[0].data
}

function sequenceSize(nal: DataView) {
  const bytes: number[] = []
  for (let i = 2; i < nal.byteLength && bytes.length < 32; i++) {
    if (nal.getUint8(i) === 3 && nal.getUint16(i - 2) === 0) continue
    bytes.push(nal.getUint8(i))
  }
  requireImage(((bytes[0] ?? 14) & 14) === 0)
  let bit = 104
  function next() {
    requireImage(bit < bytes.length * 8)
    return ((bytes[bit >> 3] ?? 0) >> (7 - (bit++ & 7))) & 1
  }
  function unsignedGolomb() {
    let zeros = 0, value = 1
    while (!next()) requireImage(++zeros <= 15)
    while (zeros-- > 0) value = value * 2 + next()
    return value - 1
  }
  unsignedGolomb()
  const chroma = unsignedGolomb()
  requireImage(chroma <= 3)
  if (chroma === 3) next()
  return dimensions(unsignedGolomb(), unsignedGolomb())
}

function codedSize(config: DataView) {
  let at = 23, size
  for (let arrays = config.getUint8(22); arrays > 0; arrays--) {
    const type = config.getUint8(at++) & 63
    let count = config.getUint16(at)
    at += 2
    requireImage(count <= 64)
    while (count-- > 0) {
      const length = config.getUint16(at)
      const nal = slice(config, at + 2, length)
      requireImage((nal.getUint8(0) >> 1 & 63) === type)
      if (type === 33) {
        requireImage(!size)
        size = sequenceSize(nal)
      }
      at += length + 2
    }
  }
  requireImage(!!size && at === config.byteLength)
  return size
}

function itemData(view: DataView, meta: Box[]) {
  const locations = one(meta, "iloc")
  const version = locations.getUint8(0)
  const offset = locations.getUint8(4), base = locations.getUint8(5)
  requireImage(version <= 2)
  let at = 6
  function read(size: number) {
    requireImage([0, 2, 4, 8].includes(size))
    const start = at
    at += size
    if (!size) return 0
    if (size === 8) requireImage(!locations.getUint32(start))
    return size === 2 ? locations.getUint16(start) : locations.getUint32(at - 4)
  }
  const items = new Map<number, DataView>()
  const idSize = version < 2 ? 2 : 4
  const count = read(idSize)
  requireImage(count <= 2048)
  const inline = meta.some(box => box.kind === "idat") ? one(meta, "idat") : undefined
  let total = 0
  for (let i = 0; i < count; i++) {
    const id = read(idSize)
    const method = version ? read(2) : 0
    requireImage(method <= 1 && read(2) === 0 && !items.has(id))
    const start = read(base >> 4)
    requireImage(read(2) === 1)
    if (version) read(base & 15)
    const position = start + read(offset >> 4)
    const length = read(offset & 15)
    total += length
    requireImage(total <= limits.bytes)
    const source = method ? inline : view
    requireImage(!!source)
    items.set(id, slice(source, position, length))
  }
  requireImage(at === locations.byteLength)
  return items
}

function gridItems(meta: Box[], primary: number) {
  const info = one(meta, "iinf")
  const grids = new Set<number>()
  let supported = false
  for (const { data } of boxes(info, info.getUint8(0) ? 8 : 6)) {
    const version = data.getUint8(0)
    requireImage(version === 2 || version === 3)
    const id = version === 2 ? data.getUint16(4) : data.getUint32(4)
    const type = tag(data, version === 2 ? 8 : 10)
    if (type === "grid") grids.add(id)
    if (id === primary) {
      requireImage(!supported && (type === "grid" || type === "hvc1"))
      supported = true
    }
  }
  requireImage(supported)
  return grids
}

function gridCount(payload: DataView, props: Box[]) {
  const extent = one(props, "ispe")
  const large = payload.getUint8(1) & 1
  requireImage(payload.getUint8(0) === 0 && payload.byteLength === (large ? 12 : 8))
  const width = large ? payload.getUint32(4) : payload.getUint16(4)
  const height = large ? payload.getUint32(8) : payload.getUint16(6)
  requireImage(width === extent.getUint32(4) && height === extent.getUint32(8))
  return (1 + payload.getUint8(2)) * (1 + payload.getUint8(3))
}

function associations(meta: Box[]) {
  const properties = boxes(one(meta, "iprp"))
  const catalog = boxes(one(properties, "ipco"))
  const map = one(properties, "ipma")
  const wide = map.getUint8(0) !== 0
  const large = (map.getUint8(3) & 1) !== 0
  const items = new Map<number, Box[]>()
  let at = 8
  for (let count = map.getUint32(4); count > 0; count--) {
    const id = wide ? map.getUint32(at) : map.getUint16(at)
    at += wide ? 4 : 2
    const props: Box[] = []
    requireImage(!items.has(id) && items.size < 2048)
    for (let n = map.getUint8(at++); n > 0; n--) {
      const index = large ? map.getUint16(at) & 32767 : map.getUint8(at) & 127
      at += large ? 2 : 1
      if (!index) continue
      const prop = catalog[index - 1]
      requireImage(!!prop && props.length < 32)
      props.push(prop)
    }
    items.set(id, props)
  }
  requireImage(at === map.byteLength)
  return items
}

function checkColor(data: DataView) {
  const kind = tag(data, 0)
  if (kind === "nclx") {
    requireImage([1, 2, 4, 5, 6, 13].includes(data.getUint16(6)))
  } else {
    requireImage(kind === "prof" || kind === "rICC")
    const icc = slice(data, 4)
    requireImage(tag(icc, 16) === "RGB ")
    checkProfile(new Uint8Array(icc.buffer, icc.byteOffset, icc.byteLength))
  }
}

function displaySize(props: Box[]) {
  const size = one(props, "ispe")
  let { width, height } = dimensions(size.getUint32(4), size.getUint32(8))
  for (const { kind, data } of props) {
    if (kind === "irot" && (data.getUint8(0) & 1)) [width, height] = [height, width]
    if (kind !== "clap") continue
    const w = data.getUint32(0) / data.getUint32(4), h = data.getUint32(8) / data.getUint32(12)
    const x = data.getInt32(16) / data.getUint32(20), y = data.getInt32(24) / data.getUint32(28)
    requireImage(Number.isInteger(w) && Number.isInteger(h) && w + 2 * Math.abs(x) <= width && h + 2 * Math.abs(y) <= height)
    width = w
    height = h
  }
  return dimensions(width, height)
}

export function heic(view: DataView) {
  const header = new Uint8Array(view.buffer, view.byteOffset, Math.min(512, view.byteLength))
  requireImage(heifBrand(String.fromCharCode(...header)) === "heic")
  const top = boxes(view)
  requireImage(!top.some(box => ["moov", "moof", "mini"].includes(box.kind)))
  one(top, "ftyp")
  const meta = boxes(one(top, "meta"), 4)
  const pitm = one(meta, "pitm")
  const primary = pitm.getUint8(0) ? pitm.getUint32(4) : pitm.getUint16(4)
  const items = associations(meta)
  const props = items.get(primary)
  requireImage(!!props)
  const coded = new Map<number, number>()
  const sizes = new Map<DataView, { width: number; height: number }>()
  const primaryItems = new Set([primary])
  for (const [id, list] of items) {
    if (list.some(p => p.kind === "ispe")) displaySize(list)
    if (list.some(p => p.kind === "hvcC")) {
      const config = one(list, "hvcC")
      const { width, height } = sizes.get(config) ?? codedSize(config)
      sizes.set(config, { width, height })
      const extent = one(list, "ispe")
      coded.set(id, Math.max(width * height, extent.getUint32(4) * extent.getUint32(8)))
    }
  }
  const grids = gridItems(meta, primary)
  const payloads = itemData(view, meta)
  requireImage(payloads.has(primary) && (grids.has(primary) || coded.has(primary)))
  if (grids.size && meta.some(p => p.kind === "iref")) {
    const refs = one(meta, "iref")
    const step = refs.getUint8(0) ? 4 : 2
    for (const { kind, data } of boxes(refs, 4)) {
      if (kind !== "dimg") continue
      const id = (at: number) => step === 4 ? data.getUint32(at) : data.getUint16(at)
      const from = id(0), count = data.getUint16(step)
      if (!grids.has(from)) continue
      const payload = payloads.get(from), grid = items.get(from)
      requireImage(!!payload && !!grid && count <= limits.tiles && count === gridCount(payload, grid))
      grids.delete(from)
      let pixels = 0
      for (let i = 0; i < count; i++) {
        const tile = id(step + 2 + step * i)
        requireImage(payloads.has(tile))
        if (from === primary) primaryItems.add(tile)
        pixels += coded.get(tile) ?? Infinity
        requireImage(pixels <= limits.gridPixels)
      }
    }
  }
  requireImage(!grids.size)
  const colors = new Set<DataView>()
  for (const id of primaryItems) {
    for (const p of items.get(id) ?? []) {
      if (p.kind === "colr") colors.add(p.data)
    }
  }
  for (const color of colors) checkColor(color)
  return { ...displaySize(props), end: view.byteLength }
}
