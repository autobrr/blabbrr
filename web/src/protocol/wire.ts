import { z } from "zod"

import { destinationList, secretState } from "./destinations.ts"
import { known, recognized, strict } from "./values.ts"

export const messageKinds = ["message", "action", "notice", "join", "part", "quit", "kick", "nick", "topic", "mode", "error"] as const
export const networkPhases = ["connecting", "authenticating", "joining", "ready", "waiting", "stopped"] as const
export const replyCertainties = ["explicit", "tagged", "quoted", "addressed"] as const
export const roles = ["owner", "admin", "op", "halfop", "voice"] as const
export const statusModes = ["grouped", "each", "hidden", "margin"] as const

const id = z.number().int().nonnegative()

export const notification = z.object({ title: z.string(), body: z.string(), buffer: id, message: id })
export type ChatNotification = z.infer<typeof notification>

const reply = z.object({
  unavailable: z.boolean().optional(),
  to: id,
  nick: z.string(),
  snippet: z.string(),
  certainty: known(replyCertainties, "addressed"),
  body: z.string().optional(),
})

const role = known(roles, undefined)

const colour = z.string().regex(/^#[0-9a-f]{6}$/i)

export const span = z.object({
  text: z.string(),
  fg: colour.optional(),
  bg: colour.optional(),
  bold: z.boolean().optional(),
  italic: z.boolean().optional(),
  underline: z.boolean().optional(),
  strike: z.boolean().optional(),
  mono: z.boolean().optional(),
  reverse: z.boolean().optional(),
})

export const message = z.object({
  id,
  buffer: id,
  ts: z.number(),
  kind: known(messageKinds, "notice"),
  nick: z.string(),
  text: z.string(),
  self: z.boolean().default(false),
  highlight: z.boolean().default(false),
  bookmarked: z.boolean().optional(),
  clientTag: z.string().optional(),
  reply: reply.optional(),
  audienceUnknown: z.boolean().optional(),
  style: z.array(span).optional().catch(undefined),
  role: role.optional(),
  via: z.string().optional(),
})

export const topic = z.object({
  text: z.string(),
  style: z.array(span).optional().catch(undefined),
  by: z.string().optional(),
  at: z.number().optional(),
})

export const buffer = z.object({
  id,
  network: id,
  name: z.string(),
  kind: strict(z.enum(["server", "channel", "query"])),
  muted: z.boolean().default(false),
  closed: z.boolean().default(false),
  readUpTo: id,
  mentionsUpTo: id.optional(),
  readMentions: z.array(id).optional(),
  readVersion: id.optional(),
  stateVersion: id.optional(),
  historyVersion: id.optional(),
  historyAdded: id.optional(),
  expiredThrough: id.optional(),
  removedThrough: id.optional(),
  mentionsExcluded: z.boolean().optional(),
  mentionsVersion: id.optional(),
  pinned: z.boolean().optional(),
  mutedUntil: id.optional(),
  position: id.optional(),
  newest: id,
  newestAt: z.number().optional().catch(undefined),
  unread: z.number().int(),
  mentions: z.number().int(),
  topic: topic.optional().catch(undefined),
  previews: known(["on", "off"], "unknown").optional(),
})
export const listedBuffer = recognized(buffer)

const buffers = z.array(listedBuffer).transform(rooms => rooms.filter(room => room !== null))

const fingerprint = z.string().regex(/^[a-f0-9]{64}$/)

export const certificateRefusal = z.object({ untrusted: fingerprint })

export class UntrustedCertificate extends Error {
  readonly fingerprint: string

  constructor(fingerprint: string) {
    super("The TLS certificate is not trusted.")
    this.fingerprint = fingerprint
  }
}

export const networkStatus = z.object({
  id,
  name: z.string(),
  phase: known(networkPhases, "waiting"),
  connection: z.string().optional(),
  operator: z.boolean().optional(),
  nick: z.string(),
  detail: z.string().optional(),
  untrusted: fingerprint.optional(),
  muted: z.boolean().default(false),
  ignored: z.array(z.string()).optional(),
  icon: z.string().optional(),
  iconTone: known(["dark", "light"], undefined).optional(),
  revision: z.number().int(),
})

export const networkMute = z.object({ network: networkStatus, buffers })

export const autobrrRevocation = z.object({
  code: strict(z.literal("autobrr_revoke")),
  network: z.string().min(1),
  revision: z.string().regex(/^[A-F0-9]{32}$/),
})

export type AutobrrPrompt =
  | { readonly kind: "save" | "leave"; readonly network: string; readonly busy: boolean }
  | { readonly kind: "revoked"; readonly network: string }

export const networkSettings = z.object({
  pins: z.array(fingerprint).optional(),
  untrusted: fingerprint.optional(),
  onConnect: z.object({
    revision: z.string(), enabled: z.boolean(), saveOperator: z.boolean(), operator: secretState,
    rows: z.array(z.object({ id: z.string(), template: z.string().optional(), state: secretState })),
    secrets: z.record(z.string(), secretState),
  }).optional(),
  id,
  name: z.string(),
  address: z.string(),
  tls: z.boolean(),
  nick: z.string(),
  account: z.string(),
  hasAccountPassword: z.boolean(),
  hasServerPassword: z.boolean(),
  accountPasswordState: secretState.optional(),
  serverPasswordState: secretState.optional(),
  inviteRevision: z.string().optional(),
  inviteCommands: z
    .array(z.string())
    .nullish()
    .transform((commands) => commands ?? []),
  invites: z.array(z.object({ id: z.string(), template: z.string().optional(), once: z.boolean().optional(), state: secretState })).optional(),
  inviteSecrets: z
    .array(z.object({ name: z.string(), state: secretState, usedBy: z.array(z.string()).nullish().transform((ids) => ids ?? []) }))
    .nullish()
    .transform((secrets) => secrets ?? []),
  connected: z.boolean(),
  website: z.string().catch(""),
  guessedWebsite: z.string().catch(""),
})

export const networkRemoved = z.object({ id })
export const bufferRemoved = z.object({ id, network: id })
export const deletionSize = z.object({ messages: id })

export const bufferOrder = z.object({ buffers: z.array(id), pinned: z.boolean() })
export const networkOrder = z.object({ networks: z.array(id) })
export const conversationOrder = z.object({
  pinned: z.array(id), channels: z.array(id), direct: z.array(id),
  states: z.array(z.object({ id, stateVersion: id })).optional(),
})
export const closedChats = z.object({ chats: z.array(z.object({ id, outcome: known(["closed", "changed", "invalid", "failed"], "failed") })) })

export const sojuNetwork = z.object({
  id: z.string().optional(), direct: z.boolean().optional(), name: z.string().min(1), host: z.string(), nick: z.string(), state: z.string(), added: z.boolean(),
  network: id.optional(), history: known(["available", "offline"], undefined).optional(),
})
export const sojuJob = z.object({
  network: id, state: known(["waiting", "fetching", "adding", "done", "failed", "unavailable"], "unknown"),
  reason: z.string().optional(), chats: z.number(), chatsFetched: z.number(),
  fetched: z.number(), added: z.number(), present: z.number(), partial: z.boolean().optional(),
})
const sojuRoom = z.object({
  name: z.string(), state: known(["joined", "parted", "disconnected", "history", "unknown"], "unknown"),
  detached: z.boolean(), hidden: z.boolean(), join: z.boolean(),
})

export const sojuMove = z.object({
  network: id, state: known(["waiting", "checking", "pausing", "fetching", "connecting", "returning", "moved", "failed"], "unknown"),
  reason: z.string().optional(), untrusted: z.string().optional(), paused: z.boolean().optional(), refusedResume: z.boolean().optional(), fetched: z.number().optional(),
  channels: z.array(z.object({ name: z.string(), reason: z.string().optional(), needs: known(["invite", "key"], undefined).optional() })),
})

export const movePlan = z.object({
  network: id, name: z.string(), address: z.string(), tls: z.boolean(), nick: z.string(), username: z.string(), realname: z.string(),
  login: known(["password", "certificate", "none"], undefined).optional(), account: z.string().optional(),
  paused: z.boolean(), history: known(["available", "offline", "memory"], undefined).optional(), complete: z.boolean(), templates: z.array(z.string()).default([]),
  channels: z.array(sojuRoom.extend({ inviteOnly: z.boolean(), key: known(["none", "known", "unknown"], "unknown"), checked: z.boolean() })),
})

export const sojuOffer = movePlan.extend({ soju: z.string(), state: z.string(), direct: z.boolean().optional(), through: z.string().optional() })

export const sojuReview = z.object({
  token: z.string().min(1), name: z.string(), address: z.string(), tls: z.boolean(),
  nick: z.string(), username: z.string(), realname: z.string(),
  complete: z.boolean(), templates: z.array(z.string()).default([]),
  targets: z.array(z.object({ id, name: z.string(), channels: z.array(sojuRoom) })).min(1),
})

export const sojuNetworks = z.object({ networks: z.array(sojuNetwork) })
export const sojuPreview = z.object({ networks: z.array(sojuOffer) })
export const sojuSetup = z.object({ moves: z.array(sojuMove) })
export const sojuImport = z.object({ networks: z.array(networkStatus) })

export const readState = z.object({ buffer: id, readUpTo: id, mentionsUpTo: id.optional(), readMentions: z.array(id).optional(), readVersion: id.optional(), unread: z.number().int(), mentions: z.number().int() })

export const networkClicks = ["messages", "fold"] as const

export const defaultPreferences = {
  revision: 0,
  imageMode: "optimized",
  imageFormat: "webp",
  imageQuality: 85,
  imageEdge: 2048,
  statusMessages: "grouped",
  networkClick: "messages",
  networkIcons: true,
  unreadBadges: "all",
  gatherMuted: true,
  emoticons: true,
  emojiTone: 0,
  linkPreviews: false,
  gifPlayback: "automatic",
  alertTiming: "away",
  neverPreview: [],
} as const

const sharedAppearance = z.object({
  theme: z.string().optional().catch(undefined),
  mode: z.string().optional().catch(undefined),
  font: z.string().optional().catch(undefined),
  size: z.string().optional().catch(undefined),
  variations: z.record(z.string(), z.string()).optional().catch(undefined),
})

export const preferences = z.object({
  doNotDisturbUntil: z.number().int().min(-1).optional().catch(undefined),
  revision: z.number().int().nonnegative().catch(0),
  imageMode: known(["optimized", "resolution"], defaultPreferences.imageMode),
  imageFormat: known(["webp", "jpeg", "png"], defaultPreferences.imageFormat),
  imageQuality: known([70, 85, 95], defaultPreferences.imageQuality),
  imageEdge: known([1024, 2048, 4096], defaultPreferences.imageEdge),
  statusMessages: known(statusModes, defaultPreferences.statusMessages),
  networkClick: known(networkClicks, defaultPreferences.networkClick),
  networkIcons: z.boolean().catch(defaultPreferences.networkIcons),
  unreadBadges: known(["all", "mentions"], defaultPreferences.unreadBadges),
  emojiTone: known([0, 1, 2, 3, 4, 5], defaultPreferences.emojiTone),
  emoticons: z.boolean().catch(false),
  gatherMuted: z.boolean().catch(defaultPreferences.gatherMuted),
  linkPreviews: z.boolean().catch(defaultPreferences.linkPreviews),
  gifPlayback: known(["automatic", "hover-or-tap"], defaultPreferences.gifPlayback),
  alertTiming: known(["away", "always"], defaultPreferences.alertTiming),
  neverPreview: z.array(z.string()).readonly().catch(defaultPreferences.neverPreview),
  appearance: sharedAppearance.optional().catch(undefined),
})

export const linkPreview = z.object({
  link: z.string(),
  site: z.string(),
  kind: strict(z.enum(["page", "image"])),
  name: z.string().optional(),
  title: z.string().optional(),
  description: z.string().optional(),
  picture: z
    .object({
      token: z.string().min(1),
      animated: z.boolean().catch(false),
      width: z.number().int().positive(),
      height: z.number().int().positive(),
      type: z.string().min(1).optional().catch(undefined),
      bytes: z.number().int().positive().optional().catch(undefined),
      sideways: z.boolean().catch(false),
    })
    .transform(({ sideways, ...picture }) => sideways ? { ...picture, width: picture.height, height: picture.width } : picture)
    .optional()
    .catch(undefined),
})
export const linkCard = recognized(linkPreview)

export const uploadDestinations = destinationList.nullable().catch(null)

export const snapshot = z.object({
  features: z.array(z.string()).optional(),
  uploads: uploadDestinations.optional(),
  bookmarks: z.array(id).optional(),
  sojuJobs: z.array(sojuJob).optional(),
  sojuMoves: z.array(sojuMove).optional(),
  networks: z.array(networkStatus),
  buffers,
  head: id,
  preferences: preferences.catch(defaultPreferences),
  order: conversationOrder.optional(),
  connection: z.string().optional(),
})

export const page = z.object({
  nicks: z.array(z.string()).optional(),
  messages: z.array(message),
  hasOlder: z.boolean(),
  hasNewer: z.boolean(),
  olderTs: z.number().optional(),
  head: id,
})

export const searchQuery = z.object({
  terms: z.array(z.string()),
  words: z.array(z.string()).default([]),
  excluded: z.array(z.string()).default([]),
  from: z.array(z.string()).default([]),
  in: z.array(z.string()).default([]),
  after: z.number().optional(),
  before: z.number().optional(),
  hasLink: z.boolean().default(false),
  bookmarked: z.boolean().optional(),
  mentions: z.boolean().default(false),
})

export const searchResult = z.object({
  query: searchQuery,
  hits: z.array(message),
  next: z.number().int().positive().optional(),
  empty: z.boolean(),
})

export const sendResult = z.object({ messages: z.array(message), partial: z.boolean(), opened: id.optional(), note: z.string().optional().catch(undefined) })
export const replyPlan = z.object({ prefix: z.string(), quoted: z.boolean() })
export const member = z.object({
  nick: z.string().min(1),
  role: role.optional(),
  host: z.string().optional().catch(undefined),
  account: z.string().optional().catch(undefined),
})
export const moderationKinds = [
  "kick",
  "ban",
  "unban",
  "quiet",
  "unquiet",
  "op",
  "deop",
  "voice",
  "devoice",
  "topic",
  "invite",
  "moderated",
  "inviteOnly",
  "topicLock",
  "key",
  "limit",
  "unexempt",
  "uninvex",
] as const
export type ModerationKind = (typeof moderationKinds)[number]
const isModerationKind = (kind: string): kind is ModerationKind => (moderationKinds as readonly string[]).includes(kind)
const may = z
  .array(z.string())
  .catch([])
  .default([])
  .transform((kinds) => kinds.filter(isModerationKind))
export type AccountMasks = { readonly ban: string | undefined; readonly quiet: string | undefined }
const byAccount = z
  .record(z.string(), z.string())
  .nullish()
  .catch(undefined)
  .transform((masks): AccountMasks => ({ ban: masks?.ban, quiet: masks?.quiet }))
export const members = z.object({ members: z.array(member), may, byAccount })
export const listNames = ["bans", "quiets", "exemptions", "invexes"] as const
export type ListName = (typeof listNames)[number]
const isListName = (name: string): name is ListName => (listNames as readonly string[]).includes(name)
const listEntry = z.object({ mask: z.string(), by: z.string().optional().catch(undefined), at: z.string().optional().catch(undefined) })
const channelList = z.object({ name: z.string(), entries: z.array(listEntry).catch([]), note: z.string().optional().catch(undefined) })
export const channelSettings = z.object({
  settings: z.object({
    moderated: z.boolean().catch(false),
    inviteOnly: z.boolean().catch(false),
    topicLock: z.boolean().catch(false),
    key: z.string().optional().catch(undefined),
    limit: z.number().int().positive().optional().catch(undefined),
    lists: z
      .array(channelList)
      .catch([])
      .transform((lists) => lists.flatMap((list) => (isListName(list.name) ? [{ ...list, name: list.name }] : []))),
    note: z.string().optional().catch(undefined),
  }),
  may,
})
export const moderated = z.object({ confirmed: z.boolean(), note: z.string().optional().catch(undefined) })
export const membersChanged = z.object({ buffer: id, added: z.string().optional(), removed: z.string().optional(), member: member.optional().catch(undefined) })
export const messagesRevised = z.object({ buffer: id, messages: z.array(message) })
export const mentionWords = z.object({ words: z.array(z.string()) })
export const mentionPreview = z.object({
  scanned: z.number().int().nonnegative(),
  count: z.number().int().nonnegative(),
  hits: z.array(z.object({ message, before: z.string(), match: z.string(), after: z.string() })),
})
const signInPolicy = {
  mode: known(["setup", "password", "both", "oidc", "none"], "unknown").optional(),
  oidc: z.boolean().optional(),
  oidcAvailable: z.boolean().optional(),
  autoRedirect: z.boolean().optional(),
}
const localHosting = strict(z.discriminatedUnion("status", [
  z.object({ status: z.literal("enabled"), limit: z.number().int().positive(), configuration: z.string().min(1).optional(), readBase: z.union([z.literal("chat"), z.string().regex(/^https?:\/\/[^/]+\//i)]) }),
  z.object({ status: z.enum(["disabled", "unavailable", "full", "unknown"]), limit: z.literal(0), readBase: z.string().optional() }),
]))
export const account = z.object({
  ...signInPolicy,
  method: known(["password", "oidc"], "unknown").optional(),
  userId: z.string().min(1).optional().catch(undefined),
  username: z.string().min(1),
  uploadLimit: z.number().int().nonnegative().catch(0),
  localHosting: localHosting.optional().catch({ status: "unknown", limit: 0 }),
})
export const uploaded = z.object({ url: z.string().min(1), name: z.string().min(1), size: z.number().int().positive() })
export const setupState = z.object({ setupRequired: z.boolean(), minimumClientVersion: z.string().optional(), ...signInPolicy })
export const serverVersion = z.object({ version: z.string(), minimumClientVersion: z.string(), features: z.array(z.string()) })
export const resetNotice = z.object({ head: id })

const presetField = z.object({
  name: z.string(),
  label: z.string(),
  help: z.string().optional(),
  default: z.string().optional(),
  secret: z.boolean().default(false),
  required: z.boolean().default(false),
  fill: z.array(z.string()).default([]),
})

export const preset = z.object({
  id: z.string(),
  name: z.string(),
  network: z.string(),
  address: z.string(),
  tls: z.boolean(),
  fields: z
    .array(presetField)
    .nullish()
    .transform((fields) => fields ?? []),
  announce: z
    .array(z.string())
    .nullish()
    .transform((names) => names ?? []),
  bots: z
    .array(z.string())
    .nullish()
    .transform((names) => names ?? []),
  chat: z
    .array(z.string())
    .nullish()
    .transform((names) => names ?? []),
  checked: z.string().optional(),
  keyPage: z.string().optional(),
})

export const presetCatalog = z.object({ source: z.string(), presets: z.array(preset), custom: preset })
export const pushKey = z.object({
  publicKey: z.string().min(1),
  session: z.string().min(1).optional(),
  recordSize: z.number().int().positive().optional(),
})
export type PushKey = z.infer<typeof pushKey>
export const openRequest = z.object({ type: strict(z.literal("snug-open")), buffer: id.positive(), message: id.positive(), receipt: z.string().optional() })

export type MessageId = number
export type BufferId = number
export type Message = z.infer<typeof message>
export type MessageKind = Message["kind"]
export type Reply = z.infer<typeof reply>
export type Span = z.infer<typeof span>
export type Role = (typeof roles)[number]
export type Member = z.infer<typeof member>
export type MemberList = z.infer<typeof members>
export type MembersChanged = z.infer<typeof membersChanged>
export type Moderated = z.infer<typeof moderated>
export type ChannelSettings = z.infer<typeof channelSettings>
export type ChannelList = ChannelSettings["settings"]["lists"][number]
export type ListEntry = ChannelList["entries"][number]
export type Moderation = {
  readonly kind: ModerationKind
  readonly nick?: string
  readonly mask?: string
  readonly reach?: "nick" | "host" | "account"
  readonly kick?: boolean
  readonly on?: boolean
  readonly reason?: string
  readonly text?: string
}
export type MentionPreview = z.infer<typeof mentionPreview>
export type MentionHit = MentionPreview["hits"][number]
export type Buffer = z.infer<typeof buffer> & { readonly place?: number }
export type ConversationOrder = z.infer<typeof conversationOrder>
export type ClosedChats = z.infer<typeof closedChats>["chats"]
export type ChatState = {
  readonly id: BufferId
  readonly newest: MessageId
  readonly historyVersion: number
  readonly readUpTo: MessageId
  readonly readVersion: number
  readonly unread: number
  readonly mentions: number
  readonly pinned: boolean
  readonly stateVersion: number
}

export type ConversationList = "pinned" | "channels" | "direct"

export type ConversationMove = {
  readonly from: ConversationList
  readonly to: ConversationList
  readonly view: "mixed" | "channels" | "direct" | "network"
  readonly network?: NetworkId
  readonly visible?: readonly BufferId[]
  readonly before?: BufferId
  readonly after?: BufferId
  readonly edge?: "start" | "end"
}

export type PinChange = ConversationMove | (Pick<ConversationMove, "from" | "to"> & { readonly restore: true })
export type Topic = z.infer<typeof topic>
export type NetworkStatus = z.infer<typeof networkStatus>
export type NetworkMute = z.infer<typeof networkMute>
export type NetworkPhase = NetworkStatus["phase"]
export type NetworkId = number
export type ConnectChange = {
  revision: string
  enabled: boolean
  saveOperator: boolean
  secrets: Record<string, string>
  operatorPassword?: string
  destination?: { address: string; tls: boolean; account: string; nick: string }
  rows: { id?: string; text?: string }[]
}

export type NetworkSettings = z.infer<typeof networkSettings>
export type SojuReview = z.infer<typeof sojuReview>
export type SojuNetwork = z.infer<typeof sojuNetwork>
export type SojuJob = z.infer<typeof sojuJob>
export type SojuMove = z.infer<typeof sojuMove>
export type MovePlan = z.infer<typeof movePlan>
export type SojuOffer = z.infer<typeof sojuOffer>
export type ReadState = z.infer<typeof readState>
export type Snapshot = z.infer<typeof snapshot>
export type Preferences = z.infer<typeof preferences>
export type StatusMode = Preferences["statusMessages"]
export type NetworkClick = Preferences["networkClick"]
export type LinkPreview = z.infer<typeof linkPreview>
export type PreviewChoice = Exclude<Buffer["previews"], "unknown">
export type SharedAppearance = z.infer<typeof sharedAppearance>
export type PreferencesChange = { readonly [Key in Exclude<keyof Preferences, "revision" | "appearance">]?: Preferences[Key] }
export type Page = z.infer<typeof page>
export type PageCursor = { latest: true } | { around: MessageId; unread?: boolean } | { before: MessageId } | { after: MessageId }
export type SearchQuery = z.infer<typeof searchQuery>
export type SearchResult = z.infer<typeof searchResult>
export type SendResult = z.infer<typeof sendResult>
export type ReplyPlan = z.infer<typeof replyPlan>
export type Preset = z.infer<typeof preset>
export type PresetField = z.infer<typeof presetField>
export type PresetCatalog = z.infer<typeof presetCatalog>
export type Account = z.infer<typeof account>
export type Uploaded = z.infer<typeof uploaded>
export type ImageMode = Preferences["imageMode"] | "original"
export type OptimizedImage = Pick<Preferences, "imageFormat" | "imageQuality" | "imageEdge">
export type UploadPrompt =
  | { readonly id: number; readonly kind: "image"; readonly name: string; readonly optimized: OptimizedImage }
  | { readonly id: number; readonly kind: "format"; readonly name: string; readonly reason: "transparent" | "unavailable"; readonly requested: OptimizedImage["imageFormat"]; readonly alternative: OptimizedImage["imageFormat"] }
  | { readonly id: number; readonly kind: "route"; readonly choices: { name: string; detail: string; address?: string; selected?: string }[]; readonly missing: boolean }
  | { readonly id: number; readonly kind: "external"; readonly service: string; readonly name: string; readonly uploadBase: string; readonly readBase: string; readonly browser: boolean }
  | { readonly id: number; readonly kind: "destination"; readonly chatServer: string; readonly publicBase: string | null }
  | { readonly id: number; readonly kind: "original"; readonly name: string; readonly failed?: boolean }
export type UploadProgress = { readonly attempt: number; readonly failure: "prepare" | "unconfirmed" | "publicUrlMismatch"; readonly name: string } | { readonly name: string; readonly index: number; readonly total: number; readonly prompt?: UploadPrompt }
export type Attachment = { readonly name: string; readonly size: number; readonly file: unknown; readonly type?: string; readonly cleaned?: `image/${Preferences["imageFormat"]}`; readonly header?: readonly number[]; readonly release?: () => void }
export type SetupState = z.infer<typeof setupState>
export type ServerVersion = z.infer<typeof serverVersion>
export const quoteModes = ["auto", "always", "never"] as const
export type QuoteMode = (typeof quoteModes)[number]

export function sojuJobActive({ state }: SojuJob): boolean {
  return state === "waiting" || state === "fetching" || state === "adding"
}

export function sojuMoveActive({ state }: SojuMove): boolean {
  return state !== "moved" && state !== "failed" && state !== "unknown"
}

export function isConversational(kind: MessageKind): boolean {
  return kind === "message" || kind === "action" || kind === "notice"
}

export function unreadMentions({ readUpTo, mentionsUpTo = 0, readMentions = [] }: Pick<Buffer, "readUpTo" | "mentionsUpTo" | "readMentions">) {
  return (id: MessageId) => id > readUpTo && id > mentionsUpTo && !readMentions.includes(id)
}

const retention = z.object({ days: id, count: id, includeEarlier: z.boolean() })
const channelType = strict(z.enum(["auto", "chat", "announce"]))
const eventKind = strict(z.enum(["join", "part", "quit", "nick", "mode", "topic", "kick"]))
const eventRule = z.partialRecord(eventKind, strict(z.enum(["save", "skip"])))
const loggingReport = z.object({
  revision: id,
  all: eventRule,
  networks: z.record(z.string(), eventRule),
  rooms: z.record(z.string(), eventRule),
})
export type EventKind = z.infer<typeof eventKind>
export type EventRule = z.infer<typeof eventRule>
export type LoggingReport = z.infer<typeof loggingReport>
export type LoggingChange = { revision: number; rule: EventRule; buffer?: BufferId; network?: NetworkId }

export type CleanupRequest = Omit<LoggingChange, "rule"> & { kinds: EventKind[]; includeEarlier: boolean }
export type CleanupCommand = { confirmation: string } | { stop: string }

export const cleanupPreview = z.object({
  confirmation: z.string(),
  total: id,
  byKind: z.partialRecord(eventKind, z.object({ removing: id, protected: id })),
})
export type CleanupPreview = z.infer<typeof cleanupPreview>

export const cleanupStatus = z.object({
  id: z.string(),
  state: strict(z.enum(["", "running", "stopping", "stopped", "failed", "stale", "done"])),
  total: id, removed: id,
})
export type CleanupStatus = z.infer<typeof cleanupStatus>

export const storageReport = z.object({
  logging: loggingReport.optional(),
  cleanup: cleanupStatus.optional(),
  revision: id,
  default: retention,
  databaseBytes: id,
  reusableBytes: id,
  ingestion: z.object({
    failures: id, interruptions: id, queued: id, longestWriteMs: id, longestWaitMs: id,
  }).optional(),
  capacity: z.object({
    limits: z.object({ storage: id, uploads: id, reserve: id }),
    files: id, database: id, free: id.nullable(), pending: id,
    growth: z.object({ hours: id, bytes: id, remainingHours: id.optional() }).optional(),
  }).optional(),
  pressure: strict(z.enum(["low", "full", "ok", "unknown", "unavailable"])).optional(),
  walBytes: id,
  pendingWalPages: id.optional(),
  fileBytes: id,
  expired: id,
  lastCheck: id,
  paused: z.boolean(),
  networks: z.array(z.object({ id, name: z.string(), rule: retention.nullable() })),
  rooms: z.array(z.object({
    id, network: id, name: z.string(), kind: strict(z.enum(["server", "channel", "query"])),
    type: channelType, detectedBy: z.string(), rule: retention.nullable(),
    effective: retention, source: strict(z.enum(["default", "network", "buffer"])),
    closed: z.boolean().default(false),
  })),
  deleting: id.optional(),
})
export const retentionPreview = z.object({
  confirmation: z.string().min(1),
  revision: id,
  rooms: z.array(z.object({
    buffer: id, effective: retention, expiring: id, protected: id,
    payloadBytes: id, oldest: z.number().int(),
  })),
})

export type StorageReport = z.infer<typeof storageReport>
export type Retention = z.infer<typeof retention>
export type RetentionPreview = z.infer<typeof retentionPreview>
export type ChannelType = z.infer<typeof channelType>
export type RetentionChange =
  | { resume: true }
  | { buffer: BufferId; rule: Retention | null }
  | { network: NetworkId; rule: Retention | null }
  | { rule: Retention }
