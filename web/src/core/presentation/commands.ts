import type { Buffer, NetworkStatus } from "@/protocol"

import { matchScore } from "./match.ts"

export const destinations = ["Room", "SearchFor", "Search", "Mentions", "Modes", "Add", "Themes", "Settings", "Notifications", "Chat", "Interface", "Channels", "People"] as const
export type Destination = typeof destinations[number]
export type Docking = { channels: boolean; people: boolean | null }
export type Action = { target: Exclude<Destination, "Room">; key: string; title: string; shortcut?: string }

export function actions(query: string, channel: boolean, docking: Docking | null): Action[] {
  const wanted = query.trim()
  const items: (Action & { keywords: string })[] = []
  function add(target: Action["target"], key: string, title: string, keywords = "", shortcut?: string) {
    items.push({ target, key, title, keywords, shortcut })
  }
  add("Search", "search", "Search history", "", "F")
  add("Mentions", "mentions", "Show mentions of you")
  if (channel) add("Modes", "modes", "Channel settings", "modes topic key limit bans quiets invite only moderated")
  add("Add", "add", "Add a network", "tracker")
  add("Themes", "appearance", "Change the theme", "appearance colours light dark")
  add("Settings", "settings", "Settings", "preferences options", ",")
  add("Notifications", "notifications", "Notifications and what pings you", "words highlights phone push alerts")
  add("Chat", "status", "Show or hide joins and leaves", "quits status messages")
  add("Interface", "size", "Change the text size", "font bigger smaller larger zoom")
  add("Interface", "muted", "Choose where muted networks go", "gather end hide group")
  add("Interface", "network", "Choose what clicking a network’s name does", "collapse fold server messages")
  add("Interface", "icons", "Show or hide network icons", "favicons website logos names only")
  if (docking !== null) {
    add("Channels", "channels", (docking.channels ? "Hide" : "Show") + " the channel list", "sidebar networks panel")
    if (docking.people !== null) add("People", "people", (docking.people ? "Hide" : "Show") + " the people list", "members nicks users panel")
  }
  const ranked: Action[] = rank(items, wanted, (item) => matchScore(item.title, wanted, [item.keywords]))
  if (wanted) ranked.push({ target: "SearchFor", key: "history", title: 'Search history for "' + wanted + '"' })
  return ranked
}

function rank<T>(items: readonly T[], query: string, score: (item: T) => number): T[] {
  if (!query.trim()) return [...items]
  return items.map((item) => ({ item, score: score(item) })).filter((hit) => hit.score > 0).sort((a, b) => b.score - a.score).map((hit) => hit.item)
}

function urgency(buffer: Buffer) {
  return buffer.muted ? 0 : buffer.mentions > 0 ? 2 : buffer.unread > 0 ? 1 : 0
}

export function placesFor(buffers: readonly Buffer[], networks: readonly NetworkStatus[], active: number | null, query: string) {
  const names = new Map(networks.map((n) => [n.id, n.name]))
  const places = buffers.filter((b) => b.id !== active && !b.closed).map((buffer) => {
    const network = names.get(buffer.network) ?? ""
    const title = buffer.kind === "server" ? network : buffer.name
    return { buffer, network, title, value: "room-" + String(buffer.id) }
  }).sort((a, b) => urgency(b.buffer) - urgency(a.buffer))
  return rank(places, query, (p) => matchScore(p.title, query, [p.network]))
}
