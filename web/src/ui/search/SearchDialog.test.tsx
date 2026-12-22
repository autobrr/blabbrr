import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { act } from "react"
import { createRoot } from "react-dom/client"
import { afterEach, expect, it, vi } from "vitest"

import { buffer, defaultPreferences } from "@/protocol"
import type * as Kit from "../kit"
import { SearchDialog } from "./SearchDialog"

const room = (id: number, name: string) => buffer.parse({ id, network: 1, name, kind: "channel", readUpTo: 0, newest: id, unread: 0, mentions: 0 })
const line = (id: number, text: string) => ({ id, buffer: id, ts: 1000, kind: "message", nick: "fox", text, self: false, highlight: false })
const state = { preferences: defaultPreferences, networks: [], buffers: [room(1, "#chat"), room(2, "#zone")], markingMentions: false }
const services = vi.hoisted(() => ({ session: { getState: (): unknown => null }, lookups: { cleanupStatus: vi.fn(), search: vi.fn() } }))

vi.mock("../kit", async (original) => ({
  ...await original<typeof Kit>(),
  useSession: () => services.session,
  useLookups: () => services.lookups,
  useSessionState: (select: (value: typeof state) => unknown) => select(state),
}))

afterEach(() => { vi.unstubAllGlobals() })

it("drops the results of a conversation as soon as it leaves the list", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  vi.stubGlobal("matchMedia", () => ({ matches: true, addEventListener: vi.fn(), removeEventListener: vi.fn() }))
  Element.prototype.scrollIntoView = vi.fn()
  services.session.getState = () => state
  services.lookups.cleanupStatus.mockReturnValue(new Promise(() => undefined))
  services.lookups.search.mockResolvedValue({
    query: { terms: ["line"], words: [], from: [], in: [], excluded: [] },
    hits: [line(1, "line in chat"), line(2, "line in zone")], empty: false,
  })
  const host = document.body.appendChild(document.createElement("div"))
  const root = createRoot(host)
  const client = new QueryClient()
  const request = { text: "line", scope: "everywhere" } as const
  const render = () => act(async () => {
    root.render(<QueryClientProvider client={client}><SearchDialog request={request} scope={null} onClose={vi.fn()} onJump={vi.fn()} /></QueryClientProvider>)
    await Promise.resolve()
  })
  const found = () => [...document.querySelectorAll(".hit-text")].map(hit => hit.textContent)
  try {
    await render()
    await vi.waitFor(() => expect(found()).toEqual(["line in chat", "line in zone"]))
    state.buffers = state.buffers.slice(0, 1)
    await render()
    expect(found()).toEqual(["line in chat"])
  } finally {
    act(() => root.unmount())
    client.clear()
    host.remove()
  }
})
