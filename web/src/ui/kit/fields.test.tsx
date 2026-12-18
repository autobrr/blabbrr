import { act, createRef } from "react"
import { createRoot } from "react-dom/client"
import { expect, it, onTestFinished, vi } from "vitest"

import { SecretInput } from "./fields"

function form(device = "iPhone", maxTouchPoints = 0) {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  vi.stubGlobal("ResizeObserver", class {
    observe() {}
    disconnect() {}
  })
  vi.stubGlobal("navigator", { userAgent: "Mozilla/5.0 (" + device + ") AppleWebKit", maxTouchPoints })
  const host = document.body.appendChild(document.createElement("form"))
  const root = createRoot(host)
  onTestFinished(() => {
    act(() => root.unmount())
    host.remove()
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })
  const ref = createRef<HTMLInputElement>()
  const change = vi.fn<(value: string) => void>()
  const render = ({ revealable = true, value, label = "Server password", moved = false, disabled = false }: {
    revealable?: boolean; value?: string; label?: string; moved?: boolean; disabled?: boolean
  } = {}) => {
    const field = <div key="field">
      <label htmlFor="server">{label}</label>
      <SecretInput id="server" ref={ref} value={value} disabled={disabled} revealable={revealable} onChange={event => change(event.target.value)} />
    </div>
    const save = <button key="save" type="submit">Save</button>
    act(() => root.render(moved ? [save, field] : [field, save]))
  }
  render()
  const input = ref.current!
  const toggle = () => act(() => host.querySelector<HTMLButtonElement>('[aria-label="Show"]')!.click())
  const type = (value: string) => {
    const view = input.ownerDocument.defaultView!
    act(() => {
      Object.getOwnPropertyDescriptor(view.HTMLInputElement.prototype, "value")!.set!.call(input, value)
      input.dispatchEvent(new view.Event("input", { bubbles: true }))
    })
  }
  return { host, input, ref, render, type, change, toggle }
}

function expectPrivate(input: HTMLInputElement) {
  expect(input.getAttribute("autocomplete")).toBe("off")
  expect(input.getAttribute("autocorrect")).toBe("off")
  expect(input.getAttribute("autocapitalize")).toBe("none")
  expect(input.getAttribute("spellcheck")).toBe("false")
  expect(input.getAttribute("data-1p-ignore")).toBe("")
  expect(input.getAttribute("data-lpignore")).toBe("true")
  expect(input.getAttribute("data-bwignore")).toBe("")
  expect(input.getAttribute("data-form-type")).toBe("other")
  expect(input.hasAttribute("name")).toBe(false)
}

it.each([["Macintosh", 0], ["Linux; Android", 5]] as const)("keeps the existing masked text field on %s", (device, touch) => {
  const field = form(device, touch)
  expect(field.input.type).toBe("text")
  expect(field.input.form === field.host).toBe(true)
  expectPrivate(field.input)
  expect(field.input.hasAttribute("data-masked")).toBe(true)
  field.toggle()
  expect(field.input.hasAttribute("data-masked")).toBe(false)
})

it.each([["iPhone", 5], ["iPad", 5], ["Macintosh", 5]] as const)("uses a native secure field in a blank document on touch %s", (device, touch) => {
  const field = form(device, touch)
  const { host, input } = field
  expect(input.type).toBe("password")
  expectPrivate(input)
  const frame = host.querySelector("iframe")!
  expect(frame.contentDocument?.querySelector("meta[http-equiv='Content-Security-Policy']")?.getAttribute("content")).toContain("default-src 'none'")
  expect(frame.hasAttribute("src")).toBe(false)
  expect(frame.hasAttribute("srcdoc")).toBe(false)
  expect(input.ownerDocument === frame.contentDocument).toBe(true)
  expect(input.form).toBeNull()
  expect(input.getAttribute("aria-label")).toBe("Server password")
  field.type("first draft")
  expect(field.change).toHaveBeenLastCalledWith("first draft")
  expect(host.outerHTML).not.toContain("first draft")
  field.toggle()
  expect(input.type).toBe("text")
  expect(input.value).toBe("first draft")
  expectPrivate(input)
  field.toggle()
  expect(input.type).toBe("password")
  field.toggle()
  field.type("")
  expect(input.type).toBe("password")
  field.type("second")
  field.toggle()
  field.render({ revealable: false })
  expect(field.ref.current === input).toBe(true)
  expect(input.type).toBe("password")
  expect(host.querySelector('[aria-label="Show"]')).toBeNull()
  expect(input.value).toBe("second")
})

it("masks a revealed draft again when the blank document goes away, with no copy in markup", () => {
  const { host, render, input, toggle, ref } = form()
  const draft = "harbor & tide"
  render({ value: draft })
  expect(input.value).toBe(draft)
  expect(input.hasAttribute("value")).toBe(false)
  expect(input.ownerDocument.documentElement.outerHTML).not.toContain("harbor")
  toggle()
  expect(input.type).toBe("text")
  const frame = host.querySelector("iframe")!
  vi.spyOn(frame, "contentDocument", "get").mockReturnValue(null)
  act(() => { frame.dispatchEvent(new Event("load")) })
  expect(host.querySelector("iframe")).toBeNull()
  const fallback = ref.current!
  expect(fallback.form === host).toBe(true)
  expect(fallback.type).toBe("password")
  expect(fallback.value).toBe(draft)
  expectPrivate(fallback)
  expect(input.value).toBe("")
  expect(host.outerHTML).not.toContain("harbor")
  expect(host.querySelector('[aria-label="Show"]')?.getAttribute("aria-pressed")).toBe("false")
})

it("uses a native password field if a frame is unavailable from the start", () => {
  vi.spyOn(HTMLIFrameElement.prototype, "contentDocument", "get").mockReturnValue(null)
  const { input, type, host, change } = form()
  expect(input.form === host).toBe(true)
  expect(input.type).toBe("password")
  expectPrivate(input)
  type("orchid")
  expect(change).toHaveBeenLastCalledWith("orchid")
})

it("keeps a write-only operator draft available through its ref when the frame fails", () => {
  const { host, input, ref, render, type } = form()
  render({ revealable: false })
  type("pineapple")
  expect(ref.current?.value).toBe("pineapple")
  const frame = host.querySelector("iframe")!
  vi.spyOn(frame, "contentDocument", "get").mockReturnValue(null)
  act(() => { frame.dispatchEvent(new Event("load")) })
  expect(input.value).toBe("")
  expect(ref.current?.type).toBe("password")
  expect(ref.current?.value).toBe("pineapple")
  expect(host.outerHTML).not.toContain("pineapple")
  expect(host.querySelector('[aria-label="Show"]')).toBeNull()
})

it("keeps a masked command editable when moving its row recreates the frame document", () => {
  const { host, ref, render } = form()
  const value = "command draft"
  render({ value })
  render({ value, moved: true })
  const frame = host.querySelector("iframe")!
  const visible = frame.contentDocument?.querySelector("input")
  expect(visible === ref.current).toBe(true)
  expect(visible?.type).toBe("password")
  expect(visible?.value).toBe(value)
})

it("updates both accessible names when switching upload services", () => {
  const { host, ref, render } = form()
  render({ revealable: false, label: "Upload-only API key" })
  render({ revealable: false, label: "Token" })
  expect(host.querySelector("iframe")?.title).toBe("Token")
  expect(ref.current?.getAttribute("aria-label")).toBe("Token")
})

it("clears focus when a save disables the field without a blur event", () => {
  const { host, input, render } = form()
  const field = host.querySelector("#server")!
  const lostFocus = vi.fn()
  host.addEventListener("focusout", lostFocus)
  act(() => input.focus())
  expect(field.hasAttribute("data-focused")).toBe(true)
  render({ disabled: true })
  expect(field.hasAttribute("data-focused")).toBe(false)
  expect(lostFocus).toHaveBeenCalledOnce()
})
