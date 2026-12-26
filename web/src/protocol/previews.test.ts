import { expect, it } from "vitest"

import { linkPreview, preferences } from "./wire"

it("uses automatic playback for older or unrecognized preferences", () => {
  for (const gifPlayback of [undefined, null, false, "sometimes"]) {
    expect(preferences.parse({ gifPlayback, linkPreviews: true })).toMatchObject({ gifPlayback: "automatic", linkPreviews: true })
  }
  expect(preferences.parse({ gifPlayback: "hover-or-tap" }).gifPlayback).toBe("hover-or-tap")
})

it("accepts only a boolean animation flag and keeps older pictures", () => {
  const page = { link: "https://gallery.test/photo.gif", site: "gallery.test", kind: "image" }
  for (const animated of [undefined, null, false, true, "true", 1]) {
    const picture = { token: "photo", width: 120, height: 80, animated }
    expect(linkPreview.parse({ ...page, picture }).picture).toEqual({ ...picture, animated: animated === true })
  }
})

it("reads a sideways photo at its upright size and keeps the size from older servers", () => {
  const page = { link: "https://gallery.test/photo.jpg", site: "gallery.test", kind: "image" }
  const picture = { token: "photo", width: 1200, height: 900, animated: false }
  const read = (sideways: unknown) => linkPreview.parse({ ...page, picture: { ...picture, sideways } }).picture
  expect(read(true)).toEqual({ ...picture, width: 900, height: 1200 })
  for (const sideways of [undefined, null, false, "true", 1]) expect(read(sideways)).toEqual(picture)
})
