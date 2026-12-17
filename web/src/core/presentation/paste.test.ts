import { expect, it } from "vitest"

import { composerPaste } from "./paste"

const photo = { name: "maple leaf.png", path: "/Pictures/maple leaf.png" }
const notes = { name: "notes.txt", path: "/Documents/notes.txt" }

it.each([
  { files: [{ name: photo.name }], text: photo.name },
  { files: [photo], text: photo.path },
  { files: [photo], text: "file:///Pictures/maple%20leaf.png" },
  { files: [photo], text: "file://localhost/Pictures/maple leaf.png" },
  { files: [photo, notes], text: photo.name + "\r\n\r\n" + notes.path + "\r\n" },
  { files: [photo, notes], text: notes.name },
  { files: [{ name: "" }], text: "" },
  { files: [{ name: "image.png" }], text: "image.png" },
])("uploads all the files when the text only names copied files ($text)", ({ files, text }) => {
  expect(composerPaste({ files, text })).toEqual({ kind: "upload", files })
})

it.each([
  { files: [], text: "" },
  { files: [], text: photo.path },
  { files: [photo], text: "\r\n" },
  { files: [{ name: "" }], text: "image.png" },
  { files: [photo], text: "Look at this" },
  { files: [photo], text: photo.name + "\nmore" },
  { files: [photo], text: "/Other/maple leaf.png" },
  { files: [photo], text: "file://remote/Pictures/maple%20leaf.png" },
  { files: [photo], text: "file:///Pictures/maple%20leaf.png?download" },
  { files: [photo], text: "file:///Pictures/maple%ZZleaf.png" },
  { files: [photo], text: "https://example.test/maple%20leaf.png" },
  { files: [{ name: "image.png" }], text: "A\tB\r\n1\t2" },
])("keeps the original text for $text", ({ files, text }) => {
  expect(composerPaste({ files, text })).toEqual({ kind: "text", text })
})
