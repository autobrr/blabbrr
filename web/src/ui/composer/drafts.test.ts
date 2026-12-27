import { expect, it, vi } from "vitest"

import { createDrafts } from "./drafts"

it("keeps a selection only when the same text and room survive a composer resize", () => {
  const drafts = createDrafts({ send: vi.fn(), command: vi.fn(), setConnected: vi.fn(), drafting: vi.fn(), attach: vi.fn() })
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

it("puts an uploaded link at the caret of the room on screen and at the end of a draft elsewhere", () => {
  const attach = vi.fn<(room: number, files: readonly { name: string; size: number; file: unknown }[], attached: (link: string) => void) => Promise<void>>(() => Promise.resolve())
  const drafts = createDrafts({ send: vi.fn(), command: vi.fn(), setConnected: vi.fn(), drafting: vi.fn(), attach })
  const field = document.createElement("textarea")
  drafts.input.current = field
  drafts.change(1, { text: "look at this" })
  drafts.change(2, { text: "elsewhere" })
  field.value = "look at this"
  field.setSelectionRange(4, 4)
  const unmount = drafts.restoreSelection(1)
  const carets: number[] = []
  const unwatch = drafts.onCaret((caret) => carets.push(caret))

  const file = new File(["png"], "cat.png")
  void drafts.attach(1, [file])
  void drafts.attach(2, [file])
  expect(attach.mock.calls.map(([room, files]) => [room, files])).toEqual([
    [1, [{ name: "cat.png", size: 3, file }]],
    [2, [{ name: "cat.png", size: 3, file }]],
  ])

  attach.mock.calls[1]![2]("https://chat.example/b.png")
  expect(drafts.read(2).text).toBe("elsewhere https://chat.example/b.png ")
  expect(drafts.takeCaret(2, drafts.read(2).text)).toBeNull()
  expect(carets).toEqual([])

  attach.mock.calls[0]![2]("https://chat.example/a.png")
  expect(drafts.read(1).text).toBe("look https://chat.example/a.png at this")
  expect(carets).toEqual([31])
  expect(drafts.takeCaret(2, drafts.read(1).text)).toBeNull()
  expect(drafts.takeCaret(1, drafts.read(1).text)).toBe(31)
  expect(drafts.takeCaret(1, drafts.read(1).text)).toBeNull()

  field.value = "typed since"
  attach.mock.calls[0]![2]("https://chat.example/c.png")
  expect(drafts.read(1).text).toBe("look https://chat.example/a.png at this https://chat.example/c.png ")
  expect(drafts.takeCaret(1, "typed since")).toBeNull()
  expect(carets).toEqual([31, drafts.read(1).text.length])

  unwatch()
  drafts.onCaret(() => carets.push(-1))()
  attach.mock.calls[0]![2]("https://chat.example/e.png")
  expect(carets).toHaveLength(2)
  drafts.change(1, { text: "look https://chat.example/a.png at this https://chat.example/c.png " })
  field.value = "typed since"
  const rewatch = drafts.onCaret((caret) => carets.push(caret))

  unmount?.()
  field.value = drafts.read(1).text
  field.setSelectionRange(0, 0)
  attach.mock.calls[0]![2]("https://chat.example/d.png")
  expect(drafts.read(1).text.endsWith("c.png https://chat.example/d.png ")).toBe(true)
  expect(drafts.takeCaret(1, drafts.read(1).text)).toBeNull()
  expect(carets).toHaveLength(2)
  rewatch()
})

it("keeps inline operator credentials out of drafts and recalled input", () => {
  const drafts = createDrafts({ send: vi.fn(), command: vi.fn(), setConnected: vi.fn(), drafting: vi.fn(), attach: vi.fn() })
  for (const [command, kept] of [
    ["/oper simop private", "/oper simop "],
    ["\uFEFF/oper simop private", "/oper simop "],
    ["/oper simop\u0085private", "/oper simop "],
    ["\u0085/quote @tag=x :s oPeR\u0085simop\u0085private", "/oper simop "],
    ["//oper simop\u0085private", "//oper simop\u0085private"],
    ["/OPERWALL simop\u0085private", "/OPERWALL simop\u0085private"],
    ["/RAW OPER simop private", "/oper simop "],
    [" /quote @tag=value :prefix oPeR simop private", "/oper simop "],
    ["//oper is a command", "//oper is a command"],
    ["/operator sample", "/operator sample"],
  ] as const) {
    drafts.change(1, { text: command })
    expect(drafts.read(1).text).toBe(kept)
  }
})

it("lets longer raw verbs pass through while typing and drops each inline password character", () => {
  const drafts = createDrafts({ send: vi.fn(), command: vi.fn(), setConnected: vi.fn(), drafting: vi.fn(), attach: vi.fn() })
  const type = (text: string) => {
    drafts.change(1, { text: "" })
    for (const character of text) drafts.change(1, { text: drafts.read(1).text + character })
    return drafts.read(1).text
  }
  expect(type("/raw OPERWALL :notice")).toBe("/raw OPERWALL :notice")
  expect(type("/quote @tag=x :s oPeR simop sample")).toBe("/oper simop ")
  expect(type("/oper simop sample")).toBe("/oper simop ")
})

it("counts text and a reply target in any listed room as unsent, and a cleared draft as nothing", () => {
  const drafts = createDrafts({ send: vi.fn(), command: vi.fn(), setConnected: vi.fn(), drafting: vi.fn(), attach: vi.fn() })
  const rooms = [{ id: 1 }, { id: 2 }]
  expect(drafts.unsent(rooms)).toBe(false)
  drafts.change(1, { quote: "never" })
  expect(drafts.unsent(rooms)).toBe(false)
  drafts.change(1, { text: "hel" })
  expect(drafts.unsent(rooms)).toBe(true)
  expect(drafts.unsent([{ id: 2 }])).toBe(false)
  drafts.change(1, { text: "" })
  expect(drafts.unsent(rooms)).toBe(false)
  drafts.change(2, { replyTo: { to: 7, nick: "fir", snippet: "hello" } })
  expect(drafts.unsent(rooms)).toBe(true)
  drafts.change(2, { replyTo: null })
  expect(drafts.unsent(rooms)).toBe(false)
})

it("counts a command that is still running as unsent after its text is cleared", async () => {
  const answer = Promise.withResolvers<boolean>()
  const drafts = createDrafts({ send: vi.fn(), command: () => answer.promise, setConnected: vi.fn(), drafting: vi.fn(), attach: vi.fn() })
  const draft = { text: "/msg fir hello", quote: "auto" } as const
  drafts.change(1, draft)
  const room = { id: 1, network: 1, name: "#lounge", kind: "channel", closed: false } as Parameters<typeof drafts.commands.submit>[0]
  const network = { id: 1, name: "Simnet", phase: "ready" } as Parameters<typeof drafts.commands.submit>[1]
  const sending = drafts.commands.submit(room, network, draft, vi.fn())
  drafts.change(1, { text: "" })
  expect(drafts.unsent([{ id: 1 }])).toBe(true)
  answer.resolve(true)
  await sending
  expect(drafts.unsent([{ id: 1 }])).toBe(false)
})
