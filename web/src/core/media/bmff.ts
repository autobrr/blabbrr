export function boxHeader(view: DataView, at: number) {
  const remaining = view.byteLength - at
  if (remaining < 8) return
  const short = view.getUint32(at)
  const header = short === 1 ? 16 : 8
  if (remaining < header) return
  const size = short === 1 ? Number(view.getBigUint64(at + 8)) : short || remaining
  if (!Number.isSafeInteger(size) || size < header || size > remaining) return
  return { header, size }
}

export function heifBrand(head: string) {
  if (!head.startsWith("ftyp", 4)) return
  const box = boxHeader(new DataView(Uint8Array.from(head, c => c.charCodeAt(0)).buffer), 0)
  if (!box) return "unsupported"
  const { header, size } = box
  let still = false, generic = false
  for (let at = header; at + 4 <= size; at += 4) {
    if (at === header + 4) continue
    const brand = head.slice(at, at + 4)
    if (["avif", "avis", "msf1", "hevc", "hevx", "hevm", "hevs", "mif3"].includes(brand)) return "unsupported"
    if (brand === "mif1") generic = true
    if (brand === "heic" || brand === "heix") still = true
  }
  if (still && size >= header + 8 && size % 4 === 0) return "heic"
  if (generic || still) return "unsupported"
}
