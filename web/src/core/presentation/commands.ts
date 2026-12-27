import type { Buffer, NetworkStatus } from "@/protocol"
import { toolLabels } from "./layout.ts"
import { quietTitle } from "./quiet.ts"
import type { SettingsSection } from "./settings"
import type { Wording } from "./wording"

export type Score = (value: string, query: string) => number

export const panelKeys = { jump: "K", search: "F", settings: ",", shortcuts: "/" } as const
export const shortcutsTitle = "Keyboard shortcuts"
export const shortcuts = (apple: boolean) => [
  ["Jump to a conversation or action", panelKeys.jump, true],
  [toolLabels.search, panelKeys.search, true],
  [toolLabels.settings, panelKeys.settings, true],
  [shortcutsTitle, panelKeys.shortcuts, true],
  ["Previous or next conversation", `${apple ? "Option" : "Alt"} ↑ or ↓`, false],
  ["Previous or next unread", `${apple ? "Option" : "Alt"} Shift ↑ or ↓`, false],
  [toolLabels.markAll, "Shift Esc", false],
  ["Go back or forward", apple ? "[ or ]" : "Alt ← or →", apple],
  ["Send a message", "Enter", false],
  ["Start a new line", "Shift Enter", false],
  ["Recall sent text", "↑ or ↓", false],
  ["Choose a message to reply to", apple ? "↑ or ↓" : "Ctrl ↑ or ↓", apple],
  ["Show commands or nicknames", "/ or @", false],
  ["Choose a suggestion", "↑ or ↓ then Enter", false],
  ["Complete a command or nickname", "Tab", false],
  ["Open a focused item’s menu", "Shift F10", false],
  ["Dismiss suggestions, a reply or a dialog", "Esc", false],
] as const
export const jumpTitle = "Jump to a channel or an action"
export const jumpPlaceholder = "Jump to a channel, or type what to do"

export const destinations = ["Room", "SearchFor", "Search", "Mentions", "Bookmarks", "Unread", "MarkAll", "Shortcuts", "Quiet", "Chats", "Modes", "Add", "Themes", "Settings", "Channels", "People"] as const
export type Destination = typeof destinations[number]
export type Docking = { channels: boolean; people: boolean | null }
type Command = Exclude<Destination, "Room" | "Settings">
export type Action = {
  key: ReturnType<typeof entries>[number]["action"]["key"] | "history"
  title: string
  shortcut?: string
} & ({ target: Command } | { target: "Settings"; section: SettingsSection | null })

function entry<K extends string>(target: Command, key: K, title: string, terms: string, shortcut?: string) {
  return { terms, action: { target, key, title, shortcut } }
}

function settings<K extends string>(section: SettingsSection | null, key: K, title: string, terms: string, shortcut?: string) {
  return { terms, action: { target: "Settings" as const, section, key, title, shortcut } }
}

function toggle<K extends "channels" | "people">(target: "Channels" | "People", key: K, shown: boolean, label: string, terms: string) {
  const title = (shown ? "Hide" : "Show") + " the " + label
  return entry(target, key, title, title.toLowerCase() + " " + terms)
}

function entries(channel: boolean, docking: Docking | null, unread: boolean, wording: Wording, canManage: boolean) {
  return [
    entry("Search", "search", toolLabels.search, "search history", panelKeys.search),
    entry("Mentions", "mentions", "Show mentions of you", "mentions of you"),
    entry("Unread", "unread", "Next unread conversation", "next unread conversation activity"),
    unread ? entry("MarkAll", "markall", toolLabels.markAll, "mark all as read") : null,
    entry("Bookmarks", "bookmarks", toolLabels.bookmarks, "bookmarks saved messages"),
    entry("Quiet", "quiet", quietTitle, "do not disturb dnd pause resume alerts notifications"),
    canManage ? entry("Chats", "chats", toolLabels.manageDirect, "manage direct messages dms private chats close") : null,
    entry("Shortcuts", "shortcuts", shortcutsTitle, "keyboard shortcuts keys help", panelKeys.shortcuts),
    channel ? entry("Modes", "modes", "Channel settings", "channel settings modes topic key limit bans quiets invite only moderated") : null,
    entry("Add", "add", toolLabels.add, wording.add),
    entry("Themes", "appearance", toolLabels.themes, "theme colours light dark"),
    settings(null, "settings", toolLabels.settings, "settings preferences options", panelKeys.settings),
    settings("notifications", "notifications", "Notifications and what pings you", "notifications what pings you words highlights phone push alerts"),
    settings("networks", "networks", "Manage networks", "networks servers connect disconnect edit remove"),
    settings("uploads", "uploads", "Change upload settings", "uploads images photos files format quality resolution destinations"),
    settings("storage", "storage", "Manage message history", "storage retention history limits cleanup announce channels disk usage"),
    settings("account", "account", "Your account", "account change password sign out log out logout user"),
    settings("chat", "status", "Show or hide joins and leaves", "joins leaves quits status messages hide"),
    settings("appearance", "size", "Change the text size", "text size bigger smaller larger zoom"),
    settings("appearance", "font", "Change the chat font", "appearance chat font typeface monospace"),
    settings("interface", "muted", "Choose where muted networks go", "muted networks gather end hide group"),
    settings("interface", "network", "Choose what clicking a network’s name does", "network name click collapse fold server messages"),
    settings("interface", "icons", "Show or hide network icons", "network icons favicons website logos names only"),
    settings("interface", "badges", "Choose which unread badges to show", "unread badges counts mentions only"),
    docking ? toggle("Channels", "channels", docking.channels, "channel list", "sidebar networks panel") : null,
    docking && docking.people !== null ? toggle("People", "people", docking.people, "people list", "members nicks users panel") : null,
  ].filter((item) => item !== null)
}

export function actions(score: Score, query: string, channel: boolean, docking: Docking | null, unread: boolean, wording: Wording, canManage = false): Action[] {
  const wanted = query.trim()
  const items = entries(channel, docking, unread, wording, canManage)
  const ranked: Action[] = rank(items, wanted, (item) => score(item.terms, wanted)).map(item => item.action)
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

export function placesFor(score: Score, buffers: readonly Buffer[], networks: readonly NetworkStatus[], active: number | null, query: string) {
  const names = new Map(networks.map((n) => [n.id, n.name]))
  const places = buffers.filter((b) => b.id !== active && (!b.closed || (b.kind === "query" && query.trim() !== ""))).map((buffer) => {
    const network = names.get(buffer.network) ?? ""
    const title = buffer.kind === "server" ? network : buffer.name
    return { buffer, network, title, value: "goto-" + String(buffer.id) }
  }).sort((a, b) => urgency(b.buffer) - urgency(a.buffer))
  return rank(places, query, (p) => score(p.buffer.name + " " + p.network + " " + String(p.buffer.id), query))
}
