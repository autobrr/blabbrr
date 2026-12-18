import { describe, expect, it } from "vitest"

import { centred, clamp, detailScale, fitView, hitsImage, imageRect, measure, panBy, toggle, wheelFactor, zoomAt } from "./zoom"

const band = 64

describe("measure", () => {
  it("fits a large picture between the bands and the side margins", () => {
    const frame = measure([1280, 800], [4000, 2000], band)
    expect(frame.body).toEqual([36, 64, 1208, 672])
    expect(frame.fit).toBeCloseTo((1208 - 24) / 4000)
    expect(imageRect(fitView, frame).map(Math.round)).toEqual([48, 104, 1184, 592])
  })

  it("never grows a small picture at rest", () => {
    const frame = measure([1280, 800], [800, 500], band)
    expect(frame.fit).toBe(1)
    expect(imageRect(fitView, frame)).toEqual([240, 150, 800, 500])
  })

  it("keeps the side margin between 8 and 36 points", () => {
    expect(measure([200, 400], [10, 10], band).body[0]).toBe(8)
    expect(measure([3000, 400], [10, 10], band).body[0]).toBe(36)
  })
})

describe("zoom", () => {
  it("doubles a picture already shown at its natural size and shows a shrunk one at 100%", () => {
    expect(detailScale(1)).toBe(2)
    expect(detailScale(0.8)).toBe(2)
    expect(detailScale(0.25)).toBe(4)
  })

  it("toggles between fit and detail about the given point", () => {
    const frame = measure([1280, 800], [800, 500], band)
    const zoomed = toggle(fitView, [100, 50], frame)
    expect(zoomed).toEqual({ scale: 2, x: -100, y: -50 })
    expect(imageRect(zoomed, frame)).toEqual([-260, -150, 1600, 1000])
    expect(toggle(zoomed, [0, 0], frame)).toBe(fitView)
  })

  it("holds the picture over the body while panning and never zooms past 8x natural", () => {
    const frame = measure([1280, 800], [800, 500], band)
    const zoomed = zoomAt(fitView, 2, [0, 0], frame)
    expect(panBy(zoomed, [10_000, -10_000], frame)).toEqual({ scale: 2, x: (1600 - 1208) / 2, y: -(1000 - 672) / 2 })
    expect(zoomAt(fitView, 100, [0, 0], frame).scale).toBe(8)
    expect(zoomAt(zoomed, 0.1, [0, 0], frame)).toEqual(fitView)
    expect(clamp({ scale: 1, x: 40, y: -40 }, frame)).toEqual(fitView)
  })

  it("turns a wheel step into a bounded factor", () => {
    expect(wheelFactor(0)).toBe(1)
    expect(wheelFactor(-1000)).toBeCloseTo(Math.exp(0.3))
    expect(wheelFactor(1000)).toBeCloseTo(Math.exp(-0.3))
  })

  it("tells the picture from the backdrop around it", () => {
    const frame = measure([1280, 800], [800, 500], band)
    expect(hitsImage(fitView, [640, 400], frame)).toBe(true)
    expect(hitsImage(fitView, [100, 400], frame)).toBe(false)
    expect(centred([640, 400], frame)).toEqual([0, 0])
  })
})
