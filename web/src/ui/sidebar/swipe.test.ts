import { afterEach, expect, it, vi } from "vitest"

import { swipeToReveal } from "./swipe"

afterEach(() => { document.body.replaceChildren() })

function setup(direction = "ltr") {
  const row = document.body.appendChild(document.createElement("div"))
  row.style.direction = direction
  const room = row.appendChild(document.createElement("button"))
  const close = row.appendChild(document.createElement("button"))
  Object.defineProperty(close, "offsetWidth", { value: 72 })
  const opened = vi.fn()
  const closed = vi.fn()
  room.addEventListener("click", opened)
  close.addEventListener("click", closed)
  const destroy = swipeToReveal(close)
  const touch = (type: string, ...points: [number, number][]) => {
    const event = new Event(type, { bubbles: true, cancelable: true })
    Object.assign(event, { touches: points.map(([clientX, clientY]) => ({ clientX, clientY })) })
    room.dispatchEvent(event)
    return event.defaultPrevented
  }
  const swipe = (dx: number, dy = 0) => {
    touch("touchstart", [200, 100])
    const claimed = [0.5, 1].map(part => touch("touchmove", [200 + dx * part, 100 + dy * part]))
    touch("touchend")
    return claimed.at(-1)
  }
  return { row, room, close, opened, closed, destroy, touch, swipe, state: () => row.getAttribute("data-swipe"), offset: () => row.style.getPropertyValue("--swipe") }
}

it.each([["ltr", -1], ["rtl", 1]] as const)("reveals the button in %s and never presses it, however long the swipe", (direction, sign) => {
  const { swipe, touch, state, offset, closed, opened } = setup(direction)
  touch("touchstart", [200, 100])
  touch("touchmove", [200 + sign * 20, 100])
  expect([state(), offset()]).toEqual(["moving", `${String(-sign * 52)}px`])
  touch("touchcancel")
  expect(swipe(sign * 30)).toBe(true)
  expect([state(), offset()]).toEqual([null, ""])
  expect(swipe(sign * 400)).toBe(true)
  expect([state(), offset()]).toEqual(["open", ""])
  expect(closed).not.toHaveBeenCalled()
  expect(opened).not.toHaveBeenCalled()
  expect(swipe(sign * -400)).toBe(true)
  expect(state()).toBeNull()
})

it("leaves scrolling, the opposite direction and pinches to the page", () => {
  const { swipe, touch, state } = setup()
  expect(swipe(-30, 60)).toBe(false)
  expect(swipe(200)).toBe(false)
  touch("touchstart", [200, 100])
  touch("touchmove", [120, 100])
  expect(state()).toBe("moving")
  touch("touchstart", [120, 100], [150, 100])
  expect(state()).toBeNull()
  expect(touch("touchmove", [20, 100], [250, 100])).toBe(false)
})

it("puts the row back on a tap without opening it, and presses the button only when tapped", () => {
  const { swipe, state, room, close, opened, closed, destroy } = setup()
  swipe(-200)
  room.click()
  expect(state()).toBeNull()
  expect(opened).not.toHaveBeenCalled()
  room.click()
  expect(opened).toHaveBeenCalledOnce()
  swipe(-200)
  document.body.dispatchEvent(new Event("pointerdown", { bubbles: true }))
  expect(state()).toBeNull()
  swipe(-200)
  close.click()
  expect(closed).toHaveBeenCalledOnce()
  expect(state()).toBeNull()
  destroy?.()
  expect(swipe(-200)).toBe(false)
})
