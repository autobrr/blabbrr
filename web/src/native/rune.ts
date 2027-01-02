import { emojiCatalog } from "@/core/emoji"
import {
  catalog,
  chatFontFor,
  chatFontPanel,
  type ChatFont,
  type FontTrial,
  fontPreview,
  messageBody,
  matchingThemes,
  resolveTarget,
  appearanceOffer,
  appearanceScopes,
  appearanceShare,
  quickScope,
  shownAppearance,
  previousAppearance,
  themeChoice,
  textSizeFor,
  themeModes,
  type Choice,
  paletteGroups,
  paneWheel,
  type Pane,
  gifButton,
  gifState,
  previewMenuLabel,
  previewOptions,
  completeNick,
  type Completion,
  completionNames,
  controlsFor,
  accountPanel,
  networkEditor,
  outdatedPanel,
  autobrrDialog,
  networkSetup,
  checkPassword,
  gatePanel,
  gateProblem,
  unavailable,
  createPingEditor,
  createStorageEditor,
  storagePanel,
  type StorageAction,
  checkingDevice,
  deviceAlert,
  isWordList,
  pingPanel,
  type PingAction,
  type PingEditor,
  settingsPanel,
  settingsSummaries,
  type SettingsSection,
  sections,
  textSizes,
  textSetting,
  statusExample,
  historyPanel,
  stageBanner,
  stageContent,
  timelineJumps,
  buildRows,
  landingRow,
  messageActions,
  type Docking,
  memberButton,
  placeName,
  searchPanel,
  type SearchStatus,
  hiddenSite,
  highlight,
  initialOf,
  networkOrder,
  networkMenu,
  channelSettings,
  networkControls,
  sidebarFor,
  unreadTarget,
  conversationTarget,
  type Collapsed,
  quietPanel,
  conversationForm,
  operatorPanel,
  nickActions,
  roomMenu,
  conversationDrop,
  dragWords,
  dropTargets,
  deletionFor,
  roomMoves,
  orderReset,
  canManageChats,
  directChats,
  type ChatView,
  searchPlan,
  searchHistory,
  searchCleanupRunning,
  searchPage,
  appendMention,
  appendSearchFilter,
  insertMention,
  composerPaste,
  insertLink,
  uploadDialog, destinationChange, destinationPanel,
  composerPanel,
  createComposer,
  createCopyFeedback,
  draftReply,
  delivery,
  replyBar,
  replyExplanation,
  mentionAt,
  createMentionPicker,
  createEmojiEditor,
  mentionTrigger,
  emojiPicker,
  type EmojiAction,
  previewExceptions,
  canLoadPreviews,
  activeMention,
  mentionNote,
  steerMention,
  type MentionPoint,
  type ModerationDraft,
  recentSpeakers,
  replyTarget,
  shapeOf,
  imageViewer,
  scheduleFlashEnd,
  targetMemory,
  type Wording,
  directMove,
  sojuLogin,
  sojuSetup,
  sojuProgress,
  startsWithProgress,
  startOfDay,
  withoutSite,
  withSite,
} from "@/core/presentation"
import { documentFor, documentStore, holding, type AppearanceAnswer, type AppearanceChoices, type AppearanceScope, type AppearanceSetting } from "@/core/appearance"
import { uploadAccess, createSession, type DeviceActivity, type Session, type SessionState } from "@/core/session"
import { roleMark, trackNicks, transcriptNames } from "@/core/roster"
import { messagesOf, wouldTrim, type PendingReply } from "@/core/timeline"
import { ApiError, type Api, createApi, openStream, type SignIn, type StreamFrame, type StreamPlatform } from "@/core/transport"
import { guardDraft, type ConversationMove, type ImageMode, type Buffer, type ChatNotification, type Moderation, type NetworkSettings, type Preset, type PresetCatalog, type QuoteMode } from "@/protocol"

import type { DialogApi, DialogMethod } from "./calls"
import { checkedDay, clockTime, dayLabel, filterDate } from "./calendar"
import { openChannel, type ChannelDrafts } from "./channel"
import { moderation, people as groupPeople } from "./members"
import { createTranscript } from "./rows"
import { copySelection } from "./selection"
import { roomChanges } from "./sidebar"

declare function commandScore(value: string, query: string, keywords?: string[]): number
declare function canParseUrl(url: string): boolean
declare function timeZone(): string
declare function uploadApproval(key: string, version: string, save: boolean): boolean
declare function newTag(): string

let next = 0
const timers = new Map<number, { due: number; run: () => void }>()
const effects: unknown[] = []
const notifications: ChatNotification[] = []
let streamId = 0
const listeners = new Map<string, (event: StreamFrame) => void>()
let composer: ReturnType<typeof createComposer>
let completed: { room: number; text: string } | undefined
let problem: string | undefined
let channel: ReturnType<typeof openChannel> | undefined
let pings: PingEditor
let storage: ReturnType<typeof createStorageEditor>
let cachedStorage: ReturnType<typeof storagePanel> | undefined
let session: Session
let signingOut = false
let savedAppearance: Record<string, unknown> = {}
let appearanceSaved = false
let site = ""
let edition: Edition
let last: {
  state: SessionState
  name: string
  me: string
  day: number
  room: Buffer | undefined
  command: ReturnType<typeof composer.state> | null
} | undefined
const transcript = createTranscript()
const copies = createCopyFeedback()
let editEmoji = createEmojiEditor()
let mentionPicker: ReturnType<typeof createMentionPicker> | undefined
const scrollPane = paneWheel()
let flash: number | undefined
let cancelFlash: (() => void) | undefined
const takeTarget = targetMemory()

class Query {
  private pairs: [string, string][]
  constructor(init: Record<string, string> | [string, string][] = []) {
    this.pairs = Array.isArray(init) ? init : Object.entries(init)
  }
  set(key: string, value: string) {
    this.pairs = this.pairs.filter(([name]) => name !== key)
    this.pairs.push([key, value])
  }
  toString() {
    return this.pairs.map(([key, value]) => encodeURIComponent(key) + "=" + encodeURIComponent(value)).join("&")
  }
}

Object.assign(globalThis, {
  URL: { canParse: canParseUrl },
  URLSearchParams: Query,
  setTimeout(run: () => void, ms: number) {
    const id = ++next
    timers.set(id, { run, due: Date.now() + ms })
    return id
  },
  clearTimeout(id: number) { timers.delete(id) },
  console: { warn: () => { problem = "Couldn’t read a server event." } },
})

let visible = true
let onShow: (() => void) | undefined
let onNetworkChange: (() => void) | undefined
const stream: StreamPlatform = {
  visible: () => visible,
  onShow(listener) {
    onShow = listener
    return () => { onShow = undefined }
  },
  onNetworkChange(listener) {
    onNetworkChange = listener
    return () => { onNetworkChange = undefined }
  },
  open(path) {
    const id = ++next
    streamId = id
    effects.push({ kind: "stream", id, path })
    return {
      addEventListener: (type, listener) => listeners.set(type, listener),
      close() {
        if (streamId !== id) return
        listeners.clear()
        streamId = 0
        effects.push({ kind: "hangup" })
      },
    }
  },
}

type Response = { status: number; payload: unknown }
const outstanding = new Map<number, (response: Response) => void>()
const serverApi = createApi({
  site: () => site,
  exchange: (method, path, { body, file, size, mediaType, provider, onCancel, session: change }, timeoutMs) => new Promise((resolve, reject) => {
    const id = ++next
    effects.push({ kind: "http", id, method, path, body, file, size, mediaType, provider, session: change, timeoutMs: change === "clear" ? 2_000 : timeoutMs })
    onCancel?.(() => {
      outstanding.delete(id)
      reject(new Error("cancelled"))
    })
    outstanding.set(id, (response) => {
      if (response.status === 0) reject(new ApiError("offline", "The server cannot be reached."))
      else if (response.status === -1) reject(new ApiError("timeout", "The server took too long to answer."))
      else if (response.status === -2) reject(new ApiError("rejected", "it could not be read"))
      else resolve(response)
    })
  }),
})
let api: Api

export type Edition = {
  readonly wording: Wording
  readonly api: (server: Api) => Api
  readonly presets: (catalog: PresetCatalog) => Partial<PresetCatalog>
}

export function configure(chosen: Edition) {
  edition = chosen
  api = chosen.api(serverApi)
}

type PreviousLook = Record<string, unknown>
type SavedAppearance = Record<string, unknown> & {
  readonly legacy?: { readonly server?: string; readonly username?: string; readonly previous?: PreviousLook }
  readonly rolledBack?: { readonly server: string; readonly username: string; readonly previous: PreviousLook }
}

const choicesFrom = (previous: PreviousLook) =>
  previousAppearance(catalog, { ...previous, size: typeof previous.size === "number" ? textSizes[previous.size] : previous.size })

function appearanceDocument({ legacy, rolledBack, ...records }: SavedAppearance) {
  const edits = rolledBack && choicesFrom(rolledBack.previous)
  const saved = edits ? holding(records, rolledBack, edits) : records
  if (!legacy?.previous) return legacy ? { ...saved, legacy } : saved
  const { previous, ...owner } = legacy
  const choices = choicesFrom(previous)
  return choices ? { ...saved, legacy: { ...owner, choices } } : saved
}

type Input =
  | { op: "chooseAppearance"; change: AppearanceChoices }
  | { op: "answerAppearance"; answer: AppearanceAnswer }
  | { op: "shareAppearance" }
  | { op: "scopeAppearance"; setting: AppearanceSetting; scope: AppearanceScope }
  | { op: "start"; preferred: number | null; signedIn?: boolean; site: string; autobrrDialogs?: boolean; appearance?: SavedAppearance; activity?: DeviceActivity | null; build?: Parameters<typeof createSession>[0]["build"] }
  | { op: "recheck" }
  | { op: "answerAutobrr"; accept: boolean }
  | { op: "retryProvider" }
  | { op: "authenticate"; login: SignIn }
  | { op: "operator"; name: string; password: string }
  | { op: "cancelOperator" }
  | { op: "restoreSends"; sends: ReturnType<Session["interruptedSends"]> }
  | { op: "channel"; room: number | null }
  | { op: "changeMode"; room: number; slot: channelSettings.Slot; action: Moderation }
  | { op: "retryMembers" }
  | { op: "refreshModes" }
  | { op: "pings"; action: PingAction }
  | { op: "storage"; action: StorageAction }
  | { op: "tick" | "network" | "stopSearch" }
  | { op: "visibility"; visible: boolean }
  | { op: "activity"; activity: DeviceActivity }
  | { op: "call"; id: number; method: DialogMethod; args: unknown[] }
  | { op: "command"; room: number; text: string }
  | { op: "answerUpload"; room: number; id: number; accept: boolean | number | ImageMode }
  | { op: "attachmentMenu"; open: boolean }
  | { op: "imageMode"; mode: ImageMode | null }
  | { op: "cancelUpload"; room: number }
  | { op: "attach"; room: number; picked: boolean; retry: number | null; files: { path: string; name: string; size: number; header: number[] | null }[] }
  | { op: "manageChats" }
  | { op: "chooseChats"; rooms: number[]; chosen: boolean }
  | { op: "closeChats"; drafts: number[]; accepted?: number[] }
  | { op: "markMentions" }
  | { op: "markAll"; rooms: number[] }
  | { op: "mark"; rooms: number[] }
  | { op: "pause"; room: number | null; minutes: number }
  | { op: "orderBuffer"; room: number; pinned: boolean; over: ConversationMove | null }
  | { op: "dropConversation"; room: number; move: ConversationMove }
  | { op: "open" | "warm"; room: number }
  | { op: "travel"; back: boolean }
  | { op: "followChannel"; room: number; channel: string }
  | { op: "jump"; room: number; id: number; unread?: boolean }
  | { op: "cancelJump"; room: number; id: number }
  | { op: "notification"; room: number; id: number }
  | { op: "latest" | "retry" | "dismiss" }
  | { op: "watchSoju"; watching: boolean }
  | { op: "near"; older: boolean; newer: boolean }
  | { op: "step"; older: boolean }
  | { op: "showMentions"; room: number; ids: number[] }
  | { op: "read"; following: boolean; attending: boolean }
  | { op: "resume" | "edited" }
  | { op: "send"; text: string; reply: PendingReply | null; quote: QuoteMode }
  | { op: "discard" | "resend"; tag: string }

function failed(error: unknown): string {
  return error instanceof Error ? error.message : "Request failed"
}

let searchVersion = 0

async function refuseOutdated() {
  await session.compared()
  const { outdated } = session.getState()
  if (outdated) throw new ApiError("rejected", outdatedPanel(outdated).message)
}

async function call({ method, args, id }: Extract<Input, { op: "call" }>) {
  try {
    const handlers = {
      ...api,
      ...session,
      presets: async () => edition.presets(await api.presets()),
      signOut: async (): Promise<undefined> => {
        signingOut = true
        session.forgetAppearance()
        session.stop()
        outstanding.clear()
        try {
          await api.signOut()
        } catch (error) {
          const reason = error instanceof ApiError && (error.failure === "offline" || error.failure === "timeout")
            ? "We couldn’t reach the server"
            : "The server didn’t confirm sign-out"
          throw new Error(`Signed out on this device. ${reason}, so your session there may stay active until your password changes.`, { cause: error })
        }
      },
      saveDestination: draft => session.submitForm(session.saveDestination(destinationChange(draft))),
      setUploadDefault: version => session.submitForm(session.setUploadDefault(version)),
      removeDestination: version => session.submitForm(session.removeDestination(version)),
      moderate: (room, action) => session.submitForm(session.moderate(room, action)),
      openConversation: async (room, command) => { await session.submitForm(session.command(room, command)) },
      resetConversations: (channelsOf) => session.submitForm(session.resetConversations(channelsOf)),
      removeNetwork: (id) => session.submitForm(session.removeNetwork(id)),
      deleteConversation: (id) => session.submitForm(session.deleteConversation(id)),
      setConnected: (id, connected) => session.submitForm(session.setConnected(id, connected)),
      addNetwork: (draft) => session.submitForm(session.addNetwork(networkSetup.request(draft))),
      editNetwork: (id, draft) => session.submitForm(session.editNetwork(id, networkEditor.change(draft))),
      search: async (text, scope, before, refreshReads) => {
        const version = ++searchVersion
        if (refreshReads && (await searchCleanupRunning(api.cleanupStatus) || searchVersion !== version)) return null
        const history = searchHistory(session.getState().buffers, scope)
        let reads = 0
        const result = await searchPage(before, cursor => {
          reads++
          return api.search(text, scope, cursor, undefined, timeZone())
        }, () => session.getState().buffers, () => searchVersion !== version, refreshReads)
        const { terms, words } = result.query
        const { buffers, networks } = session.getState()
        const names = new Map(buffers.map((room) => [room.id, placeName(room, networks)]))
        const now = Date.now()
        return {
          ...result,
          reads,
          hits: result.hits.map((hit) => ({
            ...hit,
            historyVersion: history[hit.buffer],
            dayLabel: dayLabel(hit.ts, now),
            time: clockTime(hit.ts),
            place: names.get(hit.buffer) ?? "another channel",
            segments: highlight(hit.text, terms, words),
          })),
        }
      },
      linkPreview: async (id, url) => {
        const preview = await api.linkPreview(id, url).catch((error: unknown) => {
          if (error instanceof ApiError && (error.status === 403 || error.status === 404)) return null
          throw error
        })
        if (!preview) return null
        const state = session.getState()
        const room = state.buffers.find((buffer) => buffer.id === id)
        if (!canLoadPreviews(state, room) || hiddenSite(state.preferences, preview)) return null
        return { ...preview, shape: shapeOf(preview), menuLabel: previewMenuLabel(preview.site), viewer: imageViewer(preview) }
      },
      reviewSoju: async (login, id, name) => directMove.initial(await api.reviewSoju(login, id, name)),
      moveSoju: (draft) => directMove.submit(draft, body => session.submitForm(session.moveSoju(body))),
      findSoju: async (login) => {
        const draft = session.getState().support["soju-setup"] ? sojuSetup.initial(await api.previewSoju(login)) : directMove.networksOf(await api.sojuNetworks(login))
        return { draft }
      },
      submitSoju: async (login, draft) => {
        const { note } = await session.submitForm(sojuSetup.submit(sojuSetup.request(draft, sojuStatus()), login, session))
        return note ? { note } : { progress: true }
      },
      retrySoju: async (network) => {
        const plan = await api.planMove(network)
        const { sojuMoves, sojuAttempts } = session.getState()
        return { draft: sojuSetup.tryAgain(plan, sojuMoves.get(network), sojuAttempts.get(network)) }
      },
      bringOldMessages: async (network) => {
        await session.submitForm(session.bringOldMessages(network))
        return { progress: true }
      },
      pushKey: async () => {
        await refuseOutdated()
        return api.pushKey()
      },
      savePushDevice: async (device) => {
        await refuseOutdated()
        return api.savePushDevice(device)
      },
      bookmark: (message, saved) => session.bookmark(message, saved),
      markUnread: (buffer, from) => session.markUnread(buffer, from),
      muteBuffer: (buffer, muted) => session.mute({ buffer }, muted),
      muteNetwork: (network, muted) => session.mute({ network }, muted),
      excludeMentions: (buffer, excluded) => session.excludeMentions(buffer, excluded),
      choosePreviews: (buffer, choice) => session.choosePreviews(buffer, choice || undefined),
    } satisfies { [K in DialogMethod]: (...params: Parameters<DialogApi[K]>) => unknown }
    const data: unknown = await Reflect.apply(handlers[method], undefined, args)
    effects.push({ kind: "result", id, value: data })
  } catch (error) {
    effects.push({ kind: "result", id, error: failed(error) })
  }
}

export function frames(id: number, batch: [type: string, data: string][]) {
  for (const [type, data] of batch) {
    if (id !== streamId) return
    listeners.get(type)?.({ type, data })
  }
}

export function response(id: number, status: number, body: string) {
  const receive = outstanding.get(id)
  if (!receive) return
  outstanding.delete(id)
  let payload: unknown
  try {
    payload = JSON.parse(body)
  } catch {
    payload = null
  }
  receive({ status, payload })
}

export function input(raw: string) {
  if (signingOut) return
  const event = JSON.parse(raw) as Input
  switch (event.op) {
    case "start": {
      site = event.site
      savedAppearance = documentFor(site, appearanceDocument(event.appearance ?? {}))
      appearanceSaved = JSON.stringify(savedAppearance) !== JSON.stringify(event.appearance ?? {})
      session = createSession({
        appearance: event.appearance && documentStore(savedAppearance, (saved) => {
          savedAppearance = saved
          appearanceSaved = true
        }),
        shownAppearance: (choices) => shownAppearance(catalog, choices),
        api, newTag, build: event.build, preferred: event.preferred, signedIn: event.signedIn, autobrrDialogs: event.autobrrDialogs === true,
        prepareUpload: (attachment, onCancel) => {
          if (attachment.header || !attachment.size) return Promise.resolve(attachment)
          return new Promise((resolve, reject) => {
            const id = ++next
            effects.push({ kind: "inspect", id, handle: attachment.file })
            onCancel(() => {
              outstanding.delete(id)
              reject(new Error("cancelled"))
            })
            outstanding.set(id, ({ payload }) => {
              if (!Array.isArray(payload)) reject(new Error("unreadable"))
              else resolve({ ...attachment, header: payload, release: undefined })
            })
          })
        },
        image: (source, job, onCancel) => new Promise((resolve, reject) => {
          const id = ++next
          const output = `image:${id}`
          const release = () => effects.push({ kind: "released", paths: [output] })
          effects.push({ kind: "image", id, handle: source.file, size: source.size, job, output })
          const stop = () => {
            clearTimeout(deadline)
            outstanding.delete(id)
            release()
            reject(new Error("Image unavailable"))
          }
          const deadline = setTimeout(stop, 60_000)
          onCancel(stop)
          outstanding.set(id, ({ payload }) => {
            clearTimeout(deadline)
            if (payload === "transparent" || payload === "unavailable") {
              release()
              resolve(payload)
              return
            }
            if (typeof payload !== "number") {
              stop()
              return
            }
            if (job.format === "probe") {
              release()
              resolve(source)
            } else resolve({ file: output, size: payload, release })
          })
        }),
        uploadDevice: { site, browser: false, approval: (key, version, save) => typeof uploadApproval === "function" && uploadApproval(key, version, save) },
        openStream: (handlers) => openStream({ ...handlers, onNotification: (note) => notifications.push(note) }, stream),
      })
      composer = createComposer(session)
      editEmoji = createEmojiEditor()
      cachedStorage = undefined
      storage = createStorageEditor({
        read: () => api.storage(),
        preview: (change) => api.previewRetention(change),
        confirm: session.confirmRetention,
        setType: session.setChannelType,
        saveLogging: session.saveLogging,
        previewCleanup: api.previewCleanup,
        confirmCleanup: session.confirmCleanup,
        cleanupStatus: api.cleanupStatus,
        formFailure: session.formFailure,
      })
      storage.subscribe(() => { cachedStorage = undefined })
      pings = createPingEditor({
        read: () => api.mentionWords(),
        save: (words) => session.saveMentionWords(words),
        formFailure: session.formFailure,
        preview: (words) => api.previewMentions(words),
      })
      session.attend(false)
      session.noteActivity(event.activity ?? "idle")
      session.start()
      return
    }
    case "chooseAppearance": session.chooseAppearance(event.change); return
    case "answerAppearance": void session.answerAppearance(event.answer); return
    case "shareAppearance": session.shareAppearance(); return
    case "scopeAppearance": session.scopeAppearance(event.setting, event.scope); return
    case "restoreSends": { session.restoreSends(event.sends); return; }
    case "operator": void session.signInOperator(event.name, event.password); return
    case "answerAutobrr": session.answerAutobrr(event.accept); return
    case "cancelOperator": session.cancelOperator(); return
    case "retryProvider": void session.retryProvider(); return
    case "recheck": session.recheck(); return
    case "authenticate": {
      const { auth: mode, access } = session.getState()
      if ("code" in event.login) {
        const provider = gatePanel("locked", false, access).oidc
        if (mode !== "locked" || !provider) {
          effects.push({ kind: "refused", error: provider?.failed ?? unavailable.message })
          return
        }
        void session.signIn(event.login).catch(() => effects.push({ kind: "refused", error: provider.failed }))
        return
      }
      if (mode !== "locked" && mode !== "setup") return
      const { username, password, lasting } = event.login
      const login = mode === "setup" ? session.setUp({ username, password, lasting }) : session.signIn(event.login)
      login.catch((error: unknown) => effects.push({ kind: "refused", error: failed(error) }))
      return
    }
    case "storage":
      storage.dispatch(event.action)
      return
    case "pings":
      pings.dispatch(event.action)
      return
    case "channel":
      channel?.editor.close()
      channel = event.room === null ? undefined : openChannel(event.room, session, api, (message) => { problem = message })
      return
    case "retryMembers":
      session.retryMembers()
      return
    case "refreshModes":
      return void channel?.editor.refresh()
    case "changeMode":
      if (channel?.room === event.room) void channel.editor.act(event.slot, event.action)
      return
    case "visibility":
      visible = event.visible
      onShow?.()
      if (visible) session.recheck()
      return
    case "activity":
      session.noteActivity(event.activity)
      return
    case "network":
      onNetworkChange?.()
      session.recheck()
      return
    case "stopSearch":
      searchVersion++
      return
    case "tick":
      for (const [id, timer] of timers) {
        if (timer.due <= Date.now()) {
          timers.delete(id)
          timer.run()
        }
      }
      return
    case "call": return void call(event)
    case "command":
      session.command(event.room, event.text).catch((error: unknown) => { problem = failed(error) })
      return
    case "attachmentMenu": session.attachmentMenu(event.open); return
    case "imageMode": session.imageMode(event.mode); return
    case "answerUpload": session.answerUpload(event.room, event.id, event.accept); return
    case "cancelUpload": session.cancelUpload(event.room); return
    case "attach": {
      const { room } = event
      const files = event.files.map(({ path, name, size, header }) => ({
        name, size, header: header ?? undefined, file: path, release: () => effects.push({ kind: "released", paths: [path] }),
      }))
      void session.attach(room, files, (link) => {
        composer.edited(room)
        effects.push({ kind: "attached", room, link })
      }, event.retry ?? undefined, event.picked)
      return
    }
    case "pause": session.pause(event.room, event.minutes); return
    case "orderBuffer":
      if (event.over) session.moveConversation(event.room, event.over)
      else session.orderBuffer(event.room, event.pinned)
      return
    case "dropConversation": session.dropConversation(event.room, event.move); return
    case "manageChats": session.manageChats(); return
    case "chooseChats": session.chooseChats(event.rooms, event.chosen); return
    case "closeChats": void session.closeChats(event.drafts, event.accepted); return
    case "markMentions": session.markMentionsRead(); return
    case "markAll": session.markAllRead(event.rooms); return
    case "mark":
      for (const room of event.rooms) session.markRead(room)
      return
    case "showMentions": session.showMentions(event.room, event.ids); return
    case "warm": { session.warm(event.room); return; }
    case "open": { session.open(event.room); return; }
    case "travel": { session.travel(event.back); return; }
    case "followChannel": { session.followChannel(event.room, event.channel); return; }
    case "jump": { session.jump(event.room, event.id, event.unread); return; }
    case "cancelJump": { session.cancelJump(event.room, event.id); return; }
    case "notification": { session.queueNotification(event.room, event.id); return; }
    case "dismiss": { session.dismissNotice(); return; }
    case "watchSoju": { session.watchSoju(event.watching); return; }
    case "discard": case "latest": case "near": case "step": case "read": case "resend": case "retry": case "send": case "resume": case "edited": break
  }
  const state = session.getState()
  const room = state.active
  if (room === null) return
  const timeline = state.timelines.get(room)
  switch (event.op) {
    case "latest": { session.latest(room); return; }
    case "retry": { session.retry(room); return; }
    case "step": {
      session.pageOnce(room, event.older ? "older" : "newer")
      return
    }
    case "near":
      if (timeline?.want.older !== event.older) session.near(room, "older", event.older)
      if (timeline?.want.newer !== event.newer) session.near(room, "newer", event.newer)
      return
    case "read":
      session.attend(event.attending)
      if (timeline?.following !== event.following) session.follow(room, event.following)
      return
    case "edited": composer.edited(room); return
    case "resume":
    case "send": {
      const buffer = state.buffers.find((entry) => entry.id === room)
      if (!buffer) return
      const network = state.networks.find((entry) => entry.id === buffer.network) ?? null
      const draft = event.op === "send" ? { text: event.text, quote: event.quote, replyTo: event.reply ?? undefined } : null
      void composer.submit(buffer, network, draft, () => {
        if (draft) completed = { room, text: draft.text }
      })
      return
    }
    case "resend": { session.resend(room, event.tag); return; }
    case "discard": { session.discard(room, event.tag); return; }
  }
}

const holdsAccount = ({ auth }: SessionState) => auth === "open" || auth === "outdated"

function stageFor(state: SessionState) {
  const stage = stageContent(state)
  return stage.kind === "welcome" ? { ...stage, description: edition.wording.welcome } : stage
}

function appearanceFor(state: SessionState) {
  const { owner, choices, offer } = state.appearance
  return {
    owner, offer: appearanceOffer(offer), share: appearanceShare(state), scopes: appearanceScopes(catalog, state), ...themeChoice(catalog, choices),
    font: chatFontFor(choices.font).id, size: textSizeFor(choices.size),
  }
}

export function appearanceRecord() {
  return JSON.stringify(savedAppearance)
}

export function drain() {
  const opened = session.followNotification()
  const previous = last?.state
  const state = session.getState()
  if (previous && holdsAccount(previous) && (!holdsAccount(state) || previous.username !== state.username)) {
    composer = createComposer(session)
    editEmoji = createEmojiEditor()
  }
  if (channel) channel.editor.observe(channelSettings.lastOutsideChange(state.timelines.get(channel.room)))
  const { active, roster, preferences, buffers, networks } = state
  const timeline = active === null ? undefined : state.timelines.get(active)
  const jump = active !== null && timeline ? takeTarget(timeline, preferences.statusMessages) : null
  if (timeline?.status === "ready" && timeline.target && active !== null) session.landed(active, timeline.target)
  let landing: { id: number; unread: boolean } | undefined
  if (mentionPicker && (active !== previous?.active || state.auth !== previous.auth ||
      roster.data?.members !== previous.roster.data?.members || (active !== null && timeline?.chunks !== previous.timelines.get(active)?.chunks))) {
    mentionPicker = undefined
  }
  if (active !== previous?.active || state.auth !== previous.auth) copies.clear()
  if (jump !== null || active !== previous?.active) {
    if (jump?.hit) landing = { id: jump.hit.id, unread: jump.target.unread === true }
    cancelFlash?.()
    flash = jump?.hit?.flash
    cancelFlash = flash === undefined ? undefined : scheduleFlashEnd(() => { flash = undefined })
  }
  const room = buffers.find((b) => b.id === active)
  const me = networks.find((n) => n.id === room?.network)?.nick ?? ""
  const members = roster.data?.members
  const name = room ? placeName(room, networks) : ""
  const rosterChanged = roster.state !== previous?.roster.state || roster.data !== previous.roster.data || active !== previous.active || name !== last?.name || me !== last.me
  const due = Math.min(...Array.from(timers.values(), (timer) => timer.due))
  const command = active === null ? null : composer.state(active)
  const day = startOfDay(Date.now())
  const result = JSON.stringify({
    composer: !last || command !== last.command || active !== last.state.active || networks !== last.state.networks ||
      room?.name !== last.room?.name || room?.kind !== last.room?.kind || room?.network !== last.room?.network ||
      room?.closed !== last.room?.closed || state.localHosting !== last.state.localHosting || state.destinations !== last.state.destinations ||
      state.imageMode !== last.state.imageMode || state.uploads !== last.state.uploads || state.auth !== last.state.auth || state.username !== last.state.username,
    roster: rosterChanged ? {
      state: roster.state,
      button: memberButton(name, members?.length),
      members, invite: roster.data?.may.includes("invite"),
    } : undefined,
    completed, running: command?.running ?? false, refused: command !== null && command.refusal !== null,
    effects: effects.splice(0), notifications: notifications.splice(0), opened,
    delay: !signingOut && Number.isFinite(due) ? Math.max(0, Math.ceil(due - Date.now())) : null,
    problem, appearanceSaved: appearanceSaved || undefined,
    transcript: transcript(timeline, preferences.statusMessages, roster.names, me, room),
    ...roomChanges(state, previous, day !== last?.day),
    networks: networks !== previous?.networks ? networks.map((network) => ({ ...network, initial: initialOf(network.name), controls: networkControls(network) })) : undefined,
    controls: preferences !== previous?.preferences || state.support !== previous.support ? controlsFor(preferences, state.support) : undefined,
    preferences: preferences !== previous?.preferences ? preferences : undefined,
    target: landing, flash,
    view: state !== previous ? {
      appearance: appearanceFor(state),
      auth: state.auth, username: state.username, active, link: state.link, synced: state.synced,
      upload: active === null ? null : uploadDialog(state.uploads.get(active) ?? null, state.attachmentMenu),
      outdated: state.outdated && outdatedPanel(state.outdated), support: state.support,
      autobrr: autobrrDialog(state.autobrr),
      operator: state.operatorPrompt && operatorPanel(state.operatorPrompt),
      stage: stageFor(state), banner: stageBanner(state), sessionNotice: state.notice,
      jumps: timeline && room ? timelineJumps(timeline, room.kind) : {},
      pending: timeline?.pending.map(({ error, status, ...line }) => ({ ...line, nick: me, ...delivery({ status, error }) })) ?? [],
      loading: !!timeline && Object.values(timeline.inflight).some(Boolean),
      history: historyPanel(timeline, name),
      hasNewer: timeline?.edge.kind === "detached",
      fullWindow: !!timeline && wouldTrim(timeline),
      following: timeline?.following ?? true,
      nearOlder: timeline?.want.older ?? false, nearNewer: timeline?.want.newer ?? false,
      unseen: timeline?.unseen.count ?? 0,
      canBack: session.canTravel(true), canForward: session.canTravel(false),
    } : undefined,
  })
  completed = undefined
  last = { state, name, me, day, room, command }
  problem = undefined
  appearanceSaved = false
  return result
}

export type QueryInput =
  | { kind: "interruptedSends" }
  | { kind: "beginCopy"; id: number }
  | { kind: "finishCopy"; id: number; attempt: number; accepted: boolean }
  | { kind: "copySelection"; parts: [string, string][] }
  | { kind: "draftReply"; id: number }
  | { kind: "composer"; text: string; prefix: string | null; reply?: PendingReply | null }
  | ({ kind: "composerPaste" } & Parameters<typeof composerPaste>[0])
  | { kind: "attachLink"; text: string; caret: number | null; link: string }
  | { kind: "initialNetwork"; settings: NetworkSettings }
  | { kind: "networkEditor"; name: string; settings: NetworkSettings | null; draft: networkEditor.Draft; saving: boolean }
  | { kind: "pingDraft" }
  | { kind: "isWordList"; text: string }
  | { kind: "gate"; checking: boolean }
  | { kind: "gateProblem"; lengths: Parameters<typeof gateProblem>[1]; same: boolean }
  | { kind: "unavailable" }
  | { kind: "secure" }
  | { kind: "checkPassword"; lengths: Parameters<typeof checkPassword>[0]; same: boolean }
  | { kind: "settings"; chosen: SettingsSection | null; split: boolean; size: number; device: "off" | "on" | "checking" | "enabling" | "blocked" | "unavailable"; now: number; look?: { theme: string; font: ChatFont["id"] } }
  | { kind: "chatFont"; saved: ChatFont["id"]; trial: FontTrial | null; now: number }
  | { kind: "themes"; query: string }
  | { kind: "appearance"; choice: Choice; preview: string | null; dark: boolean }
  | { kind: "networkMenu"; id: number; folded: boolean }
  | { kind: "orderReset"; channelsOf: number | null }
  | { kind: "directChats"; drafts: number[]; view?: ChatView }
  | { kind: "order"; id: number; over: number }
  | { kind: "searchPanel"; text: string; place: string; status: SearchStatus }
  | { kind: "search"; text: string; place: string; move: number }
  | { kind: "site"; site: string; hide: boolean }
  | { kind: "gif"; id: number; link: string; reducedMotion: boolean; inView: boolean; shown: boolean; hovered: boolean; toggle: boolean }
  | { kind: "previewOptions"; id: number; site: string }
  | { kind: "anchor"; id: number }
  | { kind: "conversation"; id: number; privateChat: boolean; name: string; key: string; saving: boolean }
  | { kind: "nickActions"; nick: string }
  | { kind: "roomMenu"; id: number; collapsed?: Collapsed }
  | { kind: "conversationDrag"; id: number; collapsed: Collapsed }
  | { kind: "conversationDrop"; id: number; collapsed: Collapsed; list: string; index: number }
  | { kind: "deletion"; id: number; messages: number | null }
  | { kind: "channelPanel"; id: number; drafts: ChannelDrafts }
  | { kind: "people"; filter: string }
  | { kind: "moderation"; room: number; nick: string; draft?: ModerationDraft & { action: string } }
  | { kind: "directMove"; draft: directMove.Draft; working: boolean }
  | { kind: "directStep"; draft: directMove.Draft; stage: string }
  | { kind: "soju"; draft: sojuSetup.Draft | null; working: boolean }
  | { kind: "sojuProgress" }
  | { kind: "initialSetup"; preset: Preset }
  | { kind: "setup"; draft: networkSetup.Draft; saving: boolean }
  | { kind: "whole"; draft: networkSetup.Draft; key: string }
  | { kind: "wheel"; origin: Pane; dx: number; at: number }
  | { kind: "quiet"; room: number | null }
  | { kind: "unreadTarget"; backwards: boolean }
  | { kind: "conversationTarget"; collapsed: Collapsed; backwards: boolean }
  | { kind: "jump"; query: string; docking: Docking | null }
  | { kind: "appendSearchFilter"; text: string; example: string }
  | { kind: "appendMention"; text: string; nick: string }
  | { kind: "guardDraft"; text: string }
  | { kind: "recall"; text: string; direction: 1 | -1 }
  | { kind: "emojiPicker"; query: string; category: number; recent: string[] }
  | { kind: "emojiEdit"; text: string; caret: number; action: EmojiAction; recent: string[] }
  | { kind: "mentionTrigger"; text: string; caret: number }
  | { kind: "mentions"; recent: string[]; text: string; caret: number; point: MentionPoint | null; dismissed: string | null; key: string | null; plain: boolean }
  | { kind: "complete"; text: string; caret: number; nick: string | null; previous: Completion | null }
  | { kind: "reply"; direction: -1 | 1; current: number | null }

function sojuStatus(): sojuSetup.Status {
  const { sojuJobs, sojuMoves, support } = session.getState()
  return { jobs: sojuJobs, moves: sojuMoves, bringsHistory: support["soju-history"] }
}

export function answer(request: QueryInput) {
  if (request.kind === "interruptedSends") return session.interruptedSends()
  if (request.kind === "beginCopy") return copies.begin(request.id)
  if (request.kind === "finishCopy") return copies.finish(request.id, request.attempt, request.accepted)
  if (request.kind === "copySelection") {
    const { active, timelines } = session.getState()
    const timeline = active === null ? undefined : timelines.get(active)
    return copySelection(request.parts, (id) => timeline && messagesOf(timeline).find((message) => message.id === id)?.via)
  }
  if (request.kind === "wheel") return scrollPane(request.origin, session.getState().roster.state !== "none", request.dx, request.at)
  if (request.kind === "mentionTrigger") return mentionTrigger(request.text, request.caret)
  if (request.kind === "initialNetwork") return networkEditor.initial(request.settings)
  if (request.kind === "networkEditor") {
    return {
      title: networkEditor.title(request.name), loading: networkEditor.loading, retry: networkEditor.retry,
      form: request.settings && networkEditor.panel(request.settings, request.draft, request.saving, edition.wording),
    }
  }
  if (request.kind === "composerPaste") return composerPaste(request).kind === "upload"
  if (request.kind === "attachLink") {
    const next = insertLink(request.text, request.caret ?? request.text.length, request.link)
    return { text: next.text, before: next.text.slice(0, next.caret) }
  }
  if (request.kind === "pingDraft") return pings.get().draft
  if (request.kind === "isWordList") return isWordList(request.text)
  if (request.kind === "unavailable") return unavailable
  if (request.kind === "secure") return api.secure()
  if (request.kind === "gate" || request.kind === "gateProblem") {
    const mode = session.getState().auth
    if (mode !== "locked" && mode !== "setup") return null
    if (request.kind === "gate") return gatePanel(mode, request.checking, session.getState().access)
    const problem = gateProblem(mode, request.lengths, request.same)
    return problem ? { invalid: problem } : "valid"
  }
  if (request.kind === "checkPassword") return checkPassword(request.lengths, request.same)
  if (request.kind === "settings") {
    const state = session.getState()
    const panel = settingsPanel(request.chosen, request.split)
    const size = textSizes[request.size] ?? "default"
    const status = {
      off: "off", enabling: "off", on: "on", checking: "checking", blocked: "systemBlocked", unavailable: "unsupported",
    } as const
    const theme = catalog.themes.find((entry) => entry.id === request.look?.theme)?.name ?? null
    const look = { theme, font: chatFontFor(request.look?.font).id, size }
    const summaries = settingsSummaries(state, look, pings.get().words.length, status[request.device])
    const menu = sections.map((item) => ({ ...item, summary: summaries[item.id] }))
    const example = panel.shown === "chat"
      ? buildRows(statusExample(request.now), null, null, state.preferences.statusMessages).flatMap((row) => {
          switch (row.kind) {
            case "message": return [{ nick: row.message.nick, ts: row.message.ts, text: row.message.text }]
            case "activity": return row.activity.kind === "margin"
              ? [{ nick: "", ts: row.message.ts, text: "", marks: row.activity.lines.map((line) => line.mark) }]
              : [{ nick: "", ts: row.message.ts, text: row.activity.text, folded: row.activity.kind === "group" }]
            case "day": case "unread": return []
          }
        })
      : []
    const account = panel.shown === "account" ? accountPanel(state.username, state.method, state.access.mode, state.uploads.size) : null
    const device = () => {
      switch (request.device) {
        case "blocked": return { hint: "Notifications are blocked for blabbrr on this device.", action: null }
        case "unavailable": return { hint: "Notifications aren’t available on this device.", action: null }
        case "checking": return { hint: checkingDevice, action: null }
        case "on": case "off": case "enabling": return deviceAlert(request.device === "on", request.device === "enabling")
      }
    }
    const alerts = panel.shown === "notifications"
      ? { ...pingPanel(pings.get(), state.networks, state.buffers), device: device() }
      : null
    const exceptions = panel.shown === "chat" ? previewExceptions(state.preferences.neverPreview, state.buffers, state.networks) : []
    const history = panel.shown === "storage" ? (cachedStorage ??= storagePanel(storage.get(), edition.wording)) : null
    return { ...panel, menu, textSetting, destinations: panel.shown === "uploads" ? destinationPanel(state.destinations, state.localHosting) : null, account, alerts, storage: history, example, exceptions, problem: state.preferencesProblem }
  }
  if (request.kind === "themes") return matchingThemes(commandScore, catalog.themes, request.query).map((entry) => entry.id)
  if (request.kind === "appearance") {
    const { choice, preview, dark } = request
    const chosen = resolveTarget(catalog, choice, null, dark)
    const { theme, scheme, variation } = resolveTarget(catalog, choice, preview, dark)
    const system = dark ? "dark" : "light"
    return {
      chosen: chosen.theme.id,
      shown: theme.id,
      scheme,
      variation,
      swatch: choice.mode === "system" ? system : choice.mode,
      modes: themeModes(theme, choice.mode, system),
      scope: quickScope(catalog, session.getState(), theme.id),
    }
  }
  if (request.kind === "chatFont") {
    const { active, timelines, buffers, networks, roster } = session.getState()
    const room = buffers.find((entry) => entry.id === active)
    const timeline = active === null ? undefined : timelines.get(active)
    const nicks = trackNicks(transcriptNames(room, roster.names), networks.find((entry) => entry.id === room?.network)?.nick ?? "").find
    const lines = fontPreview(timeline ? messagesOf(timeline) : [], request.now)
    const rows = buildRows(lines, null, null, "hidden")
      .filter((row) => row.kind === "message")
      .map((row, first) => ({
        first, lead: row.lead, mark: row.lead ? roleMark(row.message.role) : null,
        actions: messageActions(row.message, row.showReply), ...messageBody(row.message, row.showReply, nicks), previews: [],
      }))
    const saved = chatFontFor(request.saved).id
    return { ...chatFontPanel(saved, request.trial), saved, lines, rows }
  }
  if (request.kind === "appendSearchFilter") return appendSearchFilter(request.text, request.example)
  if (request.kind === "appendMention") return appendMention(request.text, request.nick)
  if (request.kind === "directStep") return directMove.step(request.draft, request.stage)
  if (request.kind === "directMove") return directMove.panel(request.draft, request.working, edition.wording)
  if (request.kind === "soju") {
    if (request.draft === null) return sojuLogin(request.working, edition.wording)
    return sojuSetup.panel(request.draft, sojuStatus(), request.working, edition.wording)
  }
  if (request.kind === "sojuProgress") {
    const { networks, sojuJobs, sojuMoves } = session.getState()
    return { ...sojuProgress(sojuJobs, sojuMoves, networks, edition.wording), starts: startsWithProgress(sojuJobs, sojuMoves) }
  }
  if (request.kind === "initialSetup") return networkSetup.initial(request.preset)
  if (request.kind === "setup") return networkSetup.panel(request.draft, request.saving, checkedDay, edition.wording)
  if (request.kind === "whole") return networkSetup.startWhole(request.draft, request.key)
  const { active, timelines, buffers, networks, preferences, roster, support } = session.getState()
  const mentionControls = support["mention-controls"]
  if (request.kind === "networkMenu") {
    const { following, quiet } = sidebarFor(networks, buffers, active, preferences.gatherMuted)
    const section = [...following, ...quiet].find((entry) => entry.network.id === request.id)
    return section ? networkMenu(section, request.folded, mentionControls, support["conversation-reset"]) : []
  }
  if (request.kind === "orderReset") return orderReset(session.getState(), request.channelsOf)
  if (request.kind === "directChats") return directChats(session.getState(), session.unfinished, request.drafts, (ts) => dayLabel(ts, Date.now()), request.view)
  if (request.kind === "order") return networkOrder(networks, preferences.gatherMuted, request.id, request.over)
  if (request.kind === "searchPanel") {
    const room = buffers.find((entry) => entry.id === active)
    const plan = searchPlan(request.text, room?.id ?? null, request.place)
    const name = room ? placeName(room, networks) : ""
    return { where: plan.where, ...searchPanel(plan, name, room?.kind === "channel", buffers, filterDate, request.status, session.getState().markingMentions) }
  }
  if (request.kind === "search") return searchPlan(request.text, active, request.place, request.move)
  if (request.kind === "site") {
    const change = request.hide ? withSite : withoutSite
    return { neverPreview: change(preferences.neverPreview, request.site) }
  }
  if (request.kind === "channelPanel") return channel?.room === request.id ? channel.panel(request.drafts) : null
  if (request.kind === "conversation") {
    const network = networks.find((entry) => entry.id === request.id)
    const server = buffers.find((room) => room.network === request.id && room.kind === "server")
    return network && server ? { server: server.id, ...conversationForm(network.name, request.privateChat, request.name, request.key, request.saving) } : null
  }
  if (request.kind === "nickActions") {
    const room = buffers.find((entry) => entry.id === active)
    return nickActions(request.nick, networks.find((entry) => entry.id === room?.network)?.ignored)
  }
  if (request.kind === "roomMenu") {
    const room = buffers.find((entry) => entry.id === request.id)
    const network = networks.find((entry) => entry.id === room?.network)
    if (!room || !network) return null
    return roomMenu(room, network, preferences, { ...roomMoves(session.getState(), room.id, request.collapsed ?? { overview: false, networks: [] }), mentionControls })
  }
  if (request.kind === "conversationDrag" || request.kind === "conversationDrop") {
    const { id, collapsed } = request
    const name = buffers.find((entry) => entry.id === id)?.name ?? ""
    if (request.kind === "conversationDrag") {
      const targets = dropTargets(session.getState(), collapsed, id)
      return targets.length ? { targets, lifted: dragWords.lifted(name), back: dragWords.back(name) } : null
    }
    const drop = conversationDrop(session.getState(), collapsed, id, request.list, request.index)
    return drop?.move ? { ...drop, over: dragWords.over(name, drop.place), dropped: dragWords.dropped(name, drop.place) } : drop
  }
  if (request.kind === "deletion") return deletionFor(buffers, networks, request.id, request.messages)
  if (request.kind === "previewOptions") {
    const chat = buffers.find((entry) => entry.id === request.id)
    return chat ? previewOptions(preferences, chat, request.site) : null
  }
  const room = buffers.find((b) => b.id === active)
  if (request.kind === "quiet") {
    const name = buffers.find((entry) => entry.id === request.room)?.name
    return quietPanel(request.room === null ? null : name ?? "this conversation", preferences.doNotDisturbUntil)
  }
  if (request.kind === "unreadTarget") {
    const target = unreadTarget(networks, buffers, active, preferences.gatherMuted, request.backwards)
    return target && [target.room, target.after]
  }
  if (request.kind === "conversationTarget") {
    return conversationTarget(networks, buffers, active, preferences.gatherMuted, request.collapsed, request.backwards)
  }
  if (request.kind === "jump") {
    const channel = room?.kind === "channel" && !room.closed
    return paletteGroups(commandScore, buffers, networks, active, request.query, channel, request.docking, edition.wording, preferences.unreadBadges, canManageChats({ buffers, support }))
  }
  if (!room) return null
  if (request.kind === "gif") {
    const { id, link } = request
    const press = timelines.get(room.id)?.gifPresses.get(id)?.get(link)
    const state = gifState({ ...request, choice: preferences.gifPlayback, press })
    const button = gifButton(state)
    if (request.toggle && button) session.pressGif(room.id, id, link, button.press)
    return { state, label: button?.label }
  }
  if (request.kind === "draftReply") {
    const timeline = timelines.get(room.id)
    const message = timeline && messagesOf(timeline).find((entry) => entry.id === request.id)
    return message ? draftReply(message) : null
  }
  if (request.kind === "emojiPicker") return emojiPicker(emojiCatalog, request.query, request.category, request.recent, preferences.emojiTone)
  if (request.kind === "emojiEdit") {
    const next = editEmoji(room.id, request.text, request.caret, request.action, preferences, request.recent, emojiCatalog)
    return next && { ...next, before: next.text.slice(0, next.caret) }
  }
  if (request.kind === "guardDraft") return guardDraft(request.text)
  if (request.kind === "recall") {
    const text = composer.recall(room.id, request.text, request.direction)
    if (text !== null) composer.edited(room.id, true)
    return text
  }
  if (request.kind === "composer") {
    const network = networks.find((entry) => entry.id === room.network) ?? null
    const { running, refusal } = composer.state(room.id)
    const state = session.getState()
    const panel = composerPanel(room, network, request.text, running, { access: uploadAccess(state), progress: state.uploads.get(room.id) ?? null, mode: state.imageMode }, request.reply)
    return {
      ...panel, error: refusal, checkingUploads: state.localHosting.status === "checking",
      reply: request.prefix === null ? null : { ...replyBar(request.reply), plan: replyExplanation(request.prefix) },
    }
  }
  if (request.kind === "people" || request.kind === "moderation") {
    if (request.kind === "moderation" && (request.room !== room.id || !roster.data)) return request.draft ? null : []
    if (!roster.data) return { rows: [], summary: "", searchable: false, empty: "" }
    const me = networks.find((n) => n.id === room.network)?.nick ?? ""
    return request.kind === "people" ? groupPeople(roster.data, me, request.filter, room.name) : moderation(roster.data, me, room.name, request.nick, request.draft)
  }
  const timeline = timelines.get(room.id) ?? null
  if (request.kind === "anchor") return timeline ? landingRow(timeline, preferences.statusMessages, request.id)?.id ?? null : null
  const members = roster.data?.members
  if (request.kind === "reply") return replyTarget(recentSpeakers(timeline), request.current, request.direction)?.id ?? null
  if (request.kind === "complete") {
    const { text, caret } = request
    const mention = mentionAt(text, caret)
    const next = mention && request.nick
      ? insertMention(text, mention, request.nick)
      : completeNick(text, caret, completionNames(recentSpeakers(timeline), members), request.previous)
    return next && { text: next.text, before: next.text.slice(0, next.caret), cycle: "stem" in next ? next : null }
  }
  const self = networks.find((n) => n.id === room.network)?.nick ?? ""
  mentionPicker ??= createMentionPicker()
  const panel = mentionPicker(room, request, timeline, members, self, roster.state === "loading", request.recent, preferences.emojiTone, emojiCatalog)
  if (!panel) return null
  const selected = activeMention(panel, request.point)
  return request.key === null ? { ...panel, active: selected < 0 ? null : selected, note: mentionNote(panel, selected) }
    : steerMention(panel, selected, request.key, request.plain, request.point)
}

export function query(raw: string) {
  return JSON.stringify(answer(JSON.parse(raw) as QueryInput))
}
