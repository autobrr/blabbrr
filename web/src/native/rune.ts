import {
  catalog,
  matchingThemes,
  resolveTarget,
  themeModes,
  type Choice,
  paletteGroups,
  behind,
  previewMenuLabel,
  previewOptions,
  completeNick,
  type Completion,
  completionNames,
  controlsFor,
  accountPanel,
  networkEditor,
  networkSetup,
  checkPassword,
  gatePanel,
  gateProblem,
  unavailable,
  createPingEditor,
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
  type Docking,
  placeName,
  mentionCount,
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
  roomBadge,
  roomMenu,
  layout,
  relativeDay,
  searchPlan,
  appendMention,
  insertMention,
  composerPanel,
  draftReply,
  delivery,
  replyBar,
  mentionAt,
  previewExceptions,
  previewsShown,
  activeMention,
  mentionPanel,
  steerMention,
  type MentionPoint,
  type ModerationDraft,
  recentSpeakers,
  replyTarget,
  shapeOf,
  targetMemory,
  trackerPicker,
  importedNetworks,
  sojuLogin,
  sojuPicker,
  waiting,
  withoutSite,
  withSite,
} from "@/core/presentation"
import { createSession, rosterVersion, type Session, type SessionState } from "@/core/session"
import { messagesOf, type PendingReply, type Timeline } from "@/core/timeline"
import { ApiError, createApi, openStream, type SignIn, type StreamFrame, type StreamPlatform } from "@/core/transport"
import type { ChatNotification, MemberList, Moderation, NetworkSettings, Preset, QuoteMode, SojuNetwork } from "@/protocol"

import type { DialogApi, DialogMethod } from "./calls"
import { openChannel, type ChannelDrafts } from "./channel"
import { moderation, people as groupPeople } from "./members"
import { rowsFor } from "./rows"
import { sidebar } from "./sidebar"

declare function dayLabel(at: number, now: number): string
declare function clockTime(at: number): string
declare function commandScore(value: string, query: string, keywords?: string[]): number
declare function canParseUrl(url: string): boolean
let roster: { room: number; list: MemberList } | undefined
let lastRoster: typeof roster
declare function newTag(): string

let next = 0
const timers = new Map<number, { due: number; run: () => void }>()
const effects: unknown[] = []
const notifications: ChatNotification[] = []
let streamId = 0
const listeners = new Map<string, (event: StreamFrame) => void>()
const commands = new Set<number>()
let refusal: { room: number; text: string; reason: string } | undefined
let completed: { room: number; text: string } | undefined
let problem: string | undefined
let channel: ReturnType<typeof openChannel> | undefined
let pings: PingEditor
let session: Session
let previous: SessionState | undefined
let lastTimeline: Timeline | undefined
let flash: number | undefined
let flashTimer: ReturnType<typeof setTimeout> | undefined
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

const stream: StreamPlatform = {
  visible: () => true,
  onShow: () => () => {},
  onNetworkChange: () => () => {},
  open(path) {
    streamId = ++next
    effects.push({ kind: "stream", id: streamId, path })
    return {
      addEventListener: (type, listener) => listeners.set(type, listener),
      close() {
        listeners.clear()
        streamId = 0
      },
    }
  },
}

type Response = { status: number; payload: unknown }
const outstanding = new Map<number, (response: Response) => void>()
const api = createApi({
  exchange: (method, path, { body }, timeoutMs) => new Promise((resolve, reject) => {
    const id = ++next
    effects.push({ kind: "http", id, method, path, body, timeoutMs })
    outstanding.set(id, (response) => {
      if (response.status === 0) reject(new ApiError("offline", "The server cannot be reached."))
      else if (response.status === -1) reject(new ApiError("timeout", "The server took too long to answer."))
      else resolve(response)
    })
  }),
})

type Input =
  | { op: "start"; preferred: number | null }
  | { op: "authenticate"; login: SignIn }
  | { op: "channel"; room: number | null }
  | { op: "changeMode"; room: number; slot: channelSettings.Slot; action: Moderation }
  | { op: "refreshModes" }
  | { op: "pings"; action: PingAction }
  | { op: "tick" }
  | { op: "frame"; id: number; type: string; data: string }
  | ({ op: "response"; id: number } & Response)
  | { op: "call"; id: number; method: DialogMethod; args: unknown[] }
  | { op: "command"; room: number; text: string }
  | { op: "mark"; rooms: number[] }
  | { op: "open" | "warm"; room: number }
  | { op: "jump"; room: number; id: number }
  | { op: "latest" | "retry" | "dismiss" }
  | { op: "near"; older: boolean; newer: boolean }
  | { op: "read"; following: boolean; attending: boolean }
  | { op: "resume" | "edited" }
  | { op: "send"; text: string; reply: PendingReply | null; quote: QuoteMode }
  | { op: "discard" | "resend"; tag: string }

function failed(error: unknown): string {
  return error instanceof Error ? error.message : "Request failed"
}

async function call({ method, args, id }: Extract<Input, { op: "call" }>) {
  try {
    const handlers = {
      ...api,
      ...session,
      signOut: api.signOut,
      addNetwork: (draft) => session.addNetwork(networkSetup.request(draft)),
      editNetwork: (id, draft) => session.editNetwork(id, networkEditor.change(draft)),
      search: async (text, scope, before) => {
        const result = await api.search(text, scope, before)
        const { terms, words } = result.query
        const { buffers, networks } = session.getState()
        const names = new Map(buffers.map((room) => [room.id, placeName(room, networks)]))
        const now = Date.now()
        return {
          ...result,
          hits: result.hits.map((hit) => ({
            ...hit,
            dayLabel: relativeDay(hit.ts, now) ?? dayLabel(hit.ts, now),
            time: clockTime(hit.ts),
            place: names.get(hit.buffer) ?? "another channel",
            segments: highlight(hit.text, terms, words),
          })),
        }
      },
      linkPreview: async (id, url) => {
        const preview = await api.linkPreview(id, url)
        const { preferences, buffers } = session.getState()
        const room = buffers.find((buffer) => buffer.id === id)
        if (!room || !previewsShown(preferences, room) || hiddenSite(preferences, preview)) return null
        return { ...preview, shape: shapeOf(preview), menuLabel: previewMenuLabel(preview.site) }
      },
      importSoju: async (login, names) => ({ note: importedNetworks(await session.importSoju(login, names)) }),
      muteBuffer: (buffer, muted) => session.mute({ buffer }, muted),
      muteNetwork: (network, muted) => session.mute({ network }, muted),
      choosePreviews: (buffer, choice) => session.choosePreviews(buffer, choice || undefined),
    } satisfies { [K in DialogMethod]: (...params: Parameters<DialogApi[K]>) => unknown }
    const data: unknown = await Reflect.apply(handlers[method], undefined, args)
    if (method === "members" && typeof args[0] === "number" && session.getState().active === args[0]) {
      roster = { room: args[0], list: data as MemberList }
    }
    const value = method === "sojuNetworks" ? { networks: data } : data
    effects.push({ kind: "result", id, value })
  } catch (error) {
    effects.push({ kind: "result", id, error: failed(error) })
  }
}

export function input(raw: string) {
  const event = JSON.parse(raw) as Input
  switch (event.op) {
    case "start": {
      session = createSession({
        api, newTag, preferred: event.preferred,
        openStream: (handlers) => openStream({ ...handlers, onNotification: (note) => notifications.push(note) }, stream),
      })
      pings = createPingEditor({
        read: () => api.mentionWords(),
        save: (words) => session.saveMentionWords(words),
        preview: (words) => api.previewMentions(words),
      })
      session.attend(false)
      session.start()
      return
    }
    case "authenticate": {
      const mode = session.getState().auth
      if (mode !== "locked" && mode !== "setup") return
      const { username, password } = event.login
      const login = mode === "setup" ? session.setUp({ username, password }) : session.signIn(event.login)
      login.catch((error: unknown) => effects.push({ kind: "refused", error: failed(error) }))
      return
    }
    case "pings":
      pings.dispatch(event.action)
      return
    case "channel":
      channel?.editor.close()
      channel = event.room === null ? undefined : openChannel(event.room, session, api, (message) => { problem = message })
      return
    case "refreshModes":
      return void channel?.editor.refresh()
    case "changeMode":
      if (channel?.room === event.room) void channel.editor.act(event.slot, event.action)
      return
    case "tick":
      for (const [id, timer] of timers) {
        if (timer.due <= Date.now()) {
          timers.delete(id)
          timer.run()
        }
      }
      return
    case "frame":
      if (event.id === streamId) listeners.get(event.type)?.(event)
      return
    case "response":
      outstanding.get(event.id)?.(event)
      outstanding.delete(event.id)
      return
    case "call": return void call(event)
    case "command":
      session.command(event.room, event.text).catch((error: unknown) => { problem = failed(error) })
      return
    case "mark":
      for (const room of event.rooms) session.markRead(room)
      return
    case "warm": { session.warm(event.room); return; }
    case "open": { session.open(event.room); return; }
    case "jump": { session.jump(event.room, event.id); return; }
    case "dismiss": { session.dismissNotice(); return; }
    case "discard": case "latest": case "near": case "read": case "resend": case "retry": case "send": case "resume": break
    case "edited": refusal = undefined; return
  }
  const state = session.getState()
  const room = state.active
  if (room === null) return
  const timeline = state.timelines.get(room)
  switch (event.op) {
    case "latest": { session.latest(room); return; }
    case "retry": { session.retry(room); return; }
    case "near":
      if (timeline?.want.older !== event.older) session.near(room, "older", event.older)
      if (timeline?.want.newer !== event.newer) session.near(room, "newer", event.newer)
      return
    case "read":
      session.attend(event.attending)
      if (timeline?.following !== event.following) session.follow(room, event.following)
      return
    case "resume":
    case "send": {
      const buffer = state.buffers.find((entry) => entry.id === room)
      if (!buffer || commands.has(room)) return
      const text = event.op === "send" ? event.text : ""
      const panel = composerPanel(buffer, state.networks.find((entry) => entry.id === buffer.network) ?? null, text, false)
      refusal = undefined
      if (event.op === "send" && panel.kind === "write" && !panel.command) {
        session.send(room, { text, quote: event.quote, replyTo: event.reply ?? undefined })
        return
      }
      if (event.op === "resume" && panel.kind === "write") return
      commands.add(room)
      const request = event.op === "resume" && panel.kind === "connect"
        ? session.setConnected(buffer.network, true)
        : session.command(room, event.op === "resume" && panel.kind === "rejoin" ? panel.command : text)
      void request.then(
        () => { if (event.op === "send") completed = { room, text } },
        (error: unknown) => { refusal = { room, text, reason: failed(error) } },
      ).finally(() => commands.delete(room))
      return
    }
    case "resend": { session.resend(room, event.tag); return; }
    case "discard": { session.discard(room, event.tag); return; }
  }
}

export function drain() {
  const state = session.getState()
  if (channel) channel.editor.observe(channelSettings.lastOutsideChange(state.timelines.get(channel.room)))
  const { active, rosters, preferences, buffers, networks } = state
  const timeline = active === null ? undefined : state.timelines.get(active)
  const target = active !== null && timeline ? takeTarget(active, timeline.status, timeline.target) : null
  let landing: number | undefined
  if (active !== previous?.active) {
    flash = undefined
    refusal = undefined
  }
  if (target !== null) {
    landing = typeof target.row === "number" ? target.row : undefined
    flash = landing
    clearTimeout(flashTimer)
    if (flash !== undefined) flashTimer = setTimeout(() => { flash = undefined }, layout.flashMs)
  }
  const changed = timeline?.chunks !== lastTimeline?.chunks || active !== previous?.active
  const rosterChanged = lastRoster !== roster || active !== previous?.active || networks !== previous.networks
  const redraw = changed || rosterChanged || timeline?.divider !== lastTimeline?.divider || preferences.statusMessages !== previous?.preferences.statusMessages
  const room = buffers.find((b) => b.id === active)
  const me = networks.find((n) => n.id === room?.network)?.nick ?? ""
  const members = roster?.room === active ? roster.list.members : []
  const due = Math.min(...Array.from(timers.values(), (timer) => timer.due))
  const result = JSON.stringify({
    rosterChanged, completed, running: active !== null && commands.has(active),
    effects: effects.splice(0), notifications: notifications.splice(0),
    delay: Number.isFinite(due) ? Math.max(0, Math.ceil(due - Date.now())) : null,
    problem: problem ?? (state.preferencesProblem !== previous?.preferencesProblem ? state.preferencesProblem : undefined),
    rows: redraw ? (timeline ? rowsFor(timeline, preferences.statusMessages, members, me) : []) : undefined,
    lines: changed ? (timeline ? messagesOf(timeline) : []) : undefined,
    sidebar: networks !== previous?.networks || buffers !== previous.buffers || active !== previous.active ||
      preferences.gatherMuted !== previous.preferences.gatherMuted ? sidebar(state) : undefined,
    networks: networks !== previous?.networks ? networks.map((network) => ({ ...network, initial: initialOf(network.name), controls: networkControls(network) })) : undefined,
    channels: buffers !== previous?.buffers || preferences !== previous.preferences ? buffers.map((b) => ({
      ...b, badge: roomBadge(b), behind: behind(b), waiting: waiting(b), previewsShown: previewsShown(preferences, b),
    })) : undefined,
    controls: preferences !== previous?.preferences ? controlsFor(preferences) : undefined,
    preferences: preferences !== previous?.preferences ? preferences : undefined,
    target: landing, flash,
    view: state !== previous ? {
      auth: state.auth, active, link: state.link, synced: state.synced,
      stage: stageContent(state), banner: stageBanner(state), sessionNotice: state.notice,
      roster: active === null ? "" : rosterVersion(rosters, active),
      jumps: timeline && room ? timelineJumps(timeline, room.kind) : {},
      pending: timeline?.pending.map(({ error, status, ...line }) => ({ ...line, nick: me, ...delivery({ status, error }) })) ?? [],
      loading: !!timeline && Object.values(timeline.inflight).some(Boolean),
      history: historyPanel(timeline, room ? placeName(room, networks) : ""),
      hasNewer: timeline?.edge.kind === "detached",
      following: timeline?.following ?? true,
      unseen: timeline?.unseen.count ?? 0,
    } : undefined,
  })
  completed = undefined
  lastRoster = roster
  previous = state
  lastTimeline = timeline
  problem = undefined
  return result
}

type QueryInput =
  | { kind: "draftReply"; id: number }
  | { kind: "composer"; text: string; replying: boolean }
  | { kind: "networkEditor"; name: string; settings: NetworkSettings | null; draft: networkEditor.Draft; saving: boolean }
  | { kind: "pingDraft" }
  | { kind: "isWordList"; text: string }
  | { kind: "gate"; checking: boolean }
  | { kind: "gateProblem"; lengths: Parameters<typeof gateProblem>[1]; same: boolean }
  | { kind: "unavailable" }
  | { kind: "checkPassword"; lengths: Parameters<typeof checkPassword>[0]; same: boolean }
  | { kind: "settings"; chosen: SettingsSection | null; split: boolean; size: number; notifications: boolean; requesting: boolean; now: number }
  | { kind: "themes"; query: string }
  | { kind: "appearance"; choice: Choice; preview: string | null; dark: boolean }
  | { kind: "networkMenu"; id: number; folded: boolean }
  | { kind: "order"; id: number; over: number }
  | { kind: "searchPanel"; text: string; place: string; status: SearchStatus }
  | { kind: "search"; text: string; place: string; move: number }
  | { kind: "site"; site: string; hide: boolean }
  | { kind: "previewOptions"; id: number; site: string }
  | { kind: "roomMenu"; id: number }
  | { kind: "channelPanel"; id: number; drafts: ChannelDrafts }
  | { kind: "people"; filter: string }
  | { kind: "moderation"; room: number; nick: string; draft?: ModerationDraft & { action: string } }
  | { kind: "soju"; networks: SojuNetwork[] | null; username: string; skipped: string[]; working: boolean }
  | { kind: "trackers"; trackers: Preset[]; open: boolean; query: string }
  | { kind: "initialSetup"; preset: Preset }
  | { kind: "setup"; draft: networkSetup.Draft; saving: boolean; checked: string }
  | { kind: "whole"; draft: networkSetup.Draft; key: string }
  | { kind: "jump"; query: string; docking: Docking | null }
  | { kind: "appendMention"; text: string; nick: string }
  | { kind: "mentionStart"; text: string; caret: number }
  | { kind: "mentions"; text: string; caret: number; loading: boolean; point: MentionPoint | null; dismissed: number | null; key: string | null; plain: boolean }
  | { kind: "complete"; text: string; caret: number; nick: string | null; previous: Completion | null }
  | { kind: "reply"; direction: -1 | 1; current: number | null }

function answer(request: QueryInput) {
  if (request.kind === "mentionStart") return mentionAt(request.text, request.caret)?.start ?? null
  if (request.kind === "networkEditor") {
    return {
      title: networkEditor.title(request.name), loading: networkEditor.loading, retry: networkEditor.retry,
      form: request.settings && networkEditor.panel(request.settings, request.draft, request.saving),
    }
  }
  if (request.kind === "pingDraft") return pings.get().draft
  if (request.kind === "isWordList") return isWordList(request.text)
  if (request.kind === "unavailable") return unavailable
  if (request.kind === "gate" || request.kind === "gateProblem") {
    const mode = session.getState().auth
    if (mode !== "locked" && mode !== "setup") return null
    if (request.kind === "gate") return gatePanel(mode, request.checking)
    const problem = gateProblem(mode, request.lengths, request.same)
    return problem ? { invalid: problem } : "valid"
  }
  if (request.kind === "checkPassword") return checkPassword(request.lengths, request.same)
  if (request.kind === "settings") {
    const state = session.getState()
    const panel = settingsPanel(request.chosen, request.split)
    const size = textSizes[request.size] ?? "default"
    const summaries = settingsSummaries(state, size, pings.get().words.length, request.notifications ? "on" : "off")
    const menu = sections.map((item) => ({ ...item, summary: summaries[item.id] }))
    const example = panel.shown === "chat"
      ? buildRows(statusExample(request.now), null, null, state.preferences.statusMessages).flatMap((row) => {
          switch (row.kind) {
            case "message": return [{ nick: row.message.nick, time: clockTime(row.message.ts), text: row.message.text }]
            case "activity": return [{ nick: "", time: "", text: row.activity.text, folded: row.activity.kind === "group" }]
            case "day": case "unread": return []
          }
        })
      : []
    const account = panel.shown === "account" ? accountPanel(state.username) : null
    const alerts = panel.shown === "notifications"
      ? { ...pingPanel(pings.get(), state.networks, state.buffers), device: deviceAlert(request.notifications, request.requesting) }
      : null
    const exceptions = panel.shown === "chat" ? previewExceptions(state.preferences.neverPreview, state.buffers, state.networks) : []
    return { ...panel, menu, textSetting, account, alerts, example, exceptions, problem: state.preferencesProblem }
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
    }
  }
  if (request.kind === "appendMention") return appendMention(request.text, request.nick)
  if (request.kind === "soju") {
    return request.networks === null
      ? sojuLogin(request.working)
      : sojuPicker(request.networks, request.username, new Set(request.skipped), request.working)
  }
  if (request.kind === "trackers") {
    const picker = trackerPicker(request.trackers, request.open, request.query)
    return { ...picker, choices: picker.choices.map(({ index }) => index) }
  }
  if (request.kind === "initialSetup") return networkSetup.initial(request.preset)
  if (request.kind === "setup") return networkSetup.panel(request.draft, request.saving, () => request.checked)
  if (request.kind === "whole") return networkSetup.startWhole(request.draft, request.key)
  const { active, timelines, buffers, networks, preferences } = session.getState()
  if (request.kind === "networkMenu") {
    const { following, quiet } = sidebarFor(networks, buffers, active, preferences.gatherMuted)
    const section = [...following, ...quiet].find((entry) => entry.network.id === request.id)
    return section ? networkMenu(section, request.folded) : []
  }
  if (request.kind === "order") return networkOrder(networks, preferences.gatherMuted, request.id, request.over)
  if (request.kind === "searchPanel") {
    const room = buffers.find((entry) => entry.id === active)
    const plan = searchPlan(request.text, room?.id ?? null, request.place)
    const name = room ? placeName(room, networks) : ""
    return { where: plan.where, ...searchPanel(plan, name, room?.kind === "channel", mentionCount(buffers), request.status) }
  }
  if (request.kind === "search") return searchPlan(request.text, active, request.place, request.move)
  if (request.kind === "site") {
    const change = request.hide ? withSite : withoutSite
    return { neverPreview: change(preferences.neverPreview, request.site) }
  }
  if (request.kind === "channelPanel") return channel?.room === request.id ? channel.panel(request.drafts) : null
  if (request.kind === "roomMenu") {
    const room = buffers.find((entry) => entry.id === request.id)
    const network = networks.find((entry) => entry.id === room?.network)
    return room && network ? roomMenu(room, network, preferences) : null
  }
  if (request.kind === "previewOptions") {
    const chat = buffers.find((entry) => entry.id === request.id)
    return chat ? previewOptions(preferences, chat, request.site) : null
  }
  const room = buffers.find((b) => b.id === active)
  if (request.kind === "jump") {
    const channel = room?.kind === "channel" && !room.closed
    return paletteGroups(commandScore, buffers, networks, active, request.query, channel, request.docking)
  }
  if (!room) return null
  if (request.kind === "draftReply") {
    const timeline = timelines.get(room.id)
    const message = timeline && messagesOf(timeline).find((entry) => entry.id === request.id)
    return message ? draftReply(message) : null
  }
  if (request.kind === "composer") {
    const network = networks.find((entry) => entry.id === room.network) ?? null
    const panel = composerPanel(room, network, request.text, commands.has(room.id))
    const error = refusal?.room === room.id && (panel.kind !== "write" || refusal.text === request.text) ? refusal.reason : null
    return { ...panel, error, reply: request.replying ? replyBar : null }
  }
  if (request.kind === "people" || request.kind === "moderation") {
    if (request.kind === "moderation" && (request.room !== room.id || roster?.room !== room.id || room.closed)) return request.draft ? null : []
    if (roster?.room !== room.id) return { rows: [], summary: "", searchable: false, empty: "" }
    const me = networks.find((n) => n.id === room.network)?.nick ?? ""
    return request.kind === "people" ? groupPeople(roster.list, me, request.filter, room.name) : moderation(roster.list, me, room.name, request.nick, request.draft)
  }
  const speakers = recentSpeakers(timelines.get(room.id) ?? null)
  const members = roster?.room === room.id ? roster.list.members : undefined
  if (request.kind === "reply") return replyTarget(speakers, request.current, request.direction)?.id ?? null
  const { text, caret } = request
  const mention = room.kind === "server" ? null : mentionAt(text, caret)
  if (request.kind === "complete") {
    const next = mention && request.nick
      ? insertMention(text, mention, request.nick)
      : completeNick(text, caret, completionNames(speakers, members), request.previous)
    return next && { text: next.text, before: next.text.slice(0, next.caret), cycle: "stem" in next ? next : null }
  }
  if (!mention || mention.start === request.dismissed) return null
  const self = networks.find((n) => n.id === room.network)?.nick ?? ""
  const panel = mentionPanel(room, mention, members, speakers.map((m) => m.nick), self, request.loading)
  if (!panel) return null
  const selected = activeMention(panel, request.point)
  return request.key === null ? { ...panel, active: selected < 0 ? null : selected } : steerMention(panel, selected, request.key, request.plain)
}

export function query(raw: string) {
  return JSON.stringify(answer(JSON.parse(raw) as QueryInput))
}
