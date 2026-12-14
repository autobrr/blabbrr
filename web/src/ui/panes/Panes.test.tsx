import { act, createRef } from "react"
import { createRoot } from "react-dom/client"
import { afterEach, expect, it, onTestFinished, vi } from "vitest"

import { Panes, type ShowPane } from "./Panes"

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

function mount() {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  vi.stubGlobal("matchMedia", () => ({ matches: false }))
  vi.useFakeTimers()
  const host = document.body.appendChild(document.createElement("div"))
  const root = createRoot(host)
  const show = createRef<ShowPane>()
  const Chat = vi.fn(() => <><button>People</button><textarea defaultValue="draft" /></>)
  const returnTarget = vi.fn<() => HTMLElement | null>(() => null)
  const render = (members: boolean) => act(() => root.render(
    <Panes ref={show} returnTarget={returnTarget} start={<nav />} startLabel="Channels" end={members ? <ul /> : null} endLabel="Members">
      <Chat />
    </Panes>,
  ))
  const pane = () => host.querySelector(".panes")?.getAttribute("data-shown")
  onTestFinished(() => {
    act(() => root.unmount())
    host.remove()
  })
  render(true)
  const field = host.querySelector("textarea")
  const trigger = host.querySelector("button")
  const scrim = host.querySelector<HTMLButtonElement>(".panes-scrim")
  if (!field || !trigger || !scrim) throw Error("Missing chat controls")
  trigger.focus()
  const move = (target: Parameters<ShowPane>[0]) => act(() => show.current?.(target))
  const advance = (ms: number) => act(() => { vi.advanceTimersByTime(ms) })
  const dismiss = () => {
    scrim.focus()
    act(() => scrim.click())
  }
  const enabled = () => Array.from(host.querySelectorAll(".pane-side:not([inert])"), (side) => side.getAttribute("data-pane"))
  return { render, host, Chat, field, trigger, scrim, move, advance, dismiss, enabled, pane, returnTarget }
}

it.each(["start", "end"] as const)("closes %s without rendering chat again or passing a second tap through", (side) => {
  const { Chat, trigger, field, move, advance, enabled, pane, scrim, dismiss } = mount()
  move(side)
  expect(enabled()).toEqual([side])
  advance(220)
  expect(pane()).toBe(side)
  dismiss()
  advance(95)
  expect(enabled()).toEqual([])
  expect(field.closest("[inert]")).not.toBeNull()
  expect(scrim.hasAttribute("inert")).toBe(false)
  advance(125)
  expect(document.activeElement).toBe(trigger)
  expect(field.closest("[inert]")).toBeNull()
  expect(pane()).toBe("chat")
  expect(Chat).toHaveBeenCalledTimes(1)
})

it.each(["start", "end"] as const)("returns focus when the opening of %s is interrupted", (side) => {
  const { trigger, move, advance, dismiss } = mount()
  move(side)
  advance(95)
  dismiss()
  advance(220)
  expect(document.activeElement).toBe(trigger)
})

it.each(["start", "end"] as const)("keeps the composer focused if the user immediately reverses %s", (side) => {
  const { field, move, advance, scrim, pane } = mount()
  field.focus()
  move(side)
  advance(75)
  expect(scrim.hasAttribute("inert")).toBe(false)
  expect(field.closest("[inert]")).toBeNull()
  act(() => scrim.click())
  advance(220)
  expect(pane()).toBe("chat")
  expect(document.activeElement).toBe(field)
  expect(field.value).toBe("draft")
  expect(scrim.hasAttribute("inert")).toBe(true)
})

it.each(["start", "end"] as const)("keeps the chat covered until Escape closes %s", (side) => {
  const { move, advance, field, scrim } = mount()
  move(side)
  advance(220)
  act(() => { document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })) })
  advance(95)
  expect(field.closest("[inert]")).not.toBeNull()
  expect(scrim.hasAttribute("inert")).toBe(false)
  advance(125)
  expect(field.closest("[inert]")).toBeNull()
})

it.each(["start", "end"] as const)("leaves focus in %s when a finger taps the dimmed chat", (side) => {
  const { field, move, advance, scrim, host } = mount()
  field.focus()
  move(side)
  advance(220)
  const pane = host.querySelector(`.pane-side[data-pane='${side}']`)
  expect(document.activeElement).toBe(pane)
  const press = (pointerType: string) => {
    const event = Object.assign(new Event("pointerdown", { bubbles: true, cancelable: true }), { pointerType })
    scrim.dispatchEvent(event)
    return event.defaultPrevented
  }
  expect(press("mouse")).toBe(false)
  expect(press("touch")).toBe(true)
})

it("lets the user type after a mention while the member list closes", () => {
  const { move, advance, returnTarget, field, dismiss } = mount()
  move("end")
  advance(220)
  returnTarget.mockReturnValueOnce(field)
  move("chat")
  expect(field.closest("[inert]")).toBeNull()
  expect(document.activeElement).toBe(field)
  advance(35)
  act(() => { document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })) })
  expect(field.closest("[inert]")).toBeNull()
  dismiss()
  advance(180)
  expect(document.activeElement).toBe(field)
})

it.each(["start", "end"] as const)("keeps chat non-inert while opening %s and marks it inert once settled", (side) => {
  const { field, move, advance, enabled, pane, scrim } = mount()
  move(side)
  expect(enabled()).toEqual([side])
  expect(scrim.hasAttribute("inert")).toBe(false)
  expect(field.closest("[inert]")).toBeNull()
  advance(95)
  expect(field.closest("[inert]")).toBeNull()
  advance(125)
  expect(pane()).toBe(side)
  expect(field.closest("[inert]")).not.toBeNull()
})

it("dismisses a missing member list while keeping the draft", () => {
  const { move, advance, render, pane, host, field } = mount()
  move("end")
  advance(220)
  render(false)
  expect(pane()).toBe("chat")
  expect(host.querySelector("textarea")).toBe(field)
  expect(field.value).toBe("draft")
  render(true)
  expect(pane()).toBe("chat")
})
