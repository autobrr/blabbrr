import {
  defaultPreferences,
  isConversational,
  sojuJobActive,
  sojuMoveActive,
  operatorCommand,
  operatorHint,
  operatorName,
  unreadMentions,
  type AutobrrPrompt,
  type Buffer,
  type BufferId,
  type ConversationMove,
  type ConversationOrder,
  type Message,
  type MessageId,
  type Moderated,
  type Moderation,
  type NetworkId,
  type NetworkStatus,
  type Preferences,
  type PreferencesChange,
  type PreviewChoice,
  type ReadState,
  type MembersChanged,
  type SojuJob,
  type SojuMove,
  type Account,
  type SetupState,
  type Attachment,
  type UploadProgress,
  type ImageMode, type DestinationList,
} from "@/protocol"

import { createAppearance, documentStore, type AppearanceAnswer, type AppearanceChoices, type AppearanceEdit, type AppearanceScope, type AppearanceSetting, type AppearanceState, type AppearanceStore } from "../appearance"
import { outdated, outdatedClient, type Build, type Outdated } from "../compat"
import { sameNick } from "../roster"
import { answered, asked, emptyBook, heard, replaced, shown, type Book, type Step } from "../preferences"
import { createTimeline, due, limits, messagesOf, newestId, pageLimit, reduce, rowBlocks, withoutEcho, type Draft, type Fetch, type GifPress, type Pending, type Target, type Timeline, type TimelineEvent } from "../timeline"
import {
  ApiError,
  type Api,
  type MoveRequest,
  type NetworkEdit,
  type NetworkSetup,
  type SetUp,
  type SignIn,
  type SojuAttempt,
  type SojuChoice,
  type SojuLogin,
  type Stream,
  type StreamEvent,
  type StreamHandlers,
  type StreamStatus,
  type Support,
} from "../transport"
import type { PrepareImage } from "../media"
import { createActivity, type DeviceActivity } from "./activity"
import { autobrrAccess } from "./autobrr"
import { choosing, closingHint, createClosing, type ChatClosing } from "./closing"
import { movedOrder } from "./order"
import { createUploads } from "./uploads"
import { createRoster, keptRooms, type Roster } from "./roster"

const bannerGraceMs = 1500
const refreshedRooms = 6
const maxPreloads = 2
const unreadCap = 1000
const readDelayMs = 400
const mentionDwellMs = 500
const streamBatchMs = 16
const sendAttempts = 6
const firstResendMs = 1_500
const maxResendMs = 15_000

export type Auth = "checking" | "setup" | "locked" | "open" | "unreachable" | "outdated"
export type Link = "idle" | StreamStatus

const versionRetryMs = 60_000
const appearanceProblem = "Couldn’t update the appearance on your other devices. Check your connection and try again."
const hostingRetryMs = 30_000
const checkingHosting = { status: "checking", limit: 0 } as const
const hostingFor = (account: Account) =>
  account.localHosting ?? { status: "legacy" as const, limit: account.uploadLimit }

type OperatorPrompt = {
  readonly room: BufferId
  readonly network: NetworkId
  readonly networkName: string
  readonly connection: string
  readonly name: string
  readonly awaitingGrant?: boolean
  readonly busy: boolean
  readonly error: string | null
}

function accessFor(reply: SetupState | Account) {
  return {
    mode: reply.mode ?? (reply.oidc ? "both" : "password"),
    oidcAvailable: reply.oidcAvailable ?? reply.oidc === true,
    autoRedirect: reply.autoRedirect === true,
    retrying: false,
  } as const
}

export type SessionState = {
  readonly appearance: AppearanceState
  readonly autobrr: AutobrrPrompt | null
  readonly operatorPrompt: OperatorPrompt | null
  readonly auth: Auth
  readonly access: {
    readonly mode: NonNullable<Account["mode"]>
    readonly oidcAvailable: boolean
    readonly autoRedirect: boolean
    readonly retrying: boolean
  }
  readonly outdated: (Outdated & { readonly signedIn: boolean; readonly checking: boolean; readonly unanswered: boolean }) | null
  readonly support: Support
  readonly method: NonNullable<Account["method"]> | null
  readonly username: string | null
  readonly destinations: DestinationList | null
  readonly localHosting: ReturnType<typeof hostingFor> | typeof checkingHosting
  readonly imageMode: ImageMode | null
  readonly attachmentMenu: boolean
  readonly uploads: ReadonlyMap<BufferId, UploadProgress>
  readonly closing: ChatClosing
  readonly link: Link
  readonly offline: boolean
  readonly synced: boolean
  readonly networks: readonly NetworkStatus[]
  readonly sojuJobs: ReadonlyMap<NetworkId, SojuJob>
  readonly sojuMoves: ReadonlyMap<NetworkId, SojuMove>
  readonly sojuAttempts: ReadonlyMap<NetworkId, SojuAttempt>
  readonly buffers: readonly Buffer[]
  readonly active: BufferId | null
  readonly timelines: ReadonlyMap<BufferId, Timeline>
  readonly roster: Roster
  readonly preferences: Preferences
  readonly savedPreferences: Preferences
  readonly pendingPreviews: ReadonlyMap<BufferId, PreviewChoice>
  readonly preferencesProblem: string | null
  readonly markingMentions: boolean
  readonly markingAll: boolean
  readonly notice: string | null
  readonly notification: { readonly buffer: BufferId; readonly message: MessageId; readonly opening?: true } | null
}

export type Cancel = () => void

export type SessionOptions = {
  readonly appearance?: AppearanceStore
  readonly shownAppearance?: (choices: AppearanceChoices) => AppearanceChoices
  readonly autobrrDialogs?: boolean
  readonly build?: Build
  readonly api: Pick<
    Api,
    | "me"
    | "setupState"
    | "serverVersion"
    | "support"
    | "awaitSupport"
    | "setUp"
    | "signIn"
    | "checkOperatorTransport"
    | "signInOperator"
    | "signOut"
    | "changePassword"
    | "members"
    | "page"
    | "send"
    | "markMentionsRead"
    | "markRead"
    | "reportActivity"
    | "readMentions"
    | "markUnread"
    | "bookmark"
    | "muteBuffer"
    | "muteFor"
    | "choosePreviews"
    | "excludeMentions"
    | "setRelay"
    | "moderate"
    | "muteNetwork"
    | "orderBuffers"
    | "moveConversation"
    | "pinConversation"
    | "resetConversations"
    | "closeChats"
    | "orderNetworks"
    | "addNetwork"
    | "editNetwork"
    | "setConnected"
    | "removeNetwork"
    | "deleteConversation"
    | "importSoju"
    | "bringOldMessages"
    | "startMove"
    | "moveFromSoju"
    | "moveSoju"
    | "confirmCleanup"
    | "saveLogging"
    | "setChannelType"
    | "confirmRetention"
    | "saveDestination" | "removeDestination" | "setUploadDefault"
    | "saveMentionWords"
    | "changePreferences"
    | "preferences"
    | "shareAppearance"
    | "changeAppearance"
    | "upload"
  >
  readonly uploadDevice: {
    readonly browser?: boolean
    readonly site: string
    readonly approval: (key: string, version: string, save: boolean) => boolean
  }
  readonly image?: PrepareImage
  readonly prepareUpload?: (file: Attachment, onCancel: (abort: Cancel) => void) => Promise<Attachment>
  readonly openStream: (handlers: StreamHandlers) => Stream
  readonly preferred?: BufferId | null
  readonly signedIn?: boolean
  readonly justSignedIn?: boolean
  readonly newTag?: () => string
  readonly now?: () => number
  readonly later?: (run: () => void, delayMs: number) => Cancel
}

export type MuteTarget = { readonly buffer: BufferId } | { readonly network: NetworkId }

type InterruptedSends = readonly (readonly [BufferId, readonly Pending[]])[]

export type Session = {
  readonly unsaved: () => boolean
  readonly guard: (unsaved: () => boolean) => Cancel
  readonly interruptedSends: () => InterruptedSends
  readonly restoreSends: (sends: InterruptedSends) => void
  readonly subscribe: (listener: () => void) => Cancel
  readonly onResume: (listener: () => void) => Cancel
  readonly getState: () => SessionState
  readonly start: (justSignedIn?: boolean) => void
  readonly chooseAppearance: (change: AppearanceChoices) => void
  readonly answerAppearance: (answer: AppearanceAnswer) => Promise<void>
  readonly shareAppearance: () => void
  readonly scopeAppearance: (setting: AppearanceSetting, scope: AppearanceScope) => void
  readonly paintedAppearance: (paint: unknown) => void
  readonly forgetAppearance: () => void
  readonly recheck: () => void
  readonly compared: () => Promise<void>
  readonly stop: () => void
  readonly setUp: (credentials: SetUp) => Promise<void>
  readonly retryProvider: () => Promise<void>
  readonly signIn: (signIn: SignIn) => Promise<void>
  readonly signOut: () => Promise<void>
  readonly changePassword: (currentPassword: string, newPassword: string) => Promise<void>
  readonly open: (buffer: BufferId) => void
  readonly travel: (back: boolean) => boolean
  readonly canTravel: (back: boolean) => boolean
  readonly followChannel: (source: BufferId, channel: string) => void
  readonly retryMembers: () => void
  readonly warm: (buffer: BufferId) => void
  readonly pressGif: (buffer: BufferId, id: MessageId, link: string, press: GifPress) => void
  readonly near: (buffer: BufferId, edge: "older" | "newer", near: boolean) => void
  readonly pageOnce: (buffer: BufferId, edge: "older" | "newer") => void
  readonly follow: (buffer: BufferId, following: boolean) => void
  readonly jump: (buffer: BufferId, id: MessageId, unread?: boolean) => void
  readonly cancelJump: (buffer: BufferId, id: MessageId) => void
  readonly queueNotification: (buffer: BufferId, message: MessageId) => void
  readonly followNotification: () => boolean
  readonly landed: (buffer: BufferId, target: Target) => void
  readonly formFailure: () => (error: unknown) => void
  readonly submitForm: <T>(request: Promise<T>) => Promise<T>
  readonly latest: (buffer: BufferId) => void
  readonly retry: (buffer: BufferId) => void
  readonly send: (buffer: BufferId, draft: Draft) => boolean
  readonly signInOperator: (name: string, password: string) => Promise<void>
  readonly cancelOperator: () => void
  readonly command: (buffer: BufferId, text: string) => Promise<boolean>
  readonly attachmentMenu: (open: boolean) => void
  readonly imageMode: (mode: ImageMode | null) => void
  readonly answerUpload: (room: BufferId, id: number, accept: boolean | number | ImageMode) => void
  readonly cancelUpload: (room: BufferId) => void
  readonly attach: (buffer: BufferId, files: readonly Attachment[], attached: (link: string) => void, retry?: number, picked?: boolean) => Promise<void>
  readonly resend: (buffer: BufferId, tag: string) => void
  readonly discard: (buffer: BufferId, tag: string) => boolean
  readonly attend: (attending: boolean) => void
  readonly noteActivity: (activity: DeviceActivity) => void
  readonly markMentionsRead: () => void
  readonly markAllRead: (ids: readonly BufferId[]) => void
  readonly markRead: (buffer: BufferId) => void
  readonly showMentions: (buffer: BufferId, ids: readonly MessageId[]) => void
  readonly bookmark: (message: MessageId, saved: boolean) => void
  readonly markUnread: (buffer: BufferId, from: MessageId) => void
  readonly pause: (buffer: BufferId | null, minutes: number) => void
  readonly mute: (target: MuteTarget, muted: boolean) => void
  readonly choosePreviews: (buffer: BufferId, choice: PreviewChoice) => void
  readonly excludeMentions: (buffer: BufferId, excluded: boolean) => void
  readonly orderBuffer: (room: BufferId, pinned: boolean, over?: BufferId) => void
  readonly moveConversation: (room: BufferId, move: ConversationMove) => void
  readonly dropConversation: (room: BufferId, move: ConversationMove) => void
  readonly resetConversations: (channelsOf: NetworkId | null) => Promise<void>
  readonly unfinished: (buffer: BufferId) => "sending" | "failed" | "upload" | null
  readonly manageChats: () => void
  readonly chooseChats: (ids: readonly BufferId[], chosen: boolean) => void
  readonly closeChats: (drafted: readonly BufferId[], accepted?: readonly BufferId[]) => Promise<void>
  readonly drafting: (buffer: BufferId) => void
  readonly orderNetworks: (order: readonly NetworkId[]) => void
  readonly setRelay: (buffer: BufferId, nick: string, relay: boolean) => Promise<void>
  readonly moderate: (buffer: BufferId, action: Moderation) => Promise<Moderated>
  readonly addNetwork: (setup: NetworkSetup) => Promise<void>
  readonly editNetwork: (network: NetworkId, edit: NetworkEdit) => Promise<boolean>
  readonly answerAutobrr: (accept: boolean) => void
  readonly setConnected: (network: NetworkId, connected: boolean) => Promise<void>
  readonly removeNetwork: (network: NetworkId) => Promise<void>
  readonly deleteConversation: (buffer: BufferId) => Promise<void>
  readonly moveSoju: Api["moveSoju"]
  readonly importSoju: (login: SojuLogin, names: readonly string[], history?: true) => Promise<number>
  readonly moveFromSoju: (login: SojuLogin, networks: readonly SojuChoice[]) => Promise<void>
  readonly bringOldMessages: (network: NetworkId) => Promise<void>
  readonly startMove: (move: MoveRequest) => Promise<void>
  readonly confirmCleanup: Api["confirmCleanup"]
  readonly saveLogging: Api["saveLogging"]
  readonly setChannelType: Api["setChannelType"]
  readonly confirmRetention: Api["confirmRetention"]
  readonly saveDestination: Api["saveDestination"]
  readonly setUploadDefault: Api["setUploadDefault"]
  readonly removeDestination: Api["removeDestination"]
  readonly saveMentionWords: (words: readonly string[]) => Promise<readonly string[]>
  readonly changePreferences: (change: PreferencesChange) => void
  readonly dismissNotice: () => void
  readonly watchSoju: (watching: boolean) => void
}

const initial: SessionState = {
  appearance: { owner: 0, choices: {}, own: {}, sharing: null, offer: null },
  autobrr: null,
  operatorPrompt: null,
  auth: "checking",
  access: { mode: "none", oidcAvailable: false, autoRedirect: false, retrying: false },
  outdated: null,
  support: { "search-zone": false, "mention-controls": false, "conversation-order": false, "conversation-reset": false, "conversation-pins": false, "user-identity": false, "conversation-close": false, "shared-appearance": false, "shared-appearance-edits": false, "soju-history": false, "soju-move": false, "soju-setup": false, margin: false, activity: false },
  method: null,
  username: null,
  destinations: { services: [], destinations: [] },
  localHosting: checkingHosting,
  imageMode: null,
  attachmentMenu: false,
  uploads: new Map(),
  closing: choosing,
  link: "idle",
  offline: false,
  synced: false,
  networks: [],
  sojuJobs: new Map(),
  sojuMoves: new Map(),
  sojuAttempts: new Map(),
  buffers: [],
  active: null,
  timelines: new Map(),
  roster: { state: "none" },
  preferences: defaultPreferences,
  savedPreferences: defaultPreferences,
  pendingPreviews: new Map(),
  preferencesProblem: null,
  markingMentions: false,
  markingAll: false,
  notice: null,
  notification: null,
}

const trailLimit = 50

const kindOrder = { server: 0, channel: 1, query: 2 } as const

function inSidebarOrder(left: Buffer, right: Buffer): number {
  return left.network - right.network || kindOrder[left.kind] - kindOrder[right.kind] ||
    Number(!!right.pinned) - Number(!!left.pinned) ||
    (left.place ?? Number.MAX_SAFE_INTEGER) - (right.place ?? Number.MAX_SAFE_INTEGER) ||
    (left.position || Number.MAX_SAFE_INTEGER) - (right.position || Number.MAX_SAFE_INTEGER) ||
    left.name.toLowerCase().localeCompare(right.name.toLowerCase())
}

type Place = Pick<Buffer, "pinned" | "place">

function placesOf({ pinned, channels, direct }: ConversationOrder): ReadonlyMap<BufferId, Place> {
  const places = (rooms: readonly BufferId[], pinned: boolean) => rooms.map((id, place) => [id, { pinned, place }] as const)
  return new Map([...places(pinned, true), ...places(channels, false), ...places(direct, false)])
}

function arranged<T extends { id: number }>(items: readonly T[], order: readonly number[]): T[] {
  const rank = new Map(order.map((id, index) => [id, index]))
  return [...items].sort((left, right) => (rank.get(left.id) ?? order.length) - (rank.get(right.id) ?? order.length))
}

function sameOrder<T>(left: readonly T[], right: readonly T[]): boolean {
  return left.length === right.length && left.every((item, index) => item === right[index])
}

function upserted<T extends { id: number }>(items: readonly T[], item: T): T[] {
  return items.some((existing) => existing.id === item.id) ? items.map((existing) => (existing.id === item.id ? item : existing)) : [...items, item]
}

export function createSession(options: SessionOptions): Session {
  const { api } = options
  const newTag = options.newTag ?? (() => crypto.randomUUID())
  const now = options.now ?? (() => Date.now())
  const later =
    options.later ??
    ((run, delayMs) => {
      const timer = setTimeout(run, delayMs)
      return () => clearTimeout(timer)
    })

  const listeners = new Set<() => void>()
  const resumes = new Set<() => void>()
  const guards = new Set<() => boolean>()
  const resume = () => {
    for (const listener of [...resumes]) listener()
  }
  let watchingSoju = false
  let sojuNotice: string | null = null
  let justSignedIn = options.justSignedIn === true
  const looks = createAppearance({
    site: options.uploadDevice.site, store: options.appearance ?? documentStore({}), shown: options.shownAppearance ?? ((choices) => choices),
  }, (appearance) => {
    const answered = state.appearance.offer?.gate && !appearance.offer?.gate
    patch({ appearance })
    if (!answered || state.active === null) return
    considerRead(state.active)
    watchMentions()
  }, () => {
    accountProbe = undefined
    if (state.auth === "open") void checkSession()
    else if (state.auth === "checking") arrive()
  })
  looks.resume(options.signedIn !== false && !justSignedIn)
  let unfollowLooks: Cancel | undefined
  let userId: string | null = null
  let state: SessionState = { ...initial, appearance: looks.state(), support: api.support(options.build ? [] : null) }
  let stream: Stream | null = null
  let leaving: Promise<void> | undefined
  let credentialVersion = 0
  let renewal: { request: Promise<Account>; recheck: boolean } | undefined
  let comparison: Promise<unknown> | undefined
  let comparisonTurn = 0
  let comparisonDue = false
  let comparisonRetry: Cancel | undefined
  let accessProbe: Promise<SetupState> | undefined
  let accountProbe: Promise<Account> | undefined
  let hostingRetry: Cancel | undefined
  let floor: MessageId | null = null
  let countedUpTo: MessageId = 0
  let openedNotifications = 0
  let attending = true
  let recency: BufferId[] = []
  const preloads = new Map<Timeline["load"], number>()
  let waitingRoom: BufferId | null = null
  let accountRevision = 0
  let preferred = options.preferred
  let early: { readonly buffer: BufferId; readonly page: ReturnType<typeof api.page> } | undefined
  let parked = new Map<BufferId, readonly Pending[]>()
  const commands = new Map<BufferId, number>()
  const resends = new Map<string, { buffer: BufferId; attempt: number; cancel: Cancel | null }>()
  let bookmarks: Set<MessageId> | undefined
  let heldUnread: BufferId | null = null
  let onScreen: { readonly buffer: BufferId; readonly ids: readonly MessageId[] } | null = null
  const mentionWaits = new Map<Cancel, Set<MessageId>>()
  const reads = new Map<BufferId, { cancel: Cancel | null; inflight: boolean; sent: MessageId }>()

  let streaming = false
  let owed: Cancel | null = null
  let navigation = 0
  let opening: BufferId | null = null
  let trail: BufferId[] = []
  let trailAt = -1
  let travelling = false
  let book: Book = emptyBook

  const tell = () => {
    owed?.()
    owed = null
    for (const listener of [...listeners]) {
      listener()
    }
  }
  const activity = createActivity({ report: api.reportActivity, later, now })
  let connection: string | null = null
  const followConnection = (next: string | null) => {
    connection = next
    activity.connect(state.support.activity ? connection : null)
  }
  const roster = createRoster(api.members, now, later, (value) => patch({ roster: value }))
  const set = (next: SessionState) => {
    if (next === state) {
      return
    }
    if ((next.imageMode || next.attachmentMenu) && (next.active !== state.active || next.auth !== "open" || !next.destinations || (next.localHosting.status === "disabled" && !next.destinations.services.length) ||
        (next.buffers !== state.buffers && !next.buffers.some(room => room.id === next.active && !room.closed)))) {
      next = { ...next, imageMode: null, attachmentMenu: false }
    }
    const routesChanged = next.destinations !== state.destinations || next.localHosting !== state.localHosting
    const checkUploads = routesChanged || next.buffers !== state.buffers
    const prompt = next.operatorPrompt
    const network = prompt && next.networks.find((entry) => entry.id === prompt.network)
    if (prompt && (next.auth !== "open" || next.link !== "live" || next.active !== prompt.room ||
      network?.phase !== "ready" || network.connection !== prompt.connection || (prompt.awaitingGrant && network.operator))) {
      next = { ...next, operatorPrompt: null }
    }
    if (next.outdated && next.auth !== "outdated") next = { ...next, outdated: null }
    if (next.notification && next.auth === "setup") next = { ...next, notification: null }
    if (state.active !== next.active || state.buffers !== next.buffers || state.auth !== next.auth) {
      const room = next.auth === "open" ? next.buffers.find((buffer) => buffer.id === next.active) : undefined
      state = { ...next, roster: next.auth === "open" ? roster.select(room, next.roster) : roster.clear() }
    } else {
      state = next
    }
    if (checkUploads) transfers.reconcile(routesChanged)
    if (checkUploads) closing.reconcile()
    if (!streaming) {
      tell()
    } else if (owed === null) {
      owed = later(tell, streamBatchMs)
    }
  }

  const patch = (change: Partial<SessionState>) => set({ ...state, ...change })
  const access = autobrrAccess((autobrr) => patch({ autobrr }), options.autobrrDialogs !== false)

  const bufferOf = (id: BufferId) => state.buffers.find((buffer) => buffer.id === id)
  const requireRoom = (id: BufferId) => {
    if (!bufferOf(id)) throw new Error("This conversation is no longer available.")
  }
  const heardRooms = new Map<BufferId, number>()
  const hearRoom = (id: BufferId) => heardRooms.set(id, (heardRooms.get(id) ?? 0) + 1)
  const checkRoom = (id: BufferId) => {
    const connection = stream
    const heard = heardRooms.get(id)
    return (reply: Buffer | null) => {
      const room = bufferOf(id)
      if (connection !== stream || !room || heardRooms.get(id) !== heard) return
      if (reply === null) drop(new Set([id]), room.network)
      else if (reply.previews === "unknown") {
        const save = previewSaves.get(id)
        if (save) save.saved = "unknown"
        patch({ buffers: state.buffers.map(entry => entry.id === id ? { ...entry, previews: "unknown" } : entry) })
      }
    }
  }
  const openChannel = (id: BufferId) => {
    const buffer = bufferOf(id)
    return buffer?.kind === "channel" && !buffer.closed
  }
  const previewSaves = new Map<BufferId, { requested: PreviewChoice; saved: Buffer["previews"]; confirmed: boolean }>()
  const muteTurns = new Map<string, number>()
  let muteTurn = 0
  type OrderSave = { requested: readonly NetworkId[] }
  let orderSave: OrderSave | null = null
  let confirmedOrder: readonly NetworkId[] = []
  let places: ReadonlyMap<BufferId, Place> | null = null
  let order: ConversationOrder | null = null
  let drops: readonly { readonly room: BufferId; readonly move: ConversationMove }[] = []
  const inOrder = (buffers: readonly Buffer[]): Buffer[] => buffers.map((entry) => {
    const place = places?.get(entry.id)
    return !place || (entry.place === place.place && !!entry.pinned === place.pinned) ? entry : { ...entry, ...place }
  }).sort(inSidebarOrder)

  const arrange = (confirmed: ConversationOrder | null, buffers = state.buffers) => {
    order = confirmed
    places = order && placesOf(drops.reduce((shown, { room, move }) => movedOrder(shown, buffers, room, move), order))
  }

  const requestFailure = () => {
    const version = credentialVersion
    return (error: unknown) => {
      if (version !== credentialVersion || !(error instanceof ApiError)) return false
      if (error.failure === "unauthorized") {
        if (renewal) {
          renewal.recheck = true
          return false
        }
        lock("expired")
        return true
      }
      if ((error.failure === "offline" || error.failure === "timeout") && state.link === "live") stream?.probe()
      return false
    }
  }

  const confirmOrder = (saved: readonly NetworkId[]) => {
    confirmedOrder = [...new Set([...saved, ...confirmedOrder])]
  }

  const saveOrder = async (save: OrderSave) => {
    while (orderSave === save) {
      const refused = requestFailure()
      const sent = save.requested
      try {
        const saved = await api.orderNetworks(sent)
        if (orderSave !== save) return
        confirmOrder(saved)
      } catch (error) {
        if (orderSave !== save) return
        const signedOut = refused(error)
        if (!signedOut && save.requested !== sent) continue
        orderSave = null
        patch({
          networks: arranged(state.networks, confirmedOrder),
          notice: signedOut ? "Sign in again to change the order of your networks." : "The new order of your networks was not saved. Check the connection and try again.",
        })
        return
      }
      if (save.requested !== sent && !sameOrder(save.requested, confirmedOrder)) continue
      orderSave = null
      patch({ networks: arranged(state.networks, confirmedOrder) })
    }
  }

  const moveRefused = (error: unknown) => {
    const stale = error instanceof ApiError && error.failure === "rejected"
    patch({ notice: stale ? "The list changed. Try moving the conversation again." : "Could not move that conversation. Check your connection and try again." })
  }

  const saveDrops = async () => {
    const connection = stream
    for (let drop = drops[0]; drop; drop = drops[0]) {
      const { room, move } = drop
      const refused = requestFailure()
      const sent = order
      let failure: unknown = null
      try {
        await (move.from === move.to ? api.moveConversation(room, move) : api.pinConversation(room, move))
      } catch (error) {
        failure = error
      }
      if (connection !== stream || drops[0] !== drop) return
      drops = drops.slice(1)
      arrange(failure === null && order === sent && order ? movedOrder(order, state.buffers, room, move) : order)
      patch({ buffers: inOrder(state.buffers) })
      if (failure !== null && !refused(failure)) moveRefused(failure)
    }
  }

  const restorePlace = (room: BufferId, pinned: boolean, ordinary: "channels" | "direct") => {
    const connection = stream
    const refused = requestFailure()
    const change = pinned ? { from: ordinary, to: "pinned" } as const : { from: "pinned", to: ordinary } as const
    api.pinConversation(room, { ...change, restore: true }).catch((error: unknown) => {
      if (connection !== stream || refused(error)) return
      const stale = error instanceof ApiError && error.failure === "rejected"
      patch({ notice: stale ? `The list changed. Try ${pinned ? "pinning" : "unpinning"} the conversation again.` : `Could not ${pinned ? "pin" : "unpin"} that conversation. Check your connection and try again.` })
    })
  }

  const orderBuffer: Session["orderBuffer"] = (room, pinned, over) => {
    const current = bufferOf(room)
    if (!current || current.closed || current.kind === "server" || over === room) return
    if (over === undefined && state.support["conversation-pins"]) {
      if (!!current.pinned !== pinned) restorePlace(room, pinned, current.kind === "query" ? "direct" : "channels")
      return
    }
    const group = state.buffers.filter((entry) =>
      !entry.closed && entry.network === current.network && entry.kind === current.kind && !!entry.pinned === pinned,
    ).map((entry) => entry.id)
    const to = over === undefined ? 0 : group.indexOf(over)
    if (to < 0) return
    const order = group.filter((id) => id !== room)
    order.splice(to, 0, room)
    if (sameOrder(order, group)) return
    const connection = stream
    const refused = requestFailure()
    api.orderBuffers(room, order, pinned).catch((error: unknown) => {
      if (connection === stream && !refused(error)) patch({ notice: "Could not move that conversation." })
    })
  }

  let quietTimer: Cancel | null = null
  const refreshQuiet = () => {
    quietTimer?.()
    quietTimer = null
    const instant = now()
    let next = Infinity
    const until = state.preferences.doNotDisturbUntil ?? 0
    const preferences = until > 0 && until <= instant ? { ...state.preferences, doNotDisturbUntil: 0 } : state.preferences
    if (until > instant) next = until
    let refreshed: Buffer[] | undefined
    for (const [index, room] of state.buffers.entries()) {
      if (!room.mutedUntil) continue
      if (room.mutedUntil > instant) {
        next = Math.min(next, room.mutedUntil)
        continue
      }
      refreshed ??= [...state.buffers]
      const muted = state.networks.some((entry) => entry.id === room.network && entry.muted)
      refreshed[index] = { ...room, muted, mutedUntil: undefined }
    }
    if (refreshed || preferences !== state.preferences) patch({ buffers: refreshed ?? state.buffers, preferences })
    if (next !== Infinity) quietTimer = later(refreshQuiet, Math.min(next - instant, 86_400_000))
  }

  const followDefaults = () => {
    if (state.auth === "open") looks.heard(state.synced && state.support["shared-appearance"] ? book.saved.appearance ?? null : undefined, state.support["shared-appearance-edits"])
  }

  const shareAppearance = () => {
    const share = looks.share()
    if (!share) return
    const connection = stream
    const refused = requestFailure()
    api.shareAppearance(share.userId, share.choices).then((saved) => {
      if (!saved.appearance) {
        looks.notShared(share, false)
        return
      }
      looks.shared(share)
      if (connection === stream) settle({ book: heard(book, saved), send: null })
    }, async (error: unknown) => {
      if (error instanceof ApiError && (error.failure === "rejected" || error.failure === "unauthorized")) looks.refused(share)
      if (connection === stream) {
        if (refused(error)) return
        await catchUpAppearance(error)
      }
      looks.notShared(share, error instanceof ApiError && error.status === 409)
    })
  }

  const catchUpAppearance = async (error: unknown) => {
    const connection = stream
    const status = error instanceof ApiError ? error.status : 0
    if (status === 409) {
      const latest = await api.preferences().catch(() => null)
      if (latest && connection === stream) settle({ book: heard(book, latest), send: null })
    } else if (status === 403) {
      accountProbe = undefined
      await checkSession()
    }
  }

  const editAppearance = (edit: AppearanceEdit | null) => {
    if (!edit) return
    const finish = (saved: Preferences | null) => {
      const result = looks.edited(edit, saved?.appearance ?? null)
      if (!result) return
      if (!result.kept) patch({ notice: appearanceProblem })
      editAppearance(result.next)
    }
    if (state.auth !== "open") {
      finish(null)
      return
    }
    const connection = stream
    const refused = requestFailure()
    api.changeAppearance(edit.userId, edit.choices).then((saved) => {
      if (connection === stream) settle({ book: heard(book, saved), send: null })
      finish(saved)
    }, async (error: unknown) => {
      if (connection === stream) {
        if (refused(error)) return
        await catchUpAppearance(error)
      }
      finish(null)
    })
  }

  const settle = (step: Step) => {
    book = step.book
    followDefaults()
    patch({ preferences: shown(book), savedPreferences: book.saved, preferencesProblem: book.problem })
    refreshQuiet()
    const change = step.send
    if (change === null) {
      return
    }
    const connection = stream
    const refused = requestFailure()
    api.changePreferences(change).then(
      (saved) => {
        if (connection !== stream) return
        const missedTone = change.emojiTone !== undefined && book.queued?.emojiTone === undefined && change.emojiTone !== saved.emojiTone
        settle(answered(book, { saved }))
        if (missedTone) patch({ notice: "Could not save your skin tone." })
      },
      (error: unknown) => {
        if (connection !== stream) return
        const signedOut = refused(error)
        settle(answered(book, { problem: preferencesProblem(error, signedOut) }))
        if (change.emojiTone !== undefined && !signedOut) patch({ notice: "Could not save your skin tone." })
        if (change.doNotDisturbUntil !== undefined && !signedOut) patch({ notice: "Could not change Do Not Disturb." })
      },
    )
  }

  let pendingBanner: Cancel | null = null
  const updateLink = (link: Link, account?: Partial<SessionState>) => {
    if (link === "idle") waitingRoom = null
    if (link === "live" || link === "idle") {
      pendingBanner?.()
      pendingBanner = null
      if (link === "idle" && previewSaves.size) {
        const buffers = state.buffers.map((buffer) => {
          const save = previewSaves.get(buffer.id)
          return save ? { ...buffer, previews: save.saved } : buffer
        })
        previewSaves.clear()
        patch({ ...account, link, offline: false, pendingPreviews: new Map(), buffers })
      } else {
        patch({ ...account, link, offline: false })
      }
      return
    }
    if (!state.offline) {
      pendingBanner ??= later(() => {
        pendingBanner = null
        patch({ offline: true })
      }, bannerGraceMs)
    }
    patch({ link })
  }

  const interruptedSends = (): InterruptedSends => {
    const held = new Map(parked)
    for (const [room, timeline] of state.timelines) {
      const pending = timeline.pending.filter(line => line.status !== "sent")
      if (pending.length) {
        held.set(room, pending.map(line => line.status === "failed" ? line : {
          ...line, status: "failed", error: "Your session expired. Try again to send this message.",
        }))
      }
    }
    return [...held]
  }

  const cancelComparisonRetry = () => {
    comparisonRetry?.()
    comparisonRetry = undefined
  }

  const forgetComparison = () => {
    comparisonTurn++
    comparison = undefined
    comparisonDue = false
    cancelComparisonRetry()
  }

  const disconnect = () => {
    access.reset()
    forgetComparison()
    credentialVersion++
    renewal = undefined
    accessProbe = undefined
    accountProbe = undefined
    hostingRetry?.()
    transfers.clear()
    closing.reset()
    quietTimer?.()
    quietTimer = null
    orderSave = null
    drops = []
    muteTurns.clear()
    stream?.close()
    stream = null
    followConnection(null)
    early = undefined
    for (const resend of resends.values()) resend.cancel?.()
    resends.clear()
    for (const read of reads.values()) read.cancel?.()
    reads.clear()
    for (const cancel of mentionWaits.keys()) cancel()
    mentionWaits.clear()
    if (state.markingMentions || state.markingAll) patch({ markingMentions: false, markingAll: false })
  }

  const clearAccount = () => {
    access.reset()
    accountRevision++
    userId = null
    bookmarks = undefined
    heldUnread = null
    preferred = null
    parked.clear()
    recency = []
    floor = null
    countedUpTo = 0
    opening = null
    trail = []
    trailAt = -1
    book = emptyBook
    preloads.clear()
    confirmedOrder = []
    arrange(null)
    patch({ ...initial, appearance: looks.state(), auth: "locked", access: state.access, support: state.support })
  }

  const unanswered = () =>
    patch(state.outdated ? { outdated: { ...state.outdated, checking: false, unanswered: true } } : { auth: "unreachable" })

  const refreshAccess = async (retry = false) => {
    const probe = api.setupState(retry)
    accessProbe = probe
    try {
      const setup = await probe
      if (accessProbe === probe && state.auth !== "open") {
        const found = options.build ? outdatedClient(options.build, setup.minimumClientVersion) : null
        patch({
          auth: found ? "outdated" : setup.setupRequired ? "setup" : "locked", access: accessFor(setup),
          outdated: found && { ...found, signedIn: false, checking: false, unanswered: false },
        })
      }
    } catch {
      if (accessProbe === probe && state.auth !== "open") {
        if (retry) patch({ access: { ...state.access, retrying: false } })
        else unanswered()
      }
    } finally {
      if (accessProbe === probe) accessProbe = undefined
    }
  }

  const lock = (reason: "expired" | "signOut") => {
    const interrupted = state.uploads.size > 0
    const exposed = transfers.mayBePublic()
    disconnect()
    const support = options.build ? state.support : api.support(null)
    updateLink("idle", { appearance: looks.leave(), auth: "locked", username: reason === "expired" ? state.username : null, support })
    if (reason === "signOut") {
      clearAccount()
    } else {
      preferred = state.active
      book = replaced(emptyBook, book.saved)
      parked = new Map(interruptedSends())
      const { notification } = state
      patch({
        notice: exposed ? "Your sign-in expired. A file may already be public. Sign in to check your draft."
          : interrupted ? "Your sign-in expired. Sign in and choose your files again." : null,
        synced: false, timelines: new Map(), method: null, destinations: initial.destinations,
        notification: notification && { buffer: notification.buffer, message: notification.message },
      })
    }
    void refreshAccess()
  }

  const hasDivider = (timeline: Timeline, id: MessageId) =>
    timeline.divider === id && rowBlocks(timeline, state.preferences.statusMessages).some(block => block.divider === id)

  const seekingUnread = (timeline: Timeline) =>
    timeline.target?.unread === true && timeline.target.row === timeline.divider && timeline.edge.kind === "detached" &&
    timeline.edge.behind && !hasDivider(timeline, timeline.target.row)

  const dispatch = (buffer: BufferId, event: TimelineEvent) => {
    const current = state.timelines.get(buffer)
    if (current === undefined) {
      return
    }
    if (event.type === "follow" && event.following && !current.following && seekingUnread(current)) return
    const next = reduce(current, event)
    const seek = next !== current && event.type === "page" && event.fetch.slot !== "older" && seekingUnread(next)
    if (next !== current) {
      const timelines = new Map(state.timelines)
      timelines.set(buffer, next)
      const { notification } = state
      const cancelled = event.type === "cancelJump" && notification?.opening &&
        notification.buffer === buffer && notification.message === event.id
      const members = event.type === "page" || event.type === "pageFailed"
        ? roster.page(buffer, event.fetch, event.type === "page" ? event.page.nicks : undefined, state.roster)
        : state.roster
      patch({ timelines, notification: cancelled ? null : notification, roster: members })
    }
    pump(buffer, seek ? "newer" : undefined)
  }

  const pump = (buffer: BufferId, direction?: "older" | "newer") => {
    const timeline = state.timelines.get(buffer)
    if (timeline === undefined) {
      return
    }
    for (const fetch of due(timeline, direction)) {
      dispatch(buffer, { type: "requested", slot: fetch.slot })
      load(buffer, fetch)
    }
  }

  const withBookmark = (message: Message) => {
    const saved = bookmarks?.has(message.id)
    return saved === undefined || !!message.bookmarked === saved ? message : { ...message, bookmarked: saved }
  }

  const restoreBookmarks = (saved: readonly MessageId[] | undefined) => {
    bookmarks = saved && new Set(saved)
    if (!bookmarks) return
    for (const [buffer, timeline] of state.timelines) {
      const loaded = messagesOf(timeline)
      if (timeline.edge.kind === "detached") loaded.push(...timeline.edge.tail)
      const changed = loaded.map(withBookmark).filter((line, index) => line !== loaded[index])
      if (changed.length) dispatch(buffer, { type: "revised", messages: changed })
    }
  }

  const load = (buffer: BufferId, fetch: Fetch) => {
    const refused = requestFailure()
    if (openChannel(buffer)) roster.requestPage(buffer, fetch)
    const choices = bufferOf(buffer)?.mentionsVersion
    const read = () => api.page(buffer, fetch.cursor, pageLimit(state.timelines.get(buffer), fetch))
    const asked = early?.buffer === buffer && "latest" in fetch.cursor ? early.page.catch(read) : read()
    early = undefined
    const request = asked.then(
      (page) => {
        const current = bookmarks ? { ...page, messages: page.messages.map(withBookmark) } : page
        dispatch(buffer, { type: "page", fetch, page: current })
        if (bufferOf(buffer)?.mentionsVersion !== choices) void refreshMentions(buffer)
      },
      (error: unknown) => {
        if (state.timelines.get(buffer)?.load !== fetch.load) return
        refused(error)
        if (fetch.slot === "window" && fetch.load.kind === "around" && error instanceof ApiError && !error.retryable) {
          const { notification } = state
          if (notification?.buffer === buffer && notification.message === fetch.load.id) cancelNotificationJump()
          if (error.status === 404) patch({ notice: "This message is no longer available." })
        }
        dispatch(buffer, { type: "pageFailed", fetch })
      },
    )
    const pending = preloads.get(fetch.load)
    if (pending === undefined) return
    preloads.set(fetch.load, pending + 1)
    void request.finally(() => {
      const count = preloads.get(fetch.load) ?? 0
      if (count > 1) {
        preloads.set(fetch.load, count - 1)
        return
      }
      preloads.delete(fetch.load)
      if (waitingRoom !== null) warm(waitingRoom)
    })
  }

  const warm = (buffer: BufferId) => {
    waitingRoom = null
    if (stream === null || bufferOf(buffer)?.closed !== false) return
    if (!state.timelines.has(buffer) && preloads.size >= maxPreloads) {
      waitingRoom = buffer
      return
    }
    ensure(buffer, true)
  }

  const retain = (count: number, timelines = new Map(state.timelines), opened = state.active) => {
    const droppable = recency.filter((id) => id !== opened && id !== state.active && timelines.get(id)?.pending.length === 0).reverse()
    for (const stale of droppable.slice(0, Math.max(timelines.size - count, 0))) {
      timelines.delete(stale)
      roster.forget(stale)
    }
    recency = recency.filter((id) => timelines.has(id))
    patch({ timelines })
  }

  const ensure = (buffer: BufferId, preload = false) => {
    recency = [buffer, ...recency.filter((id) => id !== buffer)]
    if (state.timelines.has(buffer)) {
      return
    }
    const known = bufferOf(buffer)
    const divider = known !== undefined && known.unread > 0 ? known.readUpTo : null
    const timelines = new Map(state.timelines)
    const timeline = { ...createTimeline(floor, divider), pending: parked.get(buffer) ?? [] }
    parked.delete(buffer)
    if (preload) preloads.set(timeline.load, 0)
    timelines.set(buffer, timeline)
    retain(keptRooms, timelines, buffer)
    pump(buffer)
  }

  const readingTimeline = (buffer: BufferId) => {
    if (state.auth !== "open" || state.appearance.offer?.gate || !attending || heldUnread === buffer || state.active !== buffer || state.notification?.buffer === buffer) return
    const timeline = state.timelines.get(buffer)
    return timeline?.following && timeline.edge.kind === "attached" ? timeline : undefined
  }

  const considerRead = (buffer: BufferId) => {
    const known = bufferOf(buffer)
    const timeline = readingTimeline(buffer)
    if (!known || !timeline || known.newest <= known.readUpTo || (newestId(timeline) ?? 0) < known.newest) {
      return
    }
    patch({ buffers: state.buffers.map((entry) => (entry.id === buffer ? { ...entry, readUpTo: entry.newest, unread: 0, mentions: 0 } : entry)) })
    scheduleRead(buffer)
  }

  const scheduleRead = (buffer: BufferId) => {
    const flight = reads.get(buffer) ?? { cancel: null, inflight: false, sent: 0 }
    reads.set(buffer, flight)
    if (flight.inflight || flight.cancel !== null) {
      return
    }
    flight.cancel = later(() => {
      flight.cancel = null
      const upTo = bufferOf(buffer)?.readUpTo ?? 0
      if (upTo <= flight.sent) {
        return
      }
      flight.inflight = true
      const version = bufferOf(buffer)?.readVersion ?? 0
      const refused = requestFailure()
      api.markRead(buffer, upTo, version).then(
        (saved) => {
          if (reads.get(buffer) === flight && (saved.readVersion ?? 0) > version) {
            applyRead(saved)
            return
          }
          if (reads.get(buffer) !== flight) return
          flight.inflight = false
          flight.sent = upTo
          if ((bufferOf(buffer)?.readUpTo ?? 0) > upTo) {
            scheduleRead(buffer)
          }
        },
        (error: unknown) => {
          if (reads.get(buffer) !== flight) return
          flight.inflight = false
          refused(error)
        },
      )
    }, readDelayMs)
  }

  const mentionsInView = () => {
    if (!onScreen || state.appearance.offer?.gate || !attending || heldUnread === onScreen.buffer || state.active !== onScreen.buffer) return null
    const room = bufferOf(onScreen.buffer)
    if (!room || room.mentions === 0) return null
    const ids = onScreen.ids.filter(unreadMentions(room))
    return ids.length ? { room, ids } : null
  }

  const watchMentions = () => {
    const fresh = new Set(mentionsInView()?.ids)
    for (const [cancel, ids] of mentionWaits) {
      for (const id of ids) if (!fresh.delete(id)) ids.delete(id)
      if (ids.size) continue
      cancel()
      mentionWaits.delete(cancel)
    }
    if (!fresh.size) return
    const cancel = later(() => {
      mentionWaits.delete(cancel)
      const shown = mentionsInView()
      const ids = shown?.ids.filter(id => fresh.has(id))
      if (!shown || !ids?.length || state.link !== "live") return
      const refused = requestFailure()
      api.readMentions(shown.room.id, ids, shown.room.readVersion ?? 0).catch(refused)
    }, mentionDwellMs)
    mentionWaits.set(cancel, fresh)
  }

  const reconcileRead = (id: BufferId, next: Pick<Buffer, "readVersion" | "unread" | "readUpTo">) => {
    const known = bufferOf(id)
    const version = next.readVersion ?? 0
    if (!known || version < (known.readVersion ?? 0)) return
    if (heldUnread === id && (next.unread === 0 || next.readUpTo > known.readUpTo)) heldUnread = null
    if (version === (known.readVersion ?? 0)) return
    reads.get(id)?.cancel?.()
    reads.delete(id)
    if (state.active === id && next.unread > 0) {
      heldUnread = id
      dispatch(id, { type: "divider", at: next.readUpTo })
    }
  }

  const applyRead = (read: ReadState) => {
    const known = bufferOf(read.buffer)
    if (!known) return
    const version = read.readVersion ?? 0
    const previous = known.readVersion ?? 0
    if (version < previous || (version === previous && read.readUpTo < known.readUpTo)) return
    if (version === previous && Math.max(read.readUpTo, read.mentionsUpTo ?? 0) < (known.mentionsUpTo ?? 0)) return
    reconcileRead(read.buffer, read)
    patch({
      buffers: state.buffers.map((entry) => entry.id === read.buffer
        ? { ...entry, readVersion: read.readVersion, readUpTo: read.readUpTo, mentionsUpTo: read.mentionsUpTo, readMentions: read.readMentions, unread: read.unread, mentions: read.mentions }
        : entry),
    })
  }

  const markBatch = (rooms: readonly Buffer[], pending: "markingAll" | "markingMentions") => {
    if (!stream || state[pending] || !rooms.length) return
    const mentions = pending === "markingMentions"
    const problem = mentions ? "Could not mark all mentions as read." : "Some conversations could not be marked as read. Try again."
    const connection = stream
    const refused = requestFailure()
    patch({ [pending]: true, notice: state.notice === problem ? null : state.notice })
    void Promise.allSettled(rooms.map(async room => {
      const version = room.readVersion ?? 0
      const saved = mentions
        ? await api.markMentionsRead(room.id, room.newest, version)
        : await api.markRead(room.id, room.newest, version)
      if (stream !== connection) return
      if (mentions && (saved.readVersion ?? 0) === version && saved.mentionsUpTo === undefined && saved.mentions > 0) {
        throw new Error("Server does not support reading mentions separately")
      }
      if (bufferOf(room.id)?.newest === room.newest) applyRead(saved)
    })).then(results => {
      if (stream !== connection) return
      const failures = results.filter(result => result.status === "rejected")
      if (failures.some(failure => refused(failure.reason))) return
      patch({ [pending]: false, notice: failures.length ? problem : state.notice })
    })
  }

  const confirmParked = (buffer: BufferId, tag: string | undefined) => {
    const held = parked.get(buffer)
    if (!held) return
    const remaining = withoutEcho(held, tag)
    if (remaining.length) parked.set(buffer, remaining)
    else parked.delete(buffer)
  }

  const applyMessage = (message: Message) => {
    confirmParked(message.buffer, message.clientTag)
    if (message.id > countedUpTo) {
      countedUpTo = message.id
      const seen = readingTimeline(message.buffer) !== undefined
      const counts = isConversational(message.kind) && !message.self && !seen
      patch({
        buffers: state.buffers.map((entry) =>
          entry.id === message.buffer
            ? {
                ...entry,
                ...(message.id > entry.newest && { newest: message.id, newestAt: message.ts }),
                unread: counts ? Math.min(entry.unread + 1, unreadCap) : entry.unread,
                mentions: counts && message.highlight ? Math.min(entry.mentions + 1, unreadCap) : entry.mentions,
              }
            : entry,
        ),
      })
    }
    dispatch(message.buffer, { type: "live", message })
    considerRead(message.buffer)
  }

  const applyNetwork = (status: NetworkStatus) => {
    const known = state.networks.find((network) => network.id === status.id)
    if (!known && !confirmedOrder.includes(status.id)) confirmedOrder = [...confirmedOrder, status.id]
    if (known === undefined || status.revision >= known.revision) {
      patch({ networks: upserted(state.networks, status) })
    }
  }

  const updateNetwork = async (request: Promise<NetworkStatus | null>) => {
    const connection = stream
    const result = await request
    if (result && connection === stream) applyNetwork(result)
    return result !== null
  }

  const withPendingChoice = (buffer: Buffer) => {
    const save = previewSaves.get(buffer.id)
    if (!save) return buffer
    save.saved = buffer.previews
    if (buffer.previews === "unknown") return buffer
    if (buffer.previews === save.requested) save.confirmed = true
    return { ...buffer, previews: state.pendingPreviews.get(buffer.id) }
  }

  const refreshMentions = async (id: BufferId) => {
    const timeline = state.timelines.get(id)
    if (timeline?.status !== "ready") return
    const connection = stream
    const choices = bufferOf(id)?.mentionsVersion
    const refused = requestFailure()
    try {
      for (const lines of [messagesOf(timeline), timeline.edge.kind === "detached" ? timeline.edge.tail : []]) {
        const first = lines[0]?.id
        const last = lines.at(-1)?.id
        if (first === undefined || last === undefined) continue
        let after = first - 1
        while (after < last) {
          const { messages, hasNewer } = await api.page(id, { after }, limits.longPage)
          if (stream !== connection || bufferOf(id)?.mentionsVersion !== choices) return
          dispatch(id, { type: "revised", messages: messages.map(withBookmark) })
          after = hasNewer ? messages.at(-1)?.id ?? last : last
        }
      }
    } catch (error) {
      if (stream !== connection || bufferOf(id)?.mentionsVersion !== choices || refused(error)) return
      dispatch(id, { type: "expired", head: countedUpTo, through: countedUpTo })
    }
  }

  const refreshHistory = (was: Buffer | undefined, next: Buffer, head: MessageId) => {
    const version = was?.historyVersion ?? 0
    const changes = (next.historyVersion ?? 0) - version
    if (!was || changes < 0) return
    const choices = (next.mentionsVersion ?? 0) - (was.mentionsVersion ?? 0)
    if (changes === 0) {
      if (!was.mentionsExcluded !== !next.mentionsExcluded) void refreshMentions(next.id)
      return
    }
    const added = (next.historyAdded ?? 0) > version
    if (changes === choices + (added ? 1 : 0)) {
      if (added) dispatch(next.id, { type: "olderAdded" })
      if (choices > 0) void refreshMentions(next.id)
      return
    }
    const { notification } = state
    const mention = notification?.opening && notification.buffer === next.id ? notification.message : undefined
    dispatch(next.id, { type: "expired", head, through: (choices ? undefined : next.removedThrough) ?? next.expiredThrough ?? head, mention })
  }

  const applyBuffer = (buffer: Buffer) => {
    const was = bufferOf(buffer.id)
    hearRoom(buffer.id)
    if (buffer.closed) roster.forget(buffer.id)
    reconcileRead(buffer.id, buffer)
    if (was && (was.readVersion ?? 0) > (buffer.readVersion ?? 0)) {
      buffer = { ...buffer, readVersion: was.readVersion, readUpTo: was.readUpTo, mentionsUpTo: was.mentionsUpTo, readMentions: was.readMentions, unread: was.unread, mentions: was.mentions }
    }
    patch({ buffers: inOrder(upserted(state.buffers, withPendingChoice(buffer))) })
    refreshHistory(was, buffer, countedUpTo)
    if (was?.mutedUntil || buffer.mutedUntil) refreshQuiet()
    if (opening === buffer.id && !buffer.closed) {
      open(buffer.id)
    } else if (buffer.closed && was?.closed === false && state.active === buffer.id) {
      const home = state.buffers.find((entry) => entry.network === buffer.network && entry.kind === "server")
      if (home !== undefined) {
        open(home.id)
      }
    }
  }

  const drop = (gone: ReadonlySet<BufferId>, home: NetworkId, networks = state.networks) => {
    const timelines = new Map(state.timelines)
    for (const buffer of gone) {
      timelines.delete(buffer)
      parked.delete(buffer)
      roster.forget(buffer)
      reads.get(buffer)?.cancel?.()
      reads.delete(buffer)
    }
    recency = recency.filter((buffer) => !gone.has(buffer))
    const buffers = state.buffers.filter((buffer) => !gone.has(buffer.id))
    const orphaned = state.active !== null && gone.has(state.active)
    patch({ networks, buffers, timelines, active: orphaned ? null : state.active })
    access.recheck()
    const next = orphaned
      ? (buffers.find((buffer) => buffer.network === home && buffer.kind === "server") ??
        buffers.find((buffer) => buffer.kind === "channel" && !buffer.closed && !buffer.muted) ?? buffers.find((buffer) => !buffer.closed))
      : undefined
    if (next !== undefined) {
      open(next.id)
    }
  }

  const applySojuJob = (job: SojuJob) => {
    const was = state.sojuJobs.get(job.network)
    patch({ sojuJobs: new Map(state.sojuJobs).set(job.network, job) })
    const network = state.networks.find((entry) => entry.id === job.network)
    const move = state.sojuMoves.get(job.network)
    if (move && sojuMoveActive(move)) return
    if (network && was && sojuJobActive(was) && job.state === "failed") noticeSoju(`Could not get all old messages from ${network.name}. Open Import from soju to try again.`)
  }

  const noticeSoju = (notice: string) => {
    if (watchingSoju) return
    sojuNotice = notice
    patch({ notice })
  }

  const applySojuMove = (move: SojuMove) => {
    const was = state.sojuMoves.get(move.network)
    patch({ sojuMoves: new Map(state.sojuMoves).set(move.network, move) })
    const network = state.networks.find((entry) => entry.id === move.network)
    const wentOn = was && sojuMoveActive(was) && was.state !== "returning"
    if (network && wentOn && (move.state === "returning" || move.state === "failed")) {
      noticeSoju(`Could not move ${network.name} to blabbrr. Open Import from soju to see why.`)
    }
  }

  const rememberAttempt = (network: NetworkId, { address, tls, pins, nick, username, realname, account = "", channels, oldMessages }: MoveRequest) => {
    const attempt = { address, tls, ...(pins ? { pins } : {}), nick, username, realname, account, channels: channels.map(({ name }) => name), oldMessages }
    patch({ sojuAttempts: new Map(state.sojuAttempts).set(network, attempt) })
  }

  const forget = (network: NetworkId) => {
    if (state.sojuMoves.has(network)) patch({ sojuMoves: new Map([...state.sojuMoves].filter(([id]) => id !== network)) })
    if (state.sojuAttempts.has(network)) patch({ sojuAttempts: new Map([...state.sojuAttempts].filter(([id]) => id !== network)) })
    if (state.sojuJobs.has(network)) patch({ sojuJobs: new Map([...state.sojuJobs].filter(([id]) => id !== network)) })
    confirmedOrder = confirmedOrder.filter((id) => id !== network)
    const gone = new Set(state.buffers.filter((buffer) => buffer.network === network).map((buffer) => buffer.id))
    drop(gone, network, state.networks.filter((entry) => entry.id !== network))
  }

  const applyGap = (head: MessageId) => {
    floor = head
    retain(refreshedRooms)
    for (const [buffer, timeline] of state.timelines) {
      dispatch(buffer, { type: "gap", head })
      if (timeline.following) {
        dispatch(buffer, { type: "latest" })
      }
    }
  }

  const onEvent = (event: StreamEvent) => {
    streaming = true
    try {
      applyEvent(event)
    } finally {
      streaming = false
    }
  }

  const isAboutMe = ({ buffer, added, removed }: MembersChanged) => {
    const me = state.networks.find((entry) => entry.id === bufferOf(buffer)?.network)?.nick
    return me !== undefined && [added, removed].some((nick) => nick !== undefined && sameNick(nick, me))
  }

  const applyEvent = (event: StreamEvent) => {
    switch (event.type) {
      case "destinations":
        patch({ destinations: event.list })
        return
      case "snapshot": {
        const first = !state.synced
        const current = state.active === null ? undefined : bufferOf(state.active)
        const previous = new Map(state.buffers.map(room => [room.id, room]))
        for (const buffer of event.snapshot.buffers) {
          hearRoom(buffer.id)
          reconcileRead(buffer.id, buffer)
        }
        countedUpTo = event.snapshot.head
        book = replaced(book, event.snapshot.preferences)
        confirmedOrder = event.snapshot.networks.map((entry) => entry.id)
        arrange(event.snapshot.order ?? null, event.snapshot.buffers)
        patch({
          synced: true,
          support: options.build ? state.support : api.support(event.snapshot.features ?? [
            "search-zone", "mention-controls", ...(places ? ["conversation-order"] : []),
          ]),
          roster: roster.clear(),
          destinations: event.snapshot.uploads === undefined ? state.destinations && initial.destinations : event.snapshot.uploads,
          networks: orderSave ? arranged(event.snapshot.networks, orderSave.requested) : event.snapshot.networks,
          sojuJobs: new Map(event.snapshot.sojuJobs?.map((job) => [job.network, job])),
          sojuMoves: new Map(event.snapshot.sojuMoves?.map((move) => [move.network, move])),
          buffers: inOrder(event.snapshot.buffers.map(withPendingChoice)),
          preferences: shown(book),
          savedPreferences: book.saved,
        })
        followConnection(event.snapshot.connection ?? null)
        if (!options.build) confirmUser()
        followDefaults()
        const gone = new Set([...previous.keys()].filter((id) => !bufferOf(id)))
        if (gone.size > 0) drop(gone, current?.network ?? 0)
        catchUp()
        refreshQuiet()
        restoreBookmarks(event.snapshot.bookmarks)
        if (!event.resumed) {
          applyGap(event.snapshot.head)
        }
        for (const buffer of event.snapshot.buffers) refreshHistory(previous.get(buffer.id), buffer, event.snapshot.head)
        if (opening !== null && bufferOf(opening)?.closed === false) {
          open(opening)
        } else if (current?.kind === "query" && !current.closed && bufferOf(current.id)?.closed) {
          const home = state.buffers.find((entry) => entry.network === current.network && entry.kind === "server")
          if (home) open(home.id)
        } else if (first && state.active === null) {
          const start =
            state.buffers.find((buffer) => buffer.id === preferred && !(buffer.closed && buffer.kind === "query")) ?? state.buffers.find((buffer) => buffer.kind === "channel" && !buffer.closed && !buffer.muted) ?? state.buffers.find((buffer) => !buffer.closed)
          if (start !== undefined) {
            open(start.id)
          }
        }
        watchMentions()
        closing.snapshot()
        return
      }
      case "message":
        applyMessage(event.message)
        return
      case "buffer":
        applyBuffer(event.buffer)
        return
      case "read":
        applyRead(event.state)
        return
      case "network":
        applyNetwork(event.status)
        return
      case "reset":
        countedUpTo = Math.max(countedUpTo, event.head)
        patch({ roster: roster.clear(state.active === null ? undefined : bufferOf(state.active)) })
        applyGap(event.head)
        return
      case "members":
        if (state.timelines.has(event.buffer) && openChannel(event.buffer)) roster.changed(event, state.roster, isAboutMe(event))
        return
      case "revised":
        if (bookmarks) {
          for (const message of event.messages) {
            if (message.bookmarked) bookmarks.add(message.id)
            else bookmarks.delete(message.id)
          }
        }
        dispatch(event.buffer, { type: "revised", messages: event.messages })
        return
      case "preferences":
        settle({ book: heard(book, event.preferences), send: null })
        return
      case "sojuJob":
        applySojuJob(event.job)
        return
      case "sojuMove":
        applySojuMove(event.move)
        return
      case "networkRemoved":
        forget(event.network)
        return
      case "bufferRemoved":
        if (bufferOf(event.buffer)) drop(new Set([event.buffer]), event.network)
        return
      case "conversationsOrdered": {
        arrange(event.order)
        const versions = new Map(event.order.states?.map(({ id, stateVersion }) => [id, stateVersion]))
        patch({ buffers: inOrder(state.buffers.map((entry) => {
          const stateVersion = versions.get(entry.id)
          return stateVersion === undefined ? entry : { ...entry, stateVersion }
        })) })
        return
      }
      case "buffersOrdered": {
        if (places) return
        const positions = new Map(event.buffers.map((id, index) => [id, index + 1]))
        const buffers = state.buffers.map((entry) => {
          const position = positions.get(entry.id)
          return position === undefined ? entry : { ...entry, pinned: event.pinned, position }
        })
        patch({ buffers: inOrder(buffers) })
        return
      }
      case "networksOrdered":
        confirmOrder(event.networks)
        if (!orderSave) {
          patch({ networks: arranged(state.networks, event.networks) })
        }
        return
      default:
        event satisfies never
    }
  }

  const retryHosting = () => {
    hostingRetry?.()
    const { status } = state.localHosting
    if (state.link === "live" && (status === "checking" || status === "full" || status === "unavailable" || status === "unknown")) {
      hostingRetry = later(() => { void checkSession() }, hostingRetryMs)
    }
  }

  const checkSession = async () => {
    if (renewal) {
      renewal.recheck = true
      return
    }
    if (accountProbe) return
    hostingRetry?.()
    const probe = api.me()
    accountProbe = probe
    try {
      const account = await probe
      if (accountProbe === probe && state.auth === "open") {
        if (account.username !== state.username || (userId !== null && account.userId !== undefined && account.userId !== userId)) {
          lock("expired")
          return
        }
        if (account.userId) userId = account.userId
        if (looks.held()) confirmUser()
        else patch({ appearance: enterAppearance(account, state.appearance.offer?.gate ?? false) })
        if (state.link === "live") followDefaults()
        patch({
          access: accessFor(account), method: account.method ?? "password",
          localHosting: state.link === "live" ? hostingFor(account) : checkingHosting,
        })
      }
    } catch (error) {
      if (accountProbe === probe && error instanceof ApiError && error.failure === "unauthorized") lock("expired")
    } finally {
      if (accountProbe === probe) {
        accountProbe = undefined
        retryHosting()
      }
    }
  }

  const refreshHosting = () => {
    accountProbe = undefined
    patch({ localHosting: checkingHosting })
    void checkSession()
  }

  const catchUp = () => {
    for (const buffer of state.timelines.keys()) {
      dispatch(buffer, { type: "retry" })
    }
    for (const [tag, resend] of [...resends]) {
      resend.cancel?.()
      resends.delete(tag)
      transmit(resend.buffer, tag, resend.attempt)
    }
  }

  const sendParked = () => {
    for (const [tag, { buffer, attempt, cancel }] of [...resends]) {
      if (cancel) continue
      resends.delete(tag)
      transmit(buffer, tag, attempt)
    }
  }

  const block = (found: Outdated, account?: Account) => {
    const identity = account && { ...identify(account), appearance: enterAppearance(account, false) }
    const unconfirmed = [...state.timelines].flatMap(([buffer, timeline]) =>
      timeline.pending.filter(line => line.status === "sending" || line.status === "waiting").map(line => ({ buffer, tag: line.tag })))
    const notice = transfers.mayBePublic() ? "Your upload stopped. A file may already be public."
      : state.uploads.size ? "Your upload stopped. Choose your files again." : state.notice
    disconnect()
    for (const { buffer, tag } of unconfirmed) resends.set(tag, { buffer, attempt: 1, cancel: null })
    book = replaced(emptyBook, book.saved)
    updateLink("idle", { ...identity, auth: "outdated", outdated: { ...found, signedIn: true, checking: false, unanswered: false }, notice })
  }

  const compare = async (passed: () => void, account?: Account, asked?: ReturnType<typeof api.serverVersion>) => {
    if (!options.build) {
      passed()
      return
    }
    const turn = ++comparisonTurn
    const refused = requestFailure()
    cancelComparisonRetry()
    let listed: readonly string[] = []
    try {
      const server = await (asked ?? api.serverVersion())
      if (turn !== comparisonTurn) return
      const found = outdated(options.build, server)
      if (found) {
        block(found, account)
        return
      }
      listed = server?.features ?? []
    } catch (error) {
      if (turn !== comparisonTurn) return
      if (error instanceof ApiError && error.failure === "unauthorized" && refused(error)) return
      comparisonRetry = later(() => { void compareAgain() }, versionRetryMs)
    }
    comparisonDue = false
    patch({ support: api.support(listed) })
    followConnection(connection)
    confirmUser()
    if (state.link === "live" || !state.support["shared-appearance"]) followDefaults()
    passed()
  }

  const track = (work: Promise<void>) => {
    const tracked: Promise<unknown> = Promise.allSettled([comparison, work]).then(() => {
      if (comparison !== tracked) return
      comparison = undefined
      if (state.link === "live") sendParked()
    })
    comparison = tracked
    return tracked
  }

  const compareAgain = () => track(compare(() => {}))
  const compareIfDue = () => comparisonDue ? comparison ?? compareAgain() : undefined
  const hold = () => renewal?.request ?? compareIfDue()
  const compared = async () => {
    while (comparison || comparisonDue) await (comparison ?? compareIfDue())
  }

  const onStatus = (status: StreamStatus) => {
    const was = state.link
    if (status === "reconnecting") {
      forgetComparison()
      if (options.build) {
        comparisonDue = true
        accountProbe = undefined
        api.awaitSupport()
      }
      hostingRetry?.()
      patch({ localHosting: checkingHosting })
    }
    updateLink(status)
    if (status === "live" && was !== "live") {
      if (was === "reconnecting") {
        accountProbe = undefined
        void checkSession()
        resume()
      } else {
        retryHosting()
      }
      if (comparisonRetry) void compareAgain()
    }
    if (status === "reconnecting") {
      followConnection(null)
      void checkSession()
    }
  }

  const identify = (account: Account) => {
    const { username } = account
    if (state.username !== null && (state.username !== username || (userId !== null && account.userId !== undefined && account.userId !== userId))) clearAccount()
    userId = account.userId ?? null
    return { username, access: accessFor(account), method: account.method ?? "password" }
  }

  const enterAppearance = (account: Account, gating: boolean) => {
    const fresh = justSignedIn
    justSignedIn = false
    return looks.enter({ username: account.username, userId: account.userId ?? null, confirmed: state.support["user-identity"] }, fresh, gating)
  }

  const confirmUser = () => {
    if (state.auth === "open" && userId !== null && state.support["user-identity"]) looks.confirm(userId)
  }

  const connect = (account: Account) => {
    transfers.clear()
    patch({ auth: "open", ...identify(account), appearance: enterAppearance(account, true), localHosting: hostingFor(account), active: state.synced ? state.active : null })
    if (stream) return
    stream = options.openStream({ onEvent, onStatus, hold })
    if (state.active === null && preferred) {
      early = { buffer: preferred, page: api.page(preferred, { latest: true }, limits.page) }
      early.page.catch(() => undefined)
    }
  }

  const admit = async (request: Promise<Account>) => {
    const account = await request
    justSignedIn = true
    await compare(() => connect(account), account)
    if (state.auth === "locked" || state.auth === "setup") {
      throw new ApiError("unauthorized", "The server ended this sign-in. Try again.", 401)
    }
  }

  const enterWith = (request: Promise<Account>) => {
    const entering = admit(request)
    void track(entering)
    return entering
  }

  const arrive = () => {
    const turn = ++comparisonTurn
    accessProbe = undefined
    const version = options.build && options.signedIn ? api.serverVersion() : undefined
    version?.catch(() => undefined)
    void track(api.me().then(
      (account) => turn === comparisonTurn ? compare(() => connect(account), account, version) : undefined,
      (error: unknown) => {
        if (turn !== comparisonTurn) return
        if (!(error instanceof ApiError && error.failure === "unauthorized")) unanswered()
        else if (state.outdated?.signedIn) lock("expired")
        else {
          patch({ appearance: looks.leave() })
          return refreshAccess()
        }
      },
    ))
  }

  const failedSend = (buffer: BufferId, tag: string) =>
    state.timelines.get(buffer)?.pending.some((line) => line.tag === tag && line.status === "failed") === true

  const transmit = (buffer: BufferId, tag: string, attempt: number) => {
    const pending = state.timelines.get(buffer)?.pending.find((entry) => entry.tag === tag)
    const connection = stream
    const sender = accountRevision
    if (pending === undefined) return
    if (connection === null || (options.build && (state.link !== "live" || comparison))) {
      if (pending.status === "failed") dispatch(buffer, { type: "resend", tag })
      resends.set(tag, { buffer, attempt, cancel: null })
      return
    }
    dispatch(buffer, { type: "resend", tag })
    const refused = requestFailure()
    api.send(buffer, { text: pending.text, clientTag: tag, replyTo: pending.reply?.to, quote: pending.quote }).then(
      (result) => {
        if (sender !== accountRevision) return
        if (result.partial) patch({ notice: "Only the first lines of that message were sent." })
        const first = result.messages[0]
        if (connection !== stream) {
          if (first) {
            confirmParked(buffer, tag)
            if (state.timelines.get(buffer)?.pending.some(line => line.tag === tag)) dispatch(buffer, { type: "discard", tag })
          }
          return
        }
        const beforeReplay = first !== undefined && floor !== null && first.id <= floor
        dispatch(buffer, beforeReplay ? { type: "discard", tag } : { type: "sendSettled", tag, status: "sent" })
      },
      (error: unknown) => {
        if (connection !== stream || !state.timelines.get(buffer)?.pending.some((entry) => entry.tag === tag)) return
        if (refused(error)) {
          return
        }
        const retryable = error instanceof ApiError && error.retryable
        const moving = error instanceof ApiError && error.failure === "moving"
        const reason = error instanceof Error ? error.message : "The message could not be sent."
        if (!retryable || attempt >= sendAttempts && !moving) {
          dispatch(buffer, { type: "sendSettled", tag, status: "failed", error: reason })
          return
        }
        dispatch(buffer, { type: "sendSettled", tag, status: "waiting", error: reason })
        const next = moving ? attempt : attempt + 1
        const delay = moving ? firstResendMs : Math.min(firstResendMs * 2 ** (attempt - 1), maxResendMs)
        const cancel = later(() => {
          resends.delete(tag)
          transmit(buffer, tag, next)
        }, delay)
        resends.set(tag, { buffer, attempt: next, cancel })
      },
    )
  }

  const enter = (buffer: BufferId) => {
    navigation++
    opening = null
    waitingRoom = null
    const entering = state.active !== buffer
    if (entering) {
      heldUnread = null
      closing.opened(buffer)
      patch({ active: buffer })
      watchMentions()
    }
    if (!travelling && trail[trailAt] !== buffer) {
      trail = [...trail.slice(Math.max(0, trailAt + 2 - trailLimit), trailAt + 1), buffer]
      trailAt = trail.length - 1
    }
    const cached = state.timelines.has(buffer)
    ensure(buffer)
    if (entering && cached) {
      const known = bufferOf(buffer)
      dispatch(buffer, { type: "divider", at: known !== undefined && known.unread > 0 ? known.readUpTo : null })
    }
  }

  const cancelNotificationJump = () => {
    if (state.notification?.opening) patch({ notification: null })
  }

  const signInOperator = async (input: string, password: string) => {
    const prompt = state.operatorPrompt
    if (!prompt || prompt.busy) return
    const invalid = "Enter an operator name without spaces and a password that fit on one IRC line."
    const name = operatorName(input)
    if (!name || !password || /[\r\n]/.test(password) || password.includes("\0")) {
      patch({ operatorPrompt: { ...prompt, error: invalid } })
      return
    }
    const refused = requestFailure()
    const alreadyOperator = state.networks.some((entry) => entry.id === prompt.network && entry.operator)
    const pending = { ...prompt, name, busy: true, error: null, awaitingGrant: false }
    patch({ operatorPrompt: pending })
    try {
      await api.signInOperator(prompt.network, prompt.connection, name, password)
      if (state.operatorPrompt === pending) patch({ operatorPrompt: null })
    } catch (reason) {
      if (state.operatorPrompt !== pending || refused(reason)) return
      const status = reason instanceof ApiError ? reason.status : 0
      const error = status === 400 ? invalid
        : status === 409 ? "The server rejected IRC operator sign-in."
        : status === 412 ? "Turn on TLS for this IRC network before signing in as an operator."
        : status === 429 ? "Wait for the previous sign-in to finish or reconnect."
        : "The server didn’t confirm IRC operator sign-in."
      const unanswered = status === 0 || status === 429 || status >= 500
      patch({ operatorPrompt: { ...pending, busy: false, error, awaitingGrant: !alreadyOperator && unanswered } })
    }
  }

  const runCommand = async (buffer: BufferId, text: string, follow?: true) => {
    const line = text.trimStart()
    if (line === "" || !bufferOf(buffer)) return false
    const operator = operatorCommand(text)
    if (operator) {
      if (operator.blocked) throw new Error(operatorHint)
      const room = bufferOf(buffer)
      const network = state.networks.find((entry) => entry.id === room?.network)
      if (state.active !== buffer || state.link !== "live" || network?.phase !== "ready" || !network.connection) {
        throw new Error("Connect to this network before signing in as an IRC operator.")
      }
      api.checkOperatorTransport()
      patch({ operatorPrompt: {
        room: buffer, network: network.id, networkName: network.name, connection: network.connection,
        name: operator.name, busy: false, error: null,
      } })
      return true
    }
    const hasMessage = /^\/(?:msg|query|notice) \p{White_Space}*\P{White_Space}+ /iu.test(line)
    if (text.includes("\0") || (/[\r\n]/.test(text) && !hasMessage)) throw new Error("Send one command at a time on a single line.")
    const connection = stream
    const refused = requestFailure()
    const request = ++navigation
    opening = null
    let result
    try {
      const body = { text: line, clientTag: newTag(), follow }
      result = /^\/(?:part|leave)(?: |$)/i.test(line)
        ? await access.run("leave", confirmAutobrr => api.send(buffer, confirmAutobrr ? { ...body, confirmAutobrr } : body), () => !!bufferOf(buffer))
        : await api.send(buffer, body)
      if (result === null) return false
    } catch (error) {
      if (connection === stream && refused(error)) {
        throw new Error("Sign in again to send this.", { cause: error })
      }
      throw error
    }
    if (connection !== stream) return true
    if (result.partial) {
      patch({ notice: "Only the first lines of that message were sent." })
    }
    if (result.note !== undefined) {
      patch({ notice: result.note })
    }
    if (request === navigation && result.opened !== undefined) {
      if (bufferOf(result.opened)?.closed === false) open(result.opened)
      else opening = result.opened
    }
    return true
  }

  const command = async (buffer: BufferId, text: string, follow?: true) => {
    if (closing.holds(buffer)) throw new Error(closingHint)
    commands.set(buffer, (commands.get(buffer) ?? 0) + 1)
    try {
      return await runCommand(buffer, text, follow)
    } finally {
      const left = (commands.get(buffer) ?? 1) - 1
      if (left > 0) {
        commands.set(buffer, left)
      } else {
        commands.delete(buffer)
        patch({})
      }
    }
  }

  const unfinished: Session["unfinished"] = (buffer) => {
    const lines = [...(state.timelines.get(buffer)?.pending ?? []), ...(parked.get(buffer) ?? [])].filter(line => line.status !== "sent")
    if (lines.some(line => line.status === "failed")) return "failed"
    if (lines.length || commands.has(buffer)) return "sending"
    return state.uploads.has(buffer) ? "upload" : null
  }

  const open = (buffer: BufferId) => {
    cancelNotificationJump()
    enter(buffer)
    considerRead(buffer)
  }

  const waypoint = (back: boolean) => {
    const step = back ? -1 : 1
    for (let at = trailAt + step; at >= 0 && at < trail.length; at += step) {
      const room = trail[at]
      if (room !== undefined && room !== state.active && bufferOf(room)?.closed === false) return { at, room }
    }
    return null
  }

  const travel = (back: boolean) => {
    const next = waypoint(back)
    if (!next) return false
    trailAt = next.at
    travelling = true
    try {
      open(next.room)
    } finally {
      travelling = false
    }
    return true
  }

  const jump = (buffer: BufferId, id: MessageId, unread = false) => {
    enter(buffer)
    const timeline = state.timelines.get(buffer)
    const marker = unread && timeline ? (hasDivider(timeline, id) ? "visible" : "missing") : undefined
    dispatch(buffer, { type: "jump", id, marker })
  }

  const latest = (buffer: BufferId) => {
    if (state.notification?.buffer === buffer) cancelNotificationJump()
    dispatch(buffer, { type: "latest" })
    considerRead(buffer)
  }

  const formFailure = () => {
    const owner = accountRevision
    const opened = openedNotifications
    return (error: unknown) => {
      if (opened !== openedNotifications && owner === accountRevision && state.auth === "open") {
        patch({ notice: error instanceof Error ? error.message : "That did not work. Try again." })
      }
    }
  }

  const transfers = createUploads(api, () => state, patch, requestFailure, refreshHosting, options, newTag)

  const closing = createClosing(api, () => state, patch, requestFailure, () => stream?.probe(), (buffer) => unfinished(buffer) !== null)

  return {
    subscribe(listener) {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
    onResume(listener) {
      resumes.add(listener)
      return () => resumes.delete(listener)
    },
    getState: () => state,
    start(returned = false) {
      if (returned) justSignedIn = true
      unfollowLooks ??= looks.follow()
      transfers.clear()
      patch({ auth: "checking" })
      arrive()
    },
    recheck() {
      if (state.outdated === null) return
      patch({ outdated: { ...state.outdated, checking: true, unanswered: false } })
      forgetComparison()
      arrive()
    },
    compared,
    chooseAppearance: (change) => editAppearance(looks.choose(change)),
    scopeAppearance: (setting, scope) => looks.scope(setting, scope),
    answerAppearance: (answer) => looks.answer(answer),
    shareAppearance,
    paintedAppearance: (paint) => looks.painted(paint),
    forgetAppearance: () => patch({ appearance: looks.leave() }),
    stop() {
      unfollowLooks?.()
      unfollowLooks = undefined
      disconnect()
      patch({ roster: roster.clear() })
      updateLink("idle")
    },
    unsaved: () => interruptedSends().length > 0 || state.uploads.size > 0 || [...guards].some(unsaved => unsaved()),
    guard(unsaved) {
      guards.add(unsaved)
      return () => guards.delete(unsaved)
    },
    interruptedSends,
    restoreSends(sends) {
      parked = new Map(sends)
    },
    async setUp(credentials) {
      await enterWith(api.setUp(credentials))
    },
    async retryProvider() {
      if (state.auth !== "locked" || state.access.retrying) return
      patch({ access: { ...state.access, retrying: true } })
      await refreshAccess(true)
    },
    async signIn(signIn) {
      if (leaving) await leaving
      await enterWith(api.signIn(signIn))
    },
    signOut() {
      if (transfers.mayBePublic()) patch({ notice: "Signing out stops uploads. A file may already be public." })
      transfers.clear()
      leaving ??= api.signOut().then(() => lock("signOut"), (error: unknown) => {
        if ((state.auth === "open" || state.outdated?.signedIn) && error instanceof ApiError && error.failure !== "unauthorized") {
          throw new ApiError(error.failure, error.message + " You’re still signed in.", error.status)
        }
        throw error
      }).finally(() => { leaving = undefined })
      return leaving
    },
    async changePassword(currentPassword, newPassword) {
      const pending = { request: api.changePassword(currentPassword, newPassword), recheck: false }
      renewal = pending
      accountProbe = undefined
      try {
        await pending.request
        if (renewal === pending) credentialVersion++
      } catch (error) {
        if (renewal === pending && error instanceof ApiError && error.failure === "unauthorized") lock("expired")
        throw error
      } finally {
        if (renewal === pending) {
          renewal = undefined
          if (pending.recheck || state.link === "reconnecting" || state.localHosting === checkingHosting) void checkSession()
        }
      }
    },
    open(buffer) {
      const room = bufferOf(buffer)
      if (room?.kind === "query" && room.closed) {
        command(buffer, "/query").catch((error: unknown) => patch({ notice: error instanceof Error ? error.message : "Could not reopen the chat." }))
        return
      }
      if (room) open(buffer)
    },
    travel,
    canTravel: (back) => waypoint(back) !== null,
    followChannel(source, channel) {
      if (!bufferOf(source) || !/^#[^\s,:\p{Cc}]+$/u.test(channel)) return
      const connection = stream
      command(source, "/join " + channel, true).catch((error: unknown) => {
        if (connection === stream) patch({ notice: error instanceof Error ? error.message : "Could not join " + channel + "." })
      })
    },
    retryMembers: () => roster.retry(),
    warm,
    pressGif: (buffer, id, link, press) => dispatch(buffer, { type: "gif", id, link, press }),
    near: (buffer, edge, near) => dispatch(buffer, { type: "near", edge, near }),
    pageOnce(buffer, edge) {
      const timeline = state.timelines.get(buffer)
      if (!timeline || timeline.status !== "ready" || timeline.inflight.older || timeline.inflight.newer) return
      if (edge === "older" && timeline.following && timeline.hasOlder) dispatch(buffer, { type: "follow", following: false })
      pump(buffer, edge)
    },
    follow(buffer, following) {
      dispatch(buffer, { type: "follow", following })
      considerRead(buffer)
    },
    jump(buffer, id, unread) {
      if (!bufferOf(buffer)) return
      cancelNotificationJump()
      jump(buffer, id, unread)
    },
    cancelJump(buffer, id) {
      if (buffer === state.active) dispatch(buffer, { type: "cancelJump", id })
    },
    queueNotification(buffer, message) {
      if (state.auth === "setup" || (state.auth === "locked" && state.username === null)) return
      patch({ notification: { buffer, message } })
    },
    followNotification() {
      const { notification } = state
      if (!notification || state.auth !== "open" || state.appearance.offer?.gate || !state.synced) return false
      const { buffer, message } = notification
      if (!bufferOf(buffer)) {
        if (countedUpTo >= message) patch({ notification: null })
        return false
      }
      if (notification.opening) return false
      openedNotifications++
      patch({ notification: { ...notification, opening: true } })
      jump(buffer, message)
      return true
    },
    landed(buffer, target) {
      const { notification } = state
      if (!notification?.opening || notification.buffer !== buffer || notification.message !== target.row) return
      const timeline = state.timelines.get(buffer)
      if (timeline?.status === "ready" && timeline.target === target) patch({ notification: null })
    },
    formFailure,
    async submitForm(request) {
      const failed = formFailure()
      try {
        return await request
      } catch (error) {
        failed(error)
        throw error
      }
    },
    latest,
    retry: (buffer) => dispatch(buffer, { type: "retry" }),
    send(buffer, draft) {
      if (operatorCommand(draft.text)) {
        patch({ notice: operatorHint })
        return false
      }
      const lines = draft.text.replace(/^(?:[^\S\n]*\n)+/, "").trimEnd()
      const text = lines.includes("\n") ? lines : lines.trimStart()
      if (text === "" || !bufferOf(buffer)) return false
      if (closing.holds(buffer)) {
        patch({ notice: closingHint })
        return false
      }
      ensure(buffer)
      latest(buffer)
      const pending: Pending = {
        tag: newTag(),
        text,
        ts: now(),
        status: "sending",
        quote: draft.quote,
        reply: draft.replyTo,
      }
      dispatch(buffer, { type: "queued", pending })
      transmit(buffer, pending.tag, 1)
      return true
    },
    command,
    signInOperator,
    cancelOperator: () => patch({ operatorPrompt: null }),
    attachmentMenu: open => patch({ attachmentMenu: open }),
    imageMode: mode => patch({ imageMode: mode, attachmentMenu: false }),
    attach(room, files, attached, retry, picked) {
      const held = closing.holds(room)
      if (!held && !leaving && stream && (!state.synced || bufferOf(room))) return transfers.attach(room, files, attached, retry, picked)
      if (held) patch({ notice: closingHint })
      for (const file of files) file.release?.()
      return Promise.resolve()
    },
    answerUpload: transfers.answer,
    cancelUpload: transfers.cancel,
    resend(buffer, tag) {
      if (failedSend(buffer, tag)) transmit(buffer, tag, 1)
    },
    discard(buffer, tag) {
      if (!failedSend(buffer, tag)) return false
      dispatch(buffer, { type: "discard", tag })
      return true
    },
    noteActivity: activity.note,
    attend(next) {
      if (next && !attending) {
        roster.resume()
        resume()
      }
      if (attending !== next) {
        attending = next
        watchMentions()
      }
      if (next && state.active !== null) {
        considerRead(state.active)
      }
    },
    orderBuffer,
    moveConversation(room, move) {
      if (!state.support["conversation-order"]) {
        orderBuffer(room, move.to === "pinned", move.before ?? move.after)
        return
      }
      const connection = stream
      const refused = requestFailure()
      api.moveConversation(room, move).catch((error: unknown) => {
        if (connection === stream && !refused(error)) moveRefused(error)
      })
    },
    dropConversation(room, move) {
      if (!order || !state.support["conversation-order"] || !state.support["conversation-pins"]) return
      drops = [...drops, { room, move }]
      arrange(order)
      patch({ buffers: inOrder(state.buffers) })
      if (drops.length === 1) void saveDrops()
    },
    resetConversations: (channelsOf) => api.resetConversations(channelsOf),
    unfinished,
    manageChats: closing.begin,
    chooseChats: closing.choose,
    closeChats: closing.close,
    drafting: closing.drafting,
    bookmark(message, saved) {
      const connection = stream
      const refused = requestFailure()
      api.bookmark(message, saved).then(
        () => {
          if (stream === connection) patch({ notice: saved ? "Message bookmarked." : "Bookmark removed." })
        },
        (error: unknown) => {
          if (connection === stream && !refused(error)) patch({ notice: "Could not update this bookmark." })
        },
      )
    },
    markUnread(buffer, from) {
      if (!bufferOf(buffer)) return
      const connection = stream
      const refused = requestFailure()
      api.markUnread(buffer, from).then(
        (read) => {
          if (stream === connection && (read.readVersion ?? 0) > (bufferOf(buffer)?.readVersion ?? 0)) applyRead(read)
        },
        (error: unknown) => {
          if (stream === connection && !refused(error)) patch({ notice: "Could not mark that message unread." })
        },
      )
    },
    markMentionsRead() {
      markBatch(state.buffers.filter(room => !room.muted && room.mentions > 0), "markingMentions")
    },
    markAllRead(ids) {
      const requested = new Set(ids)
      markBatch(state.buffers.filter(room => requested.has(room.id) && room.readUpTo < room.newest), "markingAll")
    },
    showMentions(buffer, ids) {
      onScreen = { buffer, ids }
      watchMentions()
    },
    markRead(buffer) {
      if (heldUnread === buffer) heldUnread = null
      const known = bufferOf(buffer)
      if (known === undefined || known.readUpTo >= known.newest) {
        return
      }
      patch({ buffers: state.buffers.map((entry) => (entry.id === buffer ? { ...entry, readUpTo: entry.newest, unread: 0, mentions: 0 } : entry)) })
      scheduleRead(buffer)
    },
    pause(buffer, minutes) {
      if (buffer === null) {
        settle(asked(book, { doNotDisturbUntil: minutes > 0 ? now() + minutes * 60_000 : minutes }))
        return
      }
      if (!bufferOf(buffer)) return
      const connection = stream
      const refused = requestFailure()
      api.muteFor(buffer, minutes).then(checkRoom(buffer)).catch((error: unknown) => {
        if (connection === stream && !refused(error)) patch({ notice: "Could not mute that conversation." })
      })
    },
    mute(target, muted) {
      if ("buffer" in target && !bufferOf(target.buffer)) return
      const key = "buffer" in target ? `buffer ${target.buffer}` : `network ${target.network}`
      const turn = ++muteTurn
      muteTurns.set(key, turn)
      const network = "network" in target ? state.networks.find((entry) => entry.id === target.network) : undefined
      const touched = (buffer: Buffer) => ("buffer" in target ? buffer.id === target.buffer : buffer.network === target.network && muted)
      const before = new Map(state.buffers.filter(touched).map((buffer) => [buffer.id, buffer.muted]))
      patch({
        networks: network === undefined ? state.networks : upserted(state.networks, { ...network, muted }),
        buffers: state.buffers.map((buffer) => (touched(buffer) ? { ...buffer, muted } : buffer)),
      })
      const name = network?.name ?? bufferOf("buffer" in target ? target.buffer : -1)?.name ?? "That"
      const refused = requestFailure()
      const request = "buffer" in target ? api.muteBuffer(target.buffer, muted).then(checkRoom(target.buffer)) : api.muteNetwork(target.network, muted)
      request.then(
        () => {
          if (muteTurns.get(key) === turn) {
            muteTurns.delete(key)
          }
        },
        (error: unknown) => {
          if (muteTurns.get(key) !== turn) return
          const signedOut = refused(error)
          muteTurns.delete(key)
          patch({
            networks: network === undefined ? state.networks : state.networks.map((entry) => (entry.id === network.id ? { ...entry, muted: network.muted } : entry)),
            buffers: state.buffers.map((buffer) => ({ ...buffer, muted: before.get(buffer.id) ?? buffer.muted })),
            notice: signedOut ? "Sign in again to change what is muted." : `${name} was not ${muted ? "muted" : "unmuted"}. Check the connection and try again.`,
          })
        },
      )
    },
    excludeMentions(buffer, excluded) {
      if (!bufferOf(buffer)) return
      const connection = stream
      const refused = requestFailure()
      api.excludeMentions(buffer, excluded).then(checkRoom(buffer)).catch((error: unknown) => {
        if (connection === stream && !refused(error)) patch({ notice: "Mentions did not change. Check the connection and try again." })
      })
    },
    choosePreviews(buffer, choice) {
      const known = bufferOf(buffer)
      if (known === undefined || known.previews === "unknown" || known.previews === choice) {
        return
      }
      const chosen = (previews: Buffer["previews"]) => state.buffers.map((entry) => (entry.id === buffer ? { ...entry, previews } : entry))
      const pending = state.pendingPreviews.has(buffer)
      patch({ buffers: chosen(choice), pendingPreviews: new Map(state.pendingPreviews).set(buffer, choice) })
      if (pending) return

      const save = async (requested: PreviewChoice, saved: Buffer["previews"]) => {
        const result = { requested, saved, confirmed: false }
        previewSaves.set(buffer, result)
        const refused = requestFailure()
        const check = checkRoom(buffer)
        const answer = await api.choosePreviews(buffer, requested).then(room => {
          check(room)
          return { unreadable: !room || room.previews === "unknown" }
        }, (error: unknown) => ({ error, unreadable: false }))
        const { unreadable } = answer
        const failure = "error" in answer ? answer : null
        if (previewSaves.get(buffer) !== result) return
        if (failure && refused(failure.error)) return
        previewSaves.delete(buffer)
        if (!failure && !result.confirmed && !unreadable && result.saved !== "unknown") result.saved = requested
        const latest = state.pendingPreviews.get(buffer)
        if (latest !== requested && !unreadable && result.saved !== "unknown" && state.auth === "open" && bufferOf(buffer)) {
          void save(latest, result.saved)
          return
        }
        const pendingPreviews = new Map(state.pendingPreviews)
        pendingPreviews.delete(buffer)
        patch({
          pendingPreviews,
          buffers: result.saved === latest ? state.buffers : chosen(result.saved),
          notice: failure && !result.confirmed ? `Link previews in ${known.name} did not change. Check the connection and try again.` : state.notice,
        })
      }
      void save(choice, known.previews)
    },
    orderNetworks(order) {
      const next = arranged(state.networks, order)
      if (sameOrder(next, state.networks)) {
        return
      }
      const requested = next.map((entry) => entry.id)
      const pending = orderSave
      const save = pending ?? { requested }
      save.requested = requested
      orderSave = save
      patch({ networks: next })
      if (!pending) void saveOrder(save)
    },
    async addNetwork(setup) {
      await updateNetwork(api.addNetwork(setup))
    },
    answerAutobrr: access.answer,
    editNetwork(network, edit) {
      return updateNetwork(access.run("save", confirmAutobrr =>
        api.editNetwork(network, confirmAutobrr ? { ...edit, confirmAutobrr } : edit)))
    },
    async setRelay(buffer, nick, relay) {
      requireRoom(buffer)
      await api.setRelay(buffer, nick, relay)
    },
    async moderate(buffer, action) {
      requireRoom(buffer)
      const connection = stream
      const refused = requestFailure()
      try {
        const result = await api.moderate(buffer, action)
        if (connection === stream) roster.invalidate(buffer, result.confirmed && action.nick ? "now" : "scheduled")
        return result
      } catch (error) {
        if (connection === stream && refused(error)) {
          throw new Error("Sign in again to do this.", { cause: error })
        }
        throw error
      }
    },
    async setConnected(network, connected) {
      await updateNetwork(api.setConnected(network, connected))
    },
    async removeNetwork(network) {
      const connection = stream
      await api.removeNetwork(network)
      if (connection === stream) forget(network)
    },
    async deleteConversation(buffer) {
      const connection = stream
      requireRoom(buffer)
      const room = bufferOf(buffer)
      await api.deleteConversation(buffer)
      if (connection === stream && room && bufferOf(buffer)) drop(new Set([buffer]), room.network)
    },
    confirmCleanup: command => api.confirmCleanup(command),
    saveLogging: change => api.saveLogging(change),
    setChannelType: (buffer, type) => api.setChannelType(buffer, type),
    confirmRetention: (confirmation) => api.confirmRetention(confirmation),
    saveDestination: async change => {
      if (!change.version && change.service === "gofile" && state.destinations?.destinations.some(d => d.service === "gofile")) {
        throw Error("You already have a Gofile destination. Edit it to rename it or reset the guest account.")
      }
      return api.saveDestination(change)
    },
    async setUploadDefault(version) {
      const { destinations } = state
      await api.setUploadDefault(version)
      if (destinations && state.destinations === destinations && state.auth === "open") {
        patch({ destinations: { ...destinations, default: version.id } })
      }
    },
    removeDestination: api.removeDestination,
    saveMentionWords: (words) => api.saveMentionWords(words),
    changePreferences: (change) => settle(asked(book, change)),
    async moveSoju(move) {
      const connection = stream
      const direct = await api.moveSoju(move)
      if (connection === stream) applyNetwork(direct)
      return direct
    },
    async importSoju(login, names, history) {
      const connection = stream
      const imported = await api.importSoju(login, names, history)
      if (connection === stream) {
        for (const network of imported) {
          applyNetwork(network)
          if (history && !state.sojuJobs.has(network.id)) applySojuJob({ network: network.id, state: "waiting", chats: 0, chatsFetched: 0, fetched: 0, added: 0, present: 0 })
        }
      }
      return imported.length
    },
    async bringOldMessages(network) {
      const connection = stream
      const was = state.sojuJobs.get(network)
      const job = await api.bringOldMessages(network)
      if (connection === stream && state.sojuJobs.get(network) === was) applySojuJob(job)
    },
    async startMove(request) {
      const connection = stream
      const was = state.sojuMoves.get(request.network)
      const move = await api.startMove(request)
      if (connection !== stream) return
      rememberAttempt(request.network, request)
      if (state.sojuMoves.get(request.network) === was) applySojuMove(move)
    },
    async moveFromSoju(login, networks) {
      const connection = stream
      const was = state.sojuMoves
      const moves = await api.moveFromSoju(login, networks)
      if (connection !== stream) return
      moves.forEach((move, index) => {
        const asked = networks[index]
        if (asked) rememberAttempt(move.network, asked)
        if (state.sojuMoves.get(move.network) === was.get(move.network)) applySojuMove(move)
      })
    },
    dismissNotice: () => patch({ notice: null }),
    watchSoju(watching) {
      watchingSoju = watching
      if (watching && state.notice !== null && state.notice === sojuNotice) patch({ notice: null })
    },
  }
}

function preferencesProblem(error: unknown, signedOut: boolean): string {
  if (signedOut) {
    return "Sign in again to change settings."
  }
  if (error instanceof ApiError && error.failure === "rejected") {
    return error.message
  }
  return "That setting was not saved. Check the connection and try again."
}
