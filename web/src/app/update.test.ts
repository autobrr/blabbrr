import { afterEach, beforeEach, expect, it, vi } from "vitest"

import { engaged, followUpdates } from "./update"

beforeEach(() => vi.useFakeTimers())
afterEach(() => {
  vi.useRealTimers()
  document.body.innerHTML = ""
})

function openTab(unsaved: boolean) {
  const tab = { unsaved, reload: vi.fn(), announce: vi.fn<(reload: () => void) => void>() }
  const registration = { activated: () => {} }
  followUpdates((updated) => { registration.activated = updated }, { ...tab, unsaved: () => tab.unsaved })
  return { tab, activate: () => registration.activated() }
}

it("reloads an idle tab without a notice when a new worker takes over", () => {
  const { tab, activate } = openTab(false)
  expect(tab.reload).not.toHaveBeenCalled()
  activate()
  activate()
  expect(tab.reload).toHaveBeenCalledOnce()
  expect(tab.announce).not.toHaveBeenCalled()
})

it("never reloads a tab with something to lose, however many updates land", () => {
  const { tab, activate } = openTab(true)
  activate()
  vi.advanceTimersByTime(60 * 60_000)
  activate()
  vi.advanceTimersByTime(60 * 60_000)
  expect(tab.reload).not.toHaveBeenCalled()
  expect(tab.announce).toHaveBeenCalledOnce()
  tab.announce.mock.calls[0]![0]()
  expect(tab.reload).toHaveBeenCalledOnce()
})

it("waits for a quiet spell before it reloads a tab that has nothing left to lose", () => {
  const { tab, activate } = openTab(true)
  activate()
  tab.unsaved = false
  vi.advanceTimersByTime(5000)
  tab.unsaved = true
  vi.advanceTimersByTime(5000)
  tab.unsaved = false
  vi.advanceTimersByTime(5000)
  expect(tab.reload).not.toHaveBeenCalled()
  vi.advanceTimersByTime(5000)
  expect(tab.reload).toHaveBeenCalledOnce()
  vi.advanceTimersByTime(60_000)
  expect(tab.reload).toHaveBeenCalledOnce()
})

it.each([
  ["a page with empty fields and choices", '<textarea></textarea><input><input type="checkbox" value="on"><input type="radio" value="on"><input type="hidden" value="x">', false],
  ["a phone's side panes", '<aside role="dialog" data-pane="start"><input></aside><aside role="dialog" data-pane="end" inert></aside>', false],
  ["an open dialog", '<div role="dialog"></div>', true],
  ["an open confirmation", '<div role="alertdialog"></div>', true],
  ["a half-written message", "<textarea>hel</textarea>", true],
  ["a typed username", '<input value="fir">', true],
  ["a typed password", '<input type="password" value="secret">', true],
])("sees whether someone is busy: %s", (_, body, busy) => {
  document.body.innerHTML = body
  expect(engaged(document)).toBe(busy)
})
