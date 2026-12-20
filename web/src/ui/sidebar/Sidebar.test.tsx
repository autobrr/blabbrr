import { Pin } from "lucide-react"
import { act } from "react"
import { createRoot } from "react-dom/client"
import { renderToStaticMarkup } from "react-dom/server"
import { expect, it, onTestFinished, vi } from "vitest"

import type { Buffer, NetworkStatus } from "@/protocol"
import { ActionMenu, ActionMenuButton } from "../kit"
import type * as Kit from "../kit"
import { TooltipProvider } from "../primitives"
import { PhoneMenu, Sidebar, SidebarProvider } from "./index"

const network: NetworkStatus = { id: 1, name: "North", phase: "ready", muted: false, nick: "birch", revision: 1 }
const state = { networks: [network], buffers: [] as Buffer[], preferences: { linkPreviews: true, gatherMuted: false }, active: 1 }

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

function sidebar(phone = false) {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  const host = document.createElement("div")
  const root = createRoot(host)
  const ignore = () => undefined
  onTestFinished(() => {
    act(() => root.unmount())
    state.networks = [network]
    state.buffers = []
    vi.unstubAllGlobals()
  })
  const render = () => act(() => root.render(
    <TooltipProvider>
      <SidebarProvider>
        <PhoneMenu onOpen={ignore} />
        <Sidebar
          overviewSearch={phone ? () => null : undefined}
          onPick={ignore} onLeave={ignore} onJump={ignore} onSearch={ignore} onMentions={ignore}
          onQuiet={ignore} onConversation={ignore} onAddNetwork={ignore} onEditNetwork={ignore}
          onRemoveNetwork={ignore} onChannelSettings={ignore} onDelete={ignore} onAppearance={ignore} onSettings={ignore}
        />
      </SidebarProvider>
    </TooltipProvider>,
  ))
  return { host, render }
}

it("labels direct chats from a muted network even without the network heading", () => {
  const { host, render } = sidebar(true)
  state.networks = [{ ...network, muted: true }]
  state.buffers = [
    { id: 1, kind: "query", network: 1, name: "River", closed: false, muted: false, newest: 3, readUpTo: 0, unread: 3, mentions: 1 },
  ]
  render()
  expect(host.querySelector(".room[data-muted]")?.textContent).toContain("River")
  expect(host.querySelector(".room .badge, .phone-number, .overview-clear")).toBeNull()
})

it("updates a room badge without rebuilding other rooms and refreshes controls when a neighbor moves", () => {
  const { host, render } = sidebar()
  const reads = new Set<number>()
  const room = (id: number, unread = 0): Buffer => ({
    id, kind: "channel", network: 1, name: "#chat" + String(id), closed: false, muted: false, newest: unread, readUpTo: 0, unread, mentions: 0,
    get previews() { reads.add(id); return "on" as const },
  })
  const show = () => {
    reads.clear()
    render()
  }
  state.buffers = Array.from({ length: 100 }, (_, index) => room(index + 1))
  show()
  expect(reads.size).toBe(100)
  state.buffers = state.buffers.with(34, room(35, 5))
  show()
  expect(host.querySelector(".room .badge")?.textContent).toBe("5")
  expect(host.querySelector(".phone-menu")?.getAttribute("aria-description")).toBe("5 unread in other conversations")
  expect([...reads]).toEqual([35])
  state.buffers = state.buffers.filter((entry) => entry.id !== 35)
  show()
  expect(host.querySelector(".phone-menu")?.hasAttribute("aria-description")).toBe(false)
  expect([...reads]).toEqual([34, 36])
})
