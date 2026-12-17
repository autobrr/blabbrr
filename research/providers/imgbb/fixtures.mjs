import crypto from "node:crypto"
import zlib from "node:zlib"

function crc32(buf) {
  let c = 0xffffffff
  for (let i = 0; i < buf.length; i++) {
    c ^= buf[i]
    for (let k = 0; k < 8; k++) {
      c = (c >>> 1) ^ (0xedb88320 & -(c & 1))
    }
  }
  return (c ^ 0xffffffff) >>> 0
}

function pngChunk(type, data) {
  const len = Buffer.alloc(4)
  len.writeUInt32BE(data.length, 0)
  const typeBuf = Buffer.from(type, "ascii")
  const crcBuf = Buffer.alloc(4)
  crcBuf.writeUInt32BE(crc32(Buffer.concat([typeBuf, data])), 0)
  return Buffer.concat([len, typeBuf, data, crcBuf])
}

// Generates a valid 16x16 RGBA PNG (~1 KB) with random pixels and ZERO ancillary metadata chunks.
export function generateHarmlessPng(width = 16, height = 16) {
  const sig = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a])
  const ihdr = Buffer.alloc(13)
  ihdr.writeUInt32BE(width, 0)
  ihdr.writeUInt32BE(height, 4)
  ihdr[8] = 8 // bit depth
  ihdr[9] = 6 // RGBA
  ihdr[10] = 0
  ihdr[11] = 0
  ihdr[12] = 0

  const stride = 1 + width * 4
  const raw = Buffer.alloc(stride * height)
  for (let y = 0; y < height; y++) {
    raw[y * stride] = 0 // filter type 0
    crypto.randomBytes(width * 4).copy(raw, y * stride + 1)
  }
  const idat = zlib.deflateSync(raw, { level: 6 })
  return Buffer.concat([
    sig,
    pngChunk("IHDR", ihdr),
    pngChunk("IDAT", idat),
    pngChunk("IEND", Buffer.alloc(0)),
  ])
}

// Generates a valid minimal 1x1 lossless WebP (VP8L) with a random RGB pixel and zero metadata.
// VP8L bitstream (LSB-first):
//   0x2f signature
//   14-bit (width-1)=0, 14-bit (height-1)=0, 1-bit alpha=0, 3-bit version=0 => 4 zero bytes
//   1-bit transform_present=0
//   1-bit color_cache_present=0
//   1-bit meta_huffman=0
//   5 Huffman groups (green, red, blue, alpha, distance), each encoded as a 1-symbol simple code:
//     1-bit is_simple=1, 1-bit num_symbols-1=0, 1-bit is_first_8bits=1, 8-bit symbol
export function generateHarmlessWebp() {
  const [r, g, b] = crypto.randomBytes(3)
  const bits = []
  const pushBits = (value, count) => {
    for (let i = 0; i < count; i++) {
      bits.push((value >>> i) & 1)
    }
  }
  pushBits(0, 1) // transform_present = 0
  pushBits(0, 1) // color_cache_present = 0
  pushBits(0, 1) // meta_huffman = 0
  for (const sym of [g, r, b, 255, 0]) {
    pushBits(1, 1) // simple code
    pushBits(0, 1) // 1 symbol
    pushBits(1, 1) // 8-bit symbol
    pushBits(sym, 8)
  }
  const payload = Buffer.alloc(Math.ceil(bits.length / 8))
  for (let i = 0; i < bits.length; i++) {
    if (bits[i]) payload[i >> 3] |= 1 << (i & 7)
  }
  const vp8lData = Buffer.concat([Buffer.from([0x2f, 0x00, 0x00, 0x00, 0x00]), payload])
  const pad = vp8lData.length % 2 === 1 ? Buffer.from([0x00]) : Buffer.alloc(0)
  const chunkHeader = Buffer.alloc(8)
  chunkHeader.write("VP8L", 0, "ascii")
  chunkHeader.writeUInt32LE(vp8lData.length, 4)
  const body = Buffer.concat([Buffer.from("WEBP", "ascii"), chunkHeader, vp8lData, pad])
  const riffHeader = Buffer.alloc(8)
  riffHeader.write("RIFF", 0, "ascii")
  riffHeader.writeUInt32LE(body.length, 4)
  return Buffer.concat([riffHeader, body])
}

export function sha256Hex(buf) {
  return crypto.createHash("sha256").update(buf).digest("hex")
}
