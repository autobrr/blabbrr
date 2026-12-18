import { expect, it } from "vitest"

import { gifButton, gifState } from "./gifs"

const flags = [true, false]
const modes = [
  { choice: "automatic", reducedMotion: false, autoplay: true },
  { choice: "automatic", reducedMotion: true, autoplay: false },
  { choice: "hover-or-tap", reducedMotion: false, autoplay: false },
  { choice: "hover-or-tap", reducedMotion: true, autoplay: false },
] as const

it.each(modes)("checks every visibility, hover and press for $choice with reduced motion $reducedMotion", ({ choice, reducedMotion, autoplay }) => {
  for (const inView of flags) {
    for (const shown of flags) {
      for (const hovered of flags) {
        const input = { choice, reducedMotion, inView, shown, hovered }
        const visible = inView && shown
        const normal = autoplay || hovered ? "playing" : "still"
        expect(gifState({ ...input, press: undefined })).toBe(visible ? normal : "paused")
        expect(gifState({ ...input, press: "play" })).toBe(visible ? "playing" : "paused")
        expect(gifState({ ...input, press: "pause" })).toBe(visible ? "still" : "paused")
      }
    }
  }
})

it("offers the opposite action for a visible GIF", () => {
  expect(gifButton("playing")).toEqual({ label: "Pause GIF", press: "pause" })
  expect(gifButton("still")).toEqual({ label: "Play GIF", press: "play" })
  expect(gifButton("paused")).toBeNull()
})
