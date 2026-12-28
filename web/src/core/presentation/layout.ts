export const layout = {
  wide: 52,
  split: 40,
  settingsNav: 22.5,
  settingsNavMin: 14,
  settingsNavShare: 38,
  roomy: 68,
  sidebar: 16.5,
  sideInset: 0.6,
  sideGap: 0.75,
  brandSize: 1.6,
  toolText: 0.9375,
  toolPad: 0.2,
  sideRow: 1.75,
  foldWidth: 1.5,
  roomGap: 0.375,
  sideNote: 0.75,
  iconButton: 2.25,
  previewMax: 26,
  previewButton: 1.75,
  previewInset: 0.25,
  gifButton: 2,
  gifTouch: 2.5,
  gifInset: 0.375,
  viewerBand: 4,
  viewerInset: 0.75,
  viewerPad: 0.25,
  viewerGap: 0.5,
  viewerScrim: 0.85,
  mentionWidth: 26,
  mentionHeight: 17.5,
  mentionLimit: 0.38,
  mentionRow: 2.25,
  mentionGap: 0.25,
  people: 16,
  peopleSheet: 20,
  paneWidth: 19,
  paneLimit: 86,
  header: 3.3125,
  welcomeWidth: 34,
  welcomeGap: 0.9,
  bannerPad: 0.4,
  topicMinLines: 3,
  topicMaxLines: 10,
  topicWidth: 32,
  motdWidth: 48,
  topicHeight: 40,
  captionLimit: 0.45,
  time: 3.1,
  nick: 8.5,
  gap: 0.7,
  compactGap: 0.5,
  lineHeight: 1.45,
  message: 0.9375,
  dragSlackPx: 4,
  followSlackPx: 48,
  themeWidth: 24,
  themeHeight: 72,
  themePreviewMs: 110,
  toastMs: 4000,
  sessionNoticeMs: 6000,
  toastOffset: 24,
  toastMobileOffset: 16,
  toastGap: 14,
  toastActionMinWidth: 48,
  jumpMax: 26,
  jumpPercent: 60,
  searchTipMin: 15,
  searchDelayMs: 90,
  searchRefreshMs: 500,
  flashMs: 1800,
  copiedMs: 1400,
  actionSize: 1.9,
  actionOffset: 0.7,
  actionFadeMs: 120,
  actionPress: 0.92,
  targetOffsetRatio: 0.3,
  marginSlideMs: 300,
  marginSlideBounce: 0.22,
} as const

export const marginKeys = [
  { keys: ["↑", "↓"], meaning: "move" },
  { keys: ["Esc"], meaning: "close" },
] as const

type Placement = "Pane" | "Sheet" | "Dock" | "Hidden" | "Absent"

type PanelInputs = {
  readonly wide: boolean
  readonly roomy: boolean
  readonly channels: boolean
  readonly people: boolean
  readonly hasMembers: boolean
}

export function sidePanels({ wide, roomy, channels, people, hasMembers }: PanelInputs) {
  const showChannels: Placement = !wide ? "Pane" : channels ? "Dock" : "Hidden"
  const showPeople: Placement = !hasMembers ? "Absent" : !wide ? "Pane" : !roomy && channels ? "Sheet" : people ? "Dock" : "Hidden"
  const docking = !wide ? null : { channels, people: showPeople === "Dock" || showPeople === "Hidden" ? people : null }
  return { channels: showChannels, people: showPeople, docking }
}

export const groupLabels = {
  sidebar: "Networks and channels",
  muted: "Muted networks",
  pinned: "Pinned",
  direct: "Direct messages",
  following: "Networks",
  networks: "Your networks",
  scope: "Where to search",
  scheme: "Light or dark",
} as const

export const toolLabels = {
  manageDirect: "Manage direct messages",
  channels: "Channels",
  direct: "DMs",
  history: "History",
  markAll: "Mark all as read",
  unread: "Unread",
  emptyDirect: "No direct messages yet.",
  searchMentions: "Search mentions",
  search: "Search history",
  mentions: "Mentions",
  add: "Add a network",
  themes: "Change the theme",
  settings: "Settings",
  bookmarks: "Show bookmarks",
} as const

export const peopleLabels = {
  find: "Find someone",
  failed: "The member list did not load.",
} as const

export const channelLabels = {
  asking: "Asking the server how the channel is set",
  saving: "Saving…",
  remove: "Remove",
  removing: "Removing…",
  lists: "Lists",
} as const

export const networkLabels = {
  none: "No networks yet. Add one and blabbrr connects, signs in and joins its channels.",
  find: "Find it on",
  command: "The command: ",
} as const

export const actionLabels = {
  retry: "Try again",
  failed: "That did not work. Try again.",
} as const

export const roomLabels = {
  server: "Server messages",
} as const

export const messageLabels = {
  latest: "Jump to latest",
  reply: "Reply",
  copy: "Copy message text",
  more: "More message actions",
  link: "Copy message link",
  linked: "Message link copied.",
  copyFailed: "Could not copy the message link.",
  idle: "Copy text",
  copied: "Copied",
} as const

export const sections = [
  { id: "chat", title: "Chat" },
  { id: "appearance", title: "Appearance" },
  { id: "interface", title: "Interface" },
  { id: "notifications", title: "Notifications" },
  { id: "networks", title: "Networks" },
  { id: "uploads", title: "Uploads" },
  { id: "storage", title: "Storage" },
  { id: "account", title: "Account" },
] as const

export const textSizes = ["small", "default", "large", "larger"] as const
export type TextSize = typeof textSizes[number]
export const textLabels: Record<TextSize, string> = { small: "Small", default: "Default", large: "Large", larger: "Larger" }

export const panels = {
  palette: { width: 36, height: null, drawer: false },
  search: { width: 44, height: 42, drawer: false },
  settings: { width: 60, height: 44, drawer: false },
  quiet: { width: 26, height: 24, drawer: false },
  shortcuts: { width: 32, height: 40, drawer: false },
  conversation: { width: 28, height: null, drawer: true },
  operator: { width: 28, height: null, drawer: true },
  setup: { width: 34, height: null, drawer: true },
  channel: { width: 44, height: null, drawer: true },
  chats: { width: 34, height: null, drawer: true },
  "edit-network": { width: 44, height: null, drawer: true },
} as const
