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
const state = { networks: [network], buffers: [] as Buffer[], preferences: { linkPreviews: true, gatherMuted: false, unreadBadges: "all" }, support: { "mention-controls": true, "conversation-reset": false, "conversation-order": false, "conversation-pins": false, "conversation-close": false }, active: 1 }

vi.mock("../kit", async (original) => ({
  ...await original<typeof Kit>(),
  useSession: () => ({ getState: () => state }),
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
    state.preferences.unreadBadges = "all"
    state.preferences.gatherMuted = false
    Object.assign(state.support, { "conversation-reset": false, "conversation-order": false, "conversation-pins": false, "conversation-close": false })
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
          onRemoveNetwork={ignore} onResetOrder={ignore} onManageChats={ignore} onChannelSettings={ignore} onDelete={ignore} onAppearance={ignore} onSettings={ignore}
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

it.each([false, true])("keeps unread emphasis with only mention counts, phone %s", phone => {
  const { host, render } = sidebar(phone)
  const room: Buffer = { id: 2, kind: "channel", network: 1, name: "#chat", closed: false, muted: false, pinned: true, newest: 12, readUpTo: 0, unread: 12, mentions: 0 }
  state.buffers = [room, { ...room, id: 3, name: "#music", mentions: 2 }, { ...room, id: 4, name: "#quiet", muted: true }]
  render()
  expect([...host.querySelectorAll(".room .badge")].map(badge => badge.textContent)).toEqual(["12", "2"])
  expect(host.querySelector(".room .badge + .room-network")?.textContent).toBe("North")
  state.preferences.unreadBadges = "mentions"
  render()
  expect(host.querySelectorAll(".room[data-unread]")).toHaveLength(2)
  expect(host.querySelectorAll(".room .badge")).toHaveLength(1)
  expect(host.querySelector(".room .badge-mention")?.textContent).toBe("2")
  expect(host.querySelector(".room[data-unread]")?.getAttribute("aria-description")).toBe("Unread")
})

it.each([false, true])("puts the options for direct messages beside their heading once the server can sort them, phone %s", (phone) => {
  const { host, render } = sidebar(phone)
  const room: Buffer = { id: 1, kind: "query", network: 1, name: "River", closed: false, muted: false, newest: 0, readUpTo: 0, unread: 0, mentions: 0 }
  const options = () => host.querySelectorAll('[data-group="direct"] button[aria-label="Direct messages options"]').length
  state.buffers = [room]
  render()
  expect(options()).toBe(0)
  state.support = { ...state.support, "conversation-reset": true }
  render()
  expect(options()).toBe(1)
  state.buffers = [{ ...room, pinned: true }]
  render()
  expect(options()).toBe(0)
})

it.each([false, true])("shows an empty list in Edit sidebar only for a conversation that could go there, phone %s", (phone) => {
  const { host, render } = sidebar(phone)
  Object.assign(state.support, { "conversation-order": true, "conversation-pins": true })
  const channel: Buffer = { id: 2, kind: "channel", network: 1, name: "#chat", closed: false, muted: false, pinned: true, newest: 0, readUpTo: 0, unread: 0, mentions: 0 }
  const dm: Buffer = { ...channel, id: 1, kind: "query", name: "River" }
  const pin = "Drop a conversation here to pin it."
  const unpin = "Drop a chat here to unpin it."
  const empty = () => [...host.querySelectorAll(".empty-list p")].map((list) => list.textContent)
  state.buffers = [dm, channel]
  render()
  expect(empty()).toEqual([])
  act(() => host.querySelector<HTMLElement>(".edit-sidebar")?.click())
  expect(empty()).toEqual([unpin])
  state.buffers = [{ ...dm, pinned: false }, { ...channel, pinned: false }]
  render()
  expect(empty()).toEqual([pin])
  state.preferences.gatherMuted = true
  state.networks = [{ ...network, muted: true }]
  state.buffers = [dm, channel]
  render()
  expect(empty()).toEqual(phone ? [unpin] : [])
  state.buffers = [channel]
  render()
  expect(empty()).toEqual([])
  if (phone) {
    act(() => { host.querySelectorAll('[role="tab"]')[1]?.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, button: 0 })) })
    expect(host.querySelector(".overview-list[data-state=active]")?.textContent.match(/No direct messages yet\./g)).toHaveLength(1)
    expect(empty()).toEqual([])
  }
})

it.each([false, true])("keeps the way to manage private chats when every one is pinned, phone %s", (phone) => {
  const { host, render } = sidebar(phone)
  const room: Buffer = { id: 1, kind: "query", network: 1, name: "River", closed: false, muted: false, pinned: true, newest: 0, readUpTo: 0, unread: 0, mentions: 0 }
  const options = () => host.querySelectorAll('[data-group="direct"] button[aria-label="Direct messages options"]').length
  state.support = { ...state.support, "conversation-close": true }
  state.buffers = [room]
  render()
  expect(options()).toBe(1)
  state.buffers = [{ ...room, closed: true }]
  render()
  expect(options()).toBe(0)
})

it("keeps an excluded DM gray and counts network notices on the phone tabs", () => {
  const { host, render } = sidebar(true)
  const room: Buffer = { id: 2, kind: "query", network: 1, name: "River", closed: false, muted: false, newest: 9, readUpTo: 0, unread: 3, mentions: 0, mentionsExcluded: true }
  const badges = () => Object.fromEntries([...host.querySelectorAll('[role="tab"]')].map((tab) => {
    const badge = tab.querySelector(".phone-number")
    return [tab.textContent.replace(/^\d+/, ""), badge && [badge.textContent, badge.hasAttribute("data-personal"), tab.getAttribute("aria-description")]]
  }))
  state.buffers = [room]
  render()
  expect(badges()).toEqual({ Channels: null, DMs: ["3", false, "3 unread"], Mentions: null, History: null })
  expect(host.querySelector(".phone-menu .phone-number")?.hasAttribute("data-personal")).toBe(false)
  state.buffers = [room, { ...room, id: 3, name: "Fern", unread: 1, mentions: 1, mentionsExcluded: false }, { ...room, id: 4, name: "North", kind: "server", mentions: 3, mentionsExcluded: false }]
  render()
  expect(badges()).toEqual({ Channels: null, DMs: ["1", true, "1 unread"], Mentions: ["4", true, "4 unread"], History: null })
  expect(host.querySelector(".phone-menu .phone-number")?.textContent).toBe("4")
})

it("makes only DMs and mentions red on the phone menu and respects the badge setting", () => {
  const { host, render } = sidebar(true)
  const room: Buffer = { id: 2, kind: "channel", network: 1, name: "#chat", closed: false, muted: false, newest: 1200, readUpTo: 0, unread: 1200, mentions: 0 }
  const dm = { ...room, id: 3, name: "River", kind: "query" as const, unread: 3 }
  const count = () => host.querySelector(".phone-menu .phone-number")
  state.buffers = [room, dm]
  render()
  expect(count()?.textContent).toBe("3")
  expect(count()?.hasAttribute("data-personal")).toBe(true)
  state.buffers = [room]
  render()
  expect(count()?.textContent).toBe("999+")
  expect(count()?.hasAttribute("data-personal")).toBe(false)
  state.preferences.unreadBadges = "mentions"
  state.buffers = [room, dm]
  render()
  expect(count()).toBeNull()
  state.buffers = [{ ...room, mentions: 1 }, dm]
  render()
  expect(count()?.textContent).toBe("1")
  expect(count()?.hasAttribute("data-personal")).toBe(true)
})

it.each([false, true])("offers Close beside open private chats only, phone %s", phone => {
  const { host, render } = sidebar(phone)
  const room: Buffer = { id: 2, kind: "query", network: 1, name: "River", closed: false, muted: false, newest: 1, readUpTo: 1, unread: 0, mentions: 0 }
  state.buffers = [room, { ...room, id: 3, name: "Fern", pinned: true }, { ...room, id: 4, name: "Moss", muted: true }, { ...room, id: 1, name: "Gone", closed: true }, { ...room, id: 5, name: "#chat", kind: "channel" }]
  render()
  const labels = [...host.querySelectorAll(".room-close")].map(button => button.getAttribute("aria-label"))
  expect(labels.toSorted()).toEqual(["Fern", "Moss", "River"].map(name => `Close private chat with ${name}`))
  expect(host.querySelector(".room .room-close")).toBeNull()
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
