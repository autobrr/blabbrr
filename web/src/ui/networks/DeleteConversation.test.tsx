import { act } from "react"
import { createRoot } from "react-dom/client"
import { expect, it, vi } from "vitest"

import type { Buffer, NetworkStatus } from "@/protocol"
import type * as Kit from "../kit"
import { DeleteConversation } from "./DeleteConversation"

const network: NetworkStatus = { id: 1, name: "North", phase: "ready", muted: false, nick: "birch", revision: 1 }
const room: Buffer = { id: 2, kind: "channel", network: 1, name: "#lounge", closed: false, muted: false, newest: 3, readUpTo: 0, unread: 0, mentions: 0, previews: "on" }
const state = { networks: [network], buffers: [room] }
const services = vi.hoisted(() => {
  const control = { settle: (_error?: Error): void => undefined }
  const session = {
    submitForm: (pending: Promise<void>) => pending,
    deleteConversation: () => new Promise<void>((resolve, reject) => {
      control.settle = (error) => (error ? reject(error) : resolve())
    }),
  }
  const lookups = { deletionSize: () => Promise.resolve({ messages: 3 }) }
  return { control, session, lookups }
})

vi.mock("../kit", async (original) => ({
  ...await original<typeof Kit>(),
  useSession: () => services.session,
  useLookups: () => services.lookups,
  useSessionState: (select: (value: typeof state) => unknown) => select(state),
}))

it("keeps the confirmation and its error while the delete runs, whatever keys are pressed", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  const host = document.createElement("div")
  document.body.append(host)
  const root = createRoot(host)
  const close = vi.fn()
  const shortcut = vi.fn()
  const listen = (event: KeyboardEvent) => {
    if (event.ctrlKey) shortcut()
  }
  const settled = (work: () => void) => act(async () => {
    work()
    await Promise.resolve()
  })
  window.addEventListener("keydown", listen)
  const press = (key: string, ctrlKey = false) => act(() => {
    document.activeElement?.dispatchEvent(new KeyboardEvent("keydown", { key, ctrlKey, bubbles: true }))
  })
  const dialog = () => document.querySelector('[data-panel="delete-conversation"]')
  const confirm = () => [...document.querySelectorAll("button")].find((button) => button.textContent === "Delete" || button.textContent === "Deleting")
  try {
    await settled(() => root.render(<DeleteConversation room={2} onClose={close} />))
    expect(dialog()?.textContent).toContain("with all 3 of its messages")
    await settled(() => confirm()?.click())
    expect(confirm()?.textContent).toBe("Deleting")

    state.buffers = []
    await settled(() => root.render(<DeleteConversation room={2} onClose={close} />))
    expect(dialog()?.textContent).toContain("Delete #lounge and its history?")
    press("k", true)
    press("Escape")
    expect(shortcut).not.toHaveBeenCalled()
    expect(close).not.toHaveBeenCalled()

    state.buffers = [room]
    await settled(() => services.control.settle(new Error("the server refused")))
    expect(dialog()?.querySelector('[role="alert"]')?.textContent).toBe("the server refused")
    expect(close).not.toHaveBeenCalled()
    press("k", true)
    expect(shortcut).toHaveBeenCalledOnce()
  } finally {
    window.removeEventListener("keydown", listen)
    act(() => root.unmount())
    host.remove()
    vi.unstubAllGlobals()
  }
})
