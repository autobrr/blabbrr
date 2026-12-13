import { expect, it, vi } from "vitest"

import { createDrafts } from "./drafts"

it("keeps a selection only when the same text and room survive a composer resize", () => {
  const drafts = createDrafts({ send: vi.fn(), command: vi.fn(), setConnected: vi.fn() })
  const mount = (room: number) => {
    const field = document.createElement("textarea")
    field.value = drafts.read(room).text
    field.setSelectionRange(0, 0)
    drafts.input.current = field
    const unmount = drafts.restoreSelection(room)
    return { field, unmount }
  }

  drafts.change(1, { text: "hello" })
  const wide = mount(1)
  wide.field.setSelectionRange(1, 4, "backward")
  wide.unmount?.()
  const narrow = mount(1)
  expect(narrow.field.selectionDirection).toBe("backward")
  expect(narrow.field.selectionStart).toBe(1)
  expect(narrow.field.selectionEnd).toBe(4)

  drafts.mention(1, "fir", "onReturn")
  narrow.unmount?.()
  const resized = mount(1)
  resized.field.setRangeText("ok")
  expect(resized.field.value).toBe("hello fir ok")

  drafts.change(2, { text: "hello fir " })
  resized.field.value = "hello fir "
  resized.field.select()
  resized.unmount?.()
  const other = mount(2)
  expect(other.field.selectionStart).toBe(other.field.selectionEnd)
})
