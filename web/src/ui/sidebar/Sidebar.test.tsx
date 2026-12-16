import { Pin } from "lucide-react"
import { act } from "react"
import { createRoot } from "react-dom/client"
import { renderToStaticMarkup } from "react-dom/server"
import { expect, it, vi } from "vitest"

import type { Buffer, NetworkStatus } from "@/protocol"
import { ActionMenu, ActionMenuButton } from "../kit"
import type * as Kit from "../kit"
import { TooltipProvider } from "../primitives"
import { Sidebar } from "./Sidebar"

const network: NetworkStatus = { id: 1, name: "North", phase: "ready", muted: false, nick: "birch", revision: 1 }
const state = { networks: [network], buffers: [] as Buffer[], preferences: { linkPreviews: true }, active: 1 }

vi.mock("../kit", async (original) => ({
  ...await original<typeof Kit>(),
  useSession: () => ({}),
  useSessionState: (select: (value: typeof state) => unknown) => select(state),
}))

it("leaves the actions of closed menus unbuilt", () => {
  const read = vi.fn(() => "Pin conversation")
  const actions = [[{ get label() { return read() }, icon: Pin, run: vi.fn() }]]
  renderToStaticMarkup(<ActionMenu actions={actions}><button>Room</button></ActionMenu>)
  renderToStaticMarkup(<ActionMenuButton actions={actions} label="Options" />)
  expect(read).not.toHaveBeenCalled()
})

it("updates a room badge without rebuilding other rooms and refreshes controls when a neighbor moves", () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  const host = document.createElement("div")
  const root = createRoot(host)
  const reads = new Set<number>()
  const room = (id: number, unread = 0): Buffer => ({
    id, kind: "channel", network: 1, name: "#chat" + String(id), closed: false, muted: false, newest: unread, readUpTo: 0, unread, mentions: 0,
    get previews() { reads.add(id); return "on" as const },
  })
  const ignore = () => undefined
  const show = () => {
    reads.clear()
    act(() => root.render(
      <TooltipProvider>
        <Sidebar
          onPick={ignore} onLeave={ignore} onJump={ignore} onSearch={ignore} onMentions={ignore}
          onQuiet={ignore} onConversation={ignore} onAddNetwork={ignore} onEditNetwork={ignore}
          onRemoveNetwork={ignore} onChannelSettings={ignore} onBlowfish={ignore} onAppearance={ignore} onSettings={ignore}
        />
      </TooltipProvider>,
    ))
  }
  try {
    state.buffers = Array.from({ length: 100 }, (_, index) => room(index + 1))
    show()
    expect(reads.size).toBe(100)
    state.buffers = state.buffers.with(34, room(35, 5))
    show()
    expect(host.querySelector(".room .badge")?.textContent).toBe("5")
    expect([...reads]).toEqual([35])
    state.buffers = state.buffers.filter((entry) => entry.id !== 35)
    show()
    expect([...reads]).toEqual([34, 36])
  } finally {
    act(() => root.unmount())
    vi.unstubAllGlobals()
  }
})
