import { act } from "react"
import { createRoot } from "react-dom/client"
import { afterEach, expect, it, vi } from "vitest"

import { preset } from "@/protocol"

import { TrackerPicker } from "./TrackerPicker"

const tracker = preset.parse({ id: "sample", name: "Sample", network: "Example", address: "irc.example.test:6697", tls: true })

afterEach(() => {
  vi.unstubAllGlobals()
})

it.each([
  { device: "touch", fine: false },
  { device: "mouse", fine: true },
])("keeps the list closed on $device and only focuses the field with a mouse", ({ fine }) => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  vi.stubGlobal("matchMedia", () => ({ matches: fine, addEventListener() {}, removeEventListener() {} }))
  const host = document.body.appendChild(document.createElement("div"))
  const root = createRoot(host)
  try {
    act(() => root.render(<TrackerPicker trackers={[tracker]} onPick={vi.fn()} />))
    const field = host.querySelector('[role="combobox"]')
    expect(field?.getAttribute("aria-expanded")).toBe("false")
    expect(document.querySelector('[role="listbox"]')).toBeNull()
    expect(document.activeElement === field).toBe(fine)
  } finally {
    act(() => root.unmount())
    host.remove()
  }
})
