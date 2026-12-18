import { describe, expect, it } from "vitest"

import { followVisibleHeight } from "./viewport"

function phone(height: number, standalone = false) {
  const viewport = Object.assign(new EventTarget(), { height, scale: 1, offsetTop: 0 })
  const style = new Map<string, string>()
  const scrolls: Array<[number, number]> = []
  const reveals: Array<{ readonly element: Element; readonly options: unknown }> = []
  const focus = (tag: string, attributes: Record<string, string> = {}) => {
    const element = document.createElement(tag)
    for (const [name, value] of Object.entries(attributes)) {
      element.setAttribute(name, value)
    }
    element.scrollIntoView = (options) => void reveals.push({ element, options })
    host.document.activeElement = element
    return element
  }
  const host = Object.assign(new EventTarget(), {
    matchMedia: (query: string) => ({ matches: standalone && query === "(display-mode: standalone)" }),
    visualViewport: viewport,
    innerHeight: height,
    scrollTo: (x: number, y: number) => void scrolls.push([x, y]),
    document: {
      activeElement: null as Element | null,
      documentElement: { clientHeight: height },
      body: {
        style: {
          setProperty: (name: string, value: string | null) => void style.set(name, value ?? ""),
          removeProperty: (name: string) => {
            const old = style.get(name) ?? ""
            style.delete(name)
            return old
          },
        },
      },
    },
  })
  return { viewport, style, scrolls, reveals, focus, host }
}

describe("the app follows the part of the screen the keyboard leaves free", () => {
  it("fits the app to the screen from the start", () => {
    const { style, host } = phone(844)
    followVisibleHeight(host)
    expect(style.get("--visible-height")).toBe("844px")
  })

  it("uses the whole installed window until typing and restores it on blur without a resize", () => {
    const { viewport, style, host, focus } = phone(956, true)
    viewport.height = 548
    viewport.offsetTop = 112
    const stop = followVisibleHeight(host)
    expect(style.get("--visible-height")).toBe("956px")
    expect(style.get("--visible-top")).toBe("0px")
    expect(style.get("--keyboard-height")).toBe("0px")
    focus("textarea")
    host.dispatchEvent(new Event("focusin"))
    expect(style.get("--visible-height")).toBe("548px")
    expect(style.get("--visible-top")).toBe("112px")
    expect(style.get("--keyboard-height")).toBe("408px")
    focus("button")
    host.dispatchEvent(new Event("focusout"))
    expect(style.get("--visible-height")).toBe("956px")
    expect(style.get("--visible-top")).toBe("0px")
    expect(style.get("--keyboard-height")).toBe("0px")
    stop()
    host.dispatchEvent(new Event("focusin"))
    expect(style.size).toBe(0)
  })

  it("clears the keyboard gap when the installed app returns after missing blur", () => {
    const { viewport, style, host, focus } = phone(956, true)
    focus("textarea")
    viewport.height = 548
    followVisibleHeight(host)
    expect(style.get("--visible-height")).toBe("548px")
    focus("input", { type: "checkbox" })
    host.dispatchEvent(new Event("visibilitychange"))
    expect(style.get("--visible-height")).toBe("956px")
  })

  it("releases the keyboard space when the inner field blurs but its frame stays active", () => {
    const { viewport, style, host, focus } = phone(844, true)
    const wrapper = document.createElement("div")
    wrapper.className = "secret-input"
    const field = wrapper.appendChild(document.createElement("blabbrr-secret"))
    field.append(focus("iframe"))
    field.setAttribute("data-focused", "")
    followVisibleHeight(host)
    viewport.height = 508
    viewport.dispatchEvent(new Event("resize"))
    expect(style.get("--keyboard-height")).toBe("336px")
    field.removeAttribute("data-focused")
    host.dispatchEvent(new Event("focusout"))
    expect(style.get("--keyboard-height")).toBe("0px")
    expect(style.get("--visible-height")).toBe("844px")
  })

  it("fits a smaller window even when the visual viewport still reports the launch size", () => {
    const { viewport, style, host } = phone(1320)
    const stop = followVisibleHeight(host)
    host.document.documentElement.clientHeight = 1126
    viewport.offsetTop = 80
    host.dispatchEvent(new Event("resize"))
    expect(style.get("--visible-height")).toBe("1126px")
    expect(style.get("--visible-top")).toBe("0px")
    expect(style.get("--keyboard-height")).toBe("0px")
    stop()
    host.dispatchEvent(new Event("resize"))
    expect(style.size).toBe(0)
  })

  it("remeasures when the page appears without a visual viewport event", () => {
    const { viewport, style, host } = phone(1126)
    viewport.height = 620
    followVisibleHeight(host)
    viewport.height = 1126
    host.dispatchEvent(new Event("pageshow"))
    expect(style.get("--visible-height")).toBe("1126px")
  })

  it("shrinks the app to sit on top of the keyboard, so the header and the composer stay on screen", () => {
    const { viewport, style, host } = phone(844)
    followVisibleHeight(host)
    viewport.height = 508
    viewport.dispatchEvent(new Event("resize"))
    expect(style.get("--visible-height")).toBe("508px")
  })

  it("tells how much of the page the keyboard covers, and nothing when the app is just shorter than the screen", () => {
    const { viewport, style, host } = phone(797)
    followVisibleHeight(host)
    expect(style.get("--keyboard-height")).toBe("0px")
    viewport.height = 461
    viewport.dispatchEvent(new Event("resize"))
    expect(style.get("--keyboard-height")).toBe("336px")
    host.innerHeight = 461
    host.document.documentElement.clientHeight = 461
    viewport.dispatchEvent(new Event("resize"))
    expect(style.get("--keyboard-height")).toBe("0px")
  })

  it("sees the keyboard on an iPhone, where the window height shrinks with it but the page does not", () => {
    const { viewport, style, host } = phone(797)
    followVisibleHeight(host)
    viewport.height = 461
    host.innerHeight = 461
    viewport.dispatchEvent(new Event("resize"))
    expect(style.get("--keyboard-height")).toBe("336px")
  })

  it("anchors the app to the visible top without fighting the phone's keyboard scroll", () => {
    const { viewport, scrolls, style, host } = phone(956)
    followVisibleHeight(host)
    viewport.height = 548
    viewport.dispatchEvent(new Event("resize"))
    for (const top of [0, 112, 408, 408, 214, 0, -12]) {
      viewport.offsetTop = top
      viewport.dispatchEvent(new Event("scroll"))
      expect(style.get("--visible-top")).toBe(`${Math.max(top, 0)}px`)
      expect(style.get("--visible-height")).toBe("548px")
    }
    expect(scrolls).toEqual([])
  })

  it("leaves a pinch zoom alone: the app keeps its size and the reader keeps their place", () => {
    const { viewport, style, scrolls, host } = phone(844)
    followVisibleHeight(host)
    viewport.scale = 2
    viewport.height = 422
    viewport.offsetTop = 200
    viewport.dispatchEvent(new Event("scroll"))
    viewport.dispatchEvent(new Event("resize"))
    expect(style.get("--visible-height")).toBe("844px")
    expect(style.get("--visible-top")).toBe("0px")
    expect(scrolls).toEqual([])
  })

  it("stops following and hands the height back to the stylesheet", () => {
    const { viewport, style, host } = phone(844)
    const stop = followVisibleHeight(host)
    stop()
    viewport.height = 508
    viewport.dispatchEvent(new Event("resize"))
    expect(style.has("--visible-height")).toBe(false)
    expect(style.has("--visible-top")).toBe(false)
  })

  it("reveals fields inside a scrolling form without scrolling the page or the horizontal panes", () => {
    for (const [tag, attributes, container] of [
      ["input", {}, { className: "sheet-body" }],
      ["input", {}, { className: "gate" }],
      ["input", {}, { slot: "alert-dialog-content" }],
      ["textarea", {}, { className: "sheet-body" }],
      ["div", { contenteditable: "true" }, { className: "sheet-body" }],
    ] as const) {
      const { viewport, reveals, focus, host } = phone(844)
      followVisibleHeight(host)
      const field = focus(tag, attributes)
      const form = document.createElement("div")
      if ("slot" in container) form.dataset.slot = container.slot
      else form.className = container.className
      form.append(field)
      form.getBoundingClientRect = () => new DOMRect(0, 100, 400, 300)
      field.getBoundingClientRect = () => new DOMRect(0, 460, 100, 40)
      viewport.height = 508
      viewport.dispatchEvent(new Event("resize"))
      expect(reveals).toEqual([])
      expect(form.scrollTop).toBe(100)
      field.getBoundingClientRect = () => new DOMRect(0, 60, 100, 40)
      viewport.height = 450
      viewport.dispatchEvent(new Event("resize"))
      expect(form.scrollTop).toBe(60)
    }
  })

  it("keeps setup in place on resize but reveals the submit button above the keyboard", () => {
    const { viewport, focus, host } = phone(844)
    followVisibleHeight(host)
    const gate = document.createElement("main")
    gate.className = "gate"
    const form = document.createElement("form")
    const field = focus("input")
    gate.append(form)
    form.append(field)
    gate.getBoundingClientRect = () => new DOMRect(0, 0, 320, viewport.height)
    form.getBoundingClientRect = () => new DOMRect(16, 16, 288, 438.61)
    field.getBoundingClientRect = () => new DOMRect(16, 172, 288, 36)

    host.document.documentElement.clientHeight = 420
    host.innerHeight = 420
    viewport.height = 420
    host.dispatchEvent(new Event("resize"))
    expect(gate.scrollTop).toBe(0)

    viewport.height = 360
    viewport.dispatchEvent(new Event("resize"))
    expect(gate.scrollTop).toBe(95)
  })

  it("keeps the next field and its focus ring in its own sheet while the keyboard stays open", () => {
    const { viewport, focus, host } = phone(844)
    followVisibleHeight(host)
    viewport.height = 360
    viewport.dispatchEvent(new Event("resize"))
    const sheet = document.createElement("section")
    sheet.className = "sheet-body"
    sheet.style.scrollPaddingBottom = "12px"
    const field = focus("input", {})
    sheet.append(field)
    document.body.append(sheet)
    sheet.getBoundingClientRect = () => new DOMRect(0, 60, 390, 300)
    field.getBoundingClientRect = () => new DOMRect(0, 400, 320, 36)
    host.dispatchEvent(new Event("focusin"))
    sheet.remove()
    expect(sheet.scrollTop).toBe(88)
  })

  it("leaves the scroll alone when the keyboard goes away, the height stays, or no typed field has focus", () => {
    const { viewport, reveals, focus, host } = phone(508)
    followVisibleHeight(host)
    focus("input")
    viewport.height = 844
    viewport.dispatchEvent(new Event("resize"))
    viewport.offsetTop = 40
    viewport.dispatchEvent(new Event("scroll"))
    focus("button")
    viewport.height = 508
    viewport.dispatchEvent(new Event("resize"))
    focus("div", { contenteditable: "false" })
    viewport.height = 400
    viewport.dispatchEvent(new Event("resize"))
    expect(reveals).toEqual([])
  })

  it("does nothing in a browser that does not report the visible area", () => {
    const { host, style } = phone(844)
    followVisibleHeight(Object.assign(host, { visualViewport: undefined }))()
    expect(style.size).toBe(0)
  })
})
