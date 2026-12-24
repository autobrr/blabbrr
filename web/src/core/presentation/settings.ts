import type { Message, NetworkStatus, Preferences, StatusMode } from "@/protocol"

import { optimizedLabel } from "./upload"
import { startOfDay } from "./day"
import { chatFontFor, type ChatFont } from "./chatFont"
import { sections, textLabels, toolLabels, type TextSize } from "./layout"

export type SettingsSection = (typeof sections)[number]["id"]

export function settingsPanel(chosen: SettingsSection | null, split: boolean) {
  const shown = chosen ?? (split ? "chat" : null)
  const view = split ? "split" : shown === null ? "index" : "section"
  const heading = sections.find((section) => section.id === shown)?.title ?? ""
  return { shown, view, heading, title: view === "section" ? heading : toolLabels.settings }
}

const statusLabels: Record<StatusMode, string> = {
  grouped: "Joins and leaves grouped",
  each: "Joins and leaves one by one",
  hidden: "Joins and leaves hidden",
  margin: "Joins and leaves in the margin",
}

const deviceLabels = {
  checking: "Checking this device",
  unsupported: "Not available here",
  blocked: "Blocked in this browser",
  systemBlocked: "Blocked on this device",
  off: "Off on this device",
  on: "On for this device",
}

type Profile = {
  readonly preferences: Preferences
  readonly networks: readonly NetworkStatus[]
  readonly username: string | null
}

type Appearance = {
  readonly theme: string | null
  readonly font: ChatFont["id"]
  readonly size: TextSize
}

function appearanceSummary({ theme, font, size }: Appearance) {
  const chat = font === "theme" ? null : `Chat in ${chatFontFor(font).name}`
  return [theme, chat, `${textLabels[size]} text`].filter((part) => part !== null).join(". ") + "."
}

function networkSummary(networks: readonly NetworkStatus[]) {
  const total = networks.length
  if (total === 0) return "None yet"
  const off = networks.filter((network) => network.phase === "stopped").length
  const named = total === 1 ? "1 network" : `${total} networks`
  return off === 0 ? named : `${named}, ${off} switched off`
}

export function settingsSummaries({ preferences, networks, username }: Profile, look: Appearance, words: number, device: keyof typeof deviceLabels) {
  const pings = words === 0 ? "Pings on your nick" : `Pings on your nick and ${words === 1 ? "1 word" : `${words} words`}`
  return {
    chat: `${statusLabels[preferences.statusMessages]}. ${preferences.linkPreviews ? "Link previews on" : "Plain links"}.`,
    appearance: appearanceSummary(look),
    interface: `Muted networks ${preferences.gatherMuted ? "gathered at the end" : "left in place"}.`,
    notifications: `${pings}. ${deviceLabels[device]}.`,
    networks: networkSummary(networks),
    uploads: preferences.imageMode === "resolution" ? "Original resolution, lossless PNG" : optimizedLabel(preferences),
    storage: "History, retention and channel types",
    account: username === null ? "Your account" : `Signed in as ${username}`,
  } satisfies Record<SettingsSection, string>
}

export const textSetting = {
  title: "Text size",
  hint: "Resize messages, menus and the sidebar.",
}

const firstId = Number.MAX_SAFE_INTEGER - 100

const script: ReadonlyArray<Pick<Message, "kind" | "nick" | "text">> = [
  { kind: "message", nick: "zeph", text: "anyone tried the new build yet?" },
  { kind: "join", nick: "orbitmoth", text: "" },
  { kind: "join", nick: "glintfin", text: "" },
  { kind: "quit", nick: "bitowl", text: "Ping timeout" },
  { kind: "nick", nick: "puff", text: "puff_away" },
  { kind: "message", nick: "orbitmoth", text: "works here, upgraded this morning" },
]

export function statusExample(now: number): Message[] {
  const midnight = startOfDay(now)
  return script.map((line, index) => ({ ...line, id: firstId + index, buffer: 0, ts: Math.max(midnight, now - (script.length - index) * 40_000), self: false, highlight: false }))
}
