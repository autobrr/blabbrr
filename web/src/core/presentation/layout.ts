export const layout = {
  wide: 52,
  split: 40,
  roomy: 68,
  sidebar: 16.5,
  people: 16,
  header: 3.3125,
  time: 3.1,
  nick: 8.5,
  gap: 0.7,
  compactGap: 0.5,
  lineHeight: 1.45,
  message: 0.9375,
  followSlackPx: 48,
  searchDelayMs: 90,
  flashMs: 1800,
  targetOffsetRatio: 0.3,
} as const

export const columns = {
  "--sidebar-width": String(layout.sidebar) + "rem",
  "--people-width": String(layout.people) + "rem",
  "--head-block": String(layout.header) + "rem",
  "--time-width": String(layout.time) + "rem",
  "--nick-width": String(layout.nick) + "rem",
  "--chat-gap": String(layout.gap) + "rem",
  "--compact-gap": String(layout.compactGap) + "rem",
  "--chat-leading": String(layout.lineHeight) + "em",
  "--message-size": String(layout.message) + "rem",
}

export const sections = [
  { id: "chat", title: "Chat" },
  { id: "interface", title: "Interface" },
  { id: "notifications", title: "Notifications" },
  { id: "networks", title: "Networks" },
  { id: "account", title: "Account" },
] as const

export const textSizes = ["small", "default", "large", "larger"] as const
export type TextSize = typeof textSizes[number]
export const textLabels: Record<TextSize, string> = { small: "Small", default: "Default", large: "Large", larger: "Larger" }

export const panels = {
  palette: { width: 36, height: null, drawer: false },
  search: { width: 44, height: 42, drawer: false },
  settings: { width: 44, height: 40, drawer: false },
  setup: { width: 34, height: null, drawer: true },
  channel: { width: 44, height: null, drawer: true },
  "edit-network": { width: 44, height: null, drawer: true },
} as const
