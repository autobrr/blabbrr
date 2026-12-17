import { filetypeinfo } from "magic-bytes.js"

import { heifBrand } from "./policy"
import type { Attachment } from "@/protocol"

const mediaExtensions = new Set([
  "avif", "avifs", "bmp", "cr2", "cr3", "dng", "gif", "heic", "heics", "heif", "heifs", "hif", "ico",
  "jpeg", "jpg", "jpe", "jfif", "jxl", "jp2", "nef", "orf", "png", "apng", "psd", "raf", "raw", "rw2",
  "svg", "svgz", "tif", "tiff", "webp", "arw", "exr", "qoi", "ppm", "pgm", "pbm", "tga", "jxr",
  "3g2", "3gp", "3gpp", "avi", "flv", "m2ts", "mts", "m4v", "mkv", "mov", "mpe", "mpeg", "mpg",
  "mp4", "mpv", "m2v", "ogv", "qt", "ts", "vob", "webm", "wmv", "asf", "mxf", "f4v", "h264", "hevc",
])

const additionalSignatures = [
  "IIRO", "IIRS", "MMOR", "IIU\0", "qoif", "8BPS", "FLV", "\xff\x0a", "\x30\x26\xb2\x75",
  "\0\0\0\x0cJXL ", "\0\0\0\x0cjP  ", "FUJIFILMCCD-RAW", "\x06\x0e\x2b\x34",
]

export function originalMedia({ name, type, header = [] }: Attachment) {
  const media = /^(image|video)\//i
  const extension = name.slice(name.lastIndexOf(".") + 1).trimEnd().toLowerCase()
  if (media.test(type ?? "") || (name.includes(".") && mediaExtensions.has(extension))) return true
  const head = String.fromCharCode(...header)
  if (head.startsWith("G")) return header[188] === 0x47 || head.startsWith("GIF8")
  if (heifBrand(head)) return true
  if (/^M4[ABP] /.test(head.slice(8)) && head.startsWith("ftyp", 4)) return false
  return filetypeinfo([...header]).some(file => media.test(file.mime ?? "") || mediaExtensions.has(file.typename)) ||
    additionalSignatures.some(tag => head.startsWith(tag)) ||
    /^P[1-7]\s/.test(head) || (/^(?:\xef\xbb\xbf)?\s*</.test(head) && /<svg[\s/>]/i.test(head))
}

export { alternatives, imageJob, limits, type ImageJob, type PrepareImage } from "./policy"
export { checkProfile } from "./validation"
export { cleanJpeg, cleanPng, cleanWebp, inspect } from "./container"
