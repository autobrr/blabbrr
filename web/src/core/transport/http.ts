import {
  destination, uploadGrant, sameVersion, validAddress, type Destination, type DestinationChange, type UploadVersion,
  cleanupPreview,
  closedChats,
  cleanupStatus,
  deletionSize,
  type CleanupRequest,
  type CleanupPreview,
  type CleanupCommand,
  type CleanupStatus,
  storageReport,
  retentionPreview,
  type StorageReport,
  type ConversationMove,
  type PinChange,
  type LoggingChange,
  type ChannelType,
  type RetentionChange,
  type RetentionPreview,
  account,
  autobrrRevocation,
  members,
  channelSettings,
  linkCard,
  listedBuffer,
  mentionPreview,
  moderated,
  mentionWords,
  networkMute,
  networkOrder,
  networkSettings,
  needsUpdate,
  networkStatus,
  certificateRefusal,
  UntrustedCertificate,
  page,
  preferences,
  presetCatalog,
  pushKey, type PushKey,
  readState,
  replyPlan,
  searchResult,
  sendResult,
  serverVersion,
  setupState,
  sojuImport,
  movePlan,
  sojuJob,
  sojuMove,
  type MovePlan,
  type SojuJob,
  type SojuMove,
  sojuReview,
  sojuNetworks,
  sojuPreview,
  sojuSetup,
  uploaded,
  type Account,
  type Attachment,
  type Buffer,
  type BufferId,
  type ChatState,
  type ClosedChats,
  type MemberList,
  type ChannelSettings,
  type LinkPreview,
  type MentionPreview,
  type Moderated,
  type Moderation,
  type MessageId,
  type NetworkId,
  type NetworkMute,
  type ConnectChange,
  type NetworkSettings,
  type NetworkStatus,
  type Page,
  type PageCursor,
  type Preferences,
  type PreferencesChange,
  type SharedAppearance,
  type PreviewChoice,
  type PresetCatalog,
  type QuoteMode,
  type ReadState,
  type ReplyPlan,
  type SearchResult,
  type SendResult,
  type ServerVersion,
  type SetupState,
  type SojuNetwork,
  type SojuOffer,
  type SojuReview,
  type Uploaded,
} from "@/protocol"

import { s3MaxBytes, uploadService, type ProviderUpload } from "../uploads"
import { featureGate, featureNeeds, type Needs, type Support } from "./features"

const defaultTimeoutMs = 15_000
const sendTimeoutMs = 25_000
const uploadTimeoutMs = 600_000
const slowestUploadBytesPerSecond = 32_000

export type ApiFailure = "destinationChanged" | "unauthorized" | "offline" | "timeout" | "rejected" | "unavailable" | "malformed" | "outdated" | "publicUrlMismatch" | "moving"

export class ApiError extends Error {
  readonly failure: ApiFailure
  readonly status: number

  constructor(failure: ApiFailure, message: string, status = 0) {
    super(message)
    this.name = "ApiError"
    this.failure = failure
    this.status = status
  }

  get retryable(): boolean {
    return this.failure === "offline" || this.failure === "timeout" || this.failure === "unavailable" || this.failure === "moving"
  }
}

const updateMessage = "Update or reload blabbrr to use this."
const unsupportedMessage = "Update the blabbrr server to use this."
const unreachableMessage = "The server cannot be reached."
const missingEndpoint = JSON.stringify({ error: "no such endpoint" })
const versionTimeoutMs = 5_000

export type { PageCursor }

export class AutobrrWarning extends ApiError {
  readonly network: string
  readonly revision: string

  constructor(network: string, revision: string) {
    super("rejected", "This change stops autobrr monitoring. Confirm it in an updated blabbrr client.", 409)
    this.network = network
    this.revision = revision
  }
}

export type SendBody = { confirmAutobrr?: string; follow?: true; text: string; clientTag: string; replyTo?: MessageId; quote?: QuoteMode }

export type NetworkSetup = {
  pins?: string[]
  preset: string
  name?: string
  values: Record<string, string>
  secrets?: Record<string, string>
  channels: string[]
  joinAnnounce: boolean
  address?: string
  tls?: boolean
}

export type NetworkEdit = {
  confirmAutobrr?: string
  pins?: string[]
  pinBase?: string[]
  trust?: string
  onConnect?: ConnectChange
  name: string
  address: string
  tls: boolean
  nick: string
  account: string
  accountPassword?: string
  serverPassword?: string
  inviteCommands?: string[]
  inviteBase?: string[]
  inviteRevision?: string
  invites?: { id?: string; text?: string }[]
  inviteSecrets?: Record<string, string | null>
  website: string
}

export type DirectRequest = {
  pins?: string[]
  token: string
  target: number
  address: string
  tls: boolean
  nick: string
  username: string
  realname: string
  account: string
  accountPassword: string
  serverPassword: string
  channels: { name: string; key: string }[]
  inviteCommands: string[]
  backedUp: boolean
  paused: boolean
}

export type MoveRequest = {
  readonly network: NetworkId
  readonly address: string
  readonly tls: boolean
  readonly pins?: readonly string[]
  readonly nick: string
  readonly username: string
  readonly realname: string
  readonly account?: string
  readonly accountPassword?: string
  readonly serverPassword?: string
  readonly inviteCommands?: readonly string[]
  readonly inviteSecrets?: Readonly<Record<string, string>>
  readonly channels: readonly { readonly name: string; readonly key?: string; readonly without?: boolean }[]
  readonly oldMessages: boolean
}

export type SojuAttempt = Required<Pick<MoveRequest, "account">> & Pick<MoveRequest, "address" | "tls" | "pins" | "nick" | "username" | "realname" | "oldMessages"> & { readonly channels: readonly string[] }

export type SojuChoice = MoveRequest & { readonly soju: string }

export type SojuLogin = {
  address: string
  tls: boolean
  username: string
  password: string
}

function sojuCredentials(login: SojuLogin): SojuLogin {
  return { ...login, address: login.address.trim(), username: login.username.trim() }
}

export type Credentials = { readonly username: string; readonly password: string }

type Lasting = { readonly lasting?: boolean | undefined }

export type SetUp = Credentials & Lasting

export type SignIn = (Credentials | { readonly code: string; readonly verifier: string }) & { readonly rememberMe: boolean } & Lasting

export type Api = {
  readonly secure: () => boolean
  readonly me: () => Promise<Account>
  readonly setupState: (retry?: boolean) => Promise<SetupState>
  readonly support: (listed: readonly string[] | null) => Support
  readonly awaitSupport: () => void
  readonly serverVersion: () => Promise<ServerVersion | null>
  readonly setUp: (credentials: SetUp) => Promise<Account>
  readonly signIn: (signIn: SignIn) => Promise<Account>
  readonly signOut: () => Promise<undefined>
  readonly changePassword: (currentPassword: string, newPassword: string) => Promise<Account>
  readonly page: (buffer: BufferId, cursor: PageCursor, limit: number, signal?: AbortSignal) => Promise<Page>
  readonly send: (buffer: BufferId, body: SendBody) => Promise<SendResult>
  readonly markMentionsRead: (buffer: BufferId, mentionsUpTo: MessageId, readVersion: number) => Promise<ReadState>
  readonly readMentions: (buffer: BufferId, mentions: readonly MessageId[], readVersion: number) => Promise<ReadState>
  readonly markRead: (buffer: BufferId, upTo: MessageId, readVersion: number) => Promise<ReadState>
  readonly bookmark: (message: MessageId, saved: boolean) => Promise<void>
  readonly markUnread: (buffer: BufferId, from: MessageId) => Promise<ReadState>
  readonly muteFor: (buffer: BufferId, minutes: number) => Promise<Buffer | null>
  readonly muteBuffer: (buffer: BufferId, muted: boolean) => Promise<Buffer | null>
  readonly excludeMentions: (buffer: BufferId, excluded: boolean) => Promise<Buffer | null>
  readonly choosePreviews: (buffer: BufferId, choice: PreviewChoice) => Promise<Buffer | null>
  readonly linkPreview: (buffer: BufferId, link: string, signal?: AbortSignal) => Promise<LinkPreview | null>
  readonly setRelay: (buffer: BufferId, nick: string, relay: boolean) => Promise<undefined>
  readonly muteNetwork: (network: NetworkId, muted: boolean) => Promise<NetworkMute>
  readonly orderBuffers: (room: BufferId, buffers: readonly BufferId[], pinned: boolean) => Promise<void>
  readonly moveConversation: (room: BufferId, move: ConversationMove) => Promise<void>
  readonly pinConversation: (room: BufferId, change: PinChange) => Promise<void>
  readonly resetConversations: (channelsOf: NetworkId | null) => Promise<void>
  readonly closeChats: (chats: readonly ChatState[]) => Promise<ClosedChats>
  readonly orderNetworks: (order: readonly NetworkId[]) => Promise<NetworkId[]>
  readonly members: (buffer: BufferId, signal?: AbortSignal) => Promise<MemberList>
  readonly channelSettings: (buffer: BufferId, signal?: AbortSignal) => Promise<ChannelSettings>
  readonly moderate: (buffer: BufferId, action: Moderation) => Promise<Moderated>
  readonly replyPlan: (message: MessageId, quote: QuoteMode, signal?: AbortSignal) => Promise<ReplyPlan>
  readonly search: (text: string, scope: BufferId | null, before: MessageId | null, signal?: AbortSignal, zone?: string) => Promise<SearchResult>
  readonly presets: (signal?: AbortSignal) => Promise<PresetCatalog>
  readonly addNetwork: (setup: NetworkSetup) => Promise<NetworkStatus>
  readonly networkSettings: (network: NetworkId, signal?: AbortSignal) => Promise<NetworkSettings>
  readonly editNetwork: (network: NetworkId, edit: NetworkEdit) => Promise<NetworkStatus>
  readonly checkOperatorTransport: () => void
  readonly signInOperator: (network: NetworkId, connection: string, name: string, password: string) => Promise<undefined>
  readonly setConnected: (network: NetworkId, connected: boolean) => Promise<NetworkStatus>
  readonly removeNetwork: (network: NetworkId) => Promise<undefined>
  readonly deletionSize: (buffer: BufferId, signal?: AbortSignal) => Promise<{ messages: number }>
  readonly deleteConversation: (buffer: BufferId) => Promise<undefined>
  readonly sojuNetworks: (login: SojuLogin, signal?: AbortSignal) => Promise<SojuNetwork[]>
  readonly reviewSoju: (login: SojuLogin, id: string, name: string) => Promise<SojuReview>
  readonly moveSoju: (move: DirectRequest) => Promise<NetworkStatus>
  readonly importSoju: (login: SojuLogin, names: readonly string[], history?: true) => Promise<NetworkStatus[]>
  readonly bringOldMessages: (network: NetworkId) => Promise<SojuJob>
  readonly planMove: (network: NetworkId, signal?: AbortSignal) => Promise<MovePlan>
  readonly startMove: (move: MoveRequest) => Promise<SojuMove>
  readonly previewSoju: (login: SojuLogin, signal?: AbortSignal) => Promise<SojuOffer[]>
  readonly moveFromSoju: (login: SojuLogin, networks: readonly SojuChoice[]) => Promise<SojuMove[]>
  readonly reportActivity: (connection: string, active: boolean) => Promise<void>
  readonly pushKey: () => Promise<PushKey>
  readonly savePushDevice: (device: PushDevice) => Promise<undefined>
  readonly dropPushDevice: (endpoint: string) => Promise<undefined>
  readonly storage: () => Promise<StorageReport>
  readonly previewRetention: (change: RetentionChange) => Promise<RetentionPreview>
  readonly confirmRetention: (confirmation: string) => Promise<StorageReport>
  readonly previewCleanup: (request: CleanupRequest) => Promise<CleanupPreview>
  readonly confirmCleanup: (command: CleanupCommand) => Promise<CleanupStatus>
  readonly cleanupStatus: () => Promise<CleanupStatus>
  readonly saveLogging: (change: LoggingChange) => Promise<StorageReport>
  readonly setChannelType: (buffer: BufferId, type: ChannelType) => Promise<StorageReport>
  readonly mentionWords: (signal?: AbortSignal) => Promise<string[]>
  readonly saveMentionWords: (words: readonly string[]) => Promise<string[]>
  readonly changePreferences: (change: PreferencesChange) => Promise<Preferences>
  readonly preferences: () => Promise<Preferences>
  readonly shareAppearance: (userId: string, choices: SharedAppearance) => Promise<Preferences>
  readonly changeAppearance: (userId: string, choices: SharedAppearance) => Promise<Preferences>
  readonly previewMentions: (words: readonly string[], signal?: AbortSignal) => Promise<MentionPreview>
  readonly saveDestination: (change: DestinationChange) => Promise<Destination>
  readonly setUploadDefault: (version: UploadVersion) => Promise<undefined>
  readonly removeDestination: (version: UploadVersion) => Promise<undefined>
  readonly upload: (file: Attachment, onCancel?: (abort: () => void) => void, hosting?: { readBase: string; configuration?: string }, external?: { destination: Destination; current(phase: "dispatch" | "result"): boolean }) => Promise<Uploaded & { notice?: string }>
}

export type PushDevice = { readonly endpoint: string; readonly keys: { readonly p256dh: string; readonly auth: string } }

export type Lookups = Pick<Api, "secure" | "storage" | "deletionSize" | "previewCleanup" | "cleanupStatus" | "previewRetention" | "channelSettings" | "linkPreview" | "replyPlan" | "search" | "presets" | "networkSettings" | "sojuNetworks" | "reviewSoju" | "planMove" | "previewSoju" | "mentionWords" | "previewMentions">

type Parser<T> = { parse(input: unknown, options: { reportInput: true }): T }

const nothing: Parser<undefined> = { parse: () => undefined }

const requestedWith = { "X-Requested-With": "blabbrr" }

type RequestOptions = { provider?: ProviderUpload; onCancel?: (abort: () => void) => void; size?: number; mediaType?: string; sensitive?: boolean; session?: "save" | "clear"; body?: unknown; file?: unknown; signal?: AbortSignal; timeoutMs?: number }

type Exchange = (method: string, path: string, options: RequestOptions, timeoutMs: number) => Promise<{ status: number; payload: unknown }>

export type ApiOptions = { readonly needs?: Needs; readonly root?: string; readonly site?: () => string; readonly fetch?: typeof fetch; readonly exchange?: Exchange }

async function providerResponse(response: Response): Promise<unknown> {
  const reader = response.body?.getReader()
  if (!reader) return null
  let size = 0
  let text = ""
  const decoder = new TextDecoder()
  for (;;) {
    const { done, value } = await reader.read()
    if (done) return JSON.parse(text + decoder.decode())
    size += value.byteLength
    if (size > 65536) {
      await reader.cancel()
      return null
    }
    text += decoder.decode(value, { stream: true })
  }
}

function browserExchange({ root = "", fetch: request = (input, init) => fetch(input, init) }: ApiOptions): Exchange {
  return async (method, path, options, timeoutMs) => {
    if (options.file instanceof Blob && options.file.size !== options.size) {
      throw new ApiError("rejected", "the file size changed. Choose the file again")
    }
    const timeout = AbortSignal.timeout(timeoutMs)
    const controller = options.onCancel && new AbortController()
    if (controller) options.onCancel?.(() => controller.abort())
    const external = controller?.signal ?? options.signal
    const signal = external ? AbortSignal.any([external, timeout]) : timeout
    let response: Response
    try {
      if (options.provider) {
        const provider = options.provider
        const form = new FormData()
        if ("name" in provider) form.append("file", options.file as Blob, provider.name)
        response = await request(path, {
          method, signal,
          ...("disposition" in provider
            ? { body: options.file as Blob, headers: { "Content-Type": options.mediaType ?? "application/octet-stream", "Content-Disposition": provider.disposition } }
            : { body: form, headers: provider.header ? { [provider.header]: provider.key } : {} }),
          credentials: "omit", redirect: "error", referrerPolicy: "no-referrer", cache: "no-store",
        })
      } else response = await request(`${root}${path}`, {
        method,
        signal,
        credentials: "same-origin",
        cache: options.sensitive ? "no-store" : undefined,
        mode: options.sensitive ? "same-origin" : undefined,
        redirect: options.sensitive || options.file !== undefined ? "error" : undefined,
        ...(options.file === undefined ? {
          headers: options.body === undefined ? requestedWith : { ...requestedWith, "Content-Type": "application/json" },
          body: options.body === undefined ? undefined : JSON.stringify(options.body),
        } : {
          headers: { ...requestedWith, "Content-Type": options.mediaType ?? "application/octet-stream" },
          body: options.file as BodyInit,
        }),
      })
    } catch (cause) {
      if (options.signal?.aborted) {
        throw cause
      }
      if (timeout.aborted) {
        throw new ApiError("timeout", "The server took too long to answer.")
      }
      throw new ApiError("offline", unreachableMessage)
    }
    if (options.provider && "disposition" in options.provider) {
      if (response.status === 200 && response.body && !(await response.body.getReader().read()).done) throw new ApiError("malformed", "Unexpected upload response.")
      return { status: response.status, payload: null }
    }
    const payload: unknown = await (options.provider ? providerResponse(response) : response.json()).catch(() => null)
    return { status: response.status, payload }
  }
}

async function send<T>(exchange: Exchange, method: string, path: string, parser: Parser<T>, options: RequestOptions = {}): Promise<T> {
  const { status, payload } = await exchange(method, path, options, options.timeoutMs ?? defaultTimeoutMs)
  if (status < 200 || status >= 300) {
    if ((status === 404 || status === 405) && path.endsWith("/pinned")) {
      throw new ApiError("rejected", "Update the blabbrr server to use certificate fingerprints.", status)
    }
    if (status === 400 && (path === "/api/soju/move" || path === "/api/soju/move/pinned")) {
      const refusal = certificateRefusal.safeParse(payload)
      if (refusal.success) throw new UntrustedCertificate(refusal.data.untrusted)
    }
    if (status === 409 && (path.startsWith("/api/networks/") || path.startsWith("/api/buffers/"))) {
      const warning = autobrrRevocation.safeParse(payload, { reportInput: true })
      if (warning.success) throw new AutobrrWarning(warning.data.network, warning.data.revision)
      if (needsUpdate(warning.error)) throw new ApiError("outdated", updateMessage, status)
    }
    if (status === 409 && path.startsWith("/api/uploads?") && typeof payload === "object" && payload !== null && "code" in payload && payload.code === "destination_changed") {
      throw new ApiError("destinationChanged", "The upload destination changed.", status)
    }
    if (status === 409 && (path === "/api/upload-default" || path.startsWith("/api/upload-destinations/"))) {
      throw new ApiError("rejected", "The destination changed or is unavailable. Check it in Settings.", status)
    }
    if (status === 503 && typeof payload === "object" && payload !== null && "code" in payload && payload.code === "moving") {
      throw new ApiError("moving", errorText(payload) ?? "This network is moving off soju.", status)
    }
    const message = options.sensitive ? null : errorText(payload)
    throw new ApiError(failureFor(status), message ?? `The server answered ${status}.`, status)
  }
  try {
    return parser.parse(payload, { reportInput: true })
  } catch (error) {
    if (needsUpdate(error)) throw new ApiError("outdated", updateMessage, status)
    throw new ApiError("malformed", "The server sent an answer this client cannot read.", status)
  }
}

function failureFor(status: number): ApiFailure {
  if (status === 401) {
    return "unauthorized"
  }
  if (status === 504) {
    return "timeout"
  }
  if (status >= 500) {
    return "unavailable"
  }
  return "rejected"
}

function errorText(payload: unknown): string | null {
  if (typeof payload === "object" && payload !== null && "error" in payload && typeof payload.error === "string") {
    return payload.error
  }
  return null
}

function cursorQuery(cursor: PageCursor, limit: number): string {
  const query = new URLSearchParams({ limit: String(limit) })
  if ("before" in cursor) {
    query.set("before", String(cursor.before))
  } else if ("after" in cursor) {
    query.set("after", String(cursor.after))
  } else if ("around" in cursor) {
    query.set("around", String(cursor.around))
    if (cursor.unread) query.set("unread", "1")
  }
  return query.toString()
}

function pinRoute(path: string, change: { pins?: string[]; pinBase?: string[]; trust?: string }) {
  return change.pins?.length || change.pinBase?.length || change.trust ? path + "/pinned" : path
}

function previewLookup(exchange: Exchange): Api["linkPreview"] {
  const waiting = new Set<() => void>()
  let active = 0
  return async (buffer, link, signal) => {
    if (active < 3) active++
    else await new Promise<void>((resolve, reject) => {
      signal?.throwIfAborted()
      const admit = () => {
        waiting.delete(admit)
        signal?.removeEventListener("abort", cancel)
        resolve()
      }
      const cancel = () => {
        waiting.delete(admit)
        reject(signal?.reason instanceof Error ? signal.reason : new DOMException("Aborted", "AbortError"))
      }
      waiting.add(admit)
      signal?.addEventListener("abort", cancel, { once: true })
    })
    try {
      signal?.throwIfAborted()
      const query = new URLSearchParams([["link", link]])
      return await send(exchange, "GET", `/api/buffers/${buffer}/preview?${query.toString()}`, linkCard, { signal, timeoutMs: 20_000 })
    } finally {
      const next = waiting.values().next().value
      if (next) next()
      else active--
    }
  }
}

export function createApi(options: ApiOptions = {}): Api {
  const exchange = options.exchange ?? browserExchange(options)
  const request = <T>(method: string, path: string, parser: Parser<T>, extra?: RequestOptions) => send(exchange, method, path, parser, extra)
  const site = () => {
    const page = options.site?.()
    if (options.exchange) return page ?? ""
    const path = (options.root ?? "") + "/api"
    return URL.canParse(path, page) ? new URL(path, page).origin : ""
  }
  const secure = () => /^(?:https:\/\/|http:\/\/(?:127(?:\.\d{1,3}){3}|\[::1\])(?::\d+)?(?:\/|$))/.test(site())
  const checkTransport = (action: string) => {
    if (!secure()) throw new ApiError("rejected", `Connect to blabbrr over HTTPS before ${action}.`)
  }
  const checkPassword = (action: string, instead = "") => {
    if (secure()) return
    throw new ApiError("rejected", /^http:\/\/localhost(?::\d+)?(?:\/|$)/.test(site())
      ? `Use 127.0.0.1 instead of localhost to ${action}.`
      : `Connect over HTTPS to ${action}${instead}. See “Access from other devices” in the README.`)
  }
  const checkOperatorTransport = () => checkTransport("signing in as an IRC operator")
  const features = featureGate(options.needs ?? featureNeeds, (waiting) =>
    waiting ? new ApiError("offline", unreachableMessage) : new ApiError("rejected", unsupportedMessage))
  const api = features.guard<Api>({
    secure,
    me: () => request("GET", "/api/auth/me", account),
    setupState: (retry) => request("GET", retry ? "/api/auth/check-setup?retry=true" : "/api/auth/check-setup", setupState),
    support: features.support,
    awaitSupport: features.awaitSupport,
    serverVersion: async () => {
      const answer = await exchange("GET", "/api/version", {}, versionTimeoutMs)
      if (answer.status === 404 && JSON.stringify(answer.payload) === missingEndpoint) return null
      return send(() => Promise.resolve(answer), "GET", "/api/version", serverVersion)
    },
    setUp: async (credentials) => {
      checkPassword("create your account", ", or run “blabbrr create-user” on the server")
      return request("POST", "/api/auth/setup", account, { session: "save", body: credentials })
    },
    signIn: async (signIn) => {
      if ("code" in signIn) return request("POST", "/api/auth/oidc/rune/redeem", account, { session: "save", body: signIn })
      checkPassword("sign in with a password")
      return request("POST", "/api/auth/login", account, { session: "save", body: signIn })
    },
    signOut: () => request("POST", "/api/auth/logout", nothing, { session: "clear" }),
    changePassword: async (currentPassword, newPassword) => {
      checkPassword("change your password")
      return request("PUT", "/api/auth/password", account, { session: "save", body: { currentPassword, newPassword } })
    },
    page: (buffer, cursor, limit, signal) => request("GET", `/api/buffers/${buffer}/messages?${cursorQuery(cursor, limit)}`, page, { signal }),
    send: (buffer, body) => request("POST", `/api/buffers/${buffer}/messages`, sendResult, { body, timeoutMs: sendTimeoutMs }),
    markMentionsRead: (buffer, mentionsUpTo, readVersion) => request("PUT", `/api/buffers/${buffer}/read`, readState, { body: { mentionsUpTo, readVersion } }),
    readMentions: (buffer, mentions, readVersion) => request("PUT", `/api/buffers/${buffer}/read`, readState, { body: { mentions, readVersion } }),
    markRead: (buffer, upTo, readVersion) => request("PUT", `/api/buffers/${buffer}/read`, readState, { body: { upTo, readVersion } }),
    bookmark: (message, saved) => request("PUT", `/api/messages/${message}/bookmark`, nothing, { body: { saved } }),
    markUnread: (buffer, from) => request("PUT", `/api/buffers/${buffer}/read`, readState, { body: { from } }),
    members: (buffer, signal) => request("GET", `/api/buffers/${buffer}/members`, members, { signal }),
    channelSettings: (buffer, signal) => request("GET", `/api/buffers/${buffer}/settings`, channelSettings, { signal }),
    moderate: (buffer, action) => request("POST", `/api/buffers/${buffer}/moderate`, moderated, { body: action }),
    replyPlan: (message, quote, signal) => request("GET", `/api/messages/${message}/reply-plan?quote=${quote}`, replyPlan, { signal }),
    search: (text, scope, before, signal, zone) => {
      const query = new URLSearchParams({ q: text, limit: "40" })
      if (scope !== null) {
        query.set("buffer", String(scope))
      }
      if (before !== null) {
        query.set("before", String(before))
      }
      if (zone) {
        query.set("zone", zone)
      }
      return request("GET", `/api/search?${query.toString()}`, searchResult, { signal, timeoutMs: 5_000 })
    },
    presets: (signal) => request("GET", "/api/presets", presetCatalog, { signal }),
    addNetwork: (setup) => request("POST", pinRoute("/api/networks", setup), networkStatus, { body: setup }),
    networkSettings: (network, signal) => request("GET", `/api/networks/${network}`, networkSettings, { signal }),
    editNetwork: async (network, edit) => {
      const plan = edit.onConnect
      const sensitive = !!plan && (!!plan.operatorPassword || Object.values(plan.secrets).some(Boolean) || plan.rows.some(({ text }) => text && /^\/msg /i.test(text) && !text.includes("${secret:")))
      if (sensitive) checkTransport("saving On connect credentials")
      return request("PUT", pinRoute(`/api/networks/${network}`, edit), networkStatus, { body: edit, sensitive })
    },
    checkOperatorTransport,
    signInOperator: async (network, connection, name, password) => {
      checkOperatorTransport()
      return request("POST", `/api/networks/${network}/operator`, nothing, {
        body: { connection, name, password }, timeoutMs: sendTimeoutMs, sensitive: true,
      })
    },
    setConnected: (network, connected) => request("PUT", `/api/networks/${network}/connected`, networkStatus, { body: { connected } }),
    muteFor: (buffer, minutes) => request("PUT", `/api/buffers/${buffer}/muted`, listedBuffer, { body: { muted: true, minutes } }),
    muteBuffer: (buffer, muted) => request("PUT", `/api/buffers/${buffer}/muted`, listedBuffer, { body: { muted } }),
    excludeMentions: (buffer, excluded) => request("PUT", `/api/buffers/${buffer}/mentions`, listedBuffer, { body: { excluded } }),
    choosePreviews: (buffer, choice) => request("PUT", `/api/buffers/${buffer}/previews`, listedBuffer, { body: { previews: choice ?? "" } }),
    linkPreview: previewLookup(exchange),
    setRelay: (buffer, nick, relay) => request("PUT", `/api/buffers/${buffer}/relays`, nothing, { body: { nick, relay } }),
    muteNetwork: (network, muted) => request("PUT", `/api/networks/${network}/muted`, networkMute, { body: { muted } }),
    orderBuffers: (room, buffers, pinned) => request("PUT", `/api/buffers/${room}/order`, nothing, { body: { buffers, pinned } }),
    moveConversation: (room, move) => request("PUT", `/api/buffers/${room}/place`, nothing, { body: move }),
    pinConversation: (room, change) => request("PUT", `/api/buffers/${room}/place`, nothing, { body: change }),
    resetConversations: (channelsOf) => request("POST", "/api/conversations/reset", nothing, {
      body: channelsOf === null ? { list: "direct" } : { list: "channels", network: channelsOf },
    }),
    closeChats: async (chats) => (await request("POST", "/api/conversations/close", closedChats, { body: { chats }, timeoutMs: 20_000 })).chats,
    orderNetworks: async (order) => (await request("PUT", "/api/networks/order", networkOrder, { body: { networks: order } })).networks,
    removeNetwork: (network) => request("DELETE", `/api/networks/${network}`, nothing, { timeoutMs: 60_000 }),
    deletionSize: (buffer, signal) => request("GET", `/api/buffers/${buffer}/deletion`, deletionSize, { signal }),
    deleteConversation: (buffer) => request("DELETE", `/api/buffers/${buffer}`, nothing, { timeoutMs: 60_000 }),
    sojuNetworks: async (login, signal) => (await request("POST", "/api/soju/networks", sojuNetworks, { body: sojuCredentials(login), signal, timeoutMs: 20_000 })).networks,
    reviewSoju: (login, id, name) => request("POST", "/api/soju/review", sojuReview, { body: { ...sojuCredentials(login), id, name }, timeoutMs: 25_000 }),
    moveSoju: (move) => request("POST", pinRoute("/api/soju/move", move), networkStatus, { body: move, timeoutMs: 75_000 }),
    importSoju: async (login, names, history) => (await request("POST", "/api/soju/imports", sojuImport, { body: { ...sojuCredentials(login), names, history }, timeoutMs: 60_000 })).networks,
    bringOldMessages: (network) => request("POST", "/api/soju/history", sojuJob, { body: { network } }),
    planMove: (network, signal) => request("POST", "/api/soju/moves/plan", movePlan, { body: { network }, signal, timeoutMs: 45_000 }),
    startMove: (move) => request("POST", "/api/soju/moves", sojuMove, { body: move }),
    previewSoju: async (login, signal) => (await request("POST", "/api/soju/preview", sojuPreview, { body: sojuCredentials(login), signal, timeoutMs: 45_000 })).networks,
    moveFromSoju: async (login, networks) => (await request("POST", "/api/soju/setup", sojuSetup, { body: { ...sojuCredentials(login), networks }, timeoutMs: 35_000 })).moves,
    reportActivity: (connection, active) => request("PUT", "/api/activity", nothing, { body: { connection, active } }),
    pushKey: () => request("GET", "/api/push", pushKey),
    savePushDevice: (device) => request("PUT", "/api/push/devices", nothing, { body: device }),
    dropPushDevice: (endpoint) => request("DELETE", `/api/push/devices?${new URLSearchParams({ endpoint }).toString()}`, nothing),
    storage: () => request("GET", "/api/storage", storageReport),
    previewRetention: (change) => request("POST", "/api/storage/preview", retentionPreview, { body: change, timeoutMs: 610_000 }),
    confirmRetention: (confirmation) => request("PUT", "/api/storage/retention", storageReport, { body: { confirmation } }),
    previewCleanup: body => request("POST", "/api/storage/cleanup/preview", cleanupPreview, { body, timeoutMs: 610_000 }),
    confirmCleanup: body => request("PUT", "/api/storage/cleanup", cleanupStatus, { body }),
    cleanupStatus: () => request("GET", "/api/storage/cleanup", cleanupStatus),
    saveLogging: change => request("PUT", "/api/storage/logging", storageReport, { body: change }),
    setChannelType: (buffer, type) => request("PUT", `/api/buffers/${buffer}/type`, storageReport, { body: { type } }),
    mentionWords: async (signal) => (await request("GET", "/api/mention-words", mentionWords, { signal })).words,
    saveMentionWords: async (words) => (await request("PUT", "/api/mention-words", mentionWords, { body: { words } })).words,
    changePreferences: change => request("PATCH", "/api/preferences", preferences.extend({
      emojiTone: change.emojiTone === undefined ? preferences.shape.emojiTone : preferences.shape.emojiTone.unwrap(),
      emoticons: change.emoticons === undefined ? preferences.shape.emoticons : preferences.shape.emoticons.unwrap(),
    }), { body: change }),
    preferences: () => request("GET", "/api/preferences", preferences),
    shareAppearance: (userId, choices) => request("PATCH", "/api/preferences", preferences, { body: { shareAppearance: { userId, choices } } }),
    changeAppearance: (userId, choices) => request("PATCH", "/api/preferences", preferences, { body: { changeAppearance: { userId, choices } } }),
    previewMentions: (words, signal) => request("GET", `/api/mention-words/preview?${new URLSearchParams(words.map((word) => ["word", word])).toString()}`, mentionPreview, { signal }),
    saveDestination: async change => {
      if (change.apiKey || change.accessKeyId || change.sessionToken) checkTransport("saving an upload key")
      return request(change.version ? "PUT" : "POST", "/api/upload-destinations" + (change.version ? "/" + change.version.id : ""), destination, { body: change, sensitive: true })
    },
    setUploadDefault: version => request("PUT", "/api/upload-default", nothing, { body: version }),
    removeDestination: version => request("DELETE", "/api/upload-destinations/" + version.id, nothing, { body: version }),
    upload: async ({ name, size, file, cleaned, type }, onCancel, hosting, external) => {
      const timeoutMs = Math.max(uploadTimeoutMs, Math.ceil(size / slowestUploadBytesPerSecond) * 1000)
      if (external) {
        const { version, service, uploadBase, readBase } = external.destination
        const mediaType = cleaned || type || "application/octet-stream"
        const host = uploadService(service)
        if (!host || !validAddress(uploadBase) || !validAddress(readBase)) throw new ApiError("rejected", "check the destination in Settings")
        if (service === "s3" && size > s3MaxBytes) throw new ApiError("rejected", host.sizeError)
        checkTransport(`uploading to ${host.label}`)
        const requestedAt = Date.now()
        const grant = await request("POST", `/api/upload-destinations/${version.id}/grant`, uploadGrant, {
          sensitive: true, onCancel, body: { version, size, mediaType, name: service === "s3" ? name : undefined },
        })
        if (grant.service === "s3" && Date.now() - requestedAt >= grant.expiresIn * 1000) {
          throw new ApiError("rejected", "the upload link expired. Choose the file again")
        }
        const transfer = host.request(grant, name, external.destination)
        if (!transfer || !sameVersion(version, grant.version) || grant.uploadBase !== uploadBase || grant.readBase !== readBase || !external.current("dispatch")) {
          throw new ApiError("rejected", "upload settings changed. Choose the file again")
        }
        const { status, payload } = await exchange("disposition" in transfer.provider ? "PUT" : "POST", transfer.url, {
          provider: transfer.provider, file, size, mediaType, onCancel,
        }, timeoutMs).catch(() => {
          throw new ApiError("malformed", "The service didn’t confirm the upload.")
        })
        const linked = transfer.link(status, payload)
        if (!linked.ok && linked.reason === "refused") throw new ApiError("rejected", linked.message)
        if (status === 401 || status === 403) throw new ApiError("rejected", host.authError)
        if (status === 413) throw new ApiError("rejected", host.sizeError)
        if (status === 400 || status === 415) throw new ApiError("rejected", host.fileError)
        if (!linked.ok) {
          throw linked.reason === "publicUrlMismatch"
            ? new ApiError("publicUrlMismatch", "Zipline returned a link outside the Public file URL.")
            : new ApiError("malformed", "The service didn’t confirm the upload.")
        }
        if (service === "gofile" && !external.current("result")) throw new ApiError("malformed", "Upload settings changed.")
        const saved = { url: linked.url, size, name }
        if (linked.guest) {
          const notice = "Could not save the Gofile guest account. Your file uploaded and the link was kept."
          if (!linked.guest.token) return { ...saved, notice }
          try {
            checkTransport("saving the guest account")
            await request("POST", `/api/upload-destinations/${version.id}/guest`, nothing, {
              sensitive: true, onCancel, body: { version, token: linked.guest.token },
            })
          } catch (error) {
            if (error instanceof ApiError && [401, 403, 409].includes(error.status)) {
              throw new ApiError("malformed", "Upload settings changed.", error.status)
            }
            if (!external.current("result")) throw new ApiError("malformed", "Upload settings changed.")
            return { ...saved, notice: error instanceof ApiError && !error.status
              ? "Your link is ready, but blabbrr couldn’t confirm whether the guest account was saved."
              : notice }
          }
          if (!external.current("result")) throw new ApiError("malformed", "Upload settings changed.")
        }
        return saved
      }
      const readBase = hosting?.readBase
      const query = new URLSearchParams({ name, readBase: readBase ?? "unverified", configuration: hosting?.configuration ?? "unverified" })
      const saved = await request("POST", `/api/uploads?${query.toString()}`, uploaded, { file, size, mediaType: cleaned, timeoutMs, onCancel })
      const whole = /^https?:\/\//i.test(saved.url)
      const base = readBase === "chat" ? "" : readBase
      const path = base === undefined && whole ? saved.url.slice(saved.url.lastIndexOf("/uploads/") + 1) : saved.url.slice(base?.length ?? 0)
      if ((base !== undefined && (!saved.url.startsWith(base) || saved.size !== size)) ||
          !/^uploads\/[a-z0-9]+\/[^/?#\\\s\p{Cc}]+$/iu.test(path) || /[\s\p{Cc}]/u.test(saved.url)) {
        throw new ApiError("malformed", "The server did not return a file link.")
      }
      return { ...saved, url: whole ? saved.url : `${options.site?.() ?? ""}${saved.url}` }
    },
  })
  return {
    ...api,
    search: (text, scope, before, signal, zone) =>
      api.search(text, scope, before, signal, features.refuses("search", [text, scope, before, signal, zone]) ? undefined : zone),
    changePreferences: (change) => {
      if (features.waiting()) return api.changePreferences(change)
      const supported = Object.fromEntries(Object.entries(change).filter((entry) => !features.refuses("changePreferences", [Object.fromEntries([entry])])))
      return api.changePreferences(Object.keys(supported).length ? supported : change)
    },
  }
}
