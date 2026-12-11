import { describe, expect, it } from "vitest"

import { moved, stepped } from "./order"

describe("moved", () => {
  it("takes an item out and puts it in at the new place", () => {
    expect(moved([1, 2, 3, 4], 0, 2)).toEqual([2, 3, 1, 4])
    expect(moved([1, 2, 3, 4], 3, 0)).toEqual([4, 1, 2, 3])
    expect(moved([1, 2, 3, 4], 1, 3)).toEqual([1, 3, 4, 2])
  })

  it("leaves the order alone for a place that does not exist", () => {
    expect(moved([1, 2, 3], 5, 0)).toEqual([1, 2, 3])
    expect(moved([1, 2, 3], 0, 3)).toEqual([1, 2, 3])
    expect(moved([1, 2, 3], 0, -1)).toEqual([1, 2, 3])
  })
})

describe("stepped", () => {
  it("swaps an item with its neighbour", () => {
    expect(stepped([1, 2, 3], 2, -1)).toEqual([2, 1, 3])
    expect(stepped([1, 2, 3], 2, 1)).toEqual([1, 3, 2])
  })

  it("has nowhere to go past either end, for an unknown item, or for no step", () => {
    expect(stepped([1, 2, 3], 1, -1)).toBeNull()
    expect(stepped([1, 2, 3], 3, 1)).toBeNull()
    expect(stepped([1, 2, 3], 9, 1)).toBeNull()
    expect(stepped([1, 2, 3], 2, 0)).toBeNull()
  })
})
