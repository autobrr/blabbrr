import { describe, expect, it } from "vitest"

import { defaultPreferences, type Buffer, type Member, type MemberList, type Message, type NetworkStatus, type Page, type PageCursor, type Attachment, type Preferences, type PreferencesChange, type PreviewChoice, type SendResult, type Snapshot, type Uploaded } from "@/protocol"

import { messagesOf } from "../timeline"
import { ApiError, createApi, type SendBody, type StreamEvent, type StreamHandlers, type Support } from "../transport"
import { createSession, type Session, type SessionOptions } from "./session"

function message(id: number, extra: Partial<Message> = {}): Message {
  return { id, buffer: 1, ts: id * 1000, kind: "message", nick: "zeph", text: `line ${id}`, self: false, highlight: false, ...extra }
}

function buffer(id: number, extra: Partial<Buffer> = {}): Buffer {
  return { id, network: 1, name: `#room${id}`, kind: "channel", muted: false, closed: false, readUpTo: 0, newest: 0, unread: 0, mentions: 0, ...extra }
}

const uploadLimit = 2 << 20
const hosting = { status: "enabled", limit: uploadLimit, readBase: "chat" } as const

const network: NetworkStatus = { id: 1, name: "Simnet", phase: "ready", nick: "silt", muted: false, revision: 5 }

type Deferred<T> = { resolve(value: T): void; reject(error: unknown): void }

type Rig = {
  session: Session
  emit: (event: StreamEvent) => void
  link: (status: "connecting" | "live" | "reconnecting") => void
  sends: Array<{ buffer: number; body: SendBody } & Deferred<SendResult>>
  reads: Array<{ buffer: number; upTo: number }>
  adds: Array<Deferred<NetworkStatus>>
  mutes: Array<{ target: string; muted: boolean } & Deferred<unknown>>
  choices: Array<{ buffer: number; choice: PreviewChoice } & Deferred<unknown>>
  orders: Array<{ order: readonly number[] } & Deferred<number[]>>
  settings: Array<{ change: PreferencesChange } & Deferred<Preferences>>
  uploads: Array<{ file: Attachment; destination?: string; aborted: boolean } & Deferred<Uploaded>>
  timers: Array<{ run(): void; delayMs: number; cancelled: boolean }>
  probes: { count: number }
  hold: () => Promise<unknown> | undefined
  log: Message[]
  flush: () => Promise<void>
  runTimers: () => void
}

function rig(log: Message[] = [], accounts: Partial<SessionOptions["api"]> = {}, now = () => 42, prepare?: SessionOptions["prepareUpload"], device: SessionOptions["uploadDevice"] = { site: "https://chat.example/", approval: () => true }, image?: SessionOptions["image"], build?: SessionOptions["build"], last: Pick<SessionOptions, "preferred" | "signedIn"> = {}): Rig {
  let handlers: StreamHandlers | null = null
  const sends: Rig["sends"] = []
  const reads: Rig["reads"] = []
  const adds: Rig["adds"] = []
  const mutes: Rig["mutes"] = []
  const choices: Rig["choices"] = []
  const orders: Rig["orders"] = []
  const settings: Rig["settings"] = []
  const uploads: Rig["uploads"] = []
  const timers: Rig["timers"] = []
  const probes = { count: 0 }
  const page = (cursorBuffer: number): Page => ({
    messages: log.filter((entry) => entry.buffer === cursorBuffer).slice(-100),
    hasOlder: false,
    hasNewer: false,
    head: log.at(-1)?.id ?? 0,
  })
  const api: SessionOptions["api"] = {
    me: () => Promise.resolve({ username: "silt", uploadLimit, localHosting: hosting }),
    setupState: () => Promise.resolve({ setupRequired: false }),
    serverVersion: () => Promise.reject(new Error("Unexpected version check")),
    support: createApi().support,
    awaitSupport: () => {},
    setUp: (credentials) => Promise.resolve({ username: credentials.username, uploadLimit }),
    signIn: (signIn) => Promise.resolve({ username: "username" in signIn ? signIn.username : "silt", uploadLimit, localHosting: hosting }),
    signOut: () => Promise.resolve(undefined),
    closeChats: () => Promise.reject(new Error("Unexpected close")),
    changePassword: () => Promise.resolve({ username: "silt", uploadLimit }),
    members: () => Promise.resolve({ members: [], may: [], byAccount: { ban: undefined, quiet: undefined } }),
    page: (target) => Promise.resolve(page(target)),
    reportActivity: () => Promise.resolve(),
    checkOperatorTransport: () => undefined,
    signInOperator: () => Promise.resolve(undefined),
    send: (target, body) => new Promise<SendResult>((resolve, reject) => sends.push({ buffer: target, body, resolve, reject })),
    orderBuffers: () => Promise.resolve(),
    moveConversation: () => Promise.resolve(),
    pinConversation: () => Promise.resolve(),
    resetConversations: () => Promise.resolve(),
    bookmark: () => Promise.resolve(),
    markMentionsRead: () => Promise.reject(new Error("Unexpected mention read")),
    readMentions: () => Promise.reject(new Error("Unexpected mention read")),
    markUnread: (buffer, from) => Promise.resolve({ buffer, readUpTo: from - 1, readVersion: 1, unread: 2, mentions: 1 }),
    markRead: (target, upTo) => {
      reads.push({ buffer: target, upTo })
      return Promise.resolve({ buffer: target, readUpTo: upTo, unread: 0, mentions: 0 })
    },
    addNetwork: () => new Promise<NetworkStatus>((resolve, reject) => adds.push({ resolve, reject })),
    muteFor: (target, minutes) => Promise.resolve(buffer(target, { muted: true, mutedUntil: now() + minutes * 60_000 })),
    muteBuffer: (target, muted) => new Promise((resolve, reject) => mutes.push({ target: `buffer ${target}`, muted, resolve: () => resolve(buffer(target, { muted })), reject })),
    excludeMentions: (target, excluded) => Promise.resolve(buffer(target, { mentionsExcluded: excluded })),
    choosePreviews: (target, choice) => new Promise((resolve, reject) => choices.push({ buffer: target, choice, resolve: () => resolve(buffer(target, { previews: choice })), reject })),
    muteNetwork: (target, muted) =>
      new Promise((resolve, reject) => mutes.push({ target: `network ${target}`, muted, resolve: () => resolve({ network: { ...network, muted }, buffers: [] }), reject })),
    editNetwork: (target, edit) => Promise.resolve({ ...network, id: target, nick: edit.nick, phase: "connecting", revision: network.revision + 1 }),
    setConnected: (target, connected) => Promise.resolve({ ...network, id: target, phase: connected ? "connecting" : "stopped", revision: network.revision + 1 }),
    orderNetworks: (order) => new Promise<number[]>((resolve, reject) => orders.push({ order, resolve, reject })),
    removeNetwork: () => Promise.resolve(undefined),
    deleteConversation: () => Promise.resolve(undefined),
    setRelay: () => Promise.resolve(undefined),
    moderate: () => Promise.resolve({ confirmed: true }),
    moveSoju: (move) => Promise.resolve({ ...network, id: move.target || 100, nick: move.nick }),
    importSoju: (_login, names) => Promise.resolve(names.map((name, index) => ({ ...network, id: 100 + index, name, phase: "connecting" as const }))),
    bringOldMessages: (network) => Promise.resolve({ network, state: "waiting", chats: 0, chatsFetched: 0, fetched: 0, added: 0, present: 0 }),
    startMove: ({ network }) => Promise.resolve({ network, state: "waiting", channels: [] }),
    moveFromSoju: (_login, networks) => Promise.resolve(networks.map(({ network }, index) => ({ network: network || 100 + index, state: "waiting" as const, channels: [] }))),
    confirmRetention: () => Promise.reject(new Error("No retention preview")),
    confirmCleanup: () => Promise.reject(new Error("No cleanup preview")),
    saveLogging: () => Promise.reject(new Error("No logging choices")),
    setChannelType: () => Promise.reject(new Error("No channel selected")),
    saveDestination: () => Promise.reject(Error("No destination")),
    setUploadDefault: () => Promise.resolve(undefined),
    removeDestination: () => Promise.resolve(undefined),
    saveMentionWords: (words) => Promise.resolve([...words]),
    preferences: () => Promise.reject(new Error("Unexpected preference read")),
    shareAppearance: () => Promise.reject(new Error("Unexpected shared appearance")),
    changeAppearance: () => Promise.reject(new Error("Unexpected appearance edit")),
    changePreferences: (change) => new Promise<Preferences>((resolve, reject) => settings.push({ change, resolve, reject })),
    upload: (file, onCancel, _hosting, external) => new Promise<Uploaded>((resolve, reject) => {
      const transfer = { file, destination: external?.destination.version.id, resolve, reject, aborted: false }
      onCancel?.(() => { transfer.aborted = true })
      uploads.push(transfer)
    }),
    ...accounts,
  }
  let tags = 0
  const session = createSession({
    api, prepareUpload: prepare, uploadDevice: device, image, build, ...last,
    openStream: (given) => {
      handlers = given
      return {
        close: () => {
          handlers = null
        },
        probe: () => {
          probes.count++
        },
      }
    },
    newTag: () => `tag-${++tags}`,
    now,
    later: (run, delayMs) => {
      const timer = { run, delayMs, cancelled: false }
      timers.push(timer)
      return () => {
        timer.cancelled = true
      }
    },
  })
  const flush = async () => {
    for (let turn = 0; turn < 10; turn++) {
      await Promise.resolve()
    }
  }
  return {
    session,
    emit: (event) => handlers?.onEvent(event),
    link: (status) => handlers?.onStatus(status),
    sends,
    reads,
    adds,
    mutes,
    choices,
    orders,
    settings,
    uploads,
    timers,
    probes,
    hold: () => handlers?.hold?.(),
    log,
    flush,
    runTimers: () => {
      for (const timer of timers.splice(0)) {
        if (!timer.cancelled) {
          timer.run()
        }
      }
    },
  }
}

async function started(log: Message[], snapshot: Partial<Snapshot> = {}, api: Partial<SessionOptions["api"]> = {}): Promise<Rig> {
  const built = rig(log, api)
  built.session.start()
  await built.flush()
  built.link("live")
  built.emit({
    type: "snapshot",
    resumed: false,
    snapshot: { networks: [network], buffers: [buffer(1), buffer(2)], head: log.at(-1)?.id ?? 0, preferences: defaultPreferences, ...snapshot },
  })
  await built.flush()
  return built
}

function reconnect(built: Rig) {
  built.link("reconnecting")
  built.link("live")
  built.emit({
    type: "snapshot",
    resumed: true,
    snapshot: { networks: [network], buffers: [buffer(1), buffer(2)], head: built.log.at(-1)?.id ?? 0, preferences: defaultPreferences },
  })
}

function shown(built: Pick<Rig, "session">, target = 1): number[] {
  const timeline = built.session.getState().timelines.get(target)
  return timeline === undefined ? [] : messagesOf(timeline).map((entry) => entry.id)
}

describe("notification taps", () => {
  it.each(["open", "missing", "dismissed", "signed out"] as const)("reports a late failure only for a form a tap dismissed (%s)", async status => {
    const { session } = await started([message(1)])
    const reply = Promise.withResolvers<never>()
    const submitted = session.submitForm(reply.promise)
    if (status !== "open") {
      session.queueNotification(status === "missing" ? 9 : 1, 1)
      expect(session.followNotification()).toBe(status !== "missing")
    }
    if (status === "signed out") {
      await session.signOut()
      await session.signIn({ username: "reed", password: "example", rememberMe: false })
    }
    reply.reject(new Error("Network changed"))
    await expect(submitted).rejects.toThrow("Network changed")
    expect(session.getState().notice).toBe(status === "dismissed" ? "Network changed" : null)
  })

  it("keeps the active room unread when focus returns before the notification handler", async () => {
    const built = await started([])
    const { session } = built
    session.attend(false)
    built.emit({ type: "message", message: message(5) })
    built.emit({ type: "message", message: message(6) })
    session.queueNotification(1, 5)
    session.attend(true)
    expect(session.followNotification()).toBe(true)
    built.runTimers()
    expect(built.reads).toEqual([])
    expect(session.getState().buffers[0]).toMatchObject({ readUpTo: 0, unread: 2 })
    session.landed(1, session.getState().timelines.get(1)!.target!)
    session.follow(1, true)
    built.runTimers()
    expect(built.reads).toEqual([{ buffer: 1, upTo: 6 }])
  })

  it("leaves later messages unread when the tapped conversation is preloaded", async () => {
    const built = await started([message(5, { buffer: 2 }), message(6, { buffer: 2 })], {
      buffers: [buffer(1), buffer(2, { readUpTo: 4, newest: 6, unread: 2 })],
    })
    const { session } = built
    session.attend(true)
    session.warm(2)
    await built.flush()
    expect(shown(built, 2)).toEqual([5, 6])
    session.queueNotification(2, 5)
    expect(session.followNotification()).toBe(true)
    session.attend(true)
    built.runTimers()
    expect(built.reads).toEqual([])
    expect(session.getState().buffers.find(entry => entry.id === 2)).toMatchObject({ readUpTo: 4, unread: 2 })
    session.landed(2, session.getState().timelines.get(2)!.target!)
    session.follow(2, true)
    built.runTimers()
    expect(built.reads).toEqual([{ buffer: 2, upTo: 6 }])
  })

  it("keeps the tapped message through a reset while its history is loading", async () => {
    const { session, emit, link, flush } = await started([message(5, { buffer: 2 }), message(3000)])
    link("reconnecting")
    session.queueNotification(2, 5)
    expect(session.followNotification()).toBe(true)
    session.follow(2, true)
    link("live")
    emit({ type: "reset", head: 3000 })
    await flush()
    expect(session.getState().active).toBe(2)
    expect(session.getState().timelines.get(2)?.target?.row).toBe(5)
    expect(session.followNotification()).toBe(false)
  })

  it("clears the tap only when the matching timeline has shown it", async () => {
    const { session, flush } = await started([message(5, { buffer: 2 }), message(3000)])
    session.queueNotification(2, 5)
    expect(session.followNotification()).toBe(true)
    await flush()
    const first = session.getState().timelines.get(2)!.target!
    expect(first.row).toBe(5)
    session.queueNotification(2, 5)
    expect(session.followNotification()).toBe(true)
    const second = session.getState().timelines.get(2)!.target!
    expect(second).not.toBe(first)
    session.landed(2, first)
    session.landed(1, second)
    expect(session.getState().notification).toMatchObject({ buffer: 2, message: 5 })
    session.landed(2, second)
    expect(session.getState().notification).toBeNull()
  })

  it.each(["open", "jump", "latest", "send", "sign out"] as const)("drops the in-progress tap on %s", async action => {
    const { session, flush } = await started([message(5, { buffer: 2 }), message(3000)])
    session.queueNotification(2, 5)
    expect(session.followNotification()).toBe(true)
    expect(session.getState().notification).toMatchObject({ buffer: 2, message: 5 })
    if (action === "open") session.open(1)
    if (action === "jump") session.jump(2, 4)
    if (action === "latest") session.latest(2)
    if (action === "send") session.send(2, { text: "hello", quote: "auto" })
    if (action === "sign out") await session.signOut()
    await flush()
    expect(session.getState().notification).toBeNull()
  })

  it("resumes reading only after cancelling the notification jump on the current page", async () => {
    const built = await started([message(100)])
    const { session } = built
    session.attend(true)
    session.queueNotification(1, 5)
    expect(session.followNotification()).toBe(true)
    session.cancelJump(2, 5)
    session.cancelJump(1, 6)
    expect(session.getState().notification).toMatchObject({ buffer: 1, message: 5, opening: true })
    session.cancelJump(1, 5)
    expect(session.getState().notification).toBeNull()
    session.follow(1, true)
    await built.flush()
    built.emit({ type: "message", message: message(101) })
    built.runTimers()
    expect(built.reads).toContainEqual({ buffer: 1, upTo: 101 })
    expect(shown(built, 1)).toEqual([100, 101])
  })

  it("keeps the notification for a jump with no loaded page or with a newer tap", async () => {
    const { session } = await started([message(100)])
    session.queueNotification(2, 5)
    expect(session.followNotification()).toBe(true)
    session.cancelJump(2, 5)
    expect(session.getState().notification).toMatchObject({ buffer: 2, message: 5, opening: true })
    session.jump(1, 5)
    session.queueNotification(1, 5)
    session.cancelJump(1, 5)
    expect(session.getState().notification).toEqual({ buffer: 1, message: 5 })
  })

  it("resumes reading after a send supersedes a pending notification", async () => {
    const built = await started([message(5, { buffer: 2 }), message(3000)])
    const { session } = built
    session.attend(true)
    session.queueNotification(2, 5)
    expect(session.followNotification()).toBe(true)
    expect(session.getState().timelines.get(2)?.load.kind).toBe("around")
    session.send(2, { text: "hello", quote: "auto" })
    await built.flush()
    built.emit({ type: "message", message: message(3001, { buffer: 2 }) })
    built.runTimers()
    expect(built.reads).toContainEqual({ buffer: 2, upTo: 3001 })
    expect(session.getState().timelines.get(2)?.target?.row).toBe("latest")
  })

  it("keeps the active jump when sending in another room", async () => {
    const { session, flush } = await started([message(5, { buffer: 2 }), message(3000)])
    session.queueNotification(2, 5)
    expect(session.followNotification()).toBe(true)
    session.send(1, { text: "hello", quote: "auto" })
    await flush()
    expect(session.getState().notification).toMatchObject({ buffer: 2, message: 5 })
    expect(session.getState().timelines.get(2)?.target?.row).toBe(5)
  })

  it.each(["timeout", "rejected"] as const)("keeps a failed history jump for reload only if it can be retried (%s)", async failure => {
    const { session, emit, link, flush } = rig([], {
      page: (_, cursor) => "around" in cursor
        ? Promise.reject(new ApiError(failure, "History failed"))
        : Promise.resolve({ messages: [], hasOlder: false, hasNewer: false, head: 5 }),
    })
    session.start()
    await flush()
    link("live")
    emit({
      type: "snapshot", resumed: false,
      snapshot: { networks: [network], buffers: [buffer(1)], head: 5, preferences: defaultPreferences },
    })
    await flush()
    session.queueNotification(1, 5)
    expect(session.followNotification()).toBe(true)
    await flush()
    expect(session.getState().timelines.get(1)?.status).toBe("failed")
    expect(session.getState().notification?.message).toBe(failure === "timeout" ? 5 : undefined)
  })

  it("uses only the latest tap once after the room list catches up", async () => {
    const { session, emit, link, log } = await started([message(1)])
    link("reconnecting")
    log.push(message(5, { buffer: 3 }))
    session.queueNotification(2, 1)
    session.queueNotification(3, 5)
    expect(session.getState().notification).toEqual({ buffer: 3, message: 5 })
    expect(session.followNotification()).toBe(false)
    link("live")
    expect(session.followNotification()).toBe(false)
    expect(session.getState().active).toBe(1)
    emit({
      type: "snapshot", resumed: true,
      snapshot: { networks: [network], buffers: [buffer(1), buffer(2), buffer(3, { kind: "query" })], head: 5, preferences: defaultPreferences },
    })
    expect(session.followNotification()).toBe(true)
    expect(session.getState().active).toBe(3)
    expect(session.getState().notification).toMatchObject({ buffer: 3, message: 5 })
    expect(session.followNotification()).toBe(false)
    session.open(1)
    expect(session.getState().notification).toBeNull()
    expect(session.followNotification()).toBe(false)
    expect(session.getState().active).toBe(1)
  })

  it("drops taps for a missing room once the stream has reached that message", async () => {
    const { session, emit } = await started([message(5)])
    session.queueNotification(3, 5)
    expect(session.followNotification()).toBe(false)
    expect(session.getState().notification).toBeNull()
    emit({ type: "buffer", buffer: buffer(3) })
    expect(session.followNotification()).toBe(false)
    expect(session.getState().active).toBe(1)
  })

  it("does not carry taps across sign-out or take them while signed out", async () => {
    const { session, emit, link } = await started([message(1), message(2, { buffer: 2 })])
    session.queueNotification(2, 1)
    await session.signOut()
    session.queueNotification(2, 2)
    expect(session.getState().notification).toBeNull()
    await session.signIn({ username: "reed", password: "example", rememberMe: false })
    link("live")
    emit({
      type: "snapshot", resumed: false,
      snapshot: { networks: [network], buffers: [buffer(1), buffer(2)], head: 2, preferences: defaultPreferences },
    })
    expect(session.followNotification()).toBe(false)
    expect(session.getState().active).toBe(1)
  })
})

describe("visited conversations", () => {
  const rooms = { buffers: [buffer(1), buffer(2), buffer(3), buffer(4)] }

  it("steps back and forward through opened rooms and drops the way forward at a new room", async () => {
    const { session } = await started([], rooms)
    const active = () => session.getState().active
    expect(session.travel(true)).toBe(false)
    expect(session.travel(false)).toBe(false)
    session.open(2)
    session.open(2)
    session.jump(3, 7)
    expect([session.travel(true), active()]).toEqual([true, 2])
    expect([session.travel(true), active()]).toEqual([true, 1])
    expect([session.travel(true), active()]).toEqual([false, 1])
    expect([session.travel(false), active()]).toEqual([true, 2])
    session.open(4)
    expect([session.travel(false), active()]).toEqual([false, 4])
    expect([session.travel(true), active()]).toEqual([true, 2])
    expect([session.travel(false), active()]).toEqual([true, 4])
  })

  it("passes over closed rooms, removed rooms and repeats of the open room", async () => {
    const { session, emit } = await started([], { buffers: [...rooms.buffers, buffer(5, { network: 2 })], networks: [network, { ...network, id: 2 }] })
    for (const room of [2, 5, 3, 2, 4]) session.open(room)
    emit({ type: "buffer", buffer: buffer(3, { closed: true }) })
    emit({ type: "networkRemoved", network: 2 })
    session.open(2)
    expect([session.travel(true), session.getState().active]).toEqual([true, 4])
    expect([session.travel(true), session.getState().active]).toEqual([true, 2])
    expect([session.travel(true), session.getState().active]).toEqual([true, 1])
    expect(session.travel(true)).toBe(false)
    emit({ type: "buffer", buffer: buffer(3) })
    expect([session.travel(false), session.getState().active]).toEqual([true, 2])
    expect([session.travel(false), session.getState().active]).toEqual([true, 3])
  })

  it("reports a way back or forward only past a room it can open", async () => {
    const { session, emit } = await started([], rooms)
    const ways = () => [session.canTravel(true), session.canTravel(false)]
    expect(ways()).toEqual([false, false])
    session.open(2)
    expect(ways()).toEqual([true, false])
    emit({ type: "buffer", buffer: buffer(1, { closed: true }) })
    expect(ways()).toEqual([false, false])
    emit({ type: "buffer", buffer: buffer(1) })
    session.open(3)
    session.travel(true)
    expect(ways()).toEqual([true, true])
    emit({ type: "buffer", buffer: buffer(3, { closed: true }) })
    expect(ways()).toEqual([true, false])
    emit({ type: "buffer", buffer: buffer(3) })
    session.travel(false)
    session.open(2)
    emit({ type: "buffer", buffer: buffer(3, { closed: true }) })
    emit({ type: "buffer", buffer: buffer(1, { closed: true }) })
    expect(ways()).toEqual([false, false])
    expect(session.travel(true)).toBe(false)
    expect(session.getState().active).toBe(2)
  })

  it("forgets the trail on sign-out", async () => {
    const { session, emit, link } = await started([], rooms)
    session.open(2)
    await session.signOut()
    expect(session.canTravel(true)).toBe(false)
    expect(session.travel(true)).toBe(false)
    await session.signIn({ username: "silt", password: "example", rememberMe: false })
    link("live")
    emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: rooms.buffers, head: 0, preferences: defaultPreferences } })
    session.open(2)
    expect([session.travel(true), session.getState().active]).toEqual([true, 1])
    expect(session.travel(true)).toBe(false)
  })

  it("marks the room it returns to as read", async () => {
    const built = await started([message(1), message(2, { buffer: 2 })], { buffers: [buffer(1), buffer(2)] })
    const { session, emit } = built
    session.open(2)
    await built.flush()
    emit({ type: "message", message: message(3) })
    emit({ type: "buffer", buffer: buffer(1, { unread: 1, newest: 3 }) })
    built.reads.length = 0
    session.travel(true)
    await built.flush()
    built.runTimers()
    await built.flush()
    expect(built.reads).toContainEqual({ buffer: 1, upTo: 3 })
  })

  it("remembers only the latest rooms", async () => {
    const { session } = await started([], rooms)
    for (let visit = 0; visit < 120; visit++) session.open(2 + (visit % 3))
    let steps = 0
    while (session.travel(true)) steps++
    expect(steps).toBe(49)
  })
})

describe("channel members", () => {
  const roster = (nick: string): MemberList => ({ members: [{ nick }], may: [], byAccount: { ban: undefined, quiet: undefined } })

  async function watching(confirmed = true, page?: SessionOptions["api"]["page"]) {
    const reads: Array<Deferred<MemberList> & { id: number }> = []
    const built = rig([], {
      ...(page && { page }),
      members: (id) => new Promise<MemberList>((resolve, reject) => reads.push({ id, resolve, reject })),
      moderate: () => Promise.resolve({ confirmed }),
    })
    built.session.start()
    await built.flush()
    built.emit({
      type: "snapshot",
      resumed: false,
      snapshot: { networks: [network], buffers: [buffer(1), buffer(2), buffer(3, { kind: "query" })], head: 0, preferences: defaultPreferences },
    })
    return { ...built, reads, current: () => built.session.getState().roster }
  }

  it("follows people who come and go without reading the list again", async () => {
    const { session, emit, reads, flush, current, runTimers } = await watching()
    const listed: MemberList = { ...roster("ash"), members: [{ nick: "ash", role: "op", host: "tree" }, { nick: "fern" }], may: ["kick"] }
    reads[0]?.resolve(listed)
    await flush()
    emit({ type: "members", buffer: 1, added: "Birch", member: { nick: "Birch", host: "bark", account: "birch" } })
    expect(current().data?.members).toHaveLength(3)
    emit({ type: "members", buffer: 1, removed: "Fern" })
    emit({ type: "members", buffer: 1, removed: "ash", added: "Ash_", member: { nick: "Ash_", role: "op", host: "tree" } })
    runTimers()
    const present = [{ nick: "Ash_", role: "op", host: "tree" }, { nick: "Birch", host: "bark", account: "birch" }]
    expect(current()).toMatchObject({ state: "ready", data: { members: present, may: ["kick"] } })
    expect(current().names?.get("birch")).toBe("Birch")
    expect(current().names?.get("fern")).toBeUndefined()
    session.open(2)
    emit({ type: "members", buffer: 1, removed: "Birch" })
    session.open(1)
    expect(current().data?.members).toEqual([{ nick: "Ash_", role: "op", host: "tree" }])
    runTimers()
    await flush()
    expect(reads.map((read) => read.id)).toEqual([1, 2])
  })

  it("keeps the order of a fresh list when people join and change nick", async () => {
    const { emit, reads, flush, current, runTimers } = await watching()
    const nicks = () => current().data?.members.map(({ nick }) => nick)
    reads[0]?.resolve({ ...roster(""), members: [{ nick: "alto", role: "voice" }, { nick: "alex" }, { nick: "zed" }] })
    await flush()
    emit({ type: "members", buffer: 1, added: "alan", member: { nick: "alan" } })
    expect(nicks()).toEqual(["alto", "alan", "alex", "zed"])
    emit({ type: "members", buffer: 1, added: "Alvin", member: { nick: "Alvin", role: "op" } })
    emit({ type: "members", buffer: 1, removed: "alto", added: "Alba", member: { nick: "Alba", role: "voice" } })
    emit({ type: "members", buffer: 1, removed: "alan", added: "Zoe", member: { nick: "Zoe" } })
    runTimers()
    expect(nicks()).toEqual(["Alvin", "Alba", "alex", "zed", "Zoe"])
    expect(reads).toHaveLength(1)
  })

  it("rebuilds the list once a second while half of a large channel splits off and returns", async () => {
    const { session, emit, reads, flush, current, runTimers } = await watching()
    const everyone: Member[] = Array.from({ length: 3000 }, (_, n) => ({ nick: `Guest${String(n).padStart(4, "0")}`, host: `host${n}`, ...(n < 30 && { role: "voice" as const }) }))
    const leavers = everyone.filter((_, n) => n % 2 === 0)
    for (const read of [1, 2]) {
      session.open(read)
      reads[read - 1]?.resolve({ ...roster(""), members: everyone })
      await flush()
    }
    session.open(1)
    const lists = new Set([current().data])
    const both = (change: object) => {
      for (const buffer of [1, 2]) emit({ type: "members", buffer, ...change })
      lists.add(current().data)
    }
    for (const { nick } of leavers) both({ removed: nick })
    expect(lists.size).toBe(2)
    expect(current().names?.get("guest1498")).toBeUndefined()
    runTimers()
    expect(current().data?.members).toEqual(everyone.filter((_, n) => n % 2 === 1))
    for (const member of leavers.toReversed()) both({ added: member.nick, member })
    expect(lists.size).toBe(3)
    expect(current().names?.get("guest1498")).toBe("Guest1498")
    runTimers()
    for (const room of [1, 2]) {
      session.open(room)
      expect(current().data?.members).toEqual(everyone)
    }
    expect(reads.map((read) => read.id)).toEqual([1, 2])
  })

  it("loads the list when someone’s role changes among people who come and go", async () => {
    const { emit, reads, flush, current, runTimers } = await watching()
    reads[0]?.resolve(roster("ash"))
    await flush()
    emit({ type: "members", buffer: 1, added: "Birch", member: { nick: "Birch" } })
    emit({ type: "members", buffer: 1, added: "Fern", member: { nick: "Fern" } })
    emit({ type: "members", buffer: 1 })
    expect(reads).toHaveLength(1)
    runTimers()
    expect(reads).toHaveLength(2)
    const voiced: MemberList = { ...roster("ash"), members: [{ nick: "ash" }, { nick: "Birch" }, { nick: "Fern", role: "voice" }] }
    reads[1]?.resolve(voiced)
    await flush()
    expect(current().data).toEqual(voiced)
    runTimers()
    expect(reads).toHaveLength(2)
  })

  it.each([
    ["an older server leaves out who joined", { added: "Birch" }],
    ["you are removed", { removed: "silt" }],
    ["someone’s role changes", {}],
  ])("reads the list again when %s", async (_, change) => {
    const { emit, reads, flush } = await watching()
    reads[0]?.resolve(roster("ash"))
    await flush()
    emit({ type: "members", buffer: 1, ...change })
    expect(reads).toHaveLength(2)
  })

  it.each(["reading", "scheduled"])("refreshes a confirmed role immediately while another update is %s", async (phase) => {
    const { session, emit, reads, flush, current, runTimers } = await watching()
    const before: MemberList = { ...roster("ash"), members: [{ nick: "ash", role: "op" }] }
    reads[0]?.resolve(before)
    await flush()
    emit({ type: "members", buffer: 1 })
    if (phase === "scheduled") {
      reads[1]?.resolve(before)
      await flush()
      emit({ type: "members", buffer: 1 })
    }
    expect(reads).toHaveLength(2)
    await session.moderate(1, { kind: "deop", nick: "ash" })
    expect(reads).toHaveLength(3)
    expect(current().data).toEqual(before)
    const voiced: MemberList = { ...before, members: [{ nick: "ash", role: "voice" }] }
    reads[2]?.resolve(voiced)
    await flush()
    reads[1]?.resolve(before)
    await flush()
    runTimers()
    expect(current().data).toEqual(voiced)
    expect(reads).toHaveLength(3)
  })

  it("refreshes a moderated room on return without interrupting the new room", async () => {
    const { session, reads, flush, current } = await watching()
    reads[0]?.resolve(roster("ash"))
    await flush()
    const done = session.moderate(1, { kind: "voice", nick: "ash" })
    session.open(2)
    await done
    reads[1]?.resolve(roster("maple"))
    await flush()
    expect(current().data).toEqual(roster("maple"))
    session.open(1)
    expect(reads.map((read) => read.id)).toEqual([1, 2, 1])
  })

  it.each([
    { confirmed: false, action: { kind: "voice", nick: "ash" } },
    { confirmed: true, action: { kind: "moderated", on: true } },
  ] as const)("keeps the pending read without a confirmed member change ($action.kind)", async ({ confirmed, action }) => {
    const { session, reads, flush, current } = await watching(confirmed)
    await session.moderate(1, action)
    expect(reads).toHaveLength(1)
    reads[0]?.resolve(roster("ash"))
    await flush()
    expect(current().data).toEqual(roster("ash"))
    expect(reads).toHaveLength(2)
  })

  it("coalesces bursts without losing the last change during a read or starving a busy channel", async () => {
    const { emit, reads, flush, current, runTimers } = await watching()
    const burst = () => {
      for (let n = 0; n < 50; n++) emit({ type: "members", buffer: 1 })
    }
    burst()
    expect(reads).toHaveLength(1)
    reads[0]?.resolve(roster("first"))
    await flush()
    expect(current().data).toEqual(roster("first"))
    expect(reads).toHaveLength(2)
    burst()
    reads[1]?.resolve(roster("second"))
    await flush()
    burst()
    expect(reads).toHaveLength(2)
    runTimers()
    expect(reads).toHaveLength(3)
    reads[2]?.resolve(roster("last"))
    await flush()
    runTimers()
    expect(current().data).toEqual(roster("last"))
    expect(reads).toHaveLength(3)
  })

  it("colors a new name during a burst without waiting for or trusting an earlier member request", async () => {
    const { emit, reads, flush, current, runTimers } = await watching()
    const first = roster("Maple")
    reads[0]?.resolve(first)
    await flush()
    emit({ type: "members", buffer: 1 })
    emit({ type: "members", buffer: 1, added: "Fern" })
    expect(current().names?.get("fern")).toBe("Fern")
    expect(current().data).toBe(first)
    reads[1]?.resolve(roster("Maple"))
    await flush()
    expect(current().names?.get("fern")).toBe("Fern")
    emit({ type: "members", buffer: 1, removed: "fErn", added: "Willow" })
    expect(current().names?.get("fern")).toBeUndefined()
    expect(current().names?.get("willow")).toBe("Willow")
    emit({ type: "members", buffer: 1, removed: "Willow" })
    expect(current().names?.get("willow")).toBeUndefined()
    expect(current().names?.get("maple")).toBe("Maple")
    expect(reads).toHaveLength(2)
    runTimers()
    expect(reads).toHaveLength(3)
  })

  it("keeps names with recently opened messages when an older channel is busy", async () => {
    const buffers = Array.from({ length: 21 }, (_, i) => buffer(i + 1))
    const { session, emit, flush } = await started([], { buffers }, {
      members: id => Promise.resolve(roster(`Maple${id}`)),
    })
    for (const id of [...buffers.slice(1, 20).map(room => room.id), 1, 2]) {
      session.open(id)
      await flush()
    }
    emit({ type: "members", buffer: 3, added: "Cedar" })
    session.open(21)
    await flush()
    expect(session.getState().timelines.has(3)).toBe(false)
    session.open(1)
    expect(session.getState().roster.names?.get("maple1")).toBe("Maple1")
  })

  it.each(["preload", "open"])("keeps an inactive channel's rename during a pending %s", async (mode) => {
    const page = Promise.withResolvers<Page>()
    const members = Promise.withResolvers<MemberList>()
    const { session, emit, flush } = await started([], {}, {
      members: id => id === 1 ? Promise.resolve(roster("Maple")) : members.promise,
      page: id => id === 1 ? Promise.resolve({ messages: [], head: 0, hasOlder: false, hasNewer: false }) : page.promise,
    })
    if (mode === "preload") session.warm(2)
    else {
      session.open(2)
      session.open(1)
    }
    emit({ type: "members", buffer: 2, removed: "Maple", added: "Pine" })
    page.resolve({ messages: [message(1, { buffer: 2, text: "Maple, Pine" })], head: 1, hasOlder: false, hasNewer: false, nicks: ["Maple"] })
    await flush()
    expect(session.getState().roster.names?.get("maple")).toBe("Maple")
    session.open(2)
    expect(session.getState().roster.names?.get("maple")).toBeUndefined()
    expect(session.getState().roster.names?.get("pine")).toBe("Pine")
  })

  it.each([128, 129])("keeps live names and messages but limits page hints during %i departures", async (count) => {
    const page = Promise.withResolvers<Page>()
    const built = await watching(true, id => id === 2
      ? page.promise : Promise.resolve({ messages: [], head: 0, hasOlder: false, hasNewer: false }))
    const { session, emit, flush, current } = built
    session.warm(2)
    for (let i = 0; i < count; i++) {
      const name = `Visitor${i}`
      emit({ type: "members", buffer: 2, added: name })
      emit({ type: "members", buffer: 2, removed: name })
    }
    emit({ type: "members", buffer: 2, added: "Pine" })
    page.resolve({ messages: [message(1, { buffer: 2, text: "Maple, Visitor0, Pine" })], head: 1, hasOlder: false, hasNewer: false, nicks: ["Maple", "Visitor0"] })
    await flush()
    session.open(2)
    expect(shown(built, 2)).toEqual([1])
    expect(current().names?.get("maple")).toBe(count === 128 ? "Maple" : undefined)
    expect(current().names?.get("visitor0")).toBeUndefined()
    expect(current().names?.get("pine")).toBe("Pine")
  })

  it("keeps a departure ahead of an old page after the follow-up member read fails", async () => {
    const page = Promise.withResolvers<Page>()
    const { emit, reads, flush, current } = await watching(true, () => page.promise)
    emit({ type: "members", buffer: 1, removed: "Maple" })
    reads[0]?.resolve(roster("Maple"))
    await flush()
    expect(current().names?.get("maple")).toBeUndefined()
    reads[1]?.reject(new Error("offline"))
    await flush()
    expect(current().state).toBe("failed")
    page.resolve({ messages: [message(1, { text: "Maple" })], head: 1, hasOlder: false, hasNewer: false, nicks: ["Maple"] })
    await flush()
    expect(current().names?.get("maple")).toBeUndefined()
  })

  it.each(["buffer", "snapshot"])("rejects names from before a %s closure but accepts a page after rejoining", async (via) => {
    const page = Promise.withResolvers<Page>()
    const older: Page = { messages: [message(1, { text: "Pine" })], head: 2, hasOlder: false, hasNewer: false, nicks: ["Pine"] }
    const built = await watching(true, (id, cursor) => {
      if (id !== 1) return Promise.resolve({ messages: [], head: 0, hasOlder: false, hasNewer: false })
      return "before" in cursor ? Promise.resolve(older) : page.promise
    })
    const { session, emit, flush, current } = built
    emit({ type: "members", buffer: 1, removed: "Maple" })
    session.open(2)
    const closed = buffer(1, { closed: true })
    if (via === "buffer") emit({ type: "buffer", buffer: closed })
    else emit({ type: "snapshot", resumed: true, snapshot: { networks: [network], buffers: [closed, buffer(2)], head: 2, preferences: defaultPreferences } })
    emit({ type: "members", buffer: 1, added: "Beech" })
    emit({ type: "buffer", buffer: buffer(1) })
    emit({ type: "members", buffer: 1, added: "Ash" })
    page.resolve({ messages: [message(2, { text: "Maple" })], head: 2, hasOlder: true, hasNewer: false, nicks: ["Maple"] })
    await flush()
    session.open(1)
    expect(shown(built)).toEqual([2])
    expect(current().names?.get("maple")).toBeUndefined()
    expect(current().names?.get("beech")).toBeUndefined()
    expect(current().names?.get("ash")).toBe("Ash")
    session.pageOnce(1, "older")
    await flush()
    expect(current().names?.get("pine")).toBe("Pine")
  })

  it.each(["resume", "snapshot", "reset"])("drops cached names and rejects an earlier member read on %s", async (via) => {
    const { session, emit, reads, flush, current } = await watching()
    reads[0]?.resolve({ ...roster("Maple"), may: ["kick"] })
    await flush()
    session.open(2)
    if (via === "reset") emit({ type: "reset", head: 0 })
    else emit({ type: "snapshot", resumed: via === "resume", snapshot: { networks: [network], buffers: [buffer(1), buffer(2)], head: 0, preferences: defaultPreferences } })
    reads[1]?.resolve(roster("Willow"))
    await flush()
    expect(current().names?.get("willow")).toBeUndefined()
    reads[2]?.resolve(roster("Pine"))
    await flush()
    expect(current().names?.get("pine")).toBe("Pine")
    emit({ type: "members", buffer: 1, added: "Ash" })
    session.open(1)
    expect(current().names?.get("maple")).toBeUndefined()
    expect(current().names?.get("ash")).toBe("Ash")
    expect(current().data).toBeUndefined()
  })

  it("keeps live joins and parts ahead of names from a delayed history page", async () => {
    const page = Promise.withResolvers<Page>()
    const members = Promise.withResolvers<MemberList>()
    const refreshed = Promise.withResolvers<MemberList>()
    let first = true
    const { session, emit, flush } = await started([], {}, {
      members: () => {
        const request = first ? members : refreshed
        first = false
        return request.promise
      },
      page: () => page.promise,
    })
    emit({ type: "members", buffer: 1, added: "Cedar", removed: "Maple" })
    page.resolve({ messages: [message(1, { text: "Maple, Cedar, Ash" })], head: 1, hasOlder: false, hasNewer: false, nicks: ["Maple", "Ash"] })
    await flush()
    const names = session.getState().roster.names
    expect(names?.get("ash")).toBe("Ash")
    expect(names?.get("maple")).toBeUndefined()
    expect(names?.get("cedar")).toBe("Cedar")
    members.resolve(roster("Maple"))
    await flush()
    expect(session.getState().roster.names?.get("maple")).toBeUndefined()
    refreshed.resolve(roster("Maple"))
    await flush()
    expect(session.getState().roster.names?.get("maple")).toBe("Maple")
  })

  it("uses the matching names from a cold history page on its first render, then follows the member list", async () => {
    const members = Promise.withResolvers<MemberList>()
    const lines = [message(1, { text: "Thanks, maple!" })]
    const { session, flush } = await started(lines, {}, {
      members: () => members.promise,
      page: () => Promise.resolve({ messages: lines, head: 1, hasOlder: false, hasNewer: false, nicks: ["Maple"] }),
    })
    const current = () => session.getState().roster
    expect(current().state).toBe("loading")
    expect(current().names?.get("maple")).toBe("Maple")
    expect(current().data).toBeUndefined()
    members.resolve(roster("Cedar"))
    await flush()
    expect(current().names?.get("maple")).toBeUndefined()
    expect(current().names?.get("cedar")).toBe("Cedar")
  })

  it.each(["before", "after"])("keeps history names when the member request fails %s the page arrives", async order => {
    const page = Promise.withResolvers<Page>()
    const members = Promise.withResolvers<MemberList>()
    const retry = Promise.withResolvers<MemberList>()
    let attempts = 0
    const { session, flush } = await started([], {}, {
      members: () => ++attempts === 1 ? members.promise : retry.promise,
      page: () => page.promise,
    })
    if (order === "before") members.reject(new Error("offline"))
    await flush()
    page.resolve({ messages: [message(1, { text: "Maple" })], head: 1, hasOlder: false, hasNewer: false, nicks: ["Maple"] })
    await flush()
    if (order === "after") members.reject(new Error("offline"))
    await flush()
    const current = () => session.getState().roster
    expect(current().state).toBe("failed")
    expect(current().names?.get("maple")).toBe("Maple")
    session.retryMembers()
    expect(current().state).toBe("loading")
    expect(current().data).toBeUndefined()
    expect(current().names?.get("maple")).toBe("Maple")
    retry.resolve(roster("Cedar"))
    await flush()
    expect(current().names?.get("maple")).toBeUndefined()
    expect(current().names?.get("cedar")).toBe("Cedar")
  })

  it("keeps inline names without reusing the People list or permissions when reopening a changed channel", async () => {
    const { emit, reads, flush, current, session } = await watching()
    reads[0]?.resolve({ ...roster("Maple"), may: ["kick"] })
    await flush()
    session.open(2)
    reads[1]?.resolve(roster("Birch"))
    await flush()
    emit({ type: "members", buffer: 1 })
    session.open(1)
    expect(current().state).toBe("loading")
    expect(current().data).toBeUndefined()
    expect(current().names?.get("maple")).toBe("Maple")
    expect(current().names?.get("birch")).toBeUndefined()
    reads[2]?.resolve(roster("Willow"))
    await flush()
    expect(current().names?.get("maple")).toBeUndefined()
    expect(current().names?.get("willow")).toBe("Willow")
  })

  it("drops the previous full list when a refresh fails", async () => {
    const { emit, reads, flush, current, session } = await watching()
    reads[0]?.resolve({ ...roster("Maple"), may: ["kick"] })
    await flush()
    session.open(2)
    emit({ type: "members", buffer: 1 })
    session.open(1)
    expect(current().names?.get("maple")).toBe("Maple")
    reads[2]?.reject(new Error("offline"))
    await flush()
    expect(current().state).toBe("failed")
    expect(current().names?.get("maple")).toBeUndefined()
    expect(current().data).toBeUndefined()
    session.retryMembers()
    expect(current().names?.get("maple")).toBeUndefined()
  })

  it("forgets the display names and permissions of a channel closed while another is open", async () => {
    const { emit, reads, flush, current, session } = await watching()
    reads[0]?.resolve({ ...roster("Maple"), may: ["kick"] })
    await flush()
    session.open(2)
    emit({ type: "buffer", buffer: buffer(1, { closed: true }) })
    emit({ type: "buffer", buffer: buffer(1) })
    session.open(1)
    expect(current().names?.get("maple")).toBeUndefined()
    expect(current().data).toBeUndefined()
  })

  it("uses fresh data on return, drops invalidated caches and ignores results after closing or signing out", async () => {
    const { emit, reads, flush, current, session } = await watching()
    reads[0]?.resolve(roster("first"))
    await flush()
    session.open(3)
    expect(current().state).toBe("none")
    session.open(1)
    expect(current().data).toEqual(roster("first"))
    session.open(2)
    emit({ type: "members", buffer: 1 })
    session.open(1)
    expect(current().state).toBe("loading")
    emit({ type: "buffer", buffer: buffer(1, { closed: true }) })
    reads[2]?.resolve(roster("stale"))
    await flush()
    expect(current().state).toBe("none")
    session.open(2)
    await session.signOut()
    reads[3]?.resolve(roster("gone"))
    await flush()
    expect(current().state).toBe("none")
    expect(reads.map((read) => read.id)).toEqual([1, 2, 1, 2])
  })

  it("retries a failed read once even if the button is pressed twice", async () => {
    const { reads, flush, current, session } = await watching()
    reads[0]?.reject(new Error("offline"))
    await flush()
    expect(current().state).toBe("failed")
    session.retryMembers()
    session.retryMembers()
    expect(current().state).toBe("loading")
    expect(reads).toHaveLength(2)
    reads[1]?.resolve(roster("back"))
    await flush()
    expect(current().data).toEqual(roster("back"))
  })
})

describe("session", () => {
  it("waits through one continuous outage, then clears the warning immediately on recovery", async () => {
    const built = rig([])
    built.session.start()
    await built.flush()
    const offline = () => built.session.getState().offline
    built.link("connecting")
    expect(offline()).toBe(false)
    built.link("reconnecting")
    built.link("reconnecting")
    expect(built.timers.filter((timer) => !timer.cancelled).map((timer) => timer.delayMs)).toEqual([1500])
    built.runTimers()
    expect(offline()).toBe(true)
    built.link("reconnecting")
    expect(offline()).toBe(true)
    built.link("live")
    expect(offline()).toBe(false)
    built.link("reconnecting")
    built.link("live")
    built.runTimers()
    expect(offline()).toBe(false)
    built.link("reconnecting")
    built.session.stop()
    built.runTimers()
    expect(offline()).toBe(false)
  })

  it("tells the page once about a burst of lines from the stream, and has them all in its state at once", async () => {
    const built = await started([message(1)])
    built.runTimers()
    await built.flush()
    let told = 0
    built.session.subscribe(() => {
      told++
    })
    for (let id = 2; id <= 501; id++) {
      built.emit({ type: "message", message: message(id) })
    }
    expect(shown(built).at(-1)).toBe(501)
    expect(told).toBe(0)
    const notices = built.timers.filter((timer) => timer.delayMs < 50)
    expect(notices.map((timer) => timer.cancelled)).toEqual([false])
    notices[0]?.run()
    expect(told).toBe(1)
  })

  it("tells the page at once about what the user does, also in the middle of a burst", async () => {
    const built = await started([message(1)])
    built.runTimers()
    await built.flush()
    let told = 0
    built.session.subscribe(() => {
      told++
    })
    built.emit({ type: "message", message: message(2) })
    expect(told).toBe(0)
    built.session.follow(1, false)
    expect(told).toBe(1)
    built.runTimers()
    expect(told).toBe(1)
    built.emit({ type: "message", message: message(3) })
    built.runTimers()
    expect(told).toBe(2)
  })

  it("refreshes both added and removed bookmarks after a disconnect without moving the reader", async () => {
    const built = await started([message(1, { bookmarked: true }), message(2), message(3)], { bookmarks: [1] })
    built.session.follow(1, false)
    const before = built.session.getState().timelines.get(1)!
    const snapshot = { networks: [network], buffers: [buffer(1)], head: 3, preferences: defaultPreferences, bookmarks: [2] }
    built.emit({ type: "snapshot", resumed: true, snapshot })
    const after = built.session.getState().timelines.get(1)!
    expect(messagesOf(after).filter((entry) => entry.bookmarked).map((entry) => entry.id)).toEqual([2])
    expect(messagesOf(after)[2]).toBe(messagesOf(before)[2])
    expect(after.following).toBe(false)
    expect(after.load).toBe(before.load)
    built.emit({ type: "snapshot", resumed: true, snapshot: { ...snapshot, bookmarks: [] } })
    expect(messagesOf(built.session.getState().timelines.get(1)!).some((entry) => entry.bookmarked)).toBe(false)
  })

  it("keeps a bookmark added while the history response is on the way", async () => {
    const built = await started([message(1), message(2, { buffer: 2 })], { bookmarks: [] })
    built.session.open(2)
    built.emit({ type: "revised", buffer: 2, messages: [message(2, { buffer: 2, bookmarked: true })] })
    await built.flush()
    expect(messagesOf(built.session.getState().timelines.get(2)!)[0]?.bookmarked).toBe(true)
  })

  it("relabels the lines it shows when the server finds that their nick relays others, and leaves the rest alone", async () => {
    const built = await started([message(1, { nick: "Bridge", text: "[ivy] hi" }), message(2), message(3, { nick: "Bridge", text: "[oak] yo" })])
    const before = built.session.getState().timelines.get(1)
    built.emit({
      type: "revised",
      buffer: 1,
      messages: [message(1, { nick: "ivy", via: "Bridge", text: "hi" }), message(3, { nick: "oak", via: "Bridge", text: "yo" }), message(99, { nick: "elm", via: "Bridge" })],
    })
    built.runTimers()
    const after = built.session.getState().timelines.get(1)
    const lines = after === undefined ? [] : messagesOf(after).map((entry) => `${entry.id} ${entry.nick}/${entry.via ?? ""}: ${entry.text}`)
    expect(lines).toEqual(["1 ivy/Bridge: hi", "2 zeph/: line 2", "3 oak/Bridge: yo"])
    expect(after?.load).toBe(before?.load)
    built.emit({ type: "revised", buffer: 1, messages: [message(99, { nick: "elm", via: "Bridge" })] })
    built.runTimers()
    expect(built.session.getState().timelines.get(1)).toBe(after)
  })

  it("opens the first channel and shows its newest page after the first snapshot", async () => {
    const built = await started([message(1), message(2), message(3, { buffer: 2 })])
    expect(built.session.getState().active).toBe(1)
    expect(shown(built)).toEqual([1, 2])
    expect(built.session.getState().timelines.get(1)?.edge.kind).toBe("attached")
  })

  it("shows a sent line at once and swaps it for the echo from the stream", async () => {
    const built = await started([message(1)])
    built.session.send(1, { text: "  hello there  ", quote: "auto", replyTo: { to: 1, nick: "zeph", snippet: "line 1" } })
    const pending = built.session.getState().timelines.get(1)?.pending
    expect(pending).toEqual([{ tag: "tag-1", text: "hello there", ts: 42, status: "sending", quote: "auto", reply: { to: 1, nick: "zeph", snippet: "line 1" }, error: undefined }])
    expect(built.sends[0]?.body).toEqual({ text: "hello there", clientTag: "tag-1", replyTo: 1, quote: "auto" })
    const echo = message(2, { self: true, clientTag: "tag-1", nick: "silt" })
    built.emit({ type: "message", message: echo })
    built.sends[0]?.resolve({ messages: [echo], partial: false })
    await built.flush()
    expect(built.session.getState().timelines.get(1)?.pending).toEqual([])
    expect(shown(built)).toEqual([1, 2])
    expect(built.session.getState().buffers.find((entry) => entry.id === 1)?.unread).toBe(0)
  })

  it("keeps the indentation of every line in a longer draft", async () => {
    const built = await started([message(1)])
    built.session.send(1, { text: " \n    if ready:\n        go()\n", quote: "auto" })
    expect(built.sends[0]?.body.text).toBe("    if ready:\n        go()")
  })

  it("sends nothing for a blank draft", async () => {
    const built = await started([])
    built.session.send(1, { text: "   ", quote: "auto" })
    expect(built.sends).toEqual([])
    expect(built.session.getState().timelines.get(1)?.pending).toEqual([])
  })

  it("holds a line while the server is unreachable and sends it again with the same tag when the link returns", async () => {
    const built = await started([])
    built.session.send(1, { text: "hold on", quote: "never" })
    built.sends[0]?.reject(new ApiError("offline", "The server cannot be reached."))
    await built.flush()
    expect(built.session.getState().timelines.get(1)?.pending[0]).toMatchObject({ status: "waiting", error: "The server cannot be reached." })
    expect(built.probes.count).toBe(1)
    reconnect(built)
    expect(built.sends).toHaveLength(2)
    expect(built.sends[1]?.body.clientTag).toBe("tag-1")
    expect(built.timers.filter((timer) => timer.delayMs === 1500 && !timer.cancelled)).toEqual([])
    expect(built.session.getState().timelines.get(1)?.pending[0]?.status).toBe("sending")
  })

  it.each(["tag-1", "tag-1#2"])("replaces a pending send with the history echo %s after a lost acknowledgement", async (clientTag) => {
    const built = await started([message(1)])
    built.session.send(1, { text: "hold on", quote: "never" })
    built.sends[0]?.reject(new ApiError("offline", "Connection lost"))
    await built.flush()
    reconnect(built)
    expect(built.sends[1]?.body).toEqual(built.sends[0]?.body)
    built.session.send(1, { text: "next line", quote: "never" })
    const echo = message(2, { self: true, clientTag, text: "hold on" })
    built.log.push(echo)
    built.emit({ type: "reset", head: 2 })
    await built.flush()
    expect(shown(built)).toEqual([1, 2])
    expect(built.session.getState().timelines.get(1)?.pending.map(line => line.tag)).toEqual(["tag-2"])
    built.sends[1]?.resolve({ messages: [echo], partial: false })
    await built.flush()
    const pending = built.session.getState().timelines.get(1)?.pending
    expect(pending?.map(line => line.tag)).toEqual(["tag-2"])
  })

  it.each(["timeout", "offline", "unauthorized"] as const)("ignores a late %s after history confirms a retry", async (failure) => {
    const built = await started([message(1)])
    built.session.send(1, { text: "confirmed", quote: "never" })
    built.sends[0]?.reject(new ApiError("offline", "Lost connection"))
    await built.flush()
    reconnect(built)
    built.log.push(message(2, { self: true, clientTag: "tag-1", text: "confirmed" }))
    built.emit({ type: "reset", head: 2 })
    await built.flush()
    expect(built.session.getState().timelines.get(1)?.pending).toEqual([])
    expect(built.sends[1]?.body.clientTag).toBe("tag-1")
    const timers = built.timers.length
    built.sends[1]?.reject(new ApiError(failure, "Lost acknowledgement"))
    await built.flush()
    expect(built.probes.count).toBe(1)
    expect(built.timers).toHaveLength(timers)
    expect(built.session.getState().auth).toBe("open")
  })

  it("retires a confirmed retry outside the reloaded window and waits for newer echoes", async () => {
    const built = await started([message(1)])
    built.session.send(1, { text: "before", quote: "auto" })
    built.sends[0]?.reject(new ApiError("offline", "Connection lost"))
    await built.flush()
    reconnect(built)
    const echo = message(2, { self: true, clientTag: "tag-1", text: "before" })
    built.log.push(echo, ...Array.from({ length: 200 }, (_, i) => message(3 + i)))
    built.emit({ type: "reset", head: 202 })
    await built.flush()
    expect(shown(built)).not.toContain(2)
    expect(built.session.getState().timelines.get(1)?.pending.map(line => line.tag)).toEqual(["tag-1"])
    built.session.send(1, { text: "after", quote: "auto" })
    built.sends[1]?.resolve({ messages: [echo], partial: false })
    built.sends[2]?.resolve({ messages: [message(203, { self: true, clientTag: "tag-2", text: "after" })], partial: false })
    await built.flush()
    expect(built.session.getState().timelines.get(1)?.pending.map(line => line.tag)).toEqual(["tag-2"])
  })

  it("ignores stale retry and discard clicks while a send is active or waiting", async () => {
    const built = await started([])
    built.session.send(1, { text: "hello", quote: "auto" })
    const stale = (attempts: number) => {
      built.session.resend(1, "tag-1")
      expect(built.session.discard(1, "tag-1")).toBe(false)
      expect(built.sends).toHaveLength(attempts)
      expect(built.session.getState().timelines.get(1)?.pending).toHaveLength(1)
    }
    stale(1)
    built.sends[0]?.reject(new ApiError("offline", "offline"))
    await built.flush()
    stale(1)
    built.runTimers()
    expect(built.sends).toHaveLength(2)
    built.sends[1]?.reject(new ApiError("rejected", "refused", 400))
    await built.flush()
    built.session.resend(1, "tag-1")
    stale(3)
    expect(built.sends[2]?.body.clientTag).toBe("tag-1")
    built.sends[2]?.reject(new ApiError("rejected", "refused", 400))
    await built.flush()
    expect(built.session.discard(1, "tag-1")).toBe(true)
    expect(built.session.discard(1, "tag-1")).toBe(false)
    expect(built.session.getState().timelines.get(1)?.pending).toHaveLength(0)
  })

  it("gives up after a bounded number of attempts", async () => {
    const built = await started([])
    built.session.send(1, { text: "anyone", quote: "never" })
    for (let attempt = 0; attempt < 6; attempt++) {
      built.sends[attempt]?.reject(new ApiError("timeout", "The server took too long to answer."))
      await built.flush()
      built.runTimers()
    }
    expect(built.sends).toHaveLength(6)
    expect(built.session.getState().timelines.get(1)?.pending[0]).toMatchObject({ status: "failed", error: "The server took too long to answer." })
  })

  it("keeps a message waiting for as long as its network moves off soju, and sends it once with the same tag", async () => {
    const built = await started([])
    built.session.send(1, { text: "anyone", quote: "never" })
    for (let attempt = 0; attempt < 20; attempt++) {
      built.sends[attempt]?.reject(new ApiError("moving", "This network is moving off soju.", 503))
      await built.flush()
      expect(built.session.getState().timelines.get(1)?.pending[0]).toMatchObject({ status: "waiting" })
      built.runTimers()
    }
    expect(built.sends).toHaveLength(21)
    expect(new Set(built.sends.map((sent) => sent.body.clientTag)).size).toBe(1)
    built.sends[20]?.resolve({ messages: [message(501, { self: true, clientTag: built.sends[20].body.clientTag })], partial: false })
    await built.flush()
    built.runTimers()
    expect(built.sends).toHaveLength(21)
  })

  it("has something unsaved while a send is out, failed or held for sign-in", async () => {
    const built = await started([])
    expect(built.session.unsaved()).toBe(false)
    built.session.send(1, { text: "first", quote: "auto" })
    expect(built.session.unsaved()).toBe(true)
    built.sends[0]?.reject(new ApiError("rejected", "refused", 400))
    await built.flush()
    expect(built.session.unsaved()).toBe(true)
    built.session.discard(1, "tag-1")
    expect(built.session.unsaved()).toBe(false)
    built.session.send(1, { text: "second", quote: "auto" })
    built.sends[1]?.reject(new ApiError("unauthorized", "expired", 401))
    await built.flush()
    expect(built.session.getState()).toMatchObject({ auth: "locked", timelines: new Map() })
    expect(built.session.unsaved()).toBe(true)
    await built.session.signOut()
    expect(built.session.unsaved()).toBe(false)
  })

  it("marks a rejected line as failed with the server's reason and keeps it until discarded", async () => {
    const built = await started([])
    built.session.send(1, { text: "/whois zeph", quote: "auto" })
    built.sends[0]?.reject(new ApiError("rejected", "that command is not supported yet", 400))
    await built.flush()
    expect(built.session.getState().timelines.get(1)?.pending[0]).toMatchObject({ status: "failed", error: "that command is not supported yet" })
    expect(built.timers.filter((timer) => timer.delayMs >= 1500)).toEqual([])
    built.session.discard(1, "tag-1")
    expect(built.session.getState().timelines.get(1)?.pending).toEqual([])
  })

  it("counts unread lines in other rooms and not in the room being read", async () => {
    const built = await started([])
    built.emit({ type: "message", message: message(5, { buffer: 2, highlight: true }) })
    built.emit({ type: "message", message: message(6, { buffer: 2, kind: "join" }) })
    built.emit({ type: "message", message: message(7, { buffer: 2, self: true }) })
    built.emit({ type: "message", message: message(8) })
    const [reading, other] = built.session.getState().buffers
    expect(other).toMatchObject({ id: 2, unread: 1, mentions: 1, newest: 7 })
    expect(reading).toMatchObject({ id: 1, unread: 0, readUpTo: 8, newest: 8 })
    built.runTimers()
    await built.flush()
    expect(built.reads).toEqual([{ buffer: 1, upTo: 8 }])
  })

  it("does not count replayed lines twice after a resumed connection", async () => {
    const built = await started([])
    built.emit({ type: "message", message: message(5, { buffer: 2 }) })
    built.link("reconnecting")
    built.link("live")
    built.emit({
      type: "snapshot",
      resumed: true,
      snapshot: { networks: [network], buffers: [buffer(1), buffer(2, { unread: 3, newest: 7 })], head: 7, preferences: defaultPreferences },
    })
    built.emit({ type: "message", message: message(6, { buffer: 2 }) })
    built.emit({ type: "message", message: message(7, { buffer: 2 }) })
    built.emit({ type: "message", message: message(8, { buffer: 2 }) })
    expect(built.session.getState().buffers.find((entry) => entry.id === 2)).toMatchObject({ unread: 4, newest: 8 })
  })

  it("resumes open views once per return to the app or restored stream", async () => {
    const built = await started([])
    let count = 0
    const close = built.session.onResume(() => { count++ })
    built.session.attend(true)
    built.link("live")
    built.session.attend(false)
    expect(count).toBe(0)
    built.session.attend(true)
    built.session.attend(true)
    expect(count).toBe(1)
    built.link("reconnecting")
    built.link("live")
    built.link("live")
    expect(count).toBe(2)
    close()
    built.link("reconnecting")
    built.link("live")
    built.session.attend(false)
    built.session.attend(true)
    expect(count).toBe(2)
  })

  it("jumps to a rendered divider without requesting a missing read ID", async () => {
    for (const readUpTo of [0, 2]) {
      const { session } = await started([message(1), message(3)], {
        buffers: [buffer(1, { readUpTo, newest: 3, unread: 1 })],
      })
      const before = session.getState().timelines.get(1)!
      session.jump(1, readUpTo, true)
      const jumped = session.getState().timelines.get(1)!
      expect(jumped.load).toBe(before.load)
      expect(jumped.status).toBe("ready")
      expect(jumped.target).toMatchObject({ row: readUpTo, unread: true })
    }
  })

  it("only loads one page per step as a history window grows and then slides", async () => {
    const log = Array.from({ length: 1200 }, (_, i) => message(i + 1))
    const requests: unknown[] = []
    let fail = false
    const built = rig(log, {
      page: (_, cursor) => {
        requests.push(cursor)
        if (fail) return Promise.reject(new Error("Page unavailable"))
        const start = "before" in cursor ? cursor.before - 101 : "after" in cursor ? cursor.after : 1100
        return Promise.resolve({ head: 1200, hasOlder: start > 0, hasNewer: start < 1100, messages: log.slice(start, start + 100) })
      },
    })
    const { session, flush } = built
    session.start()
    await flush()
    built.link("live")
    built.emit({
      type: "snapshot", resumed: false, snapshot: {
        networks: [network], buffers: [buffer(1, { newest: 1200, readUpTo: 1200 })], head: 1200,
        preferences: { ...defaultPreferences, statusMessages: "hidden" },
      },
    })
    await flush()
    requests.length = 0
    session.pageOnce(1, "older")
    session.pageOnce(1, "older")
    await flush()
    expect(requests).toEqual([{ before: 1101 }])
    expect(shown(built)).toEqual(log.slice(1000).map(line => line.id))
    session.follow(1, true)
    session.near(1, "older", true)
    await flush()
    session.near(1, "older", false)
    expect(shown(built)).toEqual(log.slice(400).map(line => line.id))
    requests.length = 0
    session.pageOnce(1, "older")
    session.pageOnce(1, "newer")
    session.pageOnce(1, "older")
    await flush()
    expect(requests).toEqual([{ before: 401 }])
    expect(shown(built)).toEqual(log.slice(300, 1100).map(line => line.id))
    fail = true
    session.pageOnce(1, "newer")
    await flush()
    session.pageOnce(1, "newer")
    await flush()
    expect(requests).toEqual([{ before: 401 }, { after: 1100 }])
    fail = false
    session.retry(1)
    session.pageOnce(1, "newer")
    await flush()
    expect(requests).toEqual([{ before: 401 }, { after: 1100 }, { after: 1100 }])
    expect(shown(built)).toEqual(log.slice(400).map(line => line.id))
  })

  it("fetches the unread side of a detached window even far from its newest line", async () => {
    const newer = Promise.withResolvers<undefined>()
    const log = Array.from({ length: 300 }, (_, i) => message(i + 1, i >= 100 && i < 150 ? { kind: "join" } : {}))
    const requests: unknown[] = []
    const built = rig(log, {
      page: async (_, cursor) => {
        requests.push(cursor)
        if ("after" in cursor) await newer.promise
        const start = "around" in cursor ? cursor.around - 50 : "after" in cursor ? cursor.after : 200
        return { head: 300, hasOlder: start > 0, hasNewer: start < 200, messages: log.slice(start, start + 100) }
      },
    })
    built.session.start()
    await built.flush()
    built.link("live")
    built.emit({
      type: "snapshot", resumed: false, snapshot: {
        networks: [network], buffers: [buffer(1, { readUpTo: 100, newest: 300, unread: 150 })], head: 300,
        preferences: { ...defaultPreferences, statusMessages: "hidden" },
      },
    })
    await built.flush()
    built.session.jump(1, 50)
    await built.flush()
    expect(shown(built).at(-1)).toBe(100)
    built.session.jump(1, 100, true)
    await built.flush()
    expect(shown(built).at(-1)).toBe(150)
    built.session.follow(1, true)
    built.emit({ type: "reset", head: 300 })
    newer.resolve(undefined)
    await built.flush()
    expect(shown(built)).toContain(151)
    expect(requests).toHaveLength(4)
    expect(built.session.getState().timelines.get(1)?.target).toMatchObject({ row: 100, unread: true })
  })

  it("keeps the visit's divider after marking read and jumping, then resets on re-entry", async () => {
    const { session } = await started([message(1), message(2), message(3)], {
      buffers: [buffer(1, { readUpTo: 1, newest: 3, unread: 2 }), buffer(2)],
    })
    session.attend(true)
    const divider = () => session.getState().timelines.get(1)?.divider
    expect(session.getState().buffers[0]?.readUpTo).toBe(3)
    expect(divider()).toBe(1)
    session.jump(1, 1)
    expect(divider()).toBe(1)
    session.open(1)
    expect(divider()).toBe(1)
    session.open(2)
    session.open(1)
    expect(divider()).toBeNull()
  })

  it("stops marking lines as read when nobody is looking", async () => {
    const built = await started([])
    built.session.attend(false)
    built.emit({ type: "message", message: message(5) })
    expect(built.session.getState().buffers[0]).toMatchObject({ unread: 1, readUpTo: 0 })
    built.session.attend(true)
    expect(built.session.getState().buffers[0]).toMatchObject({ unread: 0, readUpTo: 5 })
  })

  it("holds an unread line through new messages, focus and delayed reads until returning to the room", async () => {
    const built = await started([message(1), message(2), message(3)], { buffers: [buffer(1, { newest: 3 }), buffer(2)] })
    const { session } = built
    session.markUnread(1, 2)
    await built.flush()
    built.emit({ type: "read", state: { buffer: 1, readUpTo: 3, unread: 0, mentions: 0 } })
    built.emit({ type: "message", message: message(4) })
    session.attend(false)
    session.attend(true)
    built.runTimers()
    expect(built.reads).toEqual([])
    expect(session.getState().buffers[0]).toMatchObject({ readUpTo: 1, unread: 3, mentions: 1 })
    session.open(2)
    session.open(1)
    built.runTimers()
    expect(built.reads).toEqual([{ buffer: 1, upTo: 4 }])
  })

  it.each(["read", "snapshot", "buffer"])("resumes reading after another device clears a manual unread marker (%s)", async (path) => {
    const built = await started([message(1), message(2), message(3)], { buffers: [buffer(1, { newest: 3 })] })
    built.session.markUnread(1, 2)
    await built.flush()
    const saved = buffer(1, { newest: 3, readVersion: 1, readUpTo: 3, unread: 0 })
    if (path === "read") built.emit({ type: "read", state: { ...saved, buffer: saved.id } })
    if (path === "buffer") built.emit({ type: "buffer", buffer: saved })
    if (path === "snapshot") {
      built.link("reconnecting")
      built.link("live")
      built.emit({ type: "snapshot", resumed: true, snapshot: { networks: [network], buffers: [saved], head: 3, preferences: defaultPreferences } })
    }
    built.emit({ type: "message", message: message(4) })
    built.runTimers()
    expect(built.session.getState().buffers[0]).toMatchObject({ readUpTo: 4, unread: 0, readVersion: 1 })
    expect(built.reads).toEqual([{ buffer: 1, upTo: 4 }])
  })

  it.each(["replay", "reset", "menu"])("keeps unread counts until resumed history arrives or is marked read (%s)", async (path) => {
    const built = await started([message(1)])
    built.session.attend(false)
    built.link("reconnecting")
    built.link("live")
    const room = buffer(1, { newest: 8, readUpTo: 1, unread: 7, mentions: 1 })
    built.emit({ type: "snapshot", resumed: true, snapshot: { networks: [network], buffers: [room], head: 8, preferences: defaultPreferences } })
    built.session.attend(true)
    expect(shown(built)).toEqual([1])
    expect(built.session.getState().buffers[0]).toMatchObject(room)
    built.runTimers()
    expect(built.reads).toEqual([])
    if (path === "menu") {
      built.session.markRead(1)
    } else if (path === "reset") {
      built.log.push(...Array.from({ length: 7 }, (_, i) => message(2 + i)))
      built.emit({ type: "reset", head: 8 })
      built.session.attend(true)
      expect(built.session.getState().buffers[0]).toMatchObject(room)
      await built.flush()
      built.session.follow(1, true)
    } else {
      for (let id = 2; id <= 8; id++) {
        expect(built.session.getState().buffers[0]).toMatchObject(room)
        built.emit({ type: "message", message: message(id) })
      }
    }
    expect(built.session.getState().buffers[0]).toMatchObject({ readUpTo: 8, unread: 0, mentions: 0 })
    built.runTimers()
    expect(built.reads).toEqual([{ buffer: 1, upTo: 8 }])
  })

  it("never moves the read marker back for a late answer", async () => {
    const built = await started([])
    built.emit({ type: "message", message: message(5) })
    built.emit({ type: "read", state: { buffer: 1, readUpTo: 3, unread: 2, mentions: 1 } })
    expect(built.session.getState().buffers[0]).toMatchObject({ readUpTo: 5, unread: 0, mentions: 0 })
    built.emit({ type: "read", state: { buffer: 1, readUpTo: 9, unread: 1, mentions: 0 } })
    expect(built.session.getState().buffers[0]).toMatchObject({ readUpTo: 9, unread: 1 })
  })

  it("ignores a network status that is older than the one it has", async () => {
    const built = await started([])
    built.emit({ type: "network", status: { ...network, phase: "waiting", revision: 4 } })
    expect(built.session.getState().networks[0]?.phase).toBe("ready")
    built.emit({ type: "network", status: { ...network, phase: "waiting", revision: 6 } })
    expect(built.session.getState().networks[0]?.phase).toBe("waiting")
  })

  it("does not let the slow answer to adding a network put its state back", async () => {
    const built = await started([])
    const fresh: NetworkStatus = { id: 2, name: "irc.example.invalid", phase: "connecting", nick: "silt", muted: false, revision: 0 }
    const setup = { preset: "custom", values: { nick: "silt" }, channels: [], joinAnnounce: false, address: "irc.example.invalid:6697", tls: true }
    const adding = built.session.addNetwork(setup)
    built.emit({ type: "network", status: { ...fresh, phase: "ready", revision: 3 } })
    built.adds[0]?.resolve(fresh)
    await adding
    expect(built.session.getState().networks.find((entry) => entry.id === 2)?.phase).toBe("ready")
  })

  it("shows a network as soon as the server has taken it, before the stream says anything", async () => {
    const built = await started([])
    const fresh: NetworkStatus = { id: 2, name: "irc.example.invalid", phase: "connecting", nick: "silt", muted: false, revision: 0 }
    const adding = built.session.addNetwork({ preset: "custom", values: { nick: "silt" }, channels: [], joinAnnounce: false, address: "irc.example.invalid:6697", tls: true })
    built.adds[0]?.resolve(fresh)
    await adding
    expect(built.session.getState().networks.map((entry) => `${entry.name} ${entry.phase}`)).toEqual(["Simnet ready", "irc.example.invalid connecting"])
  })

  it("reloads the room being followed after the stream lost its place", async () => {
    const built = await started([message(1)])
    built.log.push(message(2), message(3))
    built.emit({ type: "reset", head: 3 })
    await built.flush()
    expect(shown(built)).toEqual([1, 2, 3])
    expect(built.session.getState().timelines.get(1)?.edge.kind).toBe("attached")
  })

  it.each(["response", "timeout", "unauthorized"] as const)("ignores a late page %s from an evicted room", async (outcome) => {
    const requests: Deferred<Page>[] = []
    const page = (id: number): Page => ({ messages: [message(id)], head: id, hasOlder: false, hasNewer: false })
    const built = rig([], {
      page: (id) => id === 1
        ? new Promise<Page>((resolve, reject) => requests.push({ resolve, reject }))
        : Promise.resolve({ ...page(2), messages: [] }),
    })
    const buffers = Array.from({ length: 21 }, (_, index) => buffer(index + 1))
    built.session.start()
    await built.flush()
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers, head: 2, preferences: defaultPreferences } })
    for (const room of buffers.slice(1)) built.session.open(room.id)
    expect(built.session.getState().timelines.has(1)).toBe(false)
    built.session.open(1)
    expect(requests).toHaveLength(2)
    if (outcome === "response") requests[0]!.resolve(page(1))
    else requests[0]!.reject(new ApiError(outcome, "old request"))
    await built.flush()
    expect(built.probes.count).toBe(0)
    expect(built.session.getState().auth).toBe("open")
    expect(built.session.getState().timelines.get(1)?.status).toBe("loading")
    requests[1]!.resolve(page(2))
    await built.flush()
    expect(shown(built)).toEqual([2])
  })

  it.each(["response", "failure", "stop", "signOut", "closed", "cached", "open", "reset", "newer", "restart"] as const)("bounds sidebar preloads and keeps only the latest hover after %s", async (outcome) => {
    const buffers = Array.from({ length: 105 }, (_, index) => buffer(index + 1))
    const requests: Array<Deferred<Page> & { room: number }> = []
    const built = rig([], { page: (room) => new Promise<Page>((resolve, reject) => requests.push({ room, resolve, reject })) })
    const { session } = built
    session.start()
    await built.flush()
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers, head: 0, preferences: defaultPreferences } })
    for (let room = 2; room <= 101; room++) session.warm(room)
    const fetched = () => requests.map(({ room }) => room)
    expect(fetched()).toEqual([1, 2, 3])
    expect(session.getState().active).toBe(1)
    if (outcome === "open") {
      session.open(102)
      expect(fetched()).toEqual([1, 2, 3, 102])
    }
    if (outcome === "stop" || outcome === "restart") session.stop()
    if (outcome === "restart") {
      session.start()
      await built.flush()
    }
    if (outcome === "signOut") await session.signOut()
    if (outcome === "closed") built.emit({ type: "buffer", buffer: buffer(101, { closed: true }) })
    if (outcome === "cached") session.warm(2)
    if (outcome === "reset") built.emit({ type: "reset", head: 10 })
    const empty = { messages: [], hasOlder: false, hasNewer: false, head: 0 }
    if (outcome === "failure") requests[1]!.reject(new Error("unavailable"))
    else requests[1]!.resolve({ ...empty, hasNewer: outcome === "newer" })
    await built.flush()
    if (outcome === "reset" || outcome === "newer") {
      expect(fetched()).toEqual([1, 2, 3, 2])
      requests[3]!.resolve({ ...empty, head: 10 })
      await built.flush()
      expect(fetched()).toEqual([1, 2, 3, 2, 101])
    } else if (outcome === "response" || outcome === "failure") {
      expect(fetched()).toEqual([1, 2, 3, 101])
      session.warm(103)
      expect(fetched()).toHaveLength(4)
      requests[2]!.resolve(empty)
      await built.flush()
      expect(fetched()).toEqual([1, 2, 3, 101, 103])
      expect(session.getState().active).toBe(1)
    } else {
      expect(fetched()).toEqual(outcome === "open" ? [1, 2, 3, 102] : [1, 2, 3])
    }
  })

  it("keeps at most twenty rooms loaded and never drops the open one", async () => {
    const rooms = Array.from({ length: 23 }, (_, index) => buffer(index + 1))
    const built = await started([], { buffers: rooms })
    for (const room of rooms) {
      built.session.warm(room.id)
      await built.flush()
    }
    const loaded = [...built.session.getState().timelines.keys()]
    expect(loaded).toHaveLength(20)
    expect(loaded).toContain(1)
    expect(loaded).toContain(23)
  })

  it("shows a room again at once, with the lines that arrived while you were elsewhere", async () => {
    const rooms = Array.from({ length: 12 }, (_, index) => buffer(index + 1))
    const built = await started([message(1, { buffer: 2 })], { buffers: rooms })
    for (const room of [...rooms.slice(1), rooms[0]!]) {
      built.session.open(room.id)
      await built.flush()
    }
    built.emit({ type: "message", message: message(2, { buffer: 2 }) })
    built.session.open(2)
    expect(shown(built, 2)).toEqual([1, 2])
  })

  it("refreshes only the latest rooms after the stream lost its place", async () => {
    const rooms = Array.from({ length: 12 }, (_, index) => buffer(index + 1))
    const built = await started([message(1)], { buffers: rooms })
    for (const room of rooms) {
      built.session.open(room.id)
      await built.flush()
    }
    built.emit({ type: "reset", head: 1 })
    await built.flush()
    expect([...built.session.getState().timelines.keys()].sort((a, b) => a - b)).toEqual([7, 8, 9, 10, 11, 12])
  })

  it("asks the message network to resolve even an open channel and waits for confirmation", async () => {
    const { session, sends, flush } = await started([], {
      networks: [network, { ...network, id: 2 }],
      buffers: [buffer(1, { name: "#ος" }), buffer(2, { kind: "query", network: 2, name: "fox" }),
        buffer(3, { network: 2, name: "#ος" }), buffer(4, { network: 2, name: "#οσ" })],
    })
    session.open(2)
    session.followChannel(2, "#ΟΣ")
    expect(session.getState().active).toBe(2)
    expect(sends).toMatchObject([{ buffer: 2, body: { text: "/join #ΟΣ", follow: true } }])
    sends[0]?.resolve({ messages: [], partial: false, opened: 4 })
    await flush()
    expect(session.getState().active).toBe(4)
  })

  it("retries a refused join even when the channel has an open transcript", async () => {
    const { session, sends, flush } = await started([], { buffers: [buffer(1), buffer(2, { name: "#full" })] })
    session.open(1)
    session.followChannel(1, "#full")
    sends[0]?.reject(new ApiError("rejected", "Cannot join channel (+l)", 409))
    await flush()
    expect(session.getState()).toMatchObject({ active: 1, notice: "Cannot join channel (+l)" })
    session.followChannel(1, "#full")
    expect(sends).toHaveLength(2)
    sends[1]?.resolve({ messages: [], partial: false, opened: 2 })
    await flush()
    expect(session.getState().active).toBe(2)
  })

  it("rejoins a closed room on the source network and waits for it to open", async () => {
    const target = buffer(3, { name: "#help", network: 2 })
    const { session, sends, flush, emit } = await started([], {
      networks: [network, { ...network, id: 2 }],
      buffers: [buffer(1, { name: "#help" }), buffer(2, { network: 2 }), { ...target, closed: true }],
    })
    session.open(2)
    session.followChannel(2, "#help")
    expect(sends).toMatchObject([{ buffer: 2, body: { text: "/join #help" } }])
    sends[0]?.resolve({ messages: [], partial: false, opened: 3 })
    await flush()
    expect(session.getState().active).toBe(2)
    emit({ type: "buffer", buffer: target })
    expect(session.getState().active).toBe(3)
  })

  it("shows a refused channel join in the original conversation and ignores invalid targets", async () => {
    const { session, sends, flush } = await started([])
    session.open(1)
    session.followChannel(99, "#missing")
    for (const invalid of ["#", "#two,#rooms", "#secret key", "#room\n/quit", "https://example.org/#help"]) {
      session.followChannel(1, invalid)
    }
    session.followChannel(1, "#locked")
    expect(sends).toMatchObject([{ buffer: 1, body: { text: "/join #locked" } }])
    sends[0]?.reject(new ApiError("rejected", "Invite only", 400))
    await flush()
    expect(session.getState()).toMatchObject({ active: 1, notice: "Invite only" })
  })

  it("switches to a channel joined from the server buffer, whether the answer or the stream comes first", async () => {
    const home = buffer(5, { kind: "server", name: "Simnet" })
    const answerFirst = await started([], { buffers: [buffer(1), home] })
    answerFirst.session.open(5)
    const joining = answerFirst.session.command(5, " /join #help ")
    expect(answerFirst.sends[0]?.body).toEqual({ text: "/join #help ", clientTag: "tag-1" })
    answerFirst.sends[0]?.resolve({ messages: [], partial: false, opened: 9 })
    await joining
    expect(answerFirst.session.getState().active).toBe(5)
    answerFirst.emit({ type: "buffer", buffer: buffer(9, { name: "#help" }) })
    expect(answerFirst.session.getState().active).toBe(9)
    answerFirst.emit({ type: "buffer", buffer: buffer(9, { name: "#help", unread: 1 }) })
    answerFirst.session.open(5)
    answerFirst.emit({ type: "buffer", buffer: buffer(9, { name: "#help", unread: 2 }) })
    expect(answerFirst.session.getState().active).toBe(5)

    const streamFirst = await started([], { buffers: [buffer(1), home] })
    streamFirst.session.open(5)
    const again = streamFirst.session.command(5, "/join #help")
    streamFirst.emit({ type: "buffer", buffer: buffer(9, { name: "#help" }) })
    expect(streamFirst.session.getState().active).toBe(5)
    streamFirst.sends[0]?.resolve({ messages: [], partial: false, opened: 9 })
    await again
    expect(streamFirst.session.getState().active).toBe(9)
  })

  it("hands back the server's reason when a command is refused, and shows nothing as pending", async () => {
    const built = await started([], { buffers: [buffer(1), buffer(5, { kind: "server", name: "Simnet" })] })
    const refusedCommand = built.session.command(5, "hello")
    built.sends[0]?.reject(new ApiError("rejected", "the server buffer takes commands, such as /msg NickServ help or /join #channel", 400))
    await expect(refusedCommand).rejects.toThrow("the server buffer takes commands")
    expect(built.session.getState().timelines.get(5)?.pending ?? []).toEqual([])
    await built.session.command(5, "   ")
    expect(built.sends).toHaveLength(1)
  })

  it("sends a command once with its original arguments and never queues it for reconnect", async () => {
    const built = await started([])
    const line = "/xTest   Target :  two spaces  "
    const sending = built.session.command(1, line)
    expect(built.sends[0]?.body).toEqual({ text: line, clientTag: "tag-1" })
    built.sends[0]?.reject(new Error("Connection lost"))
    await expect(sending).rejects.toThrow("Connection lost")
    built.emit({ type: "snapshot", resumed: true, snapshot: { networks: [network], buffers: [buffer(1)], head: 0, preferences: defaultPreferences } })
    for (const bad of [line + "\r", "\n" + line, line + "\0", line + "\nQUIT", "/msg ze\nph hi", "/notice zeph hi\0"]) {
      await expect(built.session.command(1, bad)).rejects.toThrow("single line")
    }
    expect(built.sends).toHaveLength(1)
  })

  it.each([
    "/MsG  zeph", "/query \tzeph", "/notice #lounge", "/msg \u00a0 zeph", "/query \t\nzeph", "/notice \r\n#lounge",
    "\n/msg zeph", "\r\n /query zeph", " \n/notice #lounge",
    "/msg \u0085\nzeph", "/query \u0085\nzeph", "/notice \u0085\n#lounge",
  ])("submits a multiline %s message in one request", async (prefix) => {
    const built = await started([])
    const text = prefix + " hello\r\n/motd"
    const sending = built.session.command(1, text)
    built.sends[0]?.resolve({ messages: [], partial: false })
    await sending
    expect(built.sends.map((request) => request.body.text)).toEqual([text.trimStart()])
    expect(built.session.getState().timelines.get(1)?.pending).toEqual([])
  })

  it.each(["answer", "buffer"])("respects a later room choice while a DM is waiting for its %s", async (waiting) => {
    const dm = buffer(7, { kind: "query", name: "Zeph" })
    const built = await started([], { buffers: [buffer(1), buffer(2), { ...dm, closed: true }] })
    built.session.open(7)
    if (waiting === "answer") built.emit({ type: "buffer", buffer: dm })
    else built.sends[0]!.resolve({ messages: [], partial: false, opened: 7 })
    await built.flush()
    built.session.open(2)
    if (waiting === "answer") built.sends[0]!.resolve({ messages: [], partial: false, opened: 7 })
    else built.emit({ type: "buffer", buffer: dm })
    await built.flush()
    expect(built.session.getState().active).toBe(2)
  })

  it("follows the newest request when two private chats open out of order", async () => {
    const built = await started([], { buffers: [buffer(1), buffer(2, { kind: "query" }), buffer(3, { kind: "query" })] })
    const first = built.session.command(1, "/query Rain")
    const second = built.session.command(1, "/query Zeph")
    built.sends[1]!.resolve({ messages: [], partial: false, opened: 3 })
    await second
    built.sends[0]!.resolve({ messages: [], partial: false, opened: 2 })
    await first
    expect(built.session.getState().active).toBe(3)
  })

  it("finishes opening a DM when a reconnect supplies the missing room", async () => {
    const built = await started([], { buffers: [buffer(1)] })
    const pending = built.session.command(1, "/query Rain")
    built.sends[0]!.resolve({ messages: [], partial: false, opened: 7 })
    await pending
    const dm = buffer(7, { kind: "query", name: "Rain" })
    built.emit({ type: "snapshot", resumed: true, snapshot: { networks: [network], buffers: [buffer(1), dm], head: 0, preferences: defaultPreferences } })
    expect(built.session.getState().active).toBe(7)
  })

  it("keeps a closed DM out of view through reconnects until it is chosen or receives a message", async () => {
    const dm = buffer(7, { kind: "query", name: "Zeph" })
    const home = buffer(5, { kind: "server", name: "Simnet" })
    const closed = { ...dm, closed: true }
    const built = await started([], { buffers: [buffer(1), home, dm] })
    built.session.open(7)
    built.emit({ type: "snapshot", resumed: true, snapshot: { networks: [network], buffers: [home, closed], head: 0, preferences: defaultPreferences } })
    expect(built.session.getState().active).toBe(5)
    built.session.open(7)
    expect(built.sends[0]).toMatchObject({ buffer: 7, body: { text: "/query" } })
    built.sends[0]?.resolve({ messages: [], partial: false, opened: 7 })
    await built.flush()
    expect(built.session.getState().active).toBe(5)
    built.emit({ type: "buffer", buffer: dm })
    expect(built.session.getState().active).toBe(7)
    built.emit({ type: "buffer", buffer: closed })
    expect(built.session.getState().active).toBe(5)
    built.emit({ type: "buffer", buffer: dm })
    built.emit({ type: "message", message: message(1, { buffer: dm.id, highlight: true }) })
    expect(built.session.getState().active).toBe(5)
    expect(built.session.getState().buffers.find((entry) => entry.id === dm.id)).toMatchObject({ unread: 1, mentions: 1 })
  })

  it("leaves a parted channel for the server buffer, but keeps a closed channel open when the user went there", async () => {
    const built = await started([], { buffers: [buffer(1), buffer(5, { kind: "server", name: "Simnet" })] })
    expect(built.session.getState().active).toBe(1)
    built.emit({ type: "buffer", buffer: buffer(1, { closed: true }) })
    expect(built.session.getState().active).toBe(5)
    built.session.open(1)
    built.emit({ type: "buffer", buffer: buffer(1, { closed: true, unread: 1 }) })
    expect(built.session.getState().active).toBe(1)
  })

  it("does not start in a channel the user left", async () => {
    const built = await started([], { buffers: [buffer(1, { closed: true }), buffer(2)] })
    expect(built.session.getState().active).toBe(2)
  })

  it("forgets a removed network and its rooms, and opens a room on another network", async () => {
    const other: NetworkStatus = { ...network, id: 2, name: "Other" }
    const built = await started([message(1)], { networks: [network, other], buffers: [buffer(1), buffer(2), buffer(3, { network: 2 })] })
    built.session.send(1, { text: "never sent", quote: "auto" })
    built.sends[0]?.reject(new ApiError("offline", "The server cannot be reached."))
    await built.flush()
    await built.session.removeNetwork(1)
    const state = built.session.getState()
    expect(state.networks.map((entry) => entry.id)).toEqual([2])
    expect(state.buffers.map((entry) => entry.id)).toEqual([3])
    expect([...state.timelines.keys()]).toEqual([3])
    expect(state.active).toBe(3)
    built.runTimers()
    await built.flush()
    expect(built.sends).toHaveLength(1)
    built.emit({ type: "networkRemoved", network: 1 })
    expect(built.session.getState().active).toBe(3)
  })

  it("drops a deleted conversation on every device and opens the server messages of its network", async () => {
    const other: NetworkStatus = { ...network, id: 2, name: "Other" }
    const server = buffer(9, { kind: "server", name: "*" })
    const built = await started([message(1)], { networks: [network, other], buffers: [server, buffer(1), buffer(2), buffer(3, { network: 2 })] })
    built.session.open(1)
    built.emit({ type: "bufferRemoved", buffer: 1, network: 1 })
    let state = built.session.getState()
    expect(state.buffers.map((entry) => entry.id)).toEqual([9, 2, 3])
    expect(state.timelines.has(1)).toBe(false)
    expect(state.active).toBe(9)
    built.emit({ type: "bufferRemoved", buffer: 1, network: 1 })
    expect(built.session.getState().buffers.map((entry) => entry.id)).toEqual([9, 2, 3])
    await built.session.deleteConversation(2)
    state = built.session.getState()
    expect(state.buffers.map((entry) => entry.id)).toEqual([9, 3])
    expect(state.active).toBe(9)
  })

  it("drops a conversation deleted while the stream was down and opens the server messages of its network", async () => {
    const server = buffer(9, { kind: "server", name: "*" })
    const built = await started([message(1)], { buffers: [server, buffer(1), buffer(2)] })
    built.session.open(1)
    built.emit({ type: "snapshot", resumed: true, snapshot: { networks: [network], buffers: [server, buffer(2)], head: 1, preferences: defaultPreferences } })
    const state = built.session.getState()
    expect(state.buffers.map((entry) => entry.id)).toEqual([9, 2])
    expect(state.timelines.has(1)).toBe(false)
    expect(state.active).toBe(9)
  })

  it("shows the network the stream says was removed as gone, with nothing open when it was the last", async () => {
    const built = await started([])
    built.emit({ type: "networkRemoved", network: 1 })
    expect(built.session.getState()).toMatchObject({ networks: [], buffers: [], active: null })
  })

  it("shows a disconnected network as stopped and an edited one under its new nick", async () => {
    const built = await started([])
    await built.session.setConnected(1, false)
    expect(built.session.getState().networks[0]?.phase).toBe("stopped")
    await built.session.editNetwork(1, { name: "Local", address: "irc.example.invalid:6697", tls: true, nick: "renamed", account: "", inviteCommands: [], website: "" })
    expect(built.session.getState().networks[0]?.nick).toBe("renamed")
  })

  it("shows the networks imported from soju at once, and says how many came in", async () => {
    const built = await started([])
    const count = await built.session.importSoju({ address: "soju.example.invalid:6697", tls: true, username: "silt", password: "x" }, ["Libera", "BTN"])
    expect(count).toBe(2)
    expect(built.session.getState().networks.map((entry) => entry.name)).toEqual(expect.arrayContaining(["Libera", "BTN"]))
  })

  it("shows a settings change at once, sends one at a time, and ends on what the server saved", async () => {
    const built = await started([], { preferences: { ...defaultPreferences, revision: 3, statusMessages: "each" } })
    expect(built.session.getState().preferences).toEqual({ ...defaultPreferences, revision: 3, statusMessages: "each" })

    built.session.changePreferences({ statusMessages: "hidden" })
    built.session.changePreferences({ statusMessages: "grouped" })
    expect(built.session.getState().preferences.statusMessages).toBe("grouped")
    expect(built.settings.map((sent) => sent.change)).toEqual([{ statusMessages: "hidden" }])

    built.settings[0]?.resolve({ ...defaultPreferences, revision: 4, statusMessages: "hidden" })
    await built.flush()
    expect(built.settings.map((sent) => sent.change)).toEqual([{ statusMessages: "hidden" }, { statusMessages: "grouped" }])
    built.emit({ type: "preferences", preferences: { ...defaultPreferences, revision: 5, statusMessages: "grouped" } })
    built.settings[1]?.resolve({ ...defaultPreferences, revision: 5, statusMessages: "grouped" })
    await built.flush()
    expect(built.session.getState()).toMatchObject({
      preferences: { ...defaultPreferences, revision: 5, statusMessages: "grouped" },
      preferencesProblem: null,
    })
  })

  it("mutes a channel at once and takes it back with a reason when the server did not save it", async () => {
    const built = await started([], { buffers: [buffer(1, { unread: 3 }), buffer(2)] })
    const muted = () => built.session.getState().buffers.map((entry) => `${entry.name} ${entry.muted}`)
    built.session.mute({ buffer: 1 }, true)
    expect(muted()).toEqual(["#room1 true", "#room2 false"])
    built.emit({ type: "read", state: { buffer: 1, readUpTo: 0, unread: 4, mentions: 0 } })
    built.mutes[0]?.reject(new ApiError("offline", "no route"))
    await built.flush()
    expect(muted()).toEqual(["#room1 false", "#room2 false"])
    expect(built.session.getState().buffers[0]?.unread).toBe(4)
    expect(built.session.getState().notice).toBe("#room1 was not muted. Check the connection and try again.")
  })

  it("shows a chat's link preview choice at once and takes it back with a reason when the server did not save it", async () => {
    const built = await started([], { buffers: [buffer(1), buffer(2, { previews: "on" })] })
    const choices = () => built.session.getState().buffers.map((entry) => `${entry.name} ${entry.previews ?? "usual"}`)
    built.session.choosePreviews(1, "off")
    built.session.choosePreviews(2, "on")
    expect(choices()).toEqual(["#room1 off", "#room2 on"])
    expect(built.choices.map((entry) => entry.buffer)).toEqual([1])
    built.session.choosePreviews(2, undefined)
    built.choices[0]?.reject(new ApiError("offline", "no route"))
    built.choices[1]?.resolve(undefined)
    await built.flush()
    expect(choices()).toEqual(["#room1 usual", "#room2 usual"])
    expect(built.session.getState().notice).toBe("Link previews in #room1 did not change. Check the connection and try again.")
  })

  it.each([true, false])("restores only a saved room choice if a later edit fails (first saved: %s)", async (saved) => {
    const built = await started([])
    built.session.choosePreviews(1, "on")
    built.session.choosePreviews(1, "off")
    if (saved) built.choices[0]?.resolve(undefined)
    else built.choices[0]?.reject(new ApiError("offline", "no route"))
    await built.flush()
    built.choices[1]?.reject(new ApiError("offline", "no route"))
    await built.flush()
    const state = built.session.getState()
    expect(state.buffers[0]?.previews).toBe(saved ? "on" : undefined)
    expect(state.pendingPreviews.has(1)).toBe(false)
    expect(state.notice).toContain("Link previews in #room1 did not change")
  })

  it("rolls every pending room back to its last confirmation when a save expires the session", async () => {
    const built = await started([])
    built.session.choosePreviews(1, "on")
    built.session.choosePreviews(2, "on")
    built.emit({ type: "buffer", buffer: buffer(2, { previews: "off" }) })
    built.choices[0]?.reject(new ApiError("unauthorized", "expired", 401))
    await built.flush()
    expect(built.session.getState().auth).toBe("locked")
    await built.session.signIn({ username: "silt", password: "correct horse", rememberMe: false })
    expect(built.session.getState().buffers.map((room) => room.previews)).toEqual([undefined, "off"])
    expect(built.session.getState().pendingPreviews.size).toBe(0)
  })

  it("drops queued room choices on sign-out", async () => {
    const built = await started([])
    built.session.choosePreviews(1, "on")
    built.session.choosePreviews(1, "off")
    await built.session.signOut()
    await built.session.signIn({ username: "other", password: "other password", rememberMe: false })
    built.choices[0]?.resolve(undefined)
    await built.flush()
    expect(built.choices).toHaveLength(1)
    expect(built.session.getState().pendingPreviews.size).toBe(0)
  })

  it("keeps a confirmed room choice if the response gets lost", async () => {
    const built = await started([])
    built.session.choosePreviews(1, "on")
    built.emit({ type: "buffer", buffer: buffer(1, { previews: "on" }) })
    built.choices[0]?.reject(new ApiError("timeout", "slow"))
    await built.flush()
    expect(built.session.getState().buffers[0]?.previews).toBe("on")
    expect(built.session.getState().notice).toBeNull()
  })

  it("keeps a later room choice from another client when a save completes", async () => {
    const built = await started([])
    built.session.choosePreviews(1, "on")
    built.emit({ type: "buffer", buffer: buffer(1, { previews: "on" }) })
    built.emit({ type: "buffer", buffer: buffer(1, { previews: "off" }) })
    built.choices[0]?.resolve(undefined)
    await built.flush()
    expect(built.session.getState().buffers[0]?.previews).toBe("off")
  })

  it("keeps the newer preview choice when an older one fails after it", async () => {
    const built = await started([], { buffers: [buffer(1)] })
    built.session.choosePreviews(1, "on")
    built.session.choosePreviews(1, "off")
    expect(built.choices.map((entry) => entry.choice)).toEqual(["on"])
    built.emit({ type: "buffer", buffer: buffer(1, { previews: "on" }) })
    expect(built.session.getState().buffers[0]?.previews).toBe("off")
    built.choices[0]?.reject(new ApiError("timeout", "slow"))
    await built.flush()
    expect(built.choices.map((entry) => entry.choice)).toEqual(["on", "off"])
    built.choices[1]?.resolve(undefined)
    await built.flush()
    expect(built.session.getState().buffers[0]?.previews).toBe("off")
    expect(built.session.getState().notice).toBeNull()
  })

  it("keeps the newer choice when an older mute fails after it", async () => {
    const built = await started([])
    built.session.mute({ buffer: 2 }, true)
    built.session.mute({ buffer: 2 }, false)
    built.mutes[0]?.reject(new ApiError("timeout", "slow"))
    built.mutes[1]?.resolve(undefined)
    await built.flush()
    expect(built.session.getState().buffers.find((entry) => entry.id === 2)?.muted).toBe(false)
    expect(built.session.getState().notice).toBeNull()
  })

  it("mutes every room of a muted network at once, and leaves unmuting them to the server", async () => {
    const built = await started([], { buffers: [buffer(1, { muted: true }), buffer(2), buffer(3, { network: 2 })] })
    const muted = () => built.session.getState().buffers.map((entry) => `${entry.name} ${entry.muted}`)
    built.session.mute({ network: 1 }, true)
    expect(built.session.getState().networks[0]?.muted).toBe(true)
    expect(muted()).toEqual(["#room1 true", "#room2 true", "#room3 false"])
    built.mutes[0]?.reject(new ApiError("offline", "no route"))
    await built.flush()
    expect(built.session.getState().networks[0]?.muted).toBe(false)
    expect(muted()).toEqual(["#room1 true", "#room2 false", "#room3 false"])
    expect(built.session.getState().notice).toBe("Simnet was not muted. Check the connection and try again.")

    built.emit({ type: "network", status: { ...network, muted: true, revision: 6 } })
    built.session.mute({ network: 1 }, false)
    expect(built.session.getState().networks[0]?.muted).toBe(false)
    expect(muted()).toEqual(["#room1 true", "#room2 false", "#room3 false"])
  })

  it("keeps mentions that arrived after the read event when the request finishes late", async () => {
    const saved = { buffer: 2, readUpTo: 0, mentionsUpTo: 9, unread: 1, mentions: 0 }
    const request = Promise.withResolvers<typeof saved>()
    const { session, emit, flush } = await started([message(9, { buffer: 2, highlight: true })], { buffers: [
      buffer(1), buffer(2, { newest: 9, unread: 2, mentions: 1 }),
    ], head: 9 }, { markMentionsRead: () => request.promise })
    session.markMentionsRead()
    emit({ type: "read", state: saved })
    emit({ type: "message", message: message(10, { buffer: 2, highlight: true }) })
    request.resolve(saved)
    await flush()
    expect(session.getState().buffers[1]).toMatchObject({ newest: 10, mentionsUpTo: 9, unread: 2, mentions: 1 })
  })

  it("keeps failed conversations unread across networks and retries only those still waiting", async () => {
    const calls: number[][] = []
    const { session, flush } = await started([], {
      networks: [network, { ...network, id: 2, name: "Second" }, { ...network, id: 3, muted: true }],
      buffers: [
        buffer(1), buffer(2, { newest: 9, unread: 4, mentions: 1, readVersion: 2 }),
        buffer(3, { network: 2, kind: "query", newest: 7, unread: 2, mentions: 2 }),
        buffer(4, { newest: 8, unread: 1, muted: true }), buffer(5, { newest: 5, unread: 1, network: 3 }),
        buffer(6, { newest: 6, unread: 1, closed: true }), buffer(7, { newest: 4, unread: 1, kind: "server" }),
      ],
    }, {
      markRead: (room, through, version) => {
        calls.push([room, through, version])
        if (room === 3 && calls.length === 2) return Promise.reject(new Error("offline"))
        return Promise.resolve({ buffer: room, readVersion: version, readUpTo: through, unread: 0, mentions: 0 })
      },
    })
    const room = (id: number) => session.getState().buffers.find(entry => entry.id === id)
    const markAll = () => session.markAllRead([2, 3])
    markAll()
    markAll()
    await flush()
    expect(calls).toEqual([[2, 9, 2], [3, 7, 0]])
    expect(room(2)).toMatchObject({ readUpTo: 9, unread: 0, mentions: 0 })
    expect(room(3)).toMatchObject({ readUpTo: 0, unread: 2, mentions: 2 })
    expect(session.getState().notice).toContain("read")
    markAll()
    await flush()
    expect(calls.slice(2)).toEqual([[3, 7, 0]])
    expect(room(3)).toMatchObject({ readUpTo: 7, unread: 0, mentions: 0 })
  })

  it("keeps a message that arrived while marking all conversations as read", async () => {
    const saved = { buffer: 2, readUpTo: 8, unread: 0, mentions: 0 }
    const request = Promise.withResolvers<typeof saved>()
    const { session, emit, flush } = await started([message(8, { buffer: 2 })], { head: 8, buffers: [
      buffer(1), buffer(2, { newest: 8, unread: 1 }),
    ] }, { markRead: () => request.promise })
    session.markAllRead([2])
    expect(session.getState().buffers[1]?.unread).toBe(1)
    emit({ type: "read", state: saved })
    emit({ type: "message", message: message(9, { buffer: 2, highlight: true }) })
    request.resolve(saved)
    await flush()
    expect(session.getState().buffers[1]).toMatchObject({ newest: 9, readUpTo: 8, unread: 1, mentions: 1 })
  })

  describe("mentions on screen", () => {
    const mention = (id: number) => message(id, { buffer: 2, highlight: true })
    const log = [mention(5), message(6, { buffer: 2 }), mention(7), message(8, { buffer: 2 })]
    const waiting = buffer(2, { readUpTo: 4, newest: 8, unread: 4, mentions: 2 })
    async function opened(answer = (): Promise<never> => new Promise(() => undefined)) {
      const calls: unknown[] = []
      const built = await started(log, { buffers: [buffer(1), waiting] }, {
        readMentions: (room, ids, version) => {
          calls.push([room, ids, version])
          return answer()
        },
      })
      built.session.jump(2, 7)
      await built.flush()
      built.session.follow(2, false)
      return { ...built, calls, room: () => built.session.getState().buffers.find(entry => entry.id === 2) }
    }

    it("reads only the mention a jump landed on and leaves the conversation unread", async () => {
      const { session, runTimers, emit, reads, calls, room } = await opened()
      session.showMentions(2, [7])
      expect(calls).toEqual([])
      runTimers()
      expect(calls).toEqual([[2, [7], 0]])
      emit({ type: "read", state: { buffer: 2, readUpTo: 4, readMentions: [7], unread: 3, mentions: 1 } })
      expect(room()).toMatchObject({ readUpTo: 4, readMentions: [7], unread: 3, mentions: 1 })
      session.showMentions(2, [5, 7])
      runTimers()
      expect(calls.slice(1)).toEqual([[2, [5], 0]])
      expect(reads).toEqual([])
    })

    it("ignores a mention that scrolls past", async () => {
      const { session, runTimers, calls } = await opened()
      session.showMentions(2, [5])
      session.showMentions(2, [])
      runTimers()
      session.showMentions(2, [5])
      session.open(1)
      runTimers()
      expect(calls).toEqual([])
    })

    it("keeps waiting on the same mention while the conversation moves", async () => {
      const { session, timers } = await opened()
      session.showMentions(2, [7])
      const waits = timers.length
      session.showMentions(2, [7])
      expect(timers.length).toBe(waits)
    })

    it("gives each mention its own wait", async () => {
      const { session, timers, runTimers, calls } = await opened()
      session.showMentions(2, [7])
      const wait = timers.at(-1)
      session.showMentions(2, [5, 7])
      expect(wait?.cancelled).toBe(false)
      wait?.run()
      expect(calls).toEqual([[2, [7], 0]])
      session.showMentions(2, [5])
      runTimers()
      expect(calls.slice(1)).toContainEqual([2, [5], 0])
    })

    it("drops only the mention that left", async () => {
      const { session, runTimers, calls } = await opened()
      session.showMentions(2, [5, 7])
      session.showMentions(2, [7])
      runTimers()
      expect(calls).toEqual([[2, [7], 0]])
    })

    it("starts the wait over after a visit to another conversation", async () => {
      const { session, timers, runTimers, calls } = await opened()
      session.showMentions(2, [7])
      const wait = timers.at(-1)
      session.open(1)
      expect(wait?.cancelled).toBe(true)
      session.open(2)
      runTimers()
      expect(calls).toEqual([[2, [7], 0]])
    })

    it("waits for focus", async () => {
      const { session, runTimers, calls } = await opened()
      session.attend(false)
      session.showMentions(2, [7])
      runTimers()
      expect(calls).toEqual([])
      session.attend(true)
      runTimers()
      expect(calls).toEqual([[2, [7], 0]])
    })

    it("holds a mention marked unread on screen until the conversation is opened again", async () => {
      const { session, runTimers, emit, calls } = await opened()
      emit({ type: "read", state: { buffer: 2, readUpTo: 6, readVersion: 1, unread: 2, mentions: 1 } })
      session.showMentions(2, [7])
      runTimers()
      expect(calls).toEqual([])
      session.open(1)
      session.open(2)
      session.showMentions(2, [7])
      runTimers()
      expect(calls).toEqual([[2, [7], 1]])
    })

    it("tries again after a reconnect", async () => {
      const { session, runTimers, flush, emit, link, calls } = await opened(() => Promise.reject(new Error("offline")))
      session.showMentions(2, [7])
      runTimers()
      await flush()
      link("reconnecting")
      link("live")
      emit({ type: "snapshot", resumed: true, snapshot: { networks: [network], buffers: [buffer(1), waiting], head: 8, preferences: defaultPreferences } })
      runTimers()
      expect(calls).toEqual([[2, [7], 0], [2, [7], 0]])
    })
  })

  it("marks only counted mentions through the known head and lets failed rooms retry", async () => {
    const calls: number[][] = []
    const { session, flush } = await started([], { buffers: [
      buffer(1), buffer(2, { newest: 9, unread: 4, mentions: 1, readVersion: 2 }),
      buffer(3, { newest: 5, unread: 1, mentions: 1, muted: true }),
      buffer(4, { newest: 6, unread: 1 }), buffer(5, { newest: 7, unread: 2, mentions: 2 }),
    ] }, {
      markMentionsRead: (room, through, version) => {
        calls.push([room, through, version])
        if (room === 5) return Promise.reject(new Error("offline"))
        return Promise.resolve({ buffer: room, readVersion: version, readUpTo: 0, mentionsUpTo: through, unread: 3, mentions: 0 })
      },
    })
    session.markMentionsRead()
    session.markMentionsRead()
    expect(session.getState().markingMentions).toBe(true)
    await flush()
    expect(calls).toEqual([[2, 9, 2], [5, 7, 0]])
    expect(session.getState().buffers[1]).toMatchObject({ readUpTo: 0, mentionsUpTo: 9, unread: 3, mentions: 0 })
    expect(session.getState().buffers[4]?.mentions).toBe(2)
    expect(session.getState().notice).toContain("mentions")
    expect(session.getState().markingMentions).toBe(false)
    session.markMentionsRead()
    await flush()
    expect(calls.slice(2)).toEqual([[5, 7, 0]])
  })

  it.each(["mentions", "mixed failures", "another request"])("lets the same user retry marking mentions after expiry from %s", async (source) => {
    const saved = { buffer: 2, readUpTo: 0, mentionsUpTo: 9, unread: 0, mentions: 0 }
    const old = Promise.withResolvers<typeof saved>()
    const retry = Promise.withResolvers<typeof saved>()
    const rooms = [buffer(1), buffer(2, { newest: 9, unread: 1, mentions: 1 })]
    const snapshot = { networks: [network], buffers: rooms, head: 9, preferences: defaultPreferences }
    const expired = new ApiError("unauthorized", "expired", 401)
    const buffers = source === "mixed failures" ? [...rooms, buffer(3, { newest: 8, unread: 1, mentions: 1 })] : rooms
    let calls = 0
    const { session, flush, choices, link, emit } = await started([message(9, { buffer: 2, highlight: true })], { buffers }, {
      markMentionsRead: room => {
        if (room === 3) return Promise.reject(expired)
        calls++
        return calls === 1 ? old.promise : retry.promise
      },
    })
    session.markMentionsRead()
    if (source === "another request") {
      session.choosePreviews(1, "off")
      choices[0]!.reject(expired)
    } else old.reject(source === "mentions" ? expired : new Error("offline"))
    await flush()
    expect(session.getState().auth).toBe("locked")
    await session.signIn({ username: "silt", password: "local fixture", rememberMe: false })
    link("live")
    emit({ type: "snapshot", resumed: false, snapshot })
    expect(session.getState().markingMentions).toBe(false)
    session.markMentionsRead()
    expect(calls).toBe(2)
    if (source === "another request") old.resolve(saved)
    await flush()
    expect(session.getState().markingMentions).toBe(true)
    expect(session.getState().buffers[1]?.mentions).toBe(1)
    retry.resolve(saved)
    await flush()
    expect(session.getState().markingMentions).toBe(false)
    expect(session.getState().buffers[1]?.mentions).toBe(0)
  })

  it("marks a room as read from its menu without opening it", async () => {
    const built = await started([], { buffers: [buffer(1), buffer(2, { newest: 9, unread: 4, mentions: 1 })] })
    built.session.markRead(2)
    expect(built.session.getState().buffers[1]).toMatchObject({ readUpTo: 9, unread: 0, mentions: 0 })
    built.runTimers()
    await built.flush()
    expect(built.reads).toEqual([{ buffer: 2, upTo: 9 }])
  })

  it("warns when an older server omits the emoji choices queued behind another save", async () => {
    const requests: unknown[] = []
    const { changePreferences } = createApi({
      exchange: (_method, _path, { body }) => {
        requests.push(body)
        return Promise.resolve({ status: 200, payload: { revision: 1 } })
      },
    })
    const built = await started([], {}, { changePreferences })
    const first: PreferencesChange = { emojiTone: 3, emoticons: true }
    const last: PreferencesChange = { emojiTone: 0, emoticons: false }
    built.session.changePreferences(first)
    built.session.changePreferences(last)
    await built.flush()
    await built.flush()
    expect(requests).toEqual([first, last])
    expect(built.session.getState().preferencesProblem).toBeTruthy()
    expect(built.session.getState().notice).toContain("skin tone")
  })

  it("shows a notice in chat when a skin tone cannot be saved", async () => {
    const built = await started([])
    built.session.changePreferences({ emojiTone: 3 })
    built.settings[0]?.reject(new ApiError("offline", "no route"))
    await built.flush()
    expect(built.session.getState()).toMatchObject({ preferences: defaultPreferences, notice: "Could not save your skin tone." })
  })

  it("takes back a settings change the server did not save, and follows changes made elsewhere", async () => {
    const built = await started([])
    built.session.changePreferences({ statusMessages: "hidden" })
    built.settings[0]?.reject(new ApiError("offline", "no route"))
    await built.flush()
    expect(built.session.getState()).toMatchObject({ preferences: defaultPreferences, preferencesProblem: "That setting was not saved. Check the connection and try again." })

    built.session.changePreferences({ statusMessages: "each" })
    built.settings[1]?.reject(new ApiError("rejected", "statusMessages must be grouped, each or hidden", 400))
    await built.flush()
    expect(built.session.getState().preferencesProblem).toBe("statusMessages must be grouped, each or hidden")

    built.emit({ type: "preferences", preferences: { ...defaultPreferences, revision: 9, statusMessages: "hidden" } })
    expect(built.session.getState().preferences).toEqual({ ...defaultPreferences, revision: 9, statusMessages: "hidden" })
  })
})

describe("IRC operator sign-in", () => {
  const connected = { ...network, connection: "first" }
  const rooms = { networks: [connected], buffers: [buffer(1), buffer(2)] }

  it("keeps the password prompt closed on HTTP without disabling other commands", async () => {
    const { session, sends } = await started([], rooms, {
      checkOperatorTransport: () => { throw new ApiError("rejected", "Use HTTPS") },
    })
    await expect(session.command(1, "/oper simop")).rejects.toThrow("Use HTTPS")
    expect(session.getState().operatorPrompt).toBeNull()
    await session.signInOperator("simop", "fixture")
    const sending = session.command(1, "/motd")
    expect(sends.map((request) => request.body.text)).toEqual(["/motd"])
    sends[0]?.resolve({ messages: [], partial: false })
    await sending
  })

  it("uses only the active connection and waits for network status to show privileges", async () => {
    let count = 0
    const { session, sends, emit } = await started([], rooms, {
      signInOperator: (id, connection, name, password) => {
        count++
        expect([id, connection, name]).toEqual([1, "first", "simop"])
        expect(password === "  loopback only  ").toBe(true)
        return Promise.resolve(undefined)
      },
    })
    await session.command(1, " /OpEr   simop ")
    expect(session.getState().operatorPrompt).toMatchObject({ name: "simop", network: 1, busy: false })
    const pending = session.signInOperator(" \u0085simop\u0085 ", "  loopback only  ")
    expect(session.getState().operatorPrompt?.busy).toBe(true)
    expect(JSON.stringify(session.getState()).includes("loopback only")).toBe(false)
    await session.signInOperator("duplicate", "other")
    await pending
    expect(count).toBe(1)
    expect(sends).toHaveLength(0)
    expect(session.getState().operatorPrompt).toBeNull()
    expect(session.getState().networks[0]?.operator).toBeUndefined()
    emit({ type: "network", status: { ...connected, operator: true, revision: 6 } })
    expect(session.getState().networks[0]?.operator).toBe(true)
    emit({ type: "network", status: { ...connected, connection: "second", revision: 7 } })
    expect(session.getState().networks[0]?.operator).toBeUndefined()
  })

  it("clears an unconfirmed sign-in when the same connection gains privileges", async () => {
    const other = { ...network, id: 2, connection: "other" }
    const { session, emit } = await started([], { ...rooms, networks: [connected, other] }, {
      signInOperator: () => Promise.reject(new ApiError("timeout", "timeout", 504)),
    })
    await session.command(1, "/oper simop")
    await session.signInOperator("simop", "fixture")
    emit({ type: "network", status: { ...other, operator: true, revision: 6 } })
    expect(session.getState().operatorPrompt?.error).toContain("didn’t confirm")
    emit({ type: "network", status: { ...connected, operator: true, revision: 6 } })
    expect(session.getState().operatorPrompt).toBeNull()

    await session.command(1, "/oper again")
    emit({ type: "network", status: { ...connected, operator: true, revision: 7 } })
    expect(session.getState().operatorPrompt?.name).toBe("again")
    await session.signInOperator("again", "fixture")
    expect(session.getState().operatorPrompt?.error).toContain("didn’t confirm")
  })

  it("recognizes a grant that arrives before the timeout reaches the form", async () => {
    const answer = Promise.withResolvers<undefined>()
    const { session, emit } = await started([], rooms, { signInOperator: () => answer.promise })
    await session.command(1, "/oper simop")
    const pending = session.signInOperator("simop", "fixture")
    emit({ type: "network", status: { ...connected, operator: true, revision: 6 } })
    answer.reject(new ApiError("timeout", "timeout"))
    await pending
    expect(session.getState().operatorPrompt).toBeNull()
  })

  it("explains an unprotected connection or an outstanding sign-in without reflecting input", async () => {
    let status = 412
    const { session, emit } = await started([], rooms, {
      signInOperator: () => Promise.reject(new ApiError("rejected", "private", status)),
    })
    await session.command(1, "/oper simop")
    await session.signInOperator("simop", "fixture")
    expect(session.getState().operatorPrompt?.error).toContain("TLS")
    status = 429
    await session.signInOperator("simop", "fixture")
    expect(session.getState().operatorPrompt?.error).toContain("previous sign-in")
    expect(JSON.stringify(session.getState())).not.toContain("private")
    emit({ type: "network", status: { ...connected, operator: true, revision: 6 } })
    expect(session.getState().operatorPrompt).toBeNull()
  })

  it("keeps a new form open when an earlier submission gains privileges", async () => {
    const answer = Promise.withResolvers<undefined>()
    const { session, emit } = await started([], rooms, { signInOperator: () => answer.promise })
    await session.command(1, "/oper simop")
    const first = session.signInOperator("simop", "fixture")
    session.cancelOperator()
    await session.command(1, "/oper again")
    emit({ type: "network", status: { ...connected, operator: true, revision: 6 } })
    answer.reject(new ApiError("timeout", "timeout", 504))
    await first
    expect(session.getState().operatorPrompt).toMatchObject({ name: "again", error: null, busy: false })
  })

  it("cancels on a room, connection or session change and ignores a late refusal", async () => {
    let count = 0
    const refusal = Promise.withResolvers<undefined>()
    const { session, link, emit } = await started([], rooms, {
      signInOperator: () => { count++; return refusal.promise },
    })
    await session.command(1, "/oper")
    session.cancelOperator()
    await session.signInOperator("simop", "discarded")
    expect(count).toBe(0)
    await session.command(1, "/oper")
    session.open(2)
    expect(session.getState().operatorPrompt).toBeNull()
    await expect(session.command(1, "/oper")).rejects.toThrow("Connect")
    await session.command(2, "/oper")
    emit({ type: "network", status: { ...connected, connection: "second", revision: 6 } })
    expect(session.getState().operatorPrompt).toBeNull()
    await session.command(2, "/oper")
    const first = session.signInOperator("simop", "once")
    link("reconnecting")
    expect(session.getState().operatorPrompt).toBeNull()
    await expect(session.command(2, "/oper")).rejects.toThrow("Connect")
    link("live")
    await session.command(2, "/oper")
    refusal.reject(new ApiError("rejected", "once", 409))
    await first
    expect(session.getState().operatorPrompt).toMatchObject({ name: "", error: null, busy: false })
    expect(count).toBe(1)
  })

  it("keeps passwords and server diagnostics out of errors and pending sends", async () => {
    let count = 0
    const { session, sends } = await started([], rooms, {
      signInOperator: (_id, _connection, _name, password) => {
        count++
        return Promise.reject(new ApiError("timeout", password, count === 1 ? 409 : 504))
      },
    })
    for (const text of ["/oper simop private", "/oper simop\u0085private", " /rAw @x=y :source OpEr simop private", "/QUOTE  OPER simop private"]) {
      await expect(session.command(1, text)).rejects.toThrow("sign-in form")
      session.send(1, { text, quote: "auto" })
    }
    await session.command(1, "/oper")
    await session.signInOperator("two words", "private")
    await session.signInOperator("simop\u0085private", "private")
    expect(count).toBe(0)
    await session.signInOperator("simop", "private")
    expect(session.getState().operatorPrompt?.error).toContain("rejected")
    await session.signInOperator("simop", "private")
    expect(session.getState().operatorPrompt?.error).toContain("didn’t confirm")
    expect(JSON.stringify(session.getState()).includes("private")).toBe(false)
    expect(session.getState().timelines.get(1)?.pending).toEqual([])
    expect(sends).toHaveLength(0)
    expect(count).toBe(2)
  })
})

describe("signing in", () => {
  const signedOut = () => Promise.reject(new ApiError("unauthorized", "sign in first", 401))

  it("keeps the requested message through sign-in and a provider retry", async () => {
    const { session, emit, flush } = rig([message(5, { buffer: 2 })], {
      me: signedOut,
      setupState: (retry) => Promise.resolve({ setupRequired: false, mode: "both", oidcAvailable: !!retry }),
    })
    session.queueNotification(2, 5)
    session.start()
    await flush()
    await session.retryProvider()
    expect(session.getState().notification).toEqual({ buffer: 2, message: 5 })
    expect(session.followNotification()).toBe(false)
    await session.signIn({ username: "silt", password: "example", rememberMe: false })
    emit({
      type: "snapshot", resumed: false,
      snapshot: { networks: [network], buffers: [buffer(1), buffer(2)], head: 5, preferences: defaultPreferences },
    })
    expect(session.followNotification()).toBe(true)
    await flush()
    expect(session.getState().timelines.get(2)?.target?.row).toBe(5)
  })

  it("offers the configured provider on arrival and after signing out", async () => {
    for (const me of [signedOut, () => Promise.resolve({ username: "silt", uploadLimit, oidc: true })]) {
      const built = rig([], { me, setupState: () => Promise.resolve({ setupRequired: false, oidc: true }) })
      built.session.start()
      await built.flush()
      if (built.session.getState().auth === "open") await built.session.signOut()
      expect(built.session.getState()).toMatchObject({ auth: "locked", access: { mode: "both", oidcAvailable: true } })
    }
  })

  it("refreshes the available methods after signing out", async () => {
    const built = rig([], {
      me: () => Promise.resolve({ username: "silt", uploadLimit, mode: "both", method: "oidc", oidcAvailable: true }),
      setupState: () => Promise.resolve({ setupRequired: false, mode: "oidc", oidcAvailable: false }),
    })
    built.session.start()
    await built.flush()
    await built.session.signOut()
    await built.flush()
    expect(built.session.getState()).toMatchObject({ auth: "locked", method: null, access: { mode: "oidc", oidcAvailable: false } })
  })

  it("rechecks discovery without falling back to a password", async () => {
    const built = rig([], {
      me: signedOut,
      setupState: (retry) => Promise.resolve({ setupRequired: false, mode: "oidc", oidcAvailable: !!retry, autoRedirect: true }),
    })
    built.session.start()
    await built.flush()
    expect(built.session.getState().access).toMatchObject({ mode: "oidc", oidcAvailable: false, autoRedirect: true })
    await built.session.retryProvider()
    expect(built.session.getState().access).toMatchObject({ mode: "oidc", oidcAvailable: true })
  })

  it("asks for the account on a new server, and opens the chat as soon as it is made", async () => {
    const built = rig([], { me: signedOut, setupState: () => Promise.resolve({ setupRequired: true }) })
    built.session.start()
    await built.flush()
    expect(built.session.getState().auth).toBe("setup")
    await built.session.setUp({ username: "silt", password: "correct horse" })
    expect(built.session.getState()).toMatchObject({ auth: "open", username: "silt" })
    built.link("live")
    expect(built.session.getState().link).toBe("live")
  })

  it("asks to sign in once the account exists, and opens with the name the server knows", async () => {
    const built = rig([], { me: signedOut, signIn: () => Promise.resolve({ username: "Silt", uploadLimit }) })
    built.session.start()
    await built.flush()
    expect(built.session.getState().auth).toBe("locked")
    await built.session.signIn({ username: "silt", password: "correct horse", rememberMe: true })
    expect(built.session.getState()).toMatchObject({ auth: "open", username: "Silt" })
  })

  it("keeps the sign-in form when the password is wrong", async () => {
    const built = rig([], { me: signedOut, signIn: () => Promise.reject(new ApiError("unauthorized", "wrong username or password", 401)) })
    built.session.start()
    await built.flush()
    await expect(built.session.signIn({ username: "silt", password: "wrong", rememberMe: false })).rejects.toThrow("wrong username or password")
    expect(built.session.getState().auth).toBe("locked")
  })

  it("says the server is unreachable when it cannot ask who is signed in", async () => {
    for (const accounts of [
      { me: () => Promise.reject(new ApiError("offline", "The server cannot be reached.")) },
      { me: signedOut, setupState: () => Promise.reject(new ApiError("timeout", "slow")) },
    ]) {
      const built = rig([], accounts)
      built.session.start()
      await built.flush()
      expect(built.session.getState().auth).toBe("unreachable")
    }
  })

  it("goes back to the sign-in form when the stream returns after the sign-in ended elsewhere", async () => {
    let signedIn = true
    const built = rig([], { me: () => (signedIn ? Promise.resolve({ username: "silt", uploadLimit }) : signedOut()) })
    built.session.start()
    await built.flush()
    built.link("live")
    signedIn = false
    built.link("reconnecting")
    await built.flush()
    expect(built.session.getState()).toMatchObject({ auth: "locked", link: "idle", username: "silt" })
  })

  it("keeps live chat on the device changing its password when the old stream ends before the cookie arrives", async () => {
    const change = Promise.withResolvers<{ username: string; uploadLimit: number }>()
    let current = true
    const account = { username: "silt", uploadLimit }
    const built = await started([message(1)], {}, {
      changePassword: () => change.promise,
      me: () => current ? Promise.resolve(account) : signedOut(),
    })
    const changing = built.session.changePassword("before", "after")
    built.emit({ type: "message", message: message(2) })
    current = false
    built.link("reconnecting")
    await built.flush()
    expect(built.session.getState().auth).toBe("open")
    current = true
    change.resolve(account)
    await changing
    built.link("live")
    built.emit({ type: "message", message: message(3) })
    await built.flush()
    expect(built.session.getState()).toMatchObject({ auth: "open", link: "live" })
    expect(messagesOf(built.session.getState().timelines.get(1)!).map((line) => line.id)).toEqual([1, 2, 3])
  })

  it("ignores a late refusal for the previous cookie after a password change", async () => {
    const probe = Promise.withResolvers<never>()
    const account = { username: "silt", uploadLimit }
    let oldCookie = false
    const built = await started([], {}, {
      me: () => oldCookie ? probe.promise : Promise.resolve(account),
      changePassword: () => Promise.resolve(account),
    })
    oldCookie = true
    built.link("reconnecting")
    oldCookie = false
    await built.session.changePassword("before", "after")
    probe.reject(new ApiError("unauthorized", "sign in first", 401))
    await built.flush()
    expect(built.session.getState().auth).toBe("open")
  })

  it.each(["during", "after"])("keeps chat open when a read receipt from the old session is refused %s renewal", async (when) => {
    const change = Promise.withResolvers<{ username: string; uploadLimit: number }>()
    const read = Promise.withResolvers<never>()
    let sent = false
    const built = await started([message(1)], {}, {
      changePassword: () => change.promise,
      markRead: () => { sent = true; return read.promise },
    })
    const changing = built.session.changePassword("before", "after")
    built.emit({ type: "message", message: message(2) })
    built.session.markRead(1)
    built.runTimers()
    expect(sent).toBe(true)
    const refuse = () => read.reject(new ApiError("unauthorized", "expired", 401))
    if (when === "during") refuse()
    await built.flush()
    change.resolve({ username: "silt", uploadLimit })
    await changing
    if (when === "after") refuse()
    await built.flush()
    expect(built.session.getState()).toMatchObject({ auth: "open", link: "live" })
  })

  it.each([
    ["live", true], ["reconnecting", true], ["reconnecting", false],
  ] as const)("locks a revoked device on a refused password change while %s (offline check: %s)", async (link, offline) => {
    const change = Promise.withResolvers<never>()
    let revoked = false
    const built = await started([], {}, {
      me: () => {
        if (!revoked) return Promise.resolve({ username: "silt", uploadLimit })
        return offline ? Promise.reject(new ApiError("offline", "offline")) : signedOut()
      },
      changePassword: () => change.promise,
    })
    const changing = built.session.changePassword("before", "after")
    revoked = true
    built.link(link)
    change.reject(new ApiError("unauthorized", "sign in first", 401))
    await expect(changing).rejects.toThrow("sign in first")
    await built.flush()
    expect(built.session.getState().auth).toBe("locked")
  })

  it("rechecks a background refusal if the password response never arrives", async () => {
    const change = Promise.withResolvers<never>()
    let revoked = false
    const built = await started([], {}, {
      changePassword: () => change.promise,
      me: () => revoked ? signedOut() : Promise.resolve({ username: "silt", uploadLimit }),
    })
    const changing = built.session.changePassword("before", "after")
    revoked = true
    built.session.changePreferences({ gatherMuted: true })
    built.settings[0]!.reject(new ApiError("unauthorized", "expired", 401))
    await built.flush()
    expect(built.session.getState().auth).toBe("open")
    change.reject(new ApiError("timeout", "timeout"))
    await expect(changing).rejects.toThrow("timeout")
    await built.flush()
    expect(built.session.getState().auth).toBe("locked")
  })

  it("checks again when the first account check during reconnect fails offline", async () => {
    let calls = 0
    const built = await started([], {}, { me: () => {
      if (++calls === 1) return Promise.resolve({ username: "silt", uploadLimit, localHosting: hosting })
      if (calls === 2) return Promise.reject(new ApiError("offline", "offline"))
      return signedOut()
    } })
    built.link("reconnecting")
    await built.flush()
    expect(built.session.getState().auth).toBe("open")
    built.link("reconnecting")
    await built.flush()
    expect(built.session.getState().auth).toBe("locked")
  })

  it("opens a new stream before the previous sign-in's password change finishes", async () => {
    const change = Promise.withResolvers<never>()
    const built = await started([], {}, { changePassword: () => change.promise })
    const changing = built.session.changePassword("before", "after")
    await built.session.signOut()
    await built.session.signIn({ username: "silt", password: "local fixture", rememberMe: false })
    expect(built.hold()).toBeUndefined()
    built.link("live")
    change.reject(new ApiError("unauthorized", "expired", 401))
    await expect(changing).rejects.toThrow("expired")
    expect(built.session.getState()).toMatchObject({ auth: "open", link: "live" })
  })

  it.each([
    ["offline", "The server cannot be reached."],
    ["timeout", "The server took too long to answer."],
    ["unavailable", "The server answered 503."],
    ["rejected", "Sign-out failed."],
  ] as const)("keeps the browser signed in when sign out fails (%s)", async (failure, reason) => {
    const { session } = await started([message(1)], {}, {
      signOut: () => Promise.reject(new ApiError(failure, reason)),
    })
    await expect(session.submitForm(session.signOut())).rejects.toMatchObject({
      failure, message: reason + " You’re still signed in.",
    })
    expect(session.getState()).toMatchObject({ auth: "open", username: "silt" })
  })

  it("finishes a pending logout before opening a new session after expiry", async () => {
    const logout = Promise.withResolvers<undefined>()
    const built = rig([message(1)], { signOut: () => logout.promise })
    const enter = async () => {
      built.link("live")
      built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(1)], head: 1, preferences: defaultPreferences } })
      await built.flush()
    }
    built.session.start()
    await built.flush()
    await enter()
    built.session.send(1, { text: "discard on logout", quote: "never" })
    const leaving = built.session.signOut()
    built.session.choosePreviews(1, "off")
    built.choices[0]!.reject(new ApiError("unauthorized", "expired", 401))
    await built.flush()
    expect(built.session.getState().auth).toBe("locked")
    const signingIn = built.session.signIn({ username: "silt", password: "local fixture", rememberMe: false })
    await built.flush()
    expect(built.session.getState().auth).toBe("locked")
    logout.resolve(undefined)
    await Promise.all([leaving, signingIn])
    await enter()
    expect(built.session.getState().auth).toBe("open")
    expect(built.session.getState().timelines.get(1)?.pending).toEqual([])
    built.session.send(1, { text: "new session", quote: "never" })
    expect(built.session.getState().timelines.get(1)?.pending).toMatchObject([{ text: "new session" }])
  })

  it.each(["same", "other", "logout"])("never retries a waiting send automatically across sign-in (%s)", async (path) => {
    const built = await started([message(1)])
    const replyTo = { to: 1, nick: "zeph", snippet: "line 1" }
    built.session.send(1, { text: "wait for me", replyTo, quote: "always" })
    built.sends[0]?.reject(new ApiError("offline", "Lost connection"))
    await built.flush()
    expect(built.session.getState().timelines.get(1)?.pending[0]?.status).toBe("waiting")
    if (path === "logout") await built.session.signOut()
    else {
      built.session.choosePreviews(1, "off")
      built.choices[0]?.reject(new ApiError("unauthorized", "expired", 401))
      await built.flush()
    }
    expect(built.session.getState().auth).toBe("locked")
    expect(built.timers.some(timer => timer.delayMs === 1500 && !timer.cancelled)).toBe(false)
    expect(built.sends).toHaveLength(1)
    await built.session.signIn({ username: path === "other" ? "elm" : "silt", password: "local fixture", rememberMe: false })
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(1)], head: 1, preferences: defaultPreferences } })
    await built.flush()
    built.runTimers()
    expect(built.sends).toHaveLength(1)
    const pending = built.session.getState().timelines.get(1)?.pending
    if (path === "same") {
      expect(pending).toMatchObject([{ tag: "tag-1", text: "wait for me", quote: "always", reply: replyTo, status: "failed" }])
    } else expect(pending).toEqual([])
    built.session.resend(1, "tag-1")
    expect(built.sends).toHaveLength(path === "same" ? 2 : 1)
    if (path === "same") expect(built.sends[1]?.body).toEqual(built.sends[0]?.body)
  })

  it("keeps the original retry after a send expires sign-in and a prior request fails late", async () => {
    const built = await started([])
    built.session.send(1, { text: "first", quote: "auto" })
    built.session.send(2, { text: "second", quote: "auto" })
    built.sends[1]?.reject(new ApiError("unauthorized", "expired", 401))
    await built.flush()
    expect(built.session.getState().auth).toBe("locked")
    await built.session.signIn({ username: "silt", password: "local fixture", rememberMe: false })
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(1), buffer(2)], head: 0, preferences: defaultPreferences } })
    await built.flush()
    built.session.open(2)
    expect(built.session.getState().timelines.get(2)?.pending[0]).toMatchObject({ tag: "tag-2", status: "failed" })
    built.session.open(1)
    built.sends[0]?.reject(new ApiError("timeout", "Lost acknowledgement"))
    await built.flush()
    built.runTimers()
    expect(built.sends).toHaveLength(2)
    expect(built.session.getState().timelines.get(1)?.pending[0]).toMatchObject({ tag: "tag-1", status: "failed" })
  })

  it.each(["live", "locked", "after"])("removes a confirmed message before its room reopens (%s)", async (when) => {
    const built = await started([message(when === "live" ? 1 : 8)])
    built.session.send(2, { text: "delivered", quote: "never" })
    built.session.choosePreviews(1, "off")
    built.choices[0]?.reject(new ApiError("unauthorized", "expired", 401))
    await built.flush()
    const echo = message(7, { buffer: 2, text: "delivered", clientTag: "tag-1#2", self: true })
    const confirm = () => built.sends[0]?.resolve({ messages: [echo], partial: when === "locked" })
    if (when === "locked") confirm()
    await built.flush()
    await built.session.signIn({ username: "silt", password: "local fixture", rememberMe: false })
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(1), buffer(2)], head: when === "live" ? 1 : 8, preferences: defaultPreferences } })
    if (when === "live") built.emit({ type: "message", message: echo })
    if (when === "after") confirm()
    await built.flush()
    built.session.open(2)
    expect(built.session.getState().timelines.get(2)?.pending).toEqual([])
    if (when === "locked") expect(built.session.getState().notice).toContain("Only the first lines")
  })

  it.each(["mute", "read", "probe", "preferences", "command", "moderate"])("ignores an expired %s request from a previous sign-in", async (request) => {
    const late = Promise.withResolvers<never>()
    let checking = false
    const built = rig([message(8, { buffer: 2 })], {
      me: () => checking ? late.promise : Promise.resolve({ username: "silt", uploadLimit }),
      markRead: () => late.promise,
      moderate: () => late.promise,
    })
    const enter = async () => {
      built.link("live")
      built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(1), buffer(2, { newest: 8 })], head: 8, preferences: defaultPreferences } })
      await built.flush()
    }
    built.session.start()
    await built.flush()
    await enter()
    checking = true
    const command = request === "command" ? built.session.command(1, "/join #room2").catch(() => {}) : null
    const moderation = request === "moderate" ? built.session.moderate(1, { kind: "voice", nick: "ash" }).catch(() => {}) : null
    if (request === "probe") built.link("reconnecting")
    if (request === "mute") built.session.mute({ buffer: 2 }, true)
    if (request === "preferences") built.session.changePreferences({ gatherMuted: true })
    if (request === "read") built.session.markRead(2)
    built.runTimers()
    built.session.send(1, { text: "pending", quote: "never" })
    const expired = new ApiError("unauthorized", "expired", 401)
    built.sends.at(-1)!.reject(expired)
    await built.flush()
    expect(built.session.getState().auth).toBe("locked")
    await built.session.signIn({ username: "elm", password: "local fixture", rememberMe: false })
    await enter()
    if (request === "mute") built.mutes[0]!.reject(expired)
    else if (request === "preferences") built.settings[0]!.reject(expired)
    else if (request === "command") built.sends[0]!.reject(expired)
    else late.reject(expired)
    await Promise.all([command, moderation])
    await built.flush()
    expect(built.session.getState().auth).toBe("open")
  })

  it("keeps late command and network results out of another account", async () => {
    const built = await started([])
    const command = built.session.command(1, "/join #room2")
    const adding = built.session.addNetwork({ preset: "custom", values: { nick: "silt" }, channels: [], joinAnnounce: false, address: "irc.example.invalid:6697", tls: true })
    await built.session.signOut()
    await built.session.signIn({ username: "elm", password: "local fixture", rememberMe: false })
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(1), buffer(2)], head: 0, preferences: defaultPreferences } })
    built.sends[0]!.resolve({ messages: [], partial: false, opened: 2, note: "Joined" })
    built.adds[0]!.resolve({ ...network, id: 2 })
    await Promise.all([command, adding])
    expect(built.session.getState()).toMatchObject({ active: 1, notice: null, networks: [network] })
  })

  it("closes the stream and shows the sign-in form after signing out", async () => {
    const built = await started([message(1)])
    await built.session.signOut()
    expect(built.session.getState()).toMatchObject({ auth: "locked", link: "idle", username: null })
    built.link("live")
    expect(built.session.getState().link).toBe("idle")
  })

  it("uses the saved order within each group and refuses to drop a room across groups", async () => {
    const saves: unknown[] = []
    const built = rig([], { orderBuffers: (...args) => { saves.push(args); return Promise.resolve() } })
    built.session.start()
    await built.flush()
    built.link("live")
    const buffers = [
      buffer(1, { name: "#alpha" }), buffer(2, { name: "#beta" }), buffer(3, { name: "#zulu", pinned: true }),
      buffer(4, { name: "silk", kind: "query" }), buffer(5, { name: "#a", closed: true }),
      buffer(6, { name: "#alpha", network: 2 }),
    ]
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers, head: 0, preferences: defaultPreferences } })
    const ids = () => built.session.getState().buffers.filter((entry) => !entry.closed).map((entry) => entry.id)
    expect(ids()).toEqual([3, 1, 2, 4, 6])
    for (const over of [3, 4, 5, 6]) built.session.orderBuffer(1, false, over)
    built.session.orderBuffer(1, false, 2)
    built.session.orderBuffer(1, true)
    expect(saves).toEqual([[1, [2, 1], false], [1, [1, 3], true]])
    built.emit({ type: "buffersOrdered", buffers: [2, 1], pinned: false })
    expect(ids()).toEqual([3, 2, 1, 4, 6])
    built.emit({ type: "buffersOrdered", buffers: [1, 3], pinned: true })
    expect(ids()).toEqual([1, 3, 2, 4, 6])
    built.session.orderBuffer(3, false)
    expect(saves.at(-1)).toEqual([3, [3, 2], false])
    built.session.stop()
  })

  describe("one order for every network", () => {
    const second = { ...network, id: 2, name: "Other" }
    const buffers = [
      buffer(1, { name: "#alpha", pinned: true, position: 1 }), buffer(2, { name: "#beta", pinned: true, position: 2 }),
      buffer(3, { name: "fern", kind: "query", network: 2, pinned: true, position: 1 }),
      buffer(4, { name: "amy", kind: "query", network: 2 }), buffer(5, { name: "zoe", kind: "query" }), buffer(6, { name: "#a", network: 2 }),
    ]
    const order = { pinned: [1, 3, 2], channels: [6], direct: [5, 4] }
    const past = { from: "pinned", to: "pinned", view: "mixed", before: 1 } as const
    const listed = (built: Rig) => {
      const placed = built.session.getState().buffers.filter((entry) => entry.place !== undefined).sort((left, right) => left.place! - right.place!)
      return [placed.filter((entry) => entry.pinned), placed.filter((entry) => !entry.pinned && entry.kind === "query")].map((list) => list.map((entry) => entry.id))
    }
    const opened = (api: Partial<SessionOptions["api"]> = {}, sent: Partial<Snapshot> = { order }) => started([], { networks: [network, second], buffers, ...sent }, api)

    it("takes the order from the snapshot, from either update and again after a reconnect", async () => {
      const built = await opened()
      expect(listed(built)).toEqual([[1, 3, 2], [5, 4]])
      built.emit({ type: "conversationsOrdered", order: { ...order, pinned: [3, 2, 1] } })
      expect(listed(built)).toEqual([[3, 2, 1], [5, 4]])
      built.emit({ type: "buffersOrdered", buffers: [2, 1], pinned: true })
      expect(listed(built)).toEqual([[3, 2, 1], [5, 4]])
      built.emit({ type: "conversationsOrdered", order: { pinned: [3, 5, 2, 1], channels: [6], direct: [4] } })
      expect(listed(built)).toEqual([[3, 5, 2, 1], [4]])
      built.emit({ type: "snapshot", resumed: true, snapshot: { networks: [network, second], buffers, order, head: 0, preferences: defaultPreferences } })
      expect(listed(built)).toEqual([[1, 3, 2], [5, 4]])
    })

    it("places a chat that opens later and keeps the place of one that changes", async () => {
      const built = await opened()
      built.emit({ type: "conversationsOrdered", order: { ...order, direct: [5, 7, 4] } })
      built.emit({ type: "buffer", buffer: buffer(7, { name: "bay", kind: "query" }) })
      expect(listed(built)).toEqual([[1, 3, 2], [5, 7, 4]])
      built.emit({ type: "buffer", buffer: { ...buffers[2]!, muted: true } })
      built.emit({ type: "networksOrdered", networks: [2, 1] })
      expect(listed(built)).toEqual([[1, 3, 2], [5, 7, 4]])
    })

    it("sends one move, waits for the order and explains a refusal", async () => {
      const sent: unknown[] = []
      const replies: Deferred<void>[] = []
      const built = await opened({ moveConversation: (...args) => { sent.push(args); return new Promise((resolve, reject) => replies.push({ resolve, reject })) } })
      built.session.moveConversation(3, past)
      expect(sent).toEqual([[3, past]])
      expect(listed(built)).toEqual([[1, 3, 2], [5, 4]])
      replies[0]!.reject(new ApiError("rejected", "the conversation list changed. Try moving it again"))
      await built.flush()
      expect(built.session.getState().notice).toBe("The list changed. Try moving the conversation again.")
      expect(listed(built)).toEqual([[1, 3, 2], [5, 4]])
      built.session.moveConversation(3, past)
      replies[1]!.reject(new ApiError("offline", "Offline"))
      await built.flush()
      expect(built.session.getState().notice).toContain("Could not move")
    })

    it("sorts one list on request and keeps every row still when chat arrives", async () => {
      const sent: unknown[] = []
      const built = await opened({ resetConversations: (...args) => { sent.push(args); return Promise.resolve() } })
      await built.session.submitForm(built.session.resetConversations(null))
      await built.session.submitForm(built.session.resetConversations(2))
      expect(sent).toEqual([[null], [2]])
      expect(listed(built)).toEqual([[1, 3, 2], [5, 4]])
      const sorted = { ...order, direct: [4, 5] }
      built.emit({ type: "conversationsOrdered", order: sorted })
      expect(listed(built)).toEqual([[1, 3, 2], [4, 5]])
      built.emit({ type: "message", message: message(9, { buffer: 5 }) })
      expect(built.session.getState().buffers.find((entry) => entry.id === 5)).toMatchObject({ newest: 9, unread: 1 })
      expect(listed(built)).toEqual([[1, 3, 2], [4, 5]])
      built.emit({ type: "snapshot", resumed: true, snapshot: { networks: [network, second], buffers, order: sorted, head: 9, preferences: defaultPreferences } })
      expect(listed(built)).toEqual([[1, 3, 2], [4, 5]])
    })

    it("leaves the order alone and passes on the reason when a reset is refused", async () => {
      const built = await opened({ resetConversations: () => Promise.reject(new ApiError("rejected", "those conversations are no longer in the list")) })
      await expect(built.session.submitForm(built.session.resetConversations(2))).rejects.toThrow("those conversations are no longer in the list")
      expect(listed(built)).toEqual([[1, 3, 2], [5, 4]])
      expect(built.session.getState().notice).toBeNull()
    })

    it("keeps moves and hides Sort when a web tab reconnects to a server with only moves", async () => {
      const api = createApi({ exchange: () => Promise.reject(new Error("Unexpected reset request")) })
      const built = await opened({ support: api.support, resetConversations: api.resetConversations })
      const snapshot = { networks: [network, second], buffers, head: 0, preferences: defaultPreferences }
      const offered = () => {
        const { support } = built.session.getState()
        return [support["conversation-order"], support["conversation-reset"]]
      }
      expect(offered()).toEqual([true, false])
      const current = { ...snapshot, order, features: ["conversation-order", "conversation-reset"] }
      built.emit({ type: "snapshot", resumed: true, snapshot: current })
      expect(offered()).toEqual([true, true])
      built.emit({ type: "snapshot", resumed: true, snapshot: { ...snapshot, order } })
      expect(offered()).toEqual([true, false])
      await expect(built.session.resetConversations(null)).rejects.toThrow("Update the blabbrr server")
      built.emit({ type: "snapshot", resumed: true, snapshot })
      expect(offered()).toEqual([false, false])
      built.emit({ type: "snapshot", resumed: true, snapshot: current })
      expect(offered()).toEqual([true, true])
    })

    it("switches move requests when a web tab reconnects across server versions", async () => {
      const sent: unknown[] = []
      const built = await opened({
        orderBuffers: (...args) => { sent.push(args); return Promise.resolve() },
        moveConversation: (...args) => { sent.push(args); return Promise.resolve() },
      })
      const snapshot = { networks: [network, second], buffers, head: 0, preferences: defaultPreferences }
      built.emit({ type: "snapshot", resumed: true, snapshot })
      expect(built.session.getState().support["conversation-order"]).toBe(false)
      built.session.moveConversation(2, past)
      expect(sent).toEqual([[2, [2, 1], true]])
      built.emit({ type: "snapshot", resumed: true, snapshot: { ...snapshot, order } })
      expect(built.session.getState().support["conversation-order"]).toBe(true)
      built.session.moveConversation(3, past)
      expect(sent[1]).toEqual([3, past])
    })

    it("asks for the remembered place, waits for the order and explains a refusal", async () => {
      const sent: unknown[] = []
      const replies: Deferred<void>[] = []
      const built = await opened({
        orderBuffers: () => Promise.reject(new Error("The older request replaces the remembered place")),
        pinConversation: (...args) => { sent.push(args); return new Promise((resolve, reject) => replies.push({ resolve, reject })) },
      }, { order, features: ["conversation-order", "conversation-pins"] })
      built.session.orderBuffer(4, true)
      built.session.orderBuffer(6, true)
      built.session.orderBuffer(3, false)
      built.session.orderBuffer(2, false)
      expect(sent).toEqual([
        [4, { from: "direct", to: "pinned", restore: true }], [6, { from: "channels", to: "pinned", restore: true }],
        [3, { from: "pinned", to: "direct", restore: true }], [2, { from: "pinned", to: "channels", restore: true }],
      ])
      expect(listed(built)).toEqual([[1, 3, 2], [5, 4]])
      replies[0]!.reject(new ApiError("rejected", "the conversation list changed. Try moving it again"))
      await built.flush()
      expect(built.session.getState().notice).toBe("The list changed. Try pinning the conversation again.")
      built.emit({ type: "conversationsOrdered", order: { pinned: [1, 2], channels: [6], direct: [5, 3, 4] } })
      expect(listed(built)).toEqual([[1, 2], [5, 3, 4]])
      replies[3]!.reject(new ApiError("rejected", "the conversation list changed. Try moving it again"))
      await built.flush()
      expect(built.session.getState().notice).toBe("The list changed. Try unpinning the conversation again.")
      replies[2]!.reject(new ApiError("offline", "Offline"))
      await built.flush()
      expect(built.session.getState().notice).toBe("Could not unpin that conversation. Check your connection and try again.")
    })

    it("does nothing for a pin that is already there and brings a reopened pin back to its place", async () => {
      const sent: unknown[] = []
      const built = await opened({
        orderBuffers: (...args) => { sent.push(args); return Promise.resolve() },
        pinConversation: (...args) => { sent.push(args); return Promise.resolve() },
      }, { order, features: ["conversation-order", "conversation-pins"] })
      built.session.orderBuffer(3, true)
      built.session.orderBuffer(4, false)
      built.emit({ type: "buffer", buffer: { ...buffers[2]!, closed: true } })
      built.session.orderBuffer(3, false)
      expect(sent).toEqual([])
      built.emit({ type: "conversationsOrdered", order: { ...order, pinned: [2, 3, 1] } })
      built.emit({ type: "buffer", buffer: buffers[2]! })
      expect(listed(built)).toEqual([[2, 3, 1], [5, 4]])
    })

    it("keeps the older Pin and Unpin when a web tab reconnects to a server that cannot restore a place", async () => {
      const sent: unknown[] = []
      const older: unknown[] = []
      const built = await opened({
        support: createApi({ exchange: () => Promise.reject(new Error("Unexpected request")) }).support,
        orderBuffers: (...args) => { older.push(args); return Promise.resolve() },
        pinConversation: (...args) => { sent.push(args); return Promise.resolve() },
      })
      const snapshot = { networks: [network, second], buffers, order, head: 0, preferences: defaultPreferences }
      expect(built.session.getState().support["conversation-pins"]).toBe(false)
      built.session.orderBuffer(4, true)
      expect(older).toEqual([[4, [4, 3], true]])
      built.emit({ type: "snapshot", resumed: true, snapshot: { ...snapshot, features: ["conversation-order", "conversation-pins"] } })
      built.session.orderBuffer(4, true)
      built.emit({ type: "snapshot", resumed: true, snapshot })
      built.session.orderBuffer(3, false)
      expect(sent).toEqual([[4, { from: "direct", to: "pinned", restore: true }]])
      expect(older.slice(1)).toEqual([[3, [3, 4], false]])
    })

    it("uses the older request and order with an older server", async () => {
      const saves: unknown[] = []
      const built = await opened({
        support: () => ({ "search-zone": true, "mention-controls": true, "conversation-order": false, "conversation-reset": false, "conversation-pins": false, "user-identity": false, "conversation-close": false, "shared-appearance": false, "shared-appearance-edits": false, "soju-history": false, "soju-move": false, "soju-setup": false, margin: false, activity: false }),
        orderBuffers: (...args) => { saves.push(args); return Promise.resolve() },
        moveConversation: () => Promise.reject(new Error("An older server got the new request")),
      }, {})
      const pinned = () => built.session.getState().buffers.filter((entry) => entry.pinned).map((entry) => entry.id)
      expect(pinned()).toEqual([1, 2, 3])
      expect(listed(built)).toEqual([[], []])
      built.session.moveConversation(2, past)
      expect(saves).toEqual([[2, [2, 1], true]])
      built.emit({ type: "buffersOrdered", buffers: [2, 1], pinned: true })
      expect(pinned()).toEqual([2, 1, 3])
    })

    describe("a drop", () => {
      const features = ["conversation-order", "conversation-pins"]
      const dropping = async (sent: Partial<Snapshot> = { order, features }) => {
        const asked: unknown[] = []
        const replies: Deferred<void>[] = []
        const ask = (kind: string) => (...args: unknown[]) => { asked.push([kind, ...args]); return new Promise<void>((resolve, reject) => replies.push({ resolve, reject })) }
        return { ...await opened({ moveConversation: ask("move"), pinConversation: ask("pin") }, sent), asked, replies }
      }
      const pinned = (...ids: number[]) => ({ pinned: ids, channels: [6], direct: [5, 4] })
      const first = { from: "pinned", to: "pinned", view: "mixed", before: 1 } as const
      const pin = { from: "direct", to: "pinned", view: "mixed", before: 3 } as const

      it("shows the new place at once and saves it once", async () => {
        const built = await dropping()
        built.session.dropConversation(2, { ...first, view: "channels" })
        expect(listed(built)).toEqual([[2, 3, 1], [5, 4]])
        expect(built.asked).toEqual([["move", 2, { ...first, view: "channels" }]])
        built.replies[0]!.resolve()
        await built.flush()
        expect(listed(built)).toEqual([[2, 3, 1], [5, 4]])
        built.emit({ type: "conversationsOrdered", order: pinned(2, 3, 1) })
        expect(listed(built)).toEqual([[2, 3, 1], [5, 4]])
        expect(built.asked).toHaveLength(1)
      })

      it("pins and unpins at the drop, one request at a time", async () => {
        const built = await dropping()
        built.session.dropConversation(4, pin)
        built.session.dropConversation(1, { from: "pinned", to: "channels", view: "network", network: 1, edge: "start" })
        expect(listed(built)).toEqual([[4, 3, 2], [5]])
        expect(built.asked).toEqual([["pin", 4, pin]])
        built.emit({ type: "conversationsOrdered", order: { pinned: [1, 4, 3, 2], channels: [6], direct: [5] } })
        built.replies[0]!.resolve()
        await built.flush()
        expect(built.asked).toHaveLength(2)
        expect(listed(built)).toEqual([[4, 3, 2], [5]])
        built.replies[1]!.resolve()
        await built.flush()
        expect(listed(built)).toEqual([[4, 3, 2], [5]])
        expect(built.session.getState().buffers.find((entry) => entry.id === 1)).toMatchObject({ pinned: false })
      })

      it("returns to the saved order and explains a refusal", async () => {
        const built = await dropping()
        built.session.dropConversation(4, pin)
        built.emit({ type: "conversationsOrdered", order: { pinned: [2, 1], channels: [6], direct: [5, 4, 3] } })
        expect(listed(built)).toEqual([[2, 1], [5, 4, 3]])
        built.replies[0]!.reject(new ApiError("rejected", "the conversation list changed. Try moving it again"))
        await built.flush()
        expect(listed(built)).toEqual([[2, 1], [5, 4, 3]])
        expect(built.session.getState().notice).toBe("The list changed. Try moving the conversation again.")
        built.session.dropConversation(2, { from: "pinned", to: "pinned", view: "mixed", after: 1 })
        expect(listed(built)).toEqual([[1, 2], [5, 4, 3]])
        built.replies[1]!.reject(new ApiError("offline", "Offline"))
        await built.flush()
        expect(listed(built)).toEqual([[2, 1], [5, 4, 3]])
        expect(built.session.getState().notice).toContain("Could not move")
      })

      it("keeps the drop over an unrelated reorder and a reconnect", async () => {
        const built = await dropping()
        built.session.dropConversation(2, first)
        built.emit({ type: "conversationsOrdered", order: { pinned: [1, 3, 2], channels: [6], direct: [4, 5] } })
        expect(listed(built)).toEqual([[2, 1, 3], [4, 5]])
        built.emit({ type: "snapshot", resumed: true, snapshot: { networks: [network, second], buffers, order: pinned(2, 1, 3), features, head: 0, preferences: defaultPreferences } })
        expect(listed(built)).toEqual([[2, 1, 3], [5, 4]])
        built.replies[0]!.resolve()
        await built.flush()
        expect(listed(built)).toEqual([[2, 1, 3], [5, 4]])
      })

      it("forgets a drop that was waiting at sign-out", async () => {
        const built = await dropping()
        built.session.dropConversation(2, first)
        await built.session.signOut()
        built.replies[0]!.reject(new ApiError("offline", "Offline"))
        await built.flush()
        expect(built.session.getState().notice).toBeNull()
      })

      it("is never sent to a server that cannot save it", async () => {
        const built = await dropping({ order, features: ["conversation-order"] })
        built.session.dropConversation(2, first)
        expect(built.asked).toEqual([])
        expect(listed(built)).toEqual([[1, 3, 2], [5, 4]])
      })
    })
  })

  it("expires temporary mutes and Do Not Disturb without clearing permanent mutes or unread messages", async () => {
    let now = 100
    const built = rig([], {}, () => now)
    const { session, emit } = built
    session.start()
    await built.flush()
    built.link("live")
    const buffers = [
      buffer(1), buffer(2, { muted: true, mutedUntil: 200, unread: 2 }),
      buffer(3, { muted: true }), buffer(4, { network: 2, muted: true, mutedUntil: 400 }),
    ]
    emit({ type: "snapshot", resumed: false, snapshot: {
      networks: [network, { ...network, id: 2, muted: true }], buffers, head: 0,
      preferences: { ...defaultPreferences, doNotDisturbUntil: 300 },
    } })
    const room = (id: number) => session.getState().buffers.find((entry) => entry.id === id)
    expect(room(2)?.muted).toBe(true)
    now = 200
    built.runTimers()
    expect(room(2)).toMatchObject({ muted: false, unread: 2 })
    expect(session.getState().preferences.doNotDisturbUntil).toBe(300)
    emit({ type: "buffer", buffer: buffer(2, { muted: true, mutedUntil: 900 }) })
    now = 400
    built.runTimers()
    expect(session.getState().preferences.doNotDisturbUntil).toBe(0)
    for (const id of [2, 3, 4]) expect(room(id)?.muted).toBe(true)
    session.pause(null, -1)
    expect(built.settings[0]?.change).toEqual({ doNotDisturbUntil: -1 })
    now = 1000
    built.runTimers()
    expect(room(2)?.muted).toBe(false)
    expect(session.getState().preferences.doNotDisturbUntil).toBe(-1)
    session.stop()
    expect(built.timers.every((timer) => timer.cancelled)).toBe(true)
  })

  describe("network order", () => {
    const three = [network, { ...network, id: 2, name: "Second" }, { ...network, id: 3, name: "Third" }]
    const order = (built: Rig) => built.session.getState().networks.map((entry) => entry.id)

    it("moves the networks at once, keeps what the server saved, and puts them back with a notice when the save fails", async () => {
      const built = await started([], { networks: three })
      built.session.orderNetworks([3])
      expect(order(built)).toEqual([3, 1, 2])
      expect(built.orders.map((sent) => sent.order)).toEqual([[3, 1, 2]])
      built.orders[0]?.resolve([3, 1, 2])
      await built.flush()
      expect(order(built)).toEqual([3, 1, 2])
      built.session.orderNetworks([2, 3])
      expect(order(built)).toEqual([2, 3, 1])
      built.orders[1]?.reject(new ApiError("offline", "The server cannot be reached."))
      await built.flush()
      expect(order(built)).toEqual([3, 1, 2])
      expect(built.session.getState().notice).toContain("was not saved")
    })

    it("sends nothing when the order stays the same", async () => {
      const built = await started([], { networks: three })
      built.session.orderNetworks([1, 2])
      built.session.orderNetworks([])
      expect(built.orders).toHaveLength(0)
      expect(order(built)).toEqual([1, 2, 3])
    })

    it("lets a late answer to an older move leave a newer move alone", async () => {
      const built = await started([], { networks: three })
      built.session.orderNetworks([2])
      built.session.orderNetworks([3])
      expect(order(built)).toEqual([3, 2, 1])
      expect(built.orders).toHaveLength(1)
      built.orders[0]?.resolve([2, 1, 3])
      await built.flush()
      expect(order(built)).toEqual([3, 2, 1])
      expect(built.orders[1]?.order).toEqual([3, 2, 1])
      built.orders[1]?.reject(new ApiError("timeout", "The server took too long to answer."))
      await built.flush()
      expect(order(built)).toEqual([2, 1, 3])
    })

    it("does not save twice when the last move returns to the order the server accepted", async () => {
      const built = await started([], { networks: three })
      built.session.orderNetworks([2])
      built.session.orderNetworks([3])
      built.session.orderNetworks([2, 1])
      built.orders[0]?.resolve([2, 1, 3])
      await built.flush()
      expect(built.orders).toHaveLength(1)
      expect(order(built)).toEqual([2, 1, 3])
      built.emit({ type: "networksOrdered", networks: [3, 1, 2] })
      expect(order(built)).toEqual([3, 1, 2])
    })

    it("saves a queued swap of networks added while the first move was saving", async () => {
      const built = await started([], { networks: three })
      built.session.orderNetworks([2])
      for (const id of [4, 5]) {
        built.emit({ type: "network", status: { ...network, id } })
      }
      built.session.orderNetworks([2, 1, 3, 5, 4])
      built.orders[0]?.resolve([2, 1, 3])
      await built.flush()
      expect(built.orders[1]?.order).toEqual([2, 1, 3, 5, 4])
      built.orders[1]?.reject(new ApiError("offline", "The server cannot be reached."))
      await built.flush()
      expect(order(built)).toEqual([2, 1, 3, 4, 5])
    })

    it("saves only the latest queued move after a reconnect and a failed first save", async () => {
      const built = await started([], { networks: three })
      built.session.orderNetworks([2])
      built.session.orderNetworks([3])
      built.session.orderNetworks([1])
      built.emit({ type: "snapshot", resumed: true, snapshot: { networks: three, buffers: [], head: 0, preferences: defaultPreferences } })
      expect(order(built)).toEqual([1, 3, 2])
      built.orders[0]?.reject(new ApiError("offline", "The server cannot be reached."))
      await built.flush()
      expect(built.orders.map((sent) => sent.order)).toEqual([[2, 1, 3], [1, 3, 2]])
      expect(built.session.getState().notice).toBeNull()
      built.orders[1]?.resolve([1, 3, 2])
      await built.flush()
      expect(order(built)).toEqual([1, 3, 2])
    })

    it.each(["signOut", "stop"] as const)("discards queued moves on %s", async (end) => {
      const built = await started([], { networks: three })
      built.session.orderNetworks([2])
      built.session.orderNetworks([3])
      await built.session[end]()
      built.orders[0]?.resolve([2, 1, 3])
      await built.flush()
      expect(built.orders).toHaveLength(1)
    })

    it("takes an order from another device at once, but not while a move from this device is on its way", async () => {
      const built = await started([], { networks: three })
      built.emit({ type: "networksOrdered", networks: [2, 1, 3] })
      await built.flush()
      expect(order(built)).toEqual([2, 1, 3])
      built.session.orderNetworks([3])
      built.emit({ type: "networksOrdered", networks: [1, 3, 2] })
      await built.flush()
      expect(order(built)).toEqual([3, 2, 1])
      built.orders[0]?.reject(new ApiError("offline", "The server cannot be reached."))
      await built.flush()
      expect(order(built)).toEqual([1, 3, 2])
    })
  })
})

describe("uploads", () => {
  const file = (name: string, size = 3): Attachment => ({ name, size, file: name })
  const link = (name: string): Uploaded => ({ url: `https://chat.example/uploads/k3wq9d2mzp7abc5x/${name}`, name, size: 3 })
  const progress = (built: Rig, room = 1) => built.session.getState().uploads.get(room)

  const site = "https://chat.example/team/"
  const device = () => {
    const saved = new Map<string, string>()
    return { site, approval(key: string, version: string, save: boolean) {
      if (save) saved.set(key, version)
      return saved.get(key) === version
    } }
  }
  async function connect(local = device(), read = () => "chat", username = "silt", revision?: () => string) {
    const built = rig([], { me: () => Promise.resolve({
      username, uploadLimit, localHosting: { status: "enabled", limit: uploadLimit, readBase: read(), configuration: revision?.() },
    }) }, undefined, undefined, local)
    built.session.start()
    await built.flush()
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(1)], head: 0, preferences: defaultPreferences } })
    await built.flush()
    return built
  }
  function prompt(built: Rig) {
    const current = progress(built)
    if (!current || !("prompt" in current) || !current.prompt) throw Error("No upload prompt")
    return current.prompt
  }

  const photos = {
    version: { id: "p", configuration: "first", credential: "one" },
    service: "chibisafe", name: "Photos", credential: "saved" as const, allowed: true,
    uploadBase: "https://photos.test/", readBase: "https://public.test/",
  }
  const collection = (...destinations: typeof photos[]) => ({ services: ["chibisafe"], destinations })

  it("pins the default at paste time and asks for a one-off paperclip destination", async () => {
    const built = await connect()
    const { session } = built
    const choose = (id: string) => built.emit({ type: "destinations", list: { ...collection(photos), default: id } })
    choose("p")
    const first = session.attach(1, [file("first"), file("second")], () => {})
    const next = session.attach(1, [file("queued")], () => {})
    await built.flush()
    expect(prompt(built)).toMatchObject({ kind: "external", name: "Photos" })
    choose("built-in")
    session.answerUpload(1, prompt(built).id, true)
    for (const [index, name] of ["first", "second", "queued"].entries()) {
      expect(built.uploads[index]).toMatchObject({ file: { name }, destination: photos.version.id })
      built.uploads[index]!.resolve(link(name))
      await built.flush()
    }
    await Promise.all([first, next])
    const picked = session.attach(1, [file("picked")], () => {}, undefined, true)
    expect(prompt(built).kind).toBe("route")
    session.answerUpload(1, prompt(built).id, 1)
    await built.flush()
    built.uploads[3]!.resolve(link("picked"))
    await picked
    const last = session.attach(1, [file("last")], () => {})
    await built.flush()
    expect(prompt(built).kind).toBe("destination")
    session.answerUpload(1, prompt(built).id, false)
    await last
    expect(built.sends).toEqual([])
  })

  it("asks on every paste after the default is lost, even with one approved alternative", async () => {
    const built = await started([], { uploads: { ...collection(), default: "p" } })
    for (const list of [collection(), collection({ ...photos, allowed: false })]) {
      built.emit({ type: "destinations", list: { ...list, default: "p" } })
      const done = built.session.attach(1, [file("one")], () => {})
      const index = built.uploads.length
      await built.flush()
      expect(prompt(built)).toMatchObject({ kind: "route", missing: true })
      expect(built.uploads).toHaveLength(index)
      built.session.answerUpload(1, prompt(built).id, 0)
      await built.flush()
      built.uploads[index]!.resolve(link("one"))
      await done
    }
    expect(built.session.getState().destinations?.default).toBe("p")
  })

  it("asks on a fresh session with built-in hosting disabled and only one approved service", async () => {
    const built = await started([], { uploads: { ...collection(photos), default: "built-in" } }, {
      me: () => Promise.resolve({ username: "silt", uploadLimit: 0, localHosting: { status: "disabled", limit: 0 } }),
    })
    const done = built.session.attach(1, [file("one")], () => {})
    await built.flush()
    expect(prompt(built)).toMatchObject({ kind: "route", missing: true, choices: [{ name: "Photos" }] })
    expect(built.uploads).toHaveLength(0)
    await built.session.setUploadDefault(photos.version)
    expect(prompt(built)).toMatchObject({ kind: "route", missing: false, choices: [{ selected: "Default" }] })
    built.emit({ type: "destinations", list: { ...collection(photos), default: "lost" } })
    expect(prompt(built)).toMatchObject({ kind: "route", missing: true, choices: [{ selected: undefined }] })
    built.session.answerUpload(1, prompt(built).id, false)
    await done
    expect(built.uploads).toHaveLength(0)
  })

  it("waits for the new session’s destination list after sign-in expires", async () => {
    const reply = Promise.withResolvers<undefined>()
    const built = await started([], { uploads: { ...collection(photos), default: "p" } }, { setUploadDefault: () => reply.promise })
    const write = built.session.setUploadDefault(photos.version)
    const done = built.session.attach(1, [file("first")], () => {})
    await built.flush()
    built.uploads[0]!.reject(new ApiError("unauthorized", "expired", 401))
    await done
    await built.session.signIn({ username: "silt", password: "local fixture", rememberMe: false })
    reply.resolve(undefined)
    await write
    expect(built.session.getState().destinations).toEqual({ services: [], destinations: [] })
    const early = built.session.attach(1, [file("second")], () => {})
    await built.flush()
    expect(built.uploads).toHaveLength(1)
    await early
  })

  it("keeps a newer synced choice when a default write answers late", async () => {
    const reply = Promise.withResolvers<undefined>()
    const built = await started([], { uploads: { ...collection(photos), default: "" } }, { setUploadDefault: () => reply.promise })
    const write = built.session.setUploadDefault(photos.version)
    built.emit({ type: "destinations", list: { ...collection(photos), default: "built-in" } })
    reply.resolve(undefined)
    await write
    expect(built.session.getState().destinations?.default).toBe("built-in")
  })

  it("withdraws Zipline when a capability refresh disables it and leaves the draft alone", async () => {
    const built = await connect()
    const zip = { ...photos, service: "zipline" }
    built.emit({ type: "destinations", list: { services: ["zipline"], destinations: [zip] } })
    const links: string[] = []
    const done = built.session.attach(1, [file("one"), file("two")], url => links.push(url))
    built.session.answerUpload(1, prompt(built).id, 1)
    await built.flush()
    expect(prompt(built)).toMatchObject({ kind: "external", service: "zipline", readBase: zip.readBase })
    built.session.answerUpload(1, prompt(built).id, true)
    expect(built.uploads).toHaveLength(1)
    built.emit({ type: "destinations", list: collection(zip) })
    await done
    expect(built.uploads[0]?.aborted).toBe(true)
    built.uploads[0]!.resolve(link("one"))
    await built.flush()
    expect(built.uploads).toHaveLength(1)
    expect(links).toEqual([])
  })

  it("keeps the draft and explains a transport refusal before requesting a key", async () => {
    let calls = 0
    const { upload, saveDestination } = createApi({
      site: () => "http://chat.test/",
      exchange: () => { calls++; return Promise.resolve({ status: 500, payload: null }) },
    })
    const built = await started([], { uploads: collection(photos) }, { upload, saveDestination })
    const { session } = built
    const change = { ...photos, apiKey: "replacement" }
    await expect(session.submitForm(session.saveDestination(change))).rejects.toThrow("HTTPS before saving")
    let draft = "unsent text"
    const done = session.attach(1, [file("one.txt")], url => { draft += url })
    session.answerUpload(1, prompt(built).id, 1)
    await done
    expect(progress(built)).toBeUndefined()
    expect(session.getState().notice).toContain("HTTPS before uploading")
    expect(draft).toBe("unsent text")
    expect(calls).toBe(0)
  })

  it("keeps a confirmed Gofile page and saves its token while the stream reconnects", async () => {
    const guest = { ...photos, service: "gofile", credential: "none" as const, uploadBase: "https://upload.gofile.io/", readBase: "https://gofile.io/d/" }
    const page = guest.readBase + "ABCD1234"
    let saves = 0
    const { upload } = createApi({ site: () => site, exchange: (_, target) => {
      if (target.endsWith("/grant")) return Promise.resolve({ status: 200, payload: guest })
      if (target.endsWith("/guest")) {
        saves++
        return Promise.resolve({ status: 204, payload: null })
      }
      built.link("reconnecting")
      return Promise.resolve({ status: 200, payload: { status: "ok", data: { downloadPage: page, parentFolderCode: "ABCD1234", guestToken: "example-marker" } } })
    } })
    const built = await started([], { uploads: { services: ["gofile"], destinations: [guest] } }, { upload })
    const links: string[] = []
    const done = built.session.attach(1, [file("one")], url => links.push(url))
    built.session.answerUpload(1, prompt(built).id, 1)
    await done
    expect(links).toEqual([page])
    expect(saves).toBe(1)
    await expect(built.session.saveDestination({ service: "gofile", uploadBase: guest.uploadBase, readBase: guest.readBase, name: "Another" })).rejects.toThrow("already")
  })

  it("keeps a transfer across a reconnect and discards stale batches without interrupting other destinations", async () => {
    const built = await connect()
    const links: string[] = []
    const attach = (name: string) => built.session.attach(1, [file(name)], url => links.push(url))
    built.emit({ type: "destinations", list: collection(photos) })
    const done = attach("external")
    expect(prompt(built)).toMatchObject({ kind: "route", choices: [{ name: "Built-in hosting" }, { name: "Photos", address: "https://photos.test/" }] })
    built.session.answerUpload(1, prompt(built).id, 1)
    await built.flush()
    expect(prompt(built)).toMatchObject({ kind: "external", uploadBase: photos.uploadBase, readBase: photos.readBase })
    built.session.answerUpload(1, prompt(built).id, true)
    const stale = attach("unselected")
    built.link("reconnecting")
    expect(built.uploads[0]?.aborted).toBe(false)
    built.link("live")
    built.emit({ type: "snapshot", resumed: true, snapshot: { networks: [network], buffers: [buffer(1)], head: 0, preferences: defaultPreferences, uploads: collection({ ...photos, name: "Renamed" }) } })
    await built.flush()
    expect(built.uploads[0]?.aborted).toBe(false)
    built.emit({ type: "destinations", list: collection() })
    await Promise.all([done, stale])
    expect(built.uploads[0]?.aborted).toBe(true)
    built.uploads[0]!.resolve(link("external"))
    const local = attach("local")
    built.emit({ type: "destinations", list: collection(photos) })
    const dropped = attach("choice")
    await built.flush()
    built.session.answerUpload(1, prompt(built).id, true)
    built.emit({ type: "destinations", list: collection() })
    await dropped
    expect(built.uploads[1]?.aborted).toBe(false)
    built.uploads[1]!.resolve(link("local"))
    await local
    expect(links).toEqual([link("local").url])
  })

  it("keeps recipient approval across key replacement and renames but stops old work on changes and sign-out", async () => {
    const built = await connect()
    const links: string[] = []
    async function select(destination: typeof photos) {
      built.emit({ type: "destinations", list: collection(destination) })
      void built.session.attach(1, [file("one"), file("two")], url => links.push(url))
      built.session.answerUpload(1, prompt(built).id, 1)
      await built.flush()
    }
    await select(photos)
    built.session.answerUpload(1, prompt(built).id, true)
    const replacement = { ...photos, name: "Renamed", version: { ...photos.version, credential: "two" } }
    await select(replacement)
    expect(built.uploads[0]?.aborted).toBe(true)
    expect(built.uploads[1]?.aborted).toBe(false)
    const moved = { ...photos, uploadBase: "https://new.test/", version: { ...photos.version, configuration: "second", credential: "three" } }
    await select(moved)
    expect(built.uploads[1]?.aborted).toBe(true)
    expect(prompt(built)).toMatchObject({ kind: "external", uploadBase: moved.uploadBase })
    built.session.answerUpload(1, prompt(built).id, true)
    await built.session.signOut()
    expect(built.uploads[2]?.aborted).toBe(true)
    await built.session.signIn({ username: "silt", password: "local fixture", rememberMe: false })
    for (const upload of built.uploads) upload.resolve(link("old"))
    await built.flush()
    expect(links).toEqual([])
    expect(built.uploads).toHaveLength(3)
  })

  it("asks on every external transfer when this device cannot save approvals", async () => {
    const built = await connect({ site, approval() { throw Error("No storage") } })
    built.emit({ type: "destinations", list: collection(photos) })
    const done = built.session.attach(1, [file("one"), file("two")], () => undefined)
    built.session.answerUpload(1, prompt(built).id, 1)
    await built.flush()
    expect(prompt(built).kind).toBe("external")
    built.session.answerUpload(1, prompt(built).id, true)
    built.uploads[0]!.resolve(link("one"))
    await built.flush()
    expect(prompt(built).kind).toBe("external")
    built.session.answerUpload(1, prompt(built).id, false)
    await done
    expect(built.uploads).toHaveLength(1)
  })

  it("starts a single retry at one of one when a destination change stops the rest of the batch", async () => {
    const built = await started([], { uploads: collection(photos) })
    const batch = built.session.attach(1, [file("one"), file("two"), file("three")], () => undefined)
    built.session.answerUpload(1, prompt(built).id, 1)
    await built.flush()
    built.uploads[0]!.reject(new ApiError("malformed", "reply lost"))
    await built.flush()
    expect(progress(built)).toMatchObject({ name: "two", index: 2, total: 3 })
    built.emit({ type: "destinations", list: collection() })
    await batch
    const failure = progress(built)
    if (!failure || !("attempt" in failure)) throw Error("No retry")
    const retry = built.session.attach(1, [file("one")], () => undefined, failure.attempt)
    built.session.answerUpload(1, prompt(built).id, 0)
    await built.flush()
    expect(progress(built)).toMatchObject({ name: "one", index: 1, total: 1 })
    built.uploads[2]!.resolve(link("one"))
    await retry
    expect(progress(built)).toBeUndefined()
  })

  it("does not silently retry an unconfirmed external upload on another host", async () => {
    const built = await started([], { uploads: collection(photos) })
    const done = built.session.attach(1, [file("one")], () => undefined)
    built.session.answerUpload(1, prompt(built).id, 1)
    await built.flush()
    built.uploads[0]!.reject(new ApiError("malformed", "reply lost"))
    await done
    const failure = progress(built)
    if (!failure || !("attempt" in failure)) throw Error("No retry")
    built.emit({ type: "destinations", list: collection() })
    const retry = built.session.attach(1, [file("one")], () => undefined, failure.attempt)
    await built.flush()
    expect(prompt(built)).toMatchObject({ kind: "route", choices: [{ name: "Built-in hosting" }] })
    built.session.answerUpload(1, prompt(built).id, false)
    await retry
    expect(built.uploads).toHaveLength(1)
  })

  async function connectedImages(image: NonNullable<SessionOptions["image"]>, local = { site, approval: () => true }) {
    const built = rig([], {}, undefined, undefined, local, image)
    built.session.start()
    await built.flush()
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(1), buffer(2)], head: 0, preferences: defaultPreferences } })
    return built
  }

  const jpeg = { ...file("trip.jpg"), header: [255, 216, 255] }

  it("keeps a picked batch separate from the next paste and never substitutes an original", async () => {
    const built = await connectedImages((source, job) => {
      if (job.format === "probe") return Promise.resolve(source)
      if (job.format === "png") return Promise.resolve(file("large", uploadLimit + 1))
      return Promise.reject(Error("conversion failed"))
    })
    built.session.imageMode("original")
    const batch = built.session.attach(1, [jpeg, jpeg], () => undefined, undefined, true)
    await built.flush()
    const first = prompt(built)
    expect(first.kind).toBe("image")
    built.session.answerUpload(1, first.id, "resolution")
    await built.flush()
    expect(built.session.getState().notice).toContain("trip.jpg")
    const second = prompt(built)
    expect(second.kind).toBe("image")
    built.session.answerUpload(1, first.id, "original")
    built.session.answerUpload(1, second.id, "optimized")
    await built.flush()
    expect(prompt(built)).toMatchObject({ kind: "original", failed: true })
    expect(built.uploads).toEqual([])
    built.session.answerUpload(1, prompt(built).id, false)
    await batch
    expect(built.session.getState().imageMode).toBe("original")
    const pasted = built.session.attach(1, [jpeg], () => undefined)
    await built.flush()
    expect(prompt(built).kind).toBe("original")
    built.session.answerUpload(1, prompt(built).id, true)
    expect(built.uploads[0]!.file).toBe(jpeg)
    built.uploads[0]!.resolve(link(jpeg.name))
    await pasted
  })

  it("serializes image work across chats and checks approval again after conversion", async () => {
    const ready = Promise.withResolvers<Attachment>()
    let allowed = true
    let calls = 0
    const built = await connectedImages(() => {
      calls++
      return ready.promise
    }, { site, approval: () => allowed })
    void built.session.attach(1, [jpeg], () => undefined)
    void built.session.attach(2, [jpeg], () => undefined)
    await built.flush()
    expect(calls).toBe(1)
    allowed = false
    built.session.cancelUpload(2)
    ready.resolve(file("clean"))
    await built.flush()
    expect(calls).toBe(1)
    expect(prompt(built).kind).toBe("destination")
    expect(built.uploads).toEqual([])
    built.session.cancelUpload(1)
  })

  it("checks a saved destination again after an original warning without repeating the warning", async () => {
    let allowed = true
    const built = await connectedImages(() => Promise.reject(Error("conversion failed")), { site, approval: () => allowed })
    const done = built.session.attach(1, [jpeg], () => undefined)
    await built.flush()
    expect(prompt(built).kind).toBe("original")
    allowed = false
    built.session.answerUpload(1, prompt(built).id, true)
    expect(built.uploads).toEqual([])
    expect(prompt(built).kind).toBe("destination")
    built.session.answerUpload(1, prompt(built).id, true)
    expect(built.uploads[0]!.file).toBe(jpeg)
    built.uploads[0]!.resolve(link(jpeg.name))
    await done
  })

  it("requires a file-specific answer for transparency and unavailable encoders", async () => {
    let failure: "transparent" | "unavailable" = "transparent"
    const built = await connectedImages((_, job) => Promise.resolve(job.format === "jpeg" ? failure : file(job.format, 5)))
    built.emit({ type: "preferences", preferences: { ...defaultPreferences, revision: 1, imageFormat: "jpeg" } })
    const done = built.session.attach(1, [jpeg, jpeg, jpeg, jpeg], () => undefined)
    await built.flush()
    const first = prompt(built)
    expect(first).toMatchObject({ kind: "format", reason: "transparent", alternative: "png" })
    built.session.answerUpload(1, first.id, "original")
    expect(prompt(built)).toEqual(first)
    built.session.answerUpload(1, first.id, false)
    await built.flush()
    built.session.answerUpload(1, first.id, true)
    expect(built.uploads).toHaveLength(0)
    built.session.answerUpload(1, prompt(built).id, true)
    await built.flush()
    expect(built.uploads[0]?.file.cleaned).toBe("image/png")
    failure = "unavailable"
    built.uploads[0]!.resolve(link("a.png"))
    await built.flush()
    expect(prompt(built)).toMatchObject({ kind: "format", reason: "unavailable", alternative: "png" })
    built.session.answerUpload(1, prompt(built).id, "original")
    expect(prompt(built).kind).toBe("original")
    built.session.answerUpload(1, prompt(built).id, false)
    await built.flush()
    built.session.answerUpload(1, prompt(built).id, false)
    await done
    expect(built.uploads).toHaveLength(1)
    expect(built.settings).toEqual([])
  })

  it.each(["unavailable", "rejected", "empty"])("stops a transparent image selected for JPEG when the PNG fallback is %s", async failure => {
    let released = 0
    const image = { ...file("private.png"), header: [137, 80, 78, 71, 13, 10, 26, 10], release: () => { released++ } }
    const formats: string[] = []
    const built = await connectedImages((_, job) => {
      formats.push(job.format)
      if (job.format === "jpeg") return Promise.resolve("transparent")
      if (failure === "rejected") return Promise.reject(Error("PNG failed"))
      return Promise.resolve(failure === "empty" ? file("empty", 0) : "unavailable")
    })
    built.emit({ type: "preferences", preferences: { ...defaultPreferences, revision: 1, imageFormat: "jpeg" } })
    const batch = built.session.attach(1, [image], () => undefined)
    await built.flush()
    expect(formats).toEqual(["jpeg", "png"])
    expect(progress(built)).toMatchObject({ name: image.name, failure: "prepare" })
    await batch
    expect(built.uploads).toHaveLength(0)
    expect(released).toBe(1)
    built.session.cancelUpload(1)
    expect(progress(built)).toBeUndefined()
  })

  it("asks where to retry after a failed transparent PNG loses its chosen destination", async () => {
    const built = await connectedImages((_, job) => Promise.resolve(job.format === "jpeg" ? "transparent" : "unavailable"))
    built.emit({ type: "preferences", preferences: { ...defaultPreferences, revision: 1, imageFormat: "jpeg" } })
    built.emit({ type: "destinations", list: collection(photos) })
    const image = { ...file("private.png"), header: [137, 80, 78, 71, 13, 10, 26, 10] }
    const batch = built.session.attach(1, [image], () => undefined)
    built.session.answerUpload(1, prompt(built).id, 1)
    await batch
    const failure = progress(built)
    if (!failure || !("attempt" in failure)) throw Error("No retry")
    expect(failure.failure).toBe("prepare")
    built.emit({ type: "destinations", list: collection() })
    const retry = built.session.attach(1, [image], () => undefined, failure.attempt)
    expect(prompt(built)).toMatchObject({ kind: "route", choices: [{ name: "Built-in hosting" }] })
    built.session.answerUpload(1, prompt(built).id, false)
    await retry
    expect(built.uploads).toHaveLength(0)
  })

  it("offers a working full-size encoder when both PNG and WebP are unavailable", async () => {
    const built = await connectedImages((_, job) => {
      if (job.format !== "jpeg") return Promise.resolve("unavailable")
      expect(job).toEqual({ format: "jpeg", edge: 0, quality: 85 })
      return Promise.resolve(file("jpeg", 7))
    })
    built.session.imageMode("resolution")
    const ready = Promise.withResolvers<true>()
    const unsubscribe = built.session.subscribe(() => {
      const current = progress(built)
      if (current && "prompt" in current && current.prompt) ready.resolve(true)
    })
    const done = built.session.attach(1, [jpeg], () => undefined)
    await ready.promise
    unsubscribe()
    const choice = prompt(built)
    expect(choice).toMatchObject({ kind: "format", requested: "png", alternative: "jpeg" })
    expect(built.uploads).toHaveLength(0)
    built.session.answerUpload(1, choice.id, true)
    expect(built.uploads[0]?.file.cleaned).toBe("image/jpeg")
    built.uploads[0]!.resolve(link("a.jpeg"))
    await done
  })

  it("uses synced choices at batch start and leaves them alone after an override", async () => {
    const jobs: unknown[] = []
    const built = await connectedImages((_, job) => {
      jobs.push(job)
      return Promise.resolve(file(job.format, 3))
    })
    const preferences = { ...defaultPreferences, revision: 1, imageFormat: "jpeg", imageQuality: 70, imageEdge: 1024 } as const
    built.emit({ type: "preferences", preferences })
    const batch = built.session.attach(1, [jpeg, jpeg], () => undefined)
    built.emit({ type: "preferences", preferences: { ...preferences, revision: 2, imageMode: "resolution" } })
    built.session.imageMode("optimized")
    void built.session.attach(1, [jpeg], () => undefined)
    void built.session.attach(1, [jpeg], () => undefined)
    for (const [i, format] of ["jpeg", "jpeg", "jpeg", "png"].entries()) {
      await built.flush()
      expect(jobs[i]).toEqual(format === "png" ? { format, quality: 100, edge: 0 } : { format, quality: 70, edge: 1024 })
      const upload = built.uploads[i]!
      expect(upload.file.cleaned).toBe("image/" + format)
      upload.resolve(link(upload.file.name))
    }
    await batch
    expect(built.settings).toEqual([])
  })

  it("uses the next image mode once for a whole drop, then returns to optimized", async () => {
    const built = await connectedImages((_, policy) => Promise.resolve(file(policy.format, 3)))
    const photo = { ...jpeg, size: uploadLimit + 1 }
    built.session.imageMode("resolution")
    const done = built.session.attach(1, [photo, file("notes.txt"), photo], () => undefined)
    expect(built.session.getState().imageMode).toBeNull()
    void built.session.attach(1, [photo], () => undefined)
    for (const [index, format] of ["png", null, "png", "webp"].entries()) {
      await built.flush()
      const upload = built.uploads[index]!
      if (format) {
        expect(upload.file.type).toBe("image/" + format)
        expect(upload.file.name.endsWith("." + format)).toBe(true)
      } else expect(upload.file.name).toBe("notes.txt")
      upload.resolve(link(upload.file.name))
    }
    await done
    expect(built.uploads[0]!.file.name).not.toBe(built.uploads[2]!.file.name)
    built.session.imageMode("original")
    built.session.open(2)
    expect(built.session.getState().imageMode).toBeNull()
    built.session.imageMode("resolution")
    await built.session.signOut()
    expect(built.session.getState().imageMode).toBeNull()
  })

  it("sends no bytes until this device approves the destination and each original in order", async () => {
    const built = await connect()
    const files = [file("first.HEIC"), file("second.mov"), file("notes.txt")]
    const done = built.session.attach(1, files, () => undefined)
    await built.flush()
    expect(built.uploads).toEqual([])
    const first = prompt(built)
    expect(first).toMatchObject({ kind: "destination", chatServer: site, publicBase: site })
    built.session.answerUpload(1, first.id, true)
    const photo = prompt(built)
    expect(photo).toMatchObject({ kind: "original", name: "first.HEIC" })
    built.session.answerUpload(1, photo.id, false)
    await built.flush()
    built.session.answerUpload(1, photo.id, true)
    expect(built.uploads).toEqual([])
    expect(prompt(built)).toMatchObject({ kind: "original", name: "second.mov" })
    built.session.answerUpload(1, prompt(built).id, true)
    await built.flush()
    expect(built.uploads[0]?.file).toBe(files[1])
    built.uploads[0]!.resolve(link("second.mov"))
    await built.flush()
    expect(built.uploads[1]?.file).toBe(files[2])
    built.uploads[1]!.resolve(link("notes.txt"))
    await done
    expect(built.sends).toEqual([])
  })

  it("checks media types and file signatures even without a media extension", async () => {
    const built = await started([])
    const files = [
      { ...file("clipboard"), type: "image/png" },
      { ...file("recording.bin"), type: "video/webm" },
      ...[
        "IIRO", "IIU\0", "qoif", "v/1\x01", "P6\n", "\0\0\x01\0", "G" + " ".repeat(187) + "G",
        "\0\0\0\x0cJXL ", "\0\0\0\x0cjP  ", "FUJIFILMCCD-RAW", "\x06\x0e\x2b\x34",
        "\xef\xbb\xbf<?xml version='1.0'?><!-- artist --><!DOCTYPE svg><svg width='5'>",
      ].map(data => ({ ...file("renamed"), header: Array.from(data, c => c.charCodeAt(0)) })),
      { ...file("holiday"), header: [255, 216, 255, 224] },
      { ...file("clip.dat"), header: [0, 0, 0, 20, 102, 116, 121, 112, 105, 115, 111, 109] },
    ]
    const done = built.session.attach(1, files, () => undefined)
    for (const { name } of files) {
      await built.flush()
      expect(prompt(built)).toMatchObject({ kind: "original", name })
      built.session.answerUpload(1, prompt(built).id, false)
    }
    await done
    expect(built.uploads).toEqual([])
  })

  it("remembers approval only for the same device, chat address, account and public address", async () => {
    const local = device()
    const attach = async (built: Rig) => {
      void built.session.attach(1, [file("notes.txt")], () => undefined)
      await built.flush()
      return built
    }
    const first = await attach(await connect(local))
    first.session.answerUpload(1, prompt(first).id, true)
    expect(first.uploads).toHaveLength(1)
    first.session.stop()
    const same = await attach(await connect(local))
    expect(same.uploads).toHaveLength(1)
    same.session.stop()
    for (const other of [
      await connect(), await connect({ ...local, site: "https://other.example/team/" }),
      await connect({ ...local, site: "https://chat.example/other/" }), await connect(local, undefined, "fox"),
      await connect(local, () => "https://files.example/pub/"),
      await connect(local, () => "chat", "silt", () => "new"),
    ]) {
      await attach(other)
      expect(prompt(other).kind).toBe("destination")
      other.session.answerUpload(1, prompt(other).id, false)
      expect(other.uploads).toEqual([])
      expect(other.session.getState().uploads.size).toBe(0)
    }
  })

  it("cannot remember an unverified public address from an older server", async () => {
    const built = await started([], {}, { me: () => Promise.resolve({ username: "silt", uploadLimit }) })
    const done = built.session.attach(1, [file("one"), file("two")], () => undefined)
    await built.flush()
    expect(prompt(built)).toMatchObject({ kind: "destination", publicBase: null })
    built.session.answerUpload(1, prompt(built).id, true)
    built.uploads[0]!.resolve(link("one"))
    await built.flush()
    expect(prompt(built)).toMatchObject({ kind: "destination", publicBase: null })
    built.session.answerUpload(1, prompt(built).id, false)
    await done
    expect(built.uploads).toHaveLength(1)
  })

  it("asks on each file if the device cannot read or save approvals", async () => {
    const built = await connect({ site, approval() { throw Error("blocked") } })
    const done = built.session.attach(1, [file("one"), file("two")], () => undefined)
    await built.flush()
    built.session.answerUpload(1, prompt(built).id, true)
    built.uploads[0]!.resolve(link("one"))
    await built.flush()
    expect(prompt(built).kind).toBe("destination")
    built.session.answerUpload(1, prompt(built).id, false)
    await done
    expect(built.uploads).toHaveLength(1)
  })

  it("drops a pending prompt when the public host changes and refuses its late answer", async () => {
    let base = "chat"
    const built = await connect(device(), () => base)
    const attach = () => built.session.attach(1, [file("photo.jpeg")], () => undefined)
    const done = attach()
    await built.flush()
    const old = prompt(built)
    built.link("reconnecting")
    base = "https://files.example/pub/"
    built.link("live")
    await done
    const next = attach()
    await built.flush()
    built.session.answerUpload(1, old.id, true)
    expect(prompt(built)).toMatchObject({ kind: "destination", publicBase: base, chatServer: site })
    built.session.answerUpload(1, prompt(built).id, true)
    const original = prompt(built)
    await built.session.signOut()
    built.session.answerUpload(1, original.id, true)
    await next
    expect(built.uploads).toEqual([])
  })

  it("starts fresh after expiry even when the same account still has a transfer in flight", async () => {
    const built = await started([])
    const links: string[] = []
    const old = built.session.attach(1, [file("old")], url => links.push(url))
    const expired = built.session.attach(2, [file("expired")], () => undefined)
    await built.flush()
    built.uploads[1]!.reject(new ApiError("unauthorized", "expired", 401))
    await expired
    await built.session.signIn({ username: "silt", password: "local fixture", rememberMe: false })
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(1)], head: 0, preferences: defaultPreferences } })
    const fresh = built.session.attach(1, [file("fresh")], url => links.push(url))
    await built.flush()
    expect(progress(built)).toEqual({ name: "fresh", index: 1, total: 1 })
    built.uploads[0]!.resolve(link("old"))
    await old
    await built.flush()
    expect(progress(built)).toMatchObject({ name: "fresh" })
    built.uploads[2]!.resolve(link("fresh"))
    await fresh
    expect(links).toEqual([link("fresh").url])
    expect(built.session.getState().notice).not.toContain("old")
  })

  it("checks the prepared bytes, cancels the current transfer and ignores its late answer", async () => {
    const ready = Promise.withResolvers<Attachment>()
    const built = rig([], {}, undefined, source => source.name === "first" ? ready.promise : Promise.resolve(file(source.name, source.name === "small" ? uploadLimit + 1 : 3)))
    built.session.start()
    await built.flush()
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(1)], head: 0, preferences: defaultPreferences } })
    const links: string[] = []
    const done = built.session.attach(1, [file("first", uploadLimit + 1), file("small"), file("last")], url => links.push(url))
    await built.flush()
    expect(built.uploads).toHaveLength(0)
    ready.resolve(file("fits"))
    await built.flush()
    expect(built.uploads[0]?.file).toEqual(file("fits"))
    built.session.cancelUpload(1)
    await built.flush()
    expect(built.uploads[0]?.aborted).toBe(true)
    expect(built.uploads.map(x => x.file.name)).toEqual(["fits", "last"])
    built.uploads[1]!.resolve(link("last"))
    await done
    built.uploads[0]!.resolve(link("fits"))
    await built.flush()
    expect(links).toEqual([link("last").url])
    expect(built.sends).toEqual([])
  })

  it.each(["cancel", "sign out", "expiry", "removal", "policy", "account"] as const)("releases handles during preparation on %s and ignores late output", async reason => {
    const ready = Promise.withResolvers<Attachment>()
    let stopped = false
    let username = "silt"
    let limit = uploadLimit
    const released: string[] = []
    const built = rig([], { me: () => Promise.resolve({ username, uploadLimit: limit, localHosting: { ...hosting, limit } }) }, undefined, (source, onCancel) => {
      onCancel(() => { stopped = true })
      return source.name === "pending" ? ready.promise : Promise.resolve(source)
    })
    built.session.start()
    await built.flush()
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(1)], head: 0, preferences: defaultPreferences } })
    const links: string[] = []
    const files = ["pending", "queued"].map(name => ({ ...file(name), release: () => released.push(name) }))
    const done = built.session.attach(1, files, url => links.push(url))
    await built.flush()
    switch (reason) {
      case "cancel": built.session.cancelUpload(1); break
      case "sign out": await built.session.signOut(); break
      case "expiry":
        built.session.choosePreviews(1, "off")
        built.choices[0]!.reject(new ApiError("unauthorized", "expired", 401))
        break
      case "removal": built.emit({ type: "networkRemoved", network: 1 }); break
      case "account":
      case "policy":
        if (reason === "account") username = "mira"
        else limit = 0
        built.link("reconnecting")
        built.link("live")
        break
    }
    await built.flush()
    expect(stopped).toBe(true)
    if (reason === "cancel") {
      expect(built.uploads[0]?.file.name).toBe("queued")
      built.session.cancelUpload(1)
      expect(built.uploads[0]?.aborted).toBe(true)
    }
    await done
    expect(released).toEqual(["pending", "queued"])
    ready.resolve({ ...file("late"), release: () => released.push("late") })
    await built.flush()
    expect(released).toEqual(["pending", "queued", "late"])
    expect(built.uploads).toHaveLength(reason === "cancel" ? 1 : 0)
    expect(links).toEqual([])
    expect(built.session.getState().uploads.size).toBe(0)
  })

  it("rechecks a temporary storage refusal while chat stays connected", async () => {
    let full = true
    const built = await started([], {}, { me: () => Promise.resolve(full
      ? { username: "silt", uploadLimit: 0, localHosting: { status: "full", limit: 0, readBase: "chat" } }
      : { username: "silt", uploadLimit }) })
    expect(built.session.getState().localHosting.limit).toBe(0)
    full = false
    built.runTimers()
    await built.flush()
    expect(built.session.getState().localHosting.limit).toBe(uploadLimit)
  })

  it("waits for a retry of the live check and resumes at the same destination without resending", async () => {
    let calls = 0
    const built = await started([], {}, { me: () => {
      if (++calls === 3) return Promise.reject(new ApiError("offline", "offline"))
      return Promise.resolve({ username: "silt", uploadLimit, localHosting: { status: "enabled", limit: 80, readBase: "chat" } })
    } })
    const links: string[] = []
    const done = built.session.attach(1, [file("first"), file("second")], url => links.push(url))
    await built.flush()
    built.link("reconnecting")
    await built.flush()
    built.link("live")
    built.uploads[0]!.resolve(link("first"))
    await built.flush()
    expect(built.uploads).toHaveLength(1)
    expect(links).toEqual([link("first").url])
    built.runTimers()
    await built.flush()
    expect(built.uploads.map(upload => upload.file.name)).toEqual(["first", "second"])
    built.uploads[1]!.resolve(link("second"))
    await done
    expect(links).toEqual([link("first").url, link("second").url])
  })

  it("asks again if a server without hosting details answers the refresh", async () => {
    const built = await started([], {}, { me: () => Promise.resolve({ username: "silt", uploadLimit }) })
    const done = built.session.attach(1, [file("note")], () => { throw Error("Unexpected link") })
    await built.flush()
    const first = prompt(built)
    built.session.answerUpload(1, first.id, true)
    built.uploads[0]!.reject(new ApiError("destinationChanged", "changed", 409))
    await built.flush()
    expect(prompt(built)).toMatchObject({ kind: "destination", publicBase: null })
    expect(prompt(built).id).not.toBe(first.id)
    built.session.answerUpload(1, prompt(built).id, false)
    await done
    expect(built.uploads).toHaveLength(1)
  })

  it("stops queued files across rooms even if the refresh repeats the refused destination", async () => {
    const built = await started([])
    const released: string[] = []
    const held = (name: string) => ({ ...file(name), release: () => released.push(name) })
    const first = built.session.attach(1, [held("note"), held("queued")], () => undefined)
    const other = built.session.attach(2, [held("other.png"), held("later")], () => undefined)
    await built.flush()
    expect(built.uploads).toHaveLength(1)
    built.uploads[0]!.reject(new ApiError("destinationChanged", "changed", 409))
    await built.flush()
    expect(released).toEqual(["queued", "other.png", "later"])
    expect(progress(built, 2)).toBeUndefined()
    built.session.answerUpload(1, prompt(built).id, false)
    await Promise.all([first, other])
    expect(built.uploads).toHaveLength(1)
  })

  it("holds the refused file through a failed refresh and a full disk, then releases it on cancel", async () => {
    let calls = 0
    const built = await started([], {}, { me: () => {
      if (++calls === 2) return Promise.reject(new ApiError("offline", "offline"))
      if (calls === 3) return Promise.resolve({ username: "silt", uploadLimit: 0, localHosting: { status: "full", limit: 0 } })
      return Promise.resolve({ username: "silt", uploadLimit, localHosting: hosting })
    } })
    let released = 0
    const done = built.session.attach(1, [{ ...file("note"), release: () => released++ }], () => { throw Error("Unexpected link") })
    await built.flush()
    built.uploads[0]!.reject(new ApiError("destinationChanged", "changed", 409))
    await built.flush()
    for (const status of ["checking", "full"]) {
      expect(built.session.getState().localHosting.status).toBe(status)
      expect(released).toBe(0)
      built.runTimers()
      await built.flush()
    }
    built.session.answerUpload(1, prompt(built).id, false)
    await done
    expect(released).toBe(1)
    expect(built.uploads).toHaveLength(1)
  })

  it("refreshes a refused upload, keeps the prepared file and waits for new approval even on the same host", async () => {
    let configuration = "first"
    const built = await connect(device(), () => "chat", "silt", () => configuration)
    const links: string[] = []
    const done = built.session.attach(1, [file("note"), file("queued")], url => links.push(url))
    await built.flush()
    const first = prompt(built)
    built.session.answerUpload(1, first.id, true)
    configuration = "second"
    built.uploads[0]!.reject(new ApiError("destinationChanged", "changed", 409))
    await built.flush()
    expect(links).toEqual([])
    expect(prompt(built)).toMatchObject({ kind: "destination", publicBase: site })
    built.session.answerUpload(1, first.id, true)
    expect(built.uploads).toHaveLength(1)
    built.session.answerUpload(1, prompt(built).id, true)
    expect(built.uploads[1]?.file).toBe(built.uploads[0]?.file)
    built.uploads[1]!.resolve(link("note"))
    await done
    expect(links).toEqual([link("note").url])
    expect(built.uploads).toHaveLength(2)
  })

  it("aborts in-flight and queued work when the read address changes", async () => {
    let readBase = "chat"
    const built = await started([], {}, { me: () => Promise.resolve({
      username: "silt", uploadLimit, localHosting: { status: "enabled", limit: uploadLimit, readBase },
    }) })
    const links: string[] = []
    const done = built.session.attach(1, [file("first"), file("queued")], url => links.push(url))
    await built.flush()
    built.link("reconnecting")
    readBase = "https://example.test/other/"
    built.link("live")
    await built.flush()
    built.uploads[0]!.resolve(link("first"))
    await done
    expect(links).toEqual([])
    expect(built.uploads).toHaveLength(1)
    expect(built.uploads[0]?.aborted).toBe(true)
    expect(built.session.getState().notice).toContain("settings changed")
  })

  it("uses only the fresh policy when a reconnect probe returns late", async () => {
    const stale = Promise.withResolvers<{ username: string; uploadLimit: number }>()
    let calls = 0
    const built = await started([], {}, { me: () => {
      if (++calls === 2) return stale.promise
      if (calls === 1) return Promise.resolve({ username: "silt", uploadLimit, localHosting: { status: "disabled", limit: 0 } })
      return Promise.resolve({ username: "silt", uploadLimit: 0, localHosting: { status: "enabled", limit: 12, readBase: "chat" } })
    } })
    await built.session.attach(1, [file("off")], () => undefined)
    expect(built.uploads).toEqual([])
    built.link("reconnecting")
    built.link("live")
    await built.flush()
    stale.resolve({ username: "silt", uploadLimit: 0 })
    await built.flush()
    expect(built.session.getState().localHosting).toEqual({ status: "enabled", limit: 12, readBase: "chat" })
    const done = built.session.attach(1, [file("on")], () => undefined)
    await built.flush()
    expect(built.uploads).toHaveLength(1)
    built.uploads[0]!.resolve(link("on"))
    await done
  })

  it("suspends uploads across a failed probe and checks hosting again when the stream returns", async () => {
    const ready = Promise.withResolvers<{ username: string; uploadLimit: number }>()
    let calls = 0
    const built = await started([], {}, { me: () => {
      if (++calls === 1) return Promise.resolve({ username: "silt", uploadLimit, localHosting: hosting })
      if (calls === 2) return Promise.reject(new ApiError("offline", "offline"))
      return ready.promise
    } })
    const links: string[] = []
    const batch = built.session.attach(1, [file("first"), file("queued")], url => links.push(url))
    await built.flush()
    built.link("reconnecting")
    await built.flush()
    built.link("live")
    built.uploads[0]!.resolve(link("first"))
    await built.flush()
    expect(built.uploads).toHaveLength(1)
    expect(links).toEqual([link("first").url])
    expect(calls).toBe(3)
    ready.resolve({ username: "silt", uploadLimit: 0 })
    await batch
    expect(built.session.getState().notice).toContain("settings changed")
    await built.session.attach(1, [file("after")], url => links.push(url))
    expect(built.uploads).toHaveLength(1)
    expect(built.session.getState().auth).toBe("open")
  })

  it("sends files one at a time and hands back each link as it is ready", async () => {
    const built = await started([])
    const links: string[] = []
    const done = built.session.attach(1, [file("a.txt"), file("b.txt")], (url) => links.push(url))
    await built.flush()
    expect(built.uploads.map((upload) => upload.file.name)).toEqual(["a.txt"])
    expect(progress(built)).toEqual({ name: "a.txt", index: 1, total: 2 })
    built.uploads[0]?.resolve(link("a.txt"))
    await built.flush()
    expect(links).toEqual([link("a.txt").url])
    expect(progress(built)).toEqual({ name: "b.txt", index: 2, total: 2 })
    built.uploads[1]?.resolve(link("b.txt"))
    await done
    expect(links).toEqual([link("a.txt").url, link("b.txt").url])
    expect(built.session.getState().uploads.size).toBe(0)
    expect(built.session.getState().notice).toBeNull()
  })

  it("lines up files added while others are on their way, and keeps rooms apart", async () => {
    const built = await started([])
    const links: string[] = []
    void built.session.attach(1, [file("a.txt")], (url) => links.push(`1 ${url}`))
    void built.session.attach(1, [file("b.txt")], (url) => links.push(`1 ${url}`))
    void built.session.attach(2, [file("c.txt")], (url) => links.push(`2 ${url}`))
    await built.flush()
    expect(built.uploads.map((upload) => upload.file.name)).toEqual(["a.txt", "c.txt"])
    expect(progress(built)).toEqual({ name: "a.txt", index: 1, total: 2 })
    expect(progress(built, 2)).toEqual({ name: "c.txt", index: 1, total: 1 })
    built.uploads[1]?.resolve(link("c.txt"))
    built.uploads[0]?.resolve(link("a.txt"))
    await built.flush()
    expect(progress(built, 2)).toBeUndefined()
    expect(progress(built)).toEqual({ name: "b.txt", index: 2, total: 2 })
    built.uploads[2]?.resolve(link("b.txt"))
    await built.flush()
    expect(links).toEqual([`2 ${link("c.txt").url}`, `1 ${link("a.txt").url}`, `1 ${link("b.txt").url}`])
    expect(built.session.getState().uploads.size).toBe(0)

    void built.session.attach(1, [file("d.txt")], () => undefined)
    await built.flush()
    expect(progress(built)).toEqual({ name: "d.txt", index: 1, total: 1 })
  })

  it("holds back a file past the limit of the server and carries on with the next", async () => {
    const built = await started([])
    const links: string[] = []
    const done = built.session.attach(1, [file("film.mkv", uploadLimit + 1), file("fits.bin", uploadLimit)], (url) => links.push(url))
    await built.flush()
    expect(built.session.getState().notice).toBe("film.mkv is larger than the 2 MB this server takes.")
    expect(built.uploads.map((upload) => upload.file.name)).toEqual(["fits.bin"])
    expect(progress(built)).toEqual({ name: "fits.bin", index: 2, total: 2 })
    built.uploads[0]?.resolve(link("fits.bin"))
    await done
    expect(links).toEqual([link("fits.bin").url])
  })

  it.each([
    [new ApiError("rejected", "the file is empty", 400), "a.txt was not uploaded: the file is empty."],
    [new ApiError("rejected", "The server answered 413.", 413), "a.txt was not uploaded: it is larger than the proxy in front of this server lets through."],
    [new ApiError("rejected", "the file is larger than the 2 MB this server takes", 413), "a.txt was not uploaded: the file is larger than the 2 MB this server takes."],
  ])("says why a file did not arrive and sends the rest: %s", async (failure, notice) => {
    const built = await started([])
    const links: string[] = []
    const done = built.session.attach(1, [file("a.txt"), file("b.txt")], (url) => links.push(url))
    await built.flush()
    built.uploads[0]?.reject(failure)
    await built.flush()
    expect(built.session.getState().notice).toBe(notice)
    expect(built.session.getState().auth).toBe("open")
    built.uploads[1]?.resolve(link("b.txt"))
    await done
    expect(links).toEqual([link("b.txt").url])
    expect(built.session.getState().uploads.size).toBe(0)
  })

  it("says so instead of sending when the server takes no uploads", async () => {
    const built = rig([], { me: () => Promise.resolve({ username: "silt", uploadLimit: 0 }) })
    built.session.start()
    await built.flush()
    await built.session.attach(1, [file("a.txt")], () => { throw new Error("no link was expected") })
    expect(built.uploads).toEqual([])
    expect(built.session.getState()).toMatchObject({ localHosting: { limit: 0 }, notice: "Uploads are turned off on this server." })
    expect(built.session.getState().uploads.size).toBe(0)
  })

  it.each([new ApiError("offline", "offline"), new ApiError("malformed", "invalid"), new ApiError("timeout", "timeout"), new Error("lost")])("warns about possible publication without retrying a lost response (%s)", async failure => {
    const built = await started([])
    const links: string[] = []
    const done = built.session.attach(1, [file("first"), file("second")], url => links.push(url))
    await built.flush()
    built.uploads[0]!.reject(failure)
    await built.flush()
    built.uploads[1]!.resolve(link("second"))
    await done
    expect(links).toEqual([link("second").url])
    expect(built.uploads).toHaveLength(2)
    expect(progress(built)).toMatchObject({ name: "first", failure: "unconfirmed" })
    expect(progress(built, 2)).toBeUndefined()
    built.session.cancelUpload(1)
    expect(progress(built)).toBeUndefined()
  })

  it("keeps a Zipline public file URL mismatch distinct from unconfirmed uploads and still warns on sign-out", async () => {
    const built = await started([])
    const links: string[] = []
    const done = built.session.attach(1, [file("first"), file("second")], url => links.push(url))
    await built.flush()
    built.uploads[0]!.reject(new ApiError("publicUrlMismatch", "outside"))
    await built.flush()
    built.uploads[1]!.resolve(link("second"))
    await done
    expect(links).toEqual([link("second").url])
    expect(progress(built)).toMatchObject({ name: "first", failure: "publicUrlMismatch" })
    const leaving = built.session.signOut()
    expect(built.session.getState().notice).toContain("may already be public")
    await leaving
  })

  it("only clears the selected warning when its explicit replacement succeeds", async () => {
    const built = await started([])
    const links: string[] = []
    const add = (retry?: number, size = 3) => built.session.attach(1, [file("map.pdf", size)], url => links.push(url), retry)
    const first = add()
    await built.flush()
    built.uploads[0]!.reject(new Error("lost"))
    await first
    const warned = progress(built)
    if (!warned || !("failure" in warned)) throw new Error("No warning")
    const ordinary = add()
    await built.flush()
    built.uploads[1]!.resolve(link("ordinary"))
    await ordinary
    expect(progress(built)).toEqual(warned)
    await add(warned.attempt, uploadLimit + 1)
    expect(progress(built)).toEqual(warned)
    const retry = add(warned.attempt)
    await built.flush()
    built.uploads[2]!.resolve(link("replacement"))
    await retry
    expect(progress(built)).toBeUndefined()
    const another = add()
    await built.flush()
    built.uploads[3]!.reject(new Error("lost again"))
    await another
    const newer = progress(built)
    expect(newer).not.toEqual(warned)
    await add(warned.attempt)
    expect(progress(built)).toEqual(newer)
    expect(built.uploads).toHaveLength(4)
    expect(links).toEqual([link("ordinary").url, link("replacement").url])
  })

  it("reports a refusal during password renewal without suggesting the file is public", async () => {
    const renewal = Promise.withResolvers<{ username: string; uploadLimit: number }>()
    const built = await started([], {}, { changePassword: () => renewal.promise })
    const done = built.session.attach(1, [file("old")], () => undefined)
    await built.flush()
    const changed = built.session.changePassword("before", "after")
    built.uploads[0]!.reject(new ApiError("unauthorized", "sign in first", 401))
    await done
    expect(progress(built)).toBeUndefined()
    expect(built.session.getState().notice).toBe("old was not uploaded: sign in first.")
    renewal.resolve({ username: "silt", uploadLimit })
    await changed
    expect(built.session.getState().auth).toBe("open")
  })

  it("has nothing unsaved in a conversation that was deleted while signed out", async () => {
    const built = await started([])
    built.session.send(2, { text: "for a room that goes away", quote: "auto" })
    built.sends[0]?.reject(new ApiError("unauthorized", "expired", 401))
    await built.flush()
    await built.session.signIn({ username: "silt", password: "local fixture", rememberMe: false })
    built.link("live")
    expect(built.session.unsaved()).toBe(true)
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(1)], head: 0, preferences: defaultPreferences } })
    await built.flush()
    expect(built.session.unsaved()).toBe(false)
  })

  it("has something unsaved during an upload and while any guard says so", async () => {
    const built = await started([])
    const done = built.session.attach(1, [file("a.txt")], () => undefined)
    await built.flush()
    expect(built.session.unsaved()).toBe(true)
    built.uploads[0]?.resolve({ url: "https://chat.example/a.txt" } as Uploaded)
    await done
    expect(built.session.unsaved()).toBe(false)
    let typing = true
    const release = built.session.guard(() => typing)
    built.session.guard(() => false)
    expect(built.session.unsaved()).toBe(true)
    typing = false
    expect(built.session.unsaved()).toBe(false)
    typing = true
    release()
    expect(built.session.unsaved()).toBe(false)
  })

  it("stops at an expired sign-in and asks for a new one", async () => {
    const built = await started([])
    const links: string[] = []
    const done = built.session.attach(1, [file("a.txt"), file("b.txt")], (url) => links.push(url))
    await built.flush()
    built.uploads[0]?.reject(new ApiError("unauthorized", "expired", 401))
    await done
    expect(built.uploads).toHaveLength(1)
    expect(links).toEqual([])
    expect(built.session.getState()).toMatchObject({ auth: "locked", notice: "Your sign-in expired. Sign in and choose your files again." })
    expect(built.session.getState().uploads.size).toBe(0)
  })

  it("keeps previous file details out of the new session after a late refusal", async () => {
    const built = await started([])
    const first = built.session.attach(1, [file("a.txt"), file("b.txt")], () => undefined)
    const second = built.session.attach(2, [file("c.txt")], () => undefined)
    await built.flush()
    built.uploads[1]!.reject(new ApiError("unauthorized", "sign in first", 401))
    await second
    expect(built.session.getState().auth).toBe("locked")
    built.uploads[0]!.reject(new ApiError("unauthorized", "sign in first", 401))
    await first
    await built.session.signIn({ username: "silt", password: "local fixture", rememberMe: false })
    expect(built.session.getState()).toMatchObject({ auth: "open", notice: "Your sign-in expired. A file may already be public. Sign in to check your draft." })
  })

  it("ignores a late success after sign-in expires", async () => {
    const built = await started([])
    const links: string[] = []
    const first = built.session.attach(1, [file("a.txt")], (url) => links.push(url))
    const second = built.session.attach(2, [file("c.txt")], (url) => links.push(url))
    await built.flush()
    built.uploads[1]?.reject(new ApiError("unauthorized", "expired", 401))
    await second
    expect(built.session.getState()).toMatchObject({ auth: "locked", notice: "Your sign-in expired. A file may already be public. Sign in to check your draft." })
    built.uploads[0]?.resolve(link("a.txt"))
    await first
    expect(links).toEqual([])
    expect(built.session.getState()).toMatchObject({ auth: "locked", notice: "Your sign-in expired. A file may already be public. Sign in to check your draft." })
    expect(built.session.getState().uploads.size).toBe(0)
  })

  it("warns if a removed room had a transfer in flight and discards the late reply", async () => {
    const built = await started([])
    const links: string[] = []
    const done = built.session.attach(1, [file("file")], url => links.push(url))
    await built.flush()
    built.emit({ type: "networkRemoved", network: 1 })
    await done
    expect(built.uploads[0]?.aborted).toBe(true)
    expect(built.session.getState().notice).toContain("may already be public")
    built.uploads[0]!.resolve(link("file"))
    await built.flush()
    expect(links).toEqual([])
  })

  it("drops a link that arrives after signing out, and starts the next account clean", async () => {
    const built = await started([])
    const links: string[] = []
    const done = built.session.attach(1, [file("a.txt"), file("b.txt")], (url) => links.push(url))
    await built.flush()
    const leaving = built.session.signOut()
    expect(built.session.getState().notice).toContain("may already be public")
    expect(built.uploads[0]?.aborted).toBe(true)
    await leaving
    expect(built.session.getState()).toMatchObject({ localHosting: { limit: 0 }, auth: "locked" })
    expect(built.session.getState().uploads.size).toBe(0)
    built.uploads[0]?.resolve(link("a.txt"))
    await done
    expect(links).toEqual([])
    expect(built.uploads).toHaveLength(1)
    expect(built.session.getState().notice).toBeNull()
    expect(built.session.getState().uploads.size).toBe(0)

    await built.session.signIn({ username: "mira", password: "hunter22", rememberMe: false })
    expect(built.session.getState().localHosting.limit).toBe(uploadLimit)
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(1)], head: 0, preferences: defaultPreferences } })
    const next = built.session.attach(1, [file("c.txt")], (url) => links.push(url))
    await built.flush()
    expect(progress(built)).toEqual({ name: "c.txt", index: 1, total: 1 })
    built.uploads[1]?.resolve(link("c.txt"))
    await next
    expect(links).toEqual([link("c.txt").url])
  })

  it("ignores an empty pick and a pick made before signing in", async () => {
    const built = await started([])
    await built.session.attach(1, [], () => undefined)
    expect(built.session.getState().uploads.size).toBe(0)
    const fresh = rig([], { me: () => Promise.reject(new ApiError("unauthorized", "sign in first", 401)) })
    fresh.session.start()
    await fresh.flush()
    await fresh.session.attach(1, [file("a.txt")], () => undefined)
    expect(fresh.uploads).toEqual([])
    expect(fresh.session.getState().notice).toBeNull()
  })
})

describe("the last open room", () => {
  async function restarted(rooms: Buffer[], head: number, ask: (room: number, read: number) => Promise<Page>, preferred = 2) {
    const asked: number[] = []
    const built = rig([], { page: (room) => ask(room, asked.push(room)) }, undefined, undefined, undefined, undefined, undefined, { preferred })
    built.session.start()
    await built.flush()
    const early = [...asked]
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: rooms, head, preferences: defaultPreferences } })
    await built.flush()
    return { ...built, asked, early }
  }
  const page = (...ids: number[]): Page => ({ messages: ids.map((id) => message(id, { buffer: 2 })), hasOlder: false, hasNewer: false, head: ids.at(-1) ?? 0 })

  it("is read while the stream opens, and only once", async () => {
    const built = await restarted([buffer(1), buffer(2)], 5, () => Promise.resolve(page(4, 5)))
    expect(built.early).toEqual([2])
    expect(built.asked).toEqual([2])
    expect(shown(built, 2)).toEqual([4, 5])
    built.emit({ type: "message", message: message(6, { buffer: 2 }) })
    expect(shown(built, 2)).toEqual([4, 5, 6])
  })

  it("gets the lines that arrived between the page and the stream", async () => {
    const built = await restarted([buffer(1), buffer(2)], 6, (_, read) => Promise.resolve(read === 1 ? page(4, 5) : page(6)))
    expect(built.asked).toEqual([2, 2])
    expect(shown(built, 2)).toEqual([4, 5, 6])
  })

  it("is asked for again when the early read fails", async () => {
    const built = await restarted([buffer(1), buffer(2)], 5, (_, read) => read === 1 ? Promise.reject(new ApiError("offline", "Gone.")) : Promise.resolve(page(4, 5)))
    expect(built.asked).toEqual([2, 2])
    expect(shown(built, 2)).toEqual([4, 5])
  })

  it.each([
    { statusMessages: "grouped", fails: false }, { statusMessages: "hidden", fails: false }, { statusMessages: "hidden", fails: true },
  ] as const)("loads back to the messages from before a netsplit with joins $statusMessages and a failed early read $fails", async ({ statusMessages, fails }) => {
    const log = Array.from({ length: 2020 }, (_, i) => message(i + 1, { buffer: 2, kind: i < 20 ? "message" : i < 1020 ? "quit" : "join" }))
    const asked: unknown[] = []
    const built = rig([], {
      page: (room, cursor, limit) => {
        asked.push({ room, ...cursor, limit })
        if (fails && asked.length === 1) return Promise.reject(new ApiError("offline", "Gone."))
        const end = "before" in cursor ? cursor.before - 1 : log.length
        const start = Math.max(end - limit, 0)
        return Promise.resolve({ messages: log.slice(start, end), hasOlder: start > 0, hasNewer: end < log.length, head: log.length })
      },
    }, undefined, undefined, undefined, undefined, undefined, { preferred: 2 })
    const latest = { room: 2, latest: true, limit: 100 }
    built.session.start()
    await built.flush()
    expect(asked).toEqual([latest])
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(1), buffer(2, { newest: 2020, readUpTo: 2020 })], head: 2020, preferences: { ...defaultPreferences, statusMessages } } })
    await built.flush()
    const opened = fails ? [latest, latest] : [latest]
    expect(asked).toEqual(opened)
    built.session.near(2, "older", true)
    for (let turn = 0; turn < 10; turn++) await built.flush()
    expect(asked).toEqual([...opened, ...[1921, 1521, 1121, 721, 321].map((before) => ({ room: 2, before, limit: 400 }))])
    expect(shown(built, 2)).toEqual(log.map((line) => line.id))
    expect(built.session.getState().timelines.get(2)?.edge.kind).toBe("attached")
  })

  it("gives way to another room when it is gone", async () => {
    const built = await restarted([buffer(1)], 5, (room) => room === 2 ? Promise.reject(new ApiError("rejected", "Not found.", 404)) : Promise.resolve({ ...page(), head: 5 }))
    expect(built.session.getState()).toMatchObject({ active: 1, notice: null })
    expect(built.asked).toEqual([2, 1])
  })

  it("is not read for another account", async () => {
    let username = "silt"
    const asked: number[] = []
    const built = rig([], { me: () => Promise.reject(new ApiError("unauthorized", "Sign in.", 401)), signIn: () => Promise.resolve({ username, uploadLimit }), page: (room) => { asked.push(room); return Promise.resolve(page(5)) } }, undefined, undefined, undefined, undefined, undefined, { preferred: 2 })
    built.session.start()
    await built.flush()
    await built.session.signIn({ username, password: "hunter22", rememberMe: true })
    expect(asked).toEqual([2])
    await built.session.signOut()
    username = "reed"
    await built.session.signIn({ username, password: "hunter22", rememberMe: true })
    expect(asked).toEqual([2])
  })
})

describe("retained history", () => {
  it("keeps a tapped protected mention when newer messages expire before its page arrives", async () => {
    const { session, emit, flush, log } = await started([message(5, { buffer: 2, highlight: true }), message(6, { buffer: 2 }), message(7, { buffer: 2 })])
    session.queueNotification(2, 5)
    expect(session.followNotification()).toBe(true)
    log.splice(1, 1)
    emit({ type: "buffer", buffer: buffer(2, { newest: 7, historyVersion: 1, expiredThrough: 6 }) })
    await flush()
    const target = session.getState().timelines.get(2)!.target!
    expect(target.row).toBe(5)
    session.landed(2, target)
    expect(session.getState().notification).toBeNull()
  })

  it.each(["live", "snapshot"])("discards expired pages on a %s update even when the head stays put", async mode => {
    const built = await started([message(1), message(2, { buffer: 2 }), message(3)])
    const { session, emit, log, flush } = built
    session.warm(2)
    await flush()
    const other = session.getState().timelines.get(2)
    expect(shown(built)).toEqual([1, 3])
    expect(shown(built, 2)).toEqual([2])
    session.send(1, { text: "pending", quote: "never" })
    log.shift()
    const changed = buffer(1, { newest: 3, historyVersion: 1, expiredThrough: 1 })
    if (mode === "live") {
      emit({ type: "buffer", buffer: changed })
    } else {
      emit({ type: "snapshot", resumed: true, snapshot: { networks: [network], buffers: [changed, buffer(2)], head: 3, preferences: defaultPreferences } })
    }
    await flush()
    expect(shown(built)).toEqual([3])
    expect(session.getState().timelines.get(1)?.pending.map(line => line.text)).toEqual(["pending"])
    expect(session.getState().timelines.get(2)).toBe(other)
    const current = session.getState().timelines.get(1)
    emit({ type: "buffer", buffer: changed })
    await flush()
    expect(session.getState().timelines.get(1)).toBe(current)
  })

  it("ignores an older response after history changed and leaves other conversations alone", async () => {
    const first = Promise.withResolvers<Page>()
    let requests = 0
    const built = rig([], { page: () => ++requests === 1 ? first.promise : Promise.resolve({ messages: [message(2)], head: 2, hasNewer: false, hasOlder: false }) })
    built.session.start()
    await built.flush()
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(1), buffer(2)], head: 2, preferences: defaultPreferences } })
    built.emit({ type: "buffer", buffer: buffer(1, { historyVersion: 4, expiredThrough: 1 }) })
    first.resolve({ messages: [message(1), message(2)], head: 2, hasNewer: false, hasOlder: false })
    await built.flush()
    expect(shown(built)).toEqual([2])
    expect(requests).toBe(2)
  })
})

describe("old messages from soju", () => {
  const login = { address: "soju.example.invalid:6697", tls: true, username: "silt", password: "x" }
  const job = { network: 1, state: "waiting", chats: 0, chatsFetched: 0, fetched: 0, added: 0, present: 0 } as const

  it.each(["live", "snapshot"])("keeps the reader in place on a %s update and offers what was added above", async (mode) => {
    const log = [message(500), message(501)]
    const built = await started(log, {}, {
      page: (_room, cursor) => {
        const messages = "before" in cursor ? log.filter((line) => line.id < cursor.before) : log
        return Promise.resolve({ messages, hasOlder: messages[0]?.id !== log[0]?.id, hasNewer: false, head: 501 })
      },
    })
    const { session, emit, flush } = built
    expect(session.getState().timelines.get(1)?.hasOlder).toBe(false)
    const before = session.getState().timelines.get(1)!.chunks
    log.unshift(message(10), message(11))
    const changed = buffer(1, { newest: 501, historyVersion: 1, historyAdded: 1 })
    if (mode === "live") emit({ type: "buffer", buffer: changed })
    else emit({ type: "snapshot", resumed: true, snapshot: { networks: [network], buffers: [changed, buffer(2)], head: 501, preferences: defaultPreferences } })
    await flush()
    expect(session.getState().timelines.get(1)).toMatchObject({ status: "ready", hasOlder: true })
    expect(session.getState().timelines.get(1)!.chunks).toBe(before)
    session.pageOnce(1, "older")
    await flush()
    expect(shown(built)).toEqual([10, 11, 500, 501])
  })

  it.each([1, 2])("offers the older messages and drops a mention when both changed, with the messages at change %i", async (historyAdded) => {
    const log = [message(500, { highlight: true }), message(501)]
    const built = await started(log)
    log.splice(0, 2, message(10), message(500), message(501))
    built.emit({ type: "buffer", buffer: buffer(1, { newest: 501, historyVersion: 2, historyAdded, mentionsVersion: 1, mentionsExcluded: true, expiredThrough: 501 }) })
    await built.flush()
    const timeline = built.session.getState().timelines.get(1)!
    expect(timeline).toMatchObject({ status: "ready", hasOlder: true })
    expect(messagesOf(timeline).map((line) => [line.id, line.highlight])).toEqual([[500, false], [501, false]])
  })

  it("starts over when it missed an expiry before the older messages", async () => {
    const built = await started([message(500), message(501)])
    built.log.shift()
    built.emit({ type: "buffer", buffer: buffer(1, { newest: 501, historyVersion: 2, historyAdded: 2, expiredThrough: 500 }) })
    await built.flush()
    expect(shown(built)).toEqual([501])
  })

  it("follows a job from the import to its end and tells when it failed", async () => {
    const built = await started([])
    const { session, emit } = built
    await session.importSoju(login, ["Libera"], true)
    expect(session.getState().sojuJobs.get(100)?.state).toBe("waiting")
    emit({ type: "sojuJob", job: { ...job, network: 100, state: "fetching", chats: 3, chatsFetched: 1 } })
    expect(session.getState()).toMatchObject({ notice: null })
    emit({ type: "sojuJob", job: { ...job, network: 100, state: "failed", reason: "The connection to soju was lost." } })
    expect(session.getState().notice).toContain("Libera")
    await session.bringOldMessages(100)
    expect(session.getState().sojuJobs.get(100)?.state).toBe("waiting")
    emit({ type: "networkRemoved", network: 100 })
    expect(session.getState().sojuJobs.size).toBe(0)
  })

  it("follows a move off soju from the request, the stream and each snapshot", async () => {
    const answer = Promise.withResolvers<{ network: number; state: "waiting"; channels: [] }>()
    const built = await started([], {}, { startMove: () => answer.promise })
    const { session, emit } = built
    const move = { network: 1, address: "irc.example.invalid:6697", tls: true, nick: "silt", username: "", realname: "", channels: [], oldMessages: true }
    const asked = session.startMove(move)
    emit({ type: "sojuMove", move: { network: 1, state: "pausing", channels: [] } })
    answer.resolve({ network: 1, state: "waiting", channels: [] })
    await asked
    expect(session.getState().sojuMoves.get(1)?.state).toBe("pausing")
    emit({ type: "sojuMove", move: { network: 1, state: "failed", reason: "The nick is in use.", channels: [] } })
    expect(session.getState().sojuMoves.get(1)?.reason).toBe("The nick is in use.")
    await started([], {}).then((other) => other.session.startMove(move).then(() => expect(other.session.getState().sojuMoves.get(1)?.state).toBe("waiting")))
    const snapshot = { networks: [network], buffers: [buffer(1)], head: 0, preferences: defaultPreferences }
    emit({ type: "snapshot", resumed: true, snapshot: { ...snapshot, sojuMoves: [{ network: 1, state: "moved", paused: true, channels: [{ name: "#secret", needs: "invite" }] }] } })
    expect(session.getState().sojuMoves.get(1)).toMatchObject({ state: "moved", channels: [{ name: "#secret", needs: "invite" }] })
    emit({ type: "networkRemoved", network: 1 })
    expect(session.getState().sojuMoves.size).toBe(0)
  })

  const attempt = (change: object = {}) => ({ network: 1, address: "irc.example.invalid:6697", tls: true, nick: "silt", username: "", realname: "", account: "silt", accountPassword: "horse", serverPassword: "stable",
    inviteCommands: ["Bot enter sesame"], channels: [{ name: "#dock", key: "anchor" }, { name: "#pier" }], oldMessages: true, ...change })

  it("follows every move that one request starts and remembers what was typed, without a secret", async () => {
    const { session, emit } = await started([], {}, {
      moveFromSoju: (_login, networks) => {
        emit({ type: "sojuMove", move: { network: 100, state: "checking", channels: [] } })
        return Promise.resolve(networks.map(({ network }) => ({ network: network || 100, state: "waiting" as const, channels: [] })))
      },
    })
    await session.moveFromSoju(login, [{ soju: "7", ...attempt({ network: 0 }) }, { soju: "8", ...attempt() }])
    const { sojuMoves, sojuAttempts } = session.getState()
    expect([sojuMoves.get(100)?.state, sojuMoves.get(1)?.state]).toEqual(["checking", "waiting"])
    expect([...sojuAttempts.keys()]).toEqual([100, 1])
    expect(sojuAttempts.get(100)).toEqual({ address: "irc.example.invalid:6697", tls: true, nick: "silt", username: "", realname: "", account: "silt", channels: ["#dock", "#pier"], oldMessages: true })
    for (const secret of ["horse", "stable", "sesame", "anchor"]) expect(JSON.stringify([...sojuAttempts])).not.toContain(secret)
    emit({ type: "networkRemoved", network: 1 })
    expect([...session.getState().sojuAttempts.keys()]).toEqual([100])
    await session.signOut()
    expect(session.getState().sojuAttempts.size).toBe(0)
  })

  it("remembers nothing from a request that the server refused", async () => {
    const { session } = await started([], {}, { startMove: () => Promise.reject(new ApiError("rejected", "No.", 400)), moveFromSoju: () => Promise.reject(new ApiError("rejected", "No.", 400)) })
    await expect(session.startMove(attempt())).rejects.toThrow("No.")
    await expect(session.moveFromSoju(login, [{ soju: "7", ...attempt() }])).rejects.toThrow("No.")
    expect(session.getState()).toMatchObject({ sojuAttempts: new Map(), sojuMoves: new Map() })
  })

  it("tells once that a network could not move, however its history job ends", async () => {
    const { session, emit } = await started([])
    const step = (state: "checking" | "returning" | "failed" | "moved") => {
      session.dismissNotice()
      emit({ type: "sojuMove", move: { network: 1, state, channels: [] } })
      return session.getState().notice
    }
    expect(step("failed")).toBeNull()
    expect(step("checking")).toBeNull()
    emit({ type: "sojuJob", job: { ...job, state: "fetching" } })
    emit({ type: "sojuJob", job: { ...job, state: "failed", reason: "Stopped." } })
    expect(session.getState().notice).toBeNull()
    expect(step("returning")).toBe("Could not move Simnet to blabbrr. Open Import from soju to see why.")
    expect(step("failed")).toBeNull()
    step("checking")
    expect(step("failed")).toContain("Simnet")
    step("checking")
    expect(step("moved")).toBeNull()
    step("checking")
    step("failed")
    session.watchSoju(true)
    expect(session.getState().notice).toBeNull()
    step("checking")
    expect(step("failed")).toBeNull()
    session.watchSoju(false)
    step("checking")
    expect(step("failed")).toContain("Simnet")
  })

  it("keeps the news that arrived before the answer to a request", async () => {
    const answer = Promise.withResolvers<typeof job>()
    const { session, emit } = await started([], {}, { bringOldMessages: () => answer.promise })
    const asked = session.bringOldMessages(1)
    emit({ type: "sojuJob", job: { ...job, state: "done", added: 7 } })
    answer.resolve(job)
    await asked
    expect(session.getState().sojuJobs.get(1)).toMatchObject({ state: "done", added: 7 })
  })

  it("takes the jobs from each snapshot and asks for none without the choice", async () => {
    const built = await started([])
    await built.session.importSoju(login, ["Libera"])
    expect(built.session.getState().sojuJobs.size).toBe(0)
    built.emit({ type: "snapshot", resumed: true, snapshot: { networks: [network], buffers: [buffer(1)], sojuJobs: [{ ...job, state: "failed", reason: "No." }], head: 0, preferences: defaultPreferences } })
    expect(built.session.getState().sojuJobs.get(1)?.state).toBe("failed")
    built.emit({ type: "snapshot", resumed: true, snapshot: { networks: [network], buffers: [buffer(1)], head: 0, preferences: defaultPreferences } })
    expect(built.session.getState().sojuJobs.size).toBe(0)
  })
})

describe("mention choices", () => {
  const lines = Array.from({ length: 6 }, (_, i) => message(i + 1, { highlight: i % 2 === 0 }))
  const plain = (log: Message[]) => log.splice(0, log.length, ...log.map((line) => ({ ...line, highlight: false })))
  const highlighted = (built: Pick<Rig, "session">) => messagesOf(built.session.getState().timelines.get(1)!).filter((line) => line.highlight).map((line) => line.id)
  const excluded = buffer(1, { newest: 6, historyVersion: 1, mentionsVersion: 1, mentionsExcluded: true, expiredThrough: 6 })

  it.each(["live", "snapshot"])("updates the loaded lines in place after a %s change", async (mode) => {
    const built = await started([...lines])
    const { session, emit, flush } = built
    session.follow(1, false)
    emit({ type: "message", message: message(7, { highlight: true }) })
    built.log.push(message(7, { highlight: true }), message(8, { highlight: true, bookmarked: true }))
    emit({ type: "message", message: message(8, { highlight: true }) })
    const before = session.getState().timelines.get(1)!
    expect(before.unseen).toEqual({ count: 2, mentions: 2 })
    plain(built.log)
    if (mode === "live") emit({ type: "buffer", buffer: excluded })
    else emit({ type: "snapshot", resumed: true, snapshot: { networks: [network], buffers: [excluded, buffer(2)], head: 8, preferences: defaultPreferences } })
    expect(session.getState().timelines.get(1)?.status).toBe("ready")
    await flush()
    const after = session.getState().timelines.get(1)!
    expect(highlighted(built)).toEqual([])
    expect(after).toMatchObject({ status: "ready", following: false, unseen: { count: 2, mentions: 0 } })
    expect(after.load).toBe(before.load)
    expect(after.chunks.map((chunk) => chunk.key)).toEqual(before.chunks.map((chunk) => chunk.key))
  })

  it("follows a server that stops and starts supporting the choice on the same history", async () => {
    const built = await started([...lines])
    const reconnect = async (room: Buffer) => {
      built.emit({ type: "snapshot", resumed: true, snapshot: { networks: [network], buffers: [room, buffer(2)], head: 6, preferences: defaultPreferences } })
      await built.flush()
    }
    const { mentionsExcluded: _choice, mentionsVersion: _version, ...unsupported } = excluded
    const flagged = [...built.log]
    plain(built.log)
    await reconnect(excluded)
    expect(highlighted(built)).toEqual([])
    built.log.splice(0, built.log.length, ...flagged)
    await reconnect(unsupported)
    expect(highlighted(built)).toEqual([1, 3, 5])
    plain(built.log)
    await reconnect(excluded)
    expect(highlighted(built)).toEqual([])
  })

  it.each([0, 3])("refreshes only the loaded history with %i messages in a private chat", async (count) => {
    const messages = lines.slice(0, count)
    const chat = buffer(1, { kind: "query", name: "zeph", newest: count })
    const asked: PageCursor[] = []
    const built = await started(messages, { buffers: [chat] }, {
      page: (_room, cursor) => {
        asked.push(cursor)
        return Promise.resolve({ messages, head: count, hasOlder: false, hasNewer: false })
      },
    })
    asked.length = 0
    built.emit({ type: "buffer", buffer: { ...chat, historyVersion: 1, mentionsVersion: 1, mentionsExcluded: true } })
    await built.flush()
    expect(asked).toEqual(count ? [{ after: 0 }] : [])
  })

  it("refreshes a page that was requested before the change", async () => {
    const first = Promise.withResolvers<Page>()
    let requests = 0
    const answer = (highlight: boolean): Page => ({ messages: [message(1, { highlight })], head: 1, hasNewer: false, hasOlder: false })
    const built = rig([], { page: () => ++requests === 1 ? first.promise : Promise.resolve(answer(false)) })
    built.session.start()
    await built.flush()
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(1), buffer(2)], head: 1, preferences: defaultPreferences } })
    built.emit({ type: "buffer", buffer: excluded })
    first.resolve(answer(true))
    await built.flush()
    expect(shown(built)).toEqual([1])
    expect(highlighted(built)).toEqual([])
  })

  it("reads every loaded line again and takes the newest of two quick changes", async () => {
    const log = Array.from({ length: 900 }, (_, i) => message(i + 1, { highlight: true }))
    const asked: PageCursor[] = []
    const held: Array<() => void> = []
    let choice = true
    const built = await started([], { head: 900 }, {
      page: (_room, cursor, limit) => {
        asked.push(cursor)
        const start = "before" in cursor ? Math.max(cursor.before - 1 - limit, 0) : "after" in cursor ? cursor.after : log.length - limit
        const highlight = choice
        const answer = { messages: log.slice(start, start + limit).map((line) => ({ ...line, highlight })), head: 900, hasOlder: start > 0, hasNewer: start + limit < log.length }
        return "after" in cursor && held.length === 0 ? new Promise((resolve) => held.push(() => resolve(answer))) : Promise.resolve(answer)
      },
    })
    for (let turn = 0; turn < 5; turn++) {
      built.session.near(1, "older", true)
      await built.flush()
      built.session.near(1, "older", false)
    }
    const loaded = shown(built)
    expect(loaded.length).toBeGreaterThan(400)
    asked.length = 0
    built.emit({ type: "buffer", buffer: excluded })
    choice = false
    built.emit({ type: "buffer", buffer: { ...excluded, historyVersion: 2, mentionsVersion: 2 } })
    await built.flush()
    held[0]?.()
    for (let turn = 0; turn < 4; turn++) await built.flush()
    expect(shown(built)).toEqual(loaded)
    expect(highlighted(built)).toEqual([])
    expect(asked[0]).toEqual({ after: loaded[0]! - 1 })
  })

  it("loads the room again when the lines cannot be read or some expired as well", async () => {
    for (const [change, refuse] of [[excluded, true], [{ ...excluded, historyVersion: 2 }, false]] as const) {
      let refused = refuse
      const log = [...lines]
      const built = await started(log, {}, {
        page: (_room, cursor) => {
          if (refused && "after" in cursor) {
            refused = false
            return Promise.reject(new ApiError("offline", "Gone."))
          }
          return Promise.resolve({ messages: log.filter((line) => line.buffer === 1), head: 6, hasNewer: false, hasOlder: false })
        },
      })
      const before = built.session.getState().timelines.get(1)?.load
      plain(log)
      built.emit({ type: "buffer", buffer: change })
      await built.flush()
      expect(highlighted(built)).toEqual([])
      expect(built.session.getState().timelines.get(1)?.load).not.toBe(before)
    }
  })

  it("leaves newer lines alone when older ones expire after a change", async () => {
    const built = await started([...lines], { buffers: [excluded, buffer(2)] })
    const before = built.session.getState().timelines.get(1)
    built.emit({ type: "buffer", buffer: { ...excluded, historyVersion: 2, removedThrough: 0 } })
    await built.flush()
    expect(built.session.getState().timelines.get(1)).toBe(before)
  })

  it("asks the server for the choice and says when it did not change", async () => {
    const asked: unknown[] = []
    const answers = [Promise.resolve(buffer(1)), Promise.reject(new ApiError("offline", "Gone."))]
    const { session, flush } = await started([], {}, { excludeMentions: (...request) => { asked.push(request); return answers.shift()! } })
    session.excludeMentions(1, true)
    await flush()
    expect(session.getState().notice).toBeNull()
    session.excludeMentions(1, false)
    session.excludeMentions(99, true)
    await flush()
    expect(asked).toEqual([[1, true], [1, false]])
    expect(session.getState().notice).toBe("Mentions did not change. Check the connection and try again.")
  })
})

describe("autobrr access", () => {
  const edit = { name: network.name, address: "irc.example.invalid:6697", tls: true, nick: "registered", account: "new", website: "" }
  const alert = { code: "autobrr_revoke", network: network.name, revision: "A".repeat(32) }

  it("only retries the original edit on confirmation and keeps the instructions until dismissed", async () => {
    const requests: unknown[] = []
    const { editNetwork } = createApi({ exchange: (_, __, { body }) => {
      requests.push(body)
      return Promise.resolve(requests.length === 3 ? { status: 200, payload: { ...network, nick: edit.nick } } : { status: 409, payload: alert })
    } })
    const { session, flush } = await started([], {}, { editNetwork })
    const cancelled = session.editNetwork(1, edit)
    await flush()
    expect(session.getState().autobrr).toEqual({ kind: "save", network: network.name, busy: false })
    session.answerAutobrr(false)
    expect(await cancelled).toBe(false)
    expect(session.getState().autobrr).toBeNull()
    const saved = session.editNetwork(1, edit)
    await flush()
    session.answerAutobrr(true)
    session.answerAutobrr(true)
    expect(await saved).toBe(true)
    expect(requests).toEqual([edit, edit, { ...edit, confirmAutobrr: alert.revision }])
    expect(session.getState().networks[0]?.nick).toBe(edit.nick)
    expect(session.getState().autobrr).toEqual({ kind: "revoked", network: network.name })
    session.answerAutobrr(false)
    expect(session.getState().autobrr).toBeNull()
  })

  it("leaves only the confirmed channel and never approves a replacement grant", async () => {
    const requests: unknown[] = []
    const { send } = createApi({ exchange: (_, __, { body }) => {
      requests.push(body)
      return Promise.resolve({ status: 409, payload: requests.length === 1 ? alert : { ...alert, revision: "B".repeat(32) } })
    } })
    const { session, flush } = await started([], {}, { send })
    const leaving = session.command(1, "/part #room1")
    await flush()
    expect(session.getState().autobrr?.kind).toBe("leave")
    session.answerAutobrr(true)
    await expect(leaving).rejects.toThrow("access changed")
    expect(requests).toHaveLength(2)
    expect(requests[0]).toMatchObject({ text: "/part #room1" })
    expect(requests[1]).toEqual({ ...Object(requests[0]), confirmAutobrr: alert.revision })
    expect(session.getState().autobrr).toBeNull()
  })

  it("does not accept an outstanding confirmation after sign-out", async () => {
    let calls = 0
    const { editNetwork } = createApi({ exchange: () => {
      calls++
      return Promise.resolve({ status: 409, payload: alert })
    } })
    const { session, flush } = await started([], {}, { editNetwork })
    const saving = session.editNetwork(1, edit)
    await flush()
    expect(session.getState().autobrr?.kind).toBe("save")
    session.stop()
    session.answerAutobrr(true)
    expect(await saving).toBe(false)
    expect(session.getState().autobrr).toBeNull()
    expect(calls).toBe(1)
  })
})

describe("the version check of a native client", () => {
  type Compared = { version: string; minimumClientVersion: string; features: string[] } | null
  const build = { version: "1.5.0", minimumServerVersion: "1.2.0" }
  const inStep: Compared = { version: "1.4.0", minimumClientVersion: "1.0.0", features: ["pins"] }
  const olderServer: Compared = { ...inStep, version: "1.0.0" }
  const unauthorized = () => new ApiError("unauthorized", "Sign in again.", 401)

  function checked(accounts: Partial<SessionOptions["api"]> = {}, log: Message[] = [], made: SessionOptions["build"] | null = build, last?: Pick<SessionOptions, "signedIn">) {
    const versions: Deferred<Compared>[] = []
    const lists: (readonly string[] | null | "waiting")[] = []
    const built = rig(log, {
      serverVersion: () => new Promise((resolve, reject) => versions.push({ resolve, reject })),
      support: (listed) => {
        lists.push(listed)
        return { pins: listed === null || listed.includes("pins") } as Partial<Support> as Support
      },
      awaitSupport: () => { lists.push("waiting") },
      ...accounts,
    }, undefined, undefined, undefined, undefined, made ?? undefined, last)
    const answer = async (server: Compared | Error) => {
      const request = versions.shift()
      if (server instanceof Error) request!.reject(server)
      else request!.resolve(server)
      await built.flush()
    }
    const snapshot = async (head = 0, resumed = false) => {
      built.link("live")
      built.emit({ type: "snapshot", resumed, snapshot: { networks: [network], buffers: [buffer(1), buffer(2)], head, preferences: defaultPreferences } })
      await built.flush()
    }
    const open = async () => {
      built.session.start()
      await built.flush()
      await answer(inStep)
      await snapshot()
      built.session.open(1)
      await built.flush()
    }
    return { ...built, versions, lists, answer, snapshot, open }
  }

  it("reports activity once a later version check finds that the server supports it", async () => {
    const reports: [string, boolean][] = []
    const built = checked({
      support: (listed) => ({ activity: listed?.includes("activity") }) as Partial<Support> as Support,
      reportActivity: (connection, active) => {
        reports.push([connection, active])
        return Promise.resolve()
      },
    })
    built.session.start()
    await built.flush()
    await built.answer(new ApiError("offline", "Lost connection"))
    built.session.noteActivity("active")
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(1)], head: 0, preferences: defaultPreferences, connection: "first" } })
    await built.flush()
    expect(reports).toEqual([])
    await built.answer({ ...inStep, features: ["activity"] })
    expect(reports).toEqual([["first", true]])
  })

  it("never runs in the web client, which has every feature", async () => {
    const built = checked({}, [], null)
    built.session.start()
    await built.flush()
    expect(built.session.getState()).toMatchObject({ auth: "open", support: { pins: true }, outdated: null })
    expect(built.versions).toHaveLength(0)
    built.link("reconnecting")
    expect(built.hold()).toBeUndefined()
    expect(built.lists).toEqual([null])
  })

  it("asks for the version without waiting for the account after a saved sign-in", async () => {
    const account = Promise.withResolvers<Awaited<ReturnType<SessionOptions["api"]["me"]>>>()
    const built = checked({ me: () => account.promise }, [], build, { signedIn: true })
    built.session.start()
    expect(built.versions).toHaveLength(1)
    await built.answer(inStep)
    expect(built.session.getState().auth).toBe("checking")
    account.resolve({ username: "silt", uploadLimit, localHosting: hosting })
    await built.flush()
    expect(built.session.getState()).toMatchObject({ auth: "open", support: { pins: true } })
    expect(built.versions).toHaveLength(0)
  })

  it("asks again after signing in when the saved sign-in is refused", async () => {
    const built = checked({ me: () => Promise.reject(new ApiError("unauthorized", "Sign in.", 401)) }, [], build, { signedIn: true })
    built.session.start()
    await built.answer(new ApiError("unauthorized", "Sign in.", 401))
    expect(built.session.getState().auth).toBe("locked")
    const signingIn = built.session.signIn({ username: "silt", password: "hunter22", rememberMe: true })
    await built.flush()
    await built.answer(inStep)
    await signingIn
    expect(built.session.getState()).toMatchObject({ auth: "open", notice: null })
  })

  it("opens chat only after a restored session is in step", async () => {
    const built = checked()
    built.session.start()
    await built.flush()
    expect(built.session.getState()).toMatchObject({ auth: "checking", support: { pins: false } })
    await built.answer(inStep)
    expect(built.session.getState()).toMatchObject({ auth: "open", support: { pins: true }, outdated: null })
    expect(built.hold()).toBeUndefined()
  })

  it.each([
    ["sign in", (session: Session) => session.signIn({ username: "silt", password: "hunter22", rememberMe: true })],
    ["set up", (session: Session) => session.setUp({ username: "silt", password: "hunter22" })],
  ])("checks after %s and settles the form once the outcome is known", async (_, enter) => {
    const built = checked({ me: () => Promise.reject(unauthorized()) })
    built.session.start()
    await built.flush()
    let settled = false
    const entering = enter(built.session).then(() => { settled = true })
    await built.flush()
    expect(built.session.getState().auth).toBe("locked")
    expect(settled).toBe(false)
    await built.answer(olderServer)
    await entering
    expect(built.session.getState()).toMatchObject({
      auth: "outdated", username: "silt", link: "idle",
      outdated: { side: "server", client: "1.5.0", server: "1.0.0", needs: "1.2.0", signedIn: true, checking: false, unanswered: false },
    })
  })

  it.each([
    ["an older server", olderServer, { side: "server", server: "1.0.0", needs: "1.2.0" }],
    ["a server without the version endpoint", null, { side: "server", server: null, needs: "1.2.0" }],
    ["a server that needs a newer client", { ...inStep, minimumClientVersion: "1.6.0" }, { side: "client", server: "1.4.0", needs: "1.6.0" }],
  ])("keeps chat closed on %s", async (_, server, found) => {
    const built = checked()
    built.session.start()
    await built.flush()
    await built.answer(server)
    expect(built.session.getState()).toMatchObject({ auth: "outdated", outdated: { ...found, client: "1.5.0", signedIn: true } })
  })

  it.each([
    ["a dev server", { version: "dev", minimumClientVersion: "9.0.0", features: ["pins"] }, build, true],
    ["a dev client", { ...inStep, version: "0.0.1", minimumClientVersion: "9.0.0" }, { ...build, version: "dev" }, true],
    ["a server without the endpoint before any minimum", null, { ...build, minimumServerVersion: "0.0.0" }, false],
  ])("never blocks %s", async (_, server, made, pins) => {
    const built = checked({}, [], made)
    built.session.start()
    await built.flush()
    await built.answer(server)
    expect(built.session.getState()).toMatchObject({ auth: "open", support: { pins }, outdated: null })
  })

  it.each(["timeout", "offline", "unavailable", "malformed", "rejected"] as const)("opens chat without newer features after a %s failure and asks again", async (failure) => {
    const built = checked()
    built.session.start()
    await built.flush()
    await built.answer(new ApiError(failure, "No version."))
    expect(built.session.getState()).toMatchObject({ auth: "open", support: { pins: false }, outdated: null })
    await built.snapshot()
    await built.answer(new ApiError(failure, "No version."))
    expect(built.session.getState()).toMatchObject({ auth: "open", support: { pins: false }, outdated: null })
    expect(built.versions).toHaveLength(0)
    built.runTimers()
    await built.answer(inStep)
    expect(built.session.getState()).toMatchObject({ auth: "open", support: { pins: true } })
    built.runTimers()
    expect(built.versions).toHaveLength(0)
  })

  it("asks again as soon as chat is live when a server that restarts misses the check", async () => {
    const built = checked()
    await built.open()
    built.link("reconnecting")
    const held = built.hold()
    await built.answer(new ApiError("offline", "The server cannot be reached."))
    await held
    expect(built.versions).toHaveLength(0)
    await built.snapshot(0, true)
    expect(built.versions).toHaveLength(1)
    await built.answer(olderServer)
    expect(built.session.getState()).toMatchObject({ auth: "outdated", link: "idle" })
  })

  it("asks only once when a reconnect gets its answer", async () => {
    const built = checked()
    await built.open()
    built.link("reconnecting")
    void built.hold()
    await built.answer(new ApiError("offline", "The server cannot be reached."))
    built.link("reconnecting")
    void built.hold()
    await built.answer(inStep)
    await built.snapshot(0, true)
    expect(built.versions).toHaveLength(0)
  })

  it.each([
    ["as soon as chat is live", (built: ReturnType<typeof checked>) => built.snapshot()],
    ["after a minute", async (built: ReturnType<typeof checked>) => {
      await built.snapshot()
      await built.answer(new ApiError("timeout", "No version."))
      built.runTimers()
    }],
  ])("keeps push registration waiting while it asks again %s", async (_, askAgain) => {
    const built = checked()
    built.session.start()
    await built.flush()
    await built.answer(new ApiError("timeout", "No version."))
    await askAgain(built)
    expect(built.versions).toHaveLength(1)
    let settled = false
    const waiting = built.session.compared().then(() => { settled = true })
    await built.flush()
    expect(settled).toBe(false)
    await built.answer(olderServer)
    await waiting
    expect(built.session.getState().auth).toBe("outdated")
  })

  it.each([
    ["fits", inStep],
    ["still gives no answer", new ApiError("offline", "The server cannot be reached.")],
  ])("sends a waiting message only once the check that runs again as chat goes live %s", async (_, outcome) => {
    const built = checked()
    await built.open()
    built.link("reconnecting")
    void built.hold()
    built.session.send(1, { text: "waiting", quote: "auto" })
    await built.answer(new ApiError("offline", "The server cannot be reached."))
    await built.snapshot(0, true)
    expect(built.versions).toHaveLength(1)
    expect(built.sends).toHaveLength(0)
    await built.answer(outcome)
    expect(built.sends.map((send) => send.body.text)).toEqual(["waiting"])
  })

  it("keeps a waiting message for the update when the check that runs again finds an older server", async () => {
    const built = checked()
    await built.open()
    built.link("reconnecting")
    void built.hold()
    built.session.send(1, { text: "waiting", quote: "auto" })
    await built.answer(new ApiError("offline", "The server cannot be reached."))
    await built.snapshot(0, true)
    await built.answer(olderServer)
    expect(built.session.getState().auth).toBe("outdated")
    expect(built.sends).toHaveLength(0)
    built.session.recheck()
    await built.flush()
    await built.answer(inStep)
    await built.snapshot()
    expect(built.sends.map((send) => send.body.text)).toEqual(["waiting"])
  })

  it.each(["account", "version"])("sends at once after a second try fits while the first one still waits for the %s", async (stuck) => {
    const account = { username: "silt", uploadLimit, localHosting: hosting }
    let hang = false
    const built = checked({ me: () => hang ? new Promise(() => {}) : Promise.resolve(account) })
    await built.open()
    built.link("reconnecting")
    void built.hold()
    built.session.send(1, { text: "waiting", quote: "auto" })
    await built.answer(olderServer)
    hang = stuck === "account"
    built.session.recheck()
    await built.flush()
    if (stuck === "version") expect(built.versions.splice(0)).toHaveLength(1)
    hang = false
    built.session.recheck()
    await built.flush()
    await built.answer(inStep)
    await built.snapshot()
    built.session.send(1, { text: "new", quote: "auto" })
    await built.flush()
    expect(built.sends.map((send) => send.body.text)).toEqual(["waiting", "new"])
  })

  it("holds new messages and due retries while it asks again after a minute", async () => {
    const built = checked()
    await built.open()
    built.link("reconnecting")
    void built.hold()
    await built.answer(new ApiError("offline", "The server cannot be reached."))
    await built.snapshot(0, true)
    await built.answer(new ApiError("offline", "The server cannot be reached."))
    const minute = built.timers.find((timer) => !timer.cancelled && timer.delayMs === 60_000)!
    built.session.send(1, { text: "due", quote: "auto" })
    built.session.send(1, { text: "later", quote: "auto" })
    built.sends[0]!.reject(new ApiError("unavailable", "Server down"))
    await built.flush()
    const due = built.timers.at(-1)!
    built.sends[1]!.reject(new ApiError("unavailable", "Server down"))
    await built.flush()
    const later = built.timers.at(-1)!
    minute.run()
    await built.flush()
    due.run()
    built.session.send(1, { text: "new", quote: "auto" })
    await built.flush()
    expect(built.sends).toHaveLength(2)
    await built.answer(inStep)
    expect(built.sends.slice(2).map((send) => send.body.text)).toEqual(["due", "new"])
    expect(later.cancelled).toBe(false)
    later.run()
    expect(built.sends.at(-1)!.body.text).toBe("later")
  })

  it("closes chat when the server turns out to be too old after an unanswered check", async () => {
    const built = checked()
    built.session.start()
    await built.flush()
    await built.answer(new ApiError("timeout", "No version."))
    await built.snapshot()
    await built.answer(new ApiError("timeout", "No version."))
    built.runTimers()
    await built.answer(olderServer)
    expect(built.session.getState()).toMatchObject({ auth: "outdated", link: "idle" })
  })

  it("asks for a new sign-in when the check finds an expired one", async () => {
    const built = checked()
    built.session.start()
    await built.flush()
    await built.answer(unauthorized())
    expect(built.session.getState()).toMatchObject({ auth: "locked", outdated: null })
    const entering = built.session.signIn({ username: "silt", password: "hunter22", rememberMe: true })
    const refused = expect(entering).rejects.toThrow("The server ended this sign-in. Try again.")
    await built.flush()
    await built.answer(unauthorized())
    await refused
    expect(built.session.getState().auth).toBe("locked")
  })

  it.each([
    ["1.6.0", false, { auth: "outdated", outdated: { side: "client", server: null, needs: "1.6.0", signedIn: false } }],
    ["1.6.0", true, { auth: "outdated", outdated: { side: "client", server: null, needs: "1.6.0", signedIn: false } }],
    ["1.5.0", false, { auth: "locked", outdated: null }],
    ["1.5.0", true, { auth: "setup", outdated: null }],
    [undefined, false, { auth: "locked", outdated: null }],
  ])("compares with the minimum %s of the sign-in check, setup %s", async (minimumClientVersion, setupRequired, expected) => {
    const built = checked({ me: () => Promise.reject(unauthorized()), setupState: () => Promise.resolve({ setupRequired, minimumClientVersion }) })
    built.session.start()
    await built.flush()
    expect(built.session.getState()).toMatchObject(expected)
    expect(built.versions).toHaveLength(0)
  })

  it("returns to the sign-in form once the client is new enough again", async () => {
    let minimumClientVersion = "1.6.0"
    const built = checked({ me: () => Promise.reject(unauthorized()), setupState: () => Promise.resolve({ setupRequired: false, minimumClientVersion }) })
    built.session.start()
    await built.flush()
    minimumClientVersion = "1.5.0"
    built.session.recheck()
    expect(built.session.getState().outdated).toMatchObject({ checking: true })
    await built.flush()
    expect(built.session.getState()).toMatchObject({ auth: "locked", outdated: null })
  })

  it("ignores an answer from before a reconnect", async () => {
    const built = checked()
    await built.open()
    built.link("reconnecting")
    void built.hold()
    built.link("reconnecting")
    const current = built.hold()
    expect(built.versions).toHaveLength(2)
    await built.answer(olderServer)
    expect(built.session.getState().auth).toBe("open")
    expect(built.hold()).toBe(current)
    await built.answer(inStep)
    expect(built.session.getState().auth).toBe("open")
    expect(built.hold()).toBeUndefined()
  })

  it("ignores an answer that arrives after signing out", async () => {
    const built = checked()
    await built.open()
    built.link("reconnecting")
    void built.hold()
    await built.session.signOut()
    await built.answer(olderServer)
    expect(built.session.getState()).toMatchObject({ auth: "locked", outdated: null })
  })

  it("holds the stream and every waiting send until a reconnect has been checked", async () => {
    const built = checked()
    await built.open()
    built.session.send(1, { text: "before", quote: "auto" })
    built.sends[0]!.reject(new ApiError("offline", "The server cannot be reached."))
    await built.flush()
    built.link("reconnecting")
    built.session.send(1, { text: "during", quote: "auto" })
    const held = built.hold()
    expect(held).toBeDefined()
    built.runTimers()
    await built.flush()
    expect(built.sends).toHaveLength(1)
    await built.answer(inStep)
    await held
    expect(built.hold()).toBeUndefined()
    expect(built.sends).toHaveLength(1)
    await built.snapshot(0, true)
    expect(built.sends.slice(1).map((entry) => entry.body.text).sort()).toEqual(["before", "during"])
    expect(built.sends[1]!.body.clientTag).not.toBe(built.sends[2]!.body.clientTag)
  })

  it.each(["before", "after"])("sends nothing to a conversation that left the list when the retry was due %s the check ended", async (moment) => {
    const built = checked()
    await built.open()
    built.session.send(1, { text: "too late", quote: "auto" })
    built.sends[0]!.reject(new ApiError("unavailable", "Restarting."))
    await built.flush()
    built.link("reconnecting")
    void built.hold()
    if (moment === "before") built.runTimers()
    await built.answer(inStep)
    built.runTimers()
    await built.flush()
    built.link("live")
    built.emit({ type: "snapshot", resumed: true, snapshot: { networks: [network], buffers: [buffer(2)], head: 0, preferences: defaultPreferences } })
    await built.flush()
    expect(built.sends).toHaveLength(1)
  })

  it("keeps newer features on screen during a reconnect while their requests wait for the new list", async () => {
    const built = checked()
    await built.open()
    built.link("reconnecting")
    void built.hold()
    expect(built.lists.at(-1)).toBe("waiting")
    expect(built.session.getState().support).toEqual({ pins: true })
    await built.answer({ ...inStep, features: [] })
    expect(built.lists.at(-1)).toEqual([])
    expect(built.session.getState().support).toEqual({ pins: false })
  })

  it("leaves chat unread while the update screen covers it", async () => {
    const built = checked({}, [message(5), message(6)])
    await built.open()
    built.session.attend(false)
    built.link("reconnecting")
    void built.hold()
    await built.answer(inStep)
    built.link("live")
    built.emit({ type: "snapshot", resumed: true, snapshot: { networks: [network], buffers: [buffer(1, { unread: 1, mentions: 1, newest: 6 }), buffer(2)], head: 6, preferences: defaultPreferences } })
    await built.flush()
    built.link("reconnecting")
    void built.hold()
    await built.answer(olderServer)
    const before = built.reads.length
    built.session.attend(true)
    built.runTimers()
    await built.flush()
    expect(built.reads).toHaveLength(before)
    expect(built.session.getState().buffers[0]).toMatchObject({ unread: 1, mentions: 1 })
  })

  it.each([["succeeds", inStep], ["fails", olderServer]] as const)("sends a message once when Try again was pressed during a check that %s", async (_, first) => {
    const built = checked()
    await built.open()
    built.session.send(1, { text: "again", quote: "auto" })
    built.sends[0]!.reject(new ApiError("rejected", "No."))
    await built.flush()
    const tag = built.sends[0]!.body.clientTag
    built.link("reconnecting")
    void built.hold()
    built.session.resend(1, tag)
    await built.answer(first)
    if (first === inStep) built.session.resend(1, tag)
    else {
      built.session.recheck()
      await built.flush()
      await built.answer(inStep)
    }
    expect(built.sends).toHaveLength(1)
    await built.snapshot()
    expect(built.sends.map((entry) => entry.body.clientTag)).toEqual([tag, tag])
  })

  it("waits for the rooms of an updated server before Try again sends a message", async () => {
    const built = checked()
    await built.open()
    built.session.send(1, { text: "refused", quote: "auto" })
    built.sends[0]!.reject(new ApiError("rejected", "No."))
    await built.flush()
    built.link("reconnecting")
    void built.hold()
    await built.answer(olderServer)
    built.session.recheck()
    await built.flush()
    await built.answer(inStep)
    built.link("connecting")
    built.session.resend(1, built.sends[0]!.body.clientTag)
    await built.flush()
    expect(built.sends).toHaveLength(1)
    built.link("live")
    built.emit({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [buffer(2)], head: 0, preferences: defaultPreferences } })
    await built.flush()
    expect(built.sends).toHaveLength(1)
  })

  it("ignores an expired sign-in reported to an earlier connection", async () => {
    const late = Promise.withResolvers<never>()
    let answers = 0
    const built = checked({ me: () => ++answers === 2 ? late.promise : Promise.resolve({ username: "silt", uploadLimit, localHosting: hosting }) })
    await built.open()
    built.link("reconnecting")
    void built.hold()
    built.link("reconnecting")
    void built.hold()
    late.reject(unauthorized())
    await built.flush()
    expect(built.session.getState().auth).toBe("open")
  })

  it("ignores a sign-in check that answers after a later Try again", async () => {
    const late = Promise.withResolvers<{ setupRequired: boolean; minimumClientVersion: string }>()
    const answers = [Promise.resolve({ setupRequired: false, minimumClientVersion: "1.6.0" }), late.promise]
    let failure = unauthorized()
    const built = checked({ me: () => Promise.reject(failure), setupState: () => answers.shift()! })
    built.session.start()
    await built.flush()
    built.session.recheck()
    await built.flush()
    failure = new ApiError("offline", "Gone.")
    built.session.recheck()
    await built.flush()
    late.resolve({ setupRequired: false, minimumClientVersion: "1.0.0" })
    await built.flush()
    expect(built.session.getState()).toMatchObject({ auth: "outdated", outdated: { side: "client", unanswered: true } })
  })

  it("closes chat on a server that became too old and sends the waiting messages after Try again", async () => {
    const built = checked({}, [message(5)])
    await built.open()
    built.session.send(1, { text: "in flight", quote: "auto" })
    built.session.send(1, { text: "waiting", quote: "auto" })
    built.sends[1]!.reject(new ApiError("offline", "The server cannot be reached."))
    await built.flush()
    const tags = built.sends.map((entry) => entry.body.clientTag)
    built.link("reconnecting")
    void built.hold()
    await built.answer(olderServer)
    expect(built.session.getState()).toMatchObject({ auth: "outdated", username: "silt", active: 1, link: "idle", offline: false })
    built.runTimers()
    await built.flush()
    expect(built.sends).toHaveLength(2)
    built.session.recheck()
    await built.flush()
    await built.answer(inStep)
    expect(built.session.getState()).toMatchObject({ auth: "open", active: 1, outdated: null })
    expect(built.sends).toHaveLength(2)
    await built.snapshot(5)
    expect(built.sends.slice(2).map((entry) => entry.body.clientTag).sort()).toEqual([...tags].sort())
    expect(shown(built, 1)).toEqual([5])
  })

  it("drops a waiting message that the earlier connection did deliver", async () => {
    const built = checked()
    await built.open()
    built.session.send(1, { text: "delivered", quote: "auto" })
    built.link("reconnecting")
    void built.hold()
    await built.answer(olderServer)
    const delivered = message(6, { text: "delivered", self: true })
    built.log.push(delivered)
    built.sends[0]!.resolve({ messages: [delivered], partial: false })
    await built.flush()
    built.session.recheck()
    await built.flush()
    await built.answer(inStep)
    await built.snapshot(6)
    expect(built.sends).toHaveLength(1)
    expect(built.session.getState().timelines.get(1)?.pending).toEqual([])
  })

  it("keeps a setting that was not saved from blocking the next one", async () => {
    const built = checked()
    await built.open()
    built.session.changePreferences({ statusMessages: "each" })
    built.link("reconnecting")
    void built.hold()
    await built.answer(olderServer)
    built.session.recheck()
    await built.flush()
    await built.answer(inStep)
    await built.snapshot()
    built.session.changePreferences({ statusMessages: "hidden" })
    expect(built.settings.map((entry) => entry.change).at(-1)).toEqual({ statusMessages: "hidden" })
  })

  it("stays closed while the server does not answer and says so", async () => {
    let reachable = true
    const built = checked({ me: () => reachable ? Promise.resolve({ username: "silt", uploadLimit, localHosting: hosting }) : Promise.reject(new ApiError("offline", "Gone.")) })
    built.session.start()
    await built.flush()
    await built.answer(olderServer)
    reachable = false
    built.session.recheck()
    expect(built.session.getState().outdated).toMatchObject({ checking: true, unanswered: false })
    await built.flush()
    expect(built.session.getState()).toMatchObject({ auth: "outdated", outdated: { side: "server", checking: false, unanswered: true } })
    reachable = true
    built.session.recheck()
    await built.flush()
    await built.answer(olderServer)
    expect(built.session.getState().outdated).toMatchObject({ checking: false, unanswered: false })
  })

  it("asks for a sign-in that expired meanwhile and signs out on request", async () => {
    let signedIn = true
    const built = checked({ me: () => signedIn ? Promise.resolve({ username: "silt", uploadLimit, localHosting: hosting }) : Promise.reject(unauthorized()) })
    built.session.start()
    await built.flush()
    await built.answer(olderServer)
    signedIn = false
    built.session.recheck()
    await built.flush()
    expect(built.session.getState()).toMatchObject({ auth: "locked", username: "silt", outdated: null })

    const other = checked()
    other.session.start()
    await other.flush()
    await other.answer(olderServer)
    await other.session.signOut()
    expect(other.session.getState()).toMatchObject({ auth: "locked", username: null, outdated: null })
  })

  it("only checks again from the outdated state", async () => {
    const built = checked()
    await built.open()
    built.session.recheck()
    await built.flush()
    expect(built.versions).toHaveLength(0)
    expect(built.session.getState().auth).toBe("open")
  })

  it("lets a push registration wait for the outcome", async () => {
    const built = checked()
    await built.open()
    built.link("reconnecting")
    let settled = false
    const waiting = built.session.compared().then(() => { settled = true })
    await built.flush()
    expect(settled).toBe(false)
    built.link("reconnecting")
    await built.answer(inStep)
    expect(settled).toBe(false)
    await built.answer(olderServer)
    await waiting
    expect(built.session.getState().auth).toBe("outdated")
  })

  it.each([
    ["answers", () => Promise.resolve({ username: "silt", uploadLimit, localHosting: hosting }), "outdated"],
    ["is refused", () => Promise.reject(unauthorized()), "locked"],
  ])("lets a push registration wait for a sign-in that %s", async (_, answer, auth) => {
    const login = Promise.withResolvers<undefined>()
    const built = checked({ me: () => Promise.reject(unauthorized()), signIn: async () => { await login.promise; return answer() } })
    built.session.start()
    await built.flush()
    const entering = built.session.signIn({ username: "silt", password: "hunter22", rememberMe: true }).catch(() => {})
    let settled = false
    const waiting = built.session.compared().then(() => { settled = true })
    await built.flush()
    expect(settled).toBe(false)
    login.resolve(undefined)
    await built.flush()
    if (auth === "outdated") await built.answer(olderServer)
    await Promise.all([entering, waiting])
    expect(built.session.getState().auth).toBe(auth)
  })

  it("keeps a push registration waiting for the first sign-in when a second one is refused", async () => {
    const logins = [Promise.resolve({ username: "silt", uploadLimit, localHosting: hosting }), Promise.reject(unauthorized())]
    const built = checked({ me: () => Promise.reject(unauthorized()), signIn: () => logins.shift()! })
    built.session.start()
    await built.flush()
    const enter = () => built.session.signIn({ username: "silt", password: "hunter22", rememberMe: true }).catch(() => {})
    const entering = [enter(), enter()]
    let settled = false
    const waiting = built.session.compared().then(() => { settled = true })
    await built.flush()
    expect(settled).toBe(false)
    await built.answer(olderServer)
    await Promise.all([...entering, waiting])
    expect(built.session.getState().auth).toBe("outdated")
  })
})

describe("closing private chats together", () => {
  const chat = (id: number, extra: Partial<Buffer> = {}) => buffer(id, { kind: "query", name: `nick${id}`, newest: 4, readUpTo: 4, historyVersion: 2, readVersion: 3, stateVersion: 5, ...extra })
  const version = (id: number) => ({ id, newest: 4, historyVersion: 2, readUpTo: 4, readVersion: 3, unread: 0, mentions: 0, pinned: false, stateVersion: 5 })
  type Answer = Awaited<ReturnType<SessionOptions["api"]["closeChats"]>>
  const chats = [buffer(1), chat(2), chat(3), chat(4)]
  const features = ["conversation-close"]
  const all = { networks: [network], buffers: chats, head: 0, preferences: defaultPreferences, features }
  const closed = (id: number, stateVersion = 6): StreamEvent => ({ type: "buffer", buffer: chat(id, { closed: true, stateVersion }) })
  const again = (built: Rig, buffers: Buffer[], extra: Partial<Snapshot> = {}) => {
    built.link("live")
    built.emit({ type: "snapshot", resumed: true, snapshot: { ...all, buffers, ...extra } })
  }

  async function managing(ids: readonly number[], buffers = chats) {
    const asked: Array<{ ids: number[]; chats: readonly unknown[] } & Deferred<Answer>> = []
    const built = await started([], { ...all, buffers }, {
      closeChats: (sent) => new Promise((resolve, reject) => asked.push({ ids: sent.map(({ id }) => id), chats: sent, resolve, reject })),
    })
    built.session.manageChats()
    built.session.chooseChats(ids, true)
    const answer = (index: number, outcome: Answer[number]["outcome"] = "closed") => asked[index]!.resolve(asked[index]!.ids.map((id) => ({ id, outcome })))
    return { built, session: built.session, asked, answer, closing: () => built.session.getState().closing }
  }

  it("sends each chat as it was when it was selected", async () => {
    const { built, session, asked, answer, closing } = await managing([2, 3])
    built.emit({ type: "message", message: message(9, { buffer: 2 }) })
    session.chooseChats([2, 4], true)
    expect(asked).toEqual([])
    const done = session.closeChats([])
    expect(asked[0]!.chats).toEqual([version(2), version(3), version(4)])
    expect(closing().stage).toBe("closing")
    session.chooseChats([3], false)
    void session.closeChats([])
    expect(asked).toHaveLength(1)
    asked[0]!.resolve([{ id: 2, outcome: "changed" }, { id: 3, outcome: "closed" }, { id: 4, outcome: "closed" }])
    await done
    expect(closing()).toEqual({ stage: "choosing", chosen: new Map(), result: { closed: 2, left: new Map([[2, "skipped"]]) } })
    session.chooseChats([2], true)
    expect(closing().result?.left.get(2)).toBe("skipped")
    void session.closeChats([])
    expect(closing().result).toBeNull()
    answer(0)
  })

  it("selects only private chats that are open", async () => {
    const { session, closing } = await managing([1, 2, 3, 9], [buffer(1), chat(2), chat(3, { closed: true })])
    expect([...closing().chosen.keys()]).toEqual([2])
    session.chooseChats([2], false)
    expect(closing().chosen.size).toBe(0)
  })

  it("asks for nothing when the selection is only chats in use here", async () => {
    const { built, session, asked, closing } = await managing([2, 3, 4], [...chats, chat(5), chat(6), chat(7)])
    session.chooseChats([5, 6, 7], true)
    session.open(2)
    session.send(3, { text: "waiting", quote: "auto" })
    session.send(4, { text: "refused", quote: "auto" })
    built.sends[1]!.reject(new ApiError("rejected", "no"))
    void session.attach(5, [{ name: "a.png", size: 3, file: null }], () => {})
    await built.flush()
    expect([2, 3, 4, 5, 6, 7].map(session.unfinished)).toEqual([null, "sending", "failed", "upload", null, null])
    const command = session.command(6, "/whois wren")
    expect(session.unfinished(6)).toBe("sending")
    await session.closeChats([7])
    expect(asked).toEqual([])
    expect(closing().result).toEqual({ closed: 0, left: new Map([2, 3, 4, 5, 6, 7].map((id) => [id, "skipped"])) })
    built.sends.at(-1)!.resolve({ status: "sent" } as never)
    await command.catch(() => {})
    expect(session.unfinished(6)).toBeNull()
  })

  it.each(["answered", "refused"] as const)("offers a chat again once its command is %s", async (ending) => {
    const { built, session } = await managing([])
    const shown: Array<ReturnType<typeof session.unfinished>> = []
    const command = session.command(2, "/close").catch(() => {})
    session.subscribe(() => shown.push(session.unfinished(2)))
    expect(session.unfinished(2)).toBe("sending")
    if (ending === "answered") built.sends[0]!.resolve({ status: "sent" } as never)
    else built.sends[0]!.reject(new ApiError("timeout", "Lost"))
    await command
    expect(shown.at(-1)).toBeNull()
  })

  it("refuses new work in a chat until the close is settled", async () => {
    const { built, session, asked, answer } = await managing([2, 3])
    const done = session.closeChats([])
    let released = 0
    expect(session.send(2, { text: "hello", quote: "auto" })).toBe(false)
    expect(session.getState().notice).toBe("This chat is closing. Try again in a moment.")
    await expect(session.command(2, "/me waves")).rejects.toThrow("This chat is closing.")
    await session.attach(2, [{ name: "a.png", size: 3, file: null, release: () => { released++ } }], () => {})
    expect(released).toBe(1)
    expect(session.getState().uploads.size).toBe(0)
    expect(session.send(4, { text: "hello", quote: "auto" })).toBe(true)
    expect(asked[0]!.ids).toEqual([2, 3])
    built.emit(closed(2))
    asked[0]!.resolve([{ id: 2, outcome: "closed" }, { id: 3, outcome: "changed" }])
    await done
    expect(session.send(3, { text: "hello", quote: "auto" })).toBe(true)
    built.emit({ type: "buffer", buffer: chat(2, { stateVersion: 7 }) })
    expect(session.send(2, { text: "hello", quote: "auto" })).toBe(true)
    answer(0)
  })

  it("holds a closed chat until its event arrives", async () => {
    const { built, session, answer } = await managing([2])
    const done = session.closeChats([])
    answer(0)
    await done
    expect(session.send(2, { text: "early", quote: "auto" })).toBe(false)
    built.emit(closed(2))
    built.emit({ type: "buffer", buffer: chat(2, { stateVersion: 7 }) })
    expect(session.send(2, { text: "later", quote: "auto" })).toBe(true)
  })

  it("splits a long selection and keeps the results of every part", async () => {
    const many = Array.from({ length: 450 }, (_, index) => chat(index + 10))
    const { session, asked, answer, built, closing } = await managing(many.map(({ id }) => id), [buffer(1), ...many])
    const done = session.closeChats([])
    answer(0)
    await built.flush()
    asked[1]!.reject(new ApiError("rejected", "no"))
    await done
    expect(asked.map(({ ids }) => ids.length)).toEqual([200, 200])
    expect(closing().result).toEqual({ closed: 200, left: new Map(many.slice(200).map(({ id }) => [id, "failed"])) })
    expect(closing().chosen.size).toBe(250)
    void session.closeChats([])
    expect(asked[2]!.ids).toEqual(asked[1]!.ids)
  })

  it.each(["answered", "refused"] as const)("keeps chats that were opened before their part was sent when the first part is %s", async (ending) => {
    const many = Array.from({ length: 203 }, (_, index) => chat(index + 10))
    const { built, session, asked, answer, closing } = await managing(many.map(({ id }) => id), [buffer(1), ...many])
    const done = session.closeChats([])
    for (const id of [10, 210, 211]) session.open(id)
    const refused = ending === "refused"
    if (refused) asked[0]!.reject(new ApiError("rejected", "no"))
    else answer(0)
    await built.flush()
    expect(asked.slice(1).map(({ ids }) => ids)).toEqual(refused ? [] : [[212]])
    if (!refused) answer(1)
    await done
    const { chosen, result } = closing()
    expect(result?.closed).toBe(refused ? 0 : 201)
    expect([210, 211, 212].map((id) => result?.left.get(id))).toEqual(["skipped", "skipped", refused ? "failed" : undefined])
    expect([210, 211, 212].map((id) => chosen.has(id))).toEqual([false, false, refused])
  })

  it("lets a chat send as soon as opening it keeps it open", async () => {
    const many = Array.from({ length: 201 }, (_, index) => chat(index + 10))
    const { session } = await managing(many.map(({ id }) => id), [buffer(1), ...many])
    void session.closeChats([])
    expect(session.send(210, { text: "hello", quote: "auto" })).toBe(false)
    session.open(10)
    session.open(210)
    expect(session.send(10, { text: "hello", quote: "auto" })).toBe(false)
    expect(session.send(210, { text: "hello", quote: "auto" })).toBe(true)
  })

  it.each(["offline", "timeout"] as const)("reads the list again after a lost answer (%s) before it reports", async (failure) => {
    const { built, session, asked, closing } = await managing([2, 3, 4])
    const done = session.closeChats([])
    asked[0]!.reject(new ApiError(failure, "Lost"))
    await built.flush()
    expect(closing()).toMatchObject({ stage: "checking", result: null })
    expect(built.probes.count).toBeGreaterThan(0)
    expect(session.send(3, { text: "hello", quote: "auto" })).toBe(false)
    again(built, [buffer(1), chat(2, { closed: true, stateVersion: 6 }), chat(3), chat(4, { unread: 1, newest: 9 })])
    await done
    expect(asked).toHaveLength(1)
    expect(closing()).toMatchObject({ stage: "choosing", result: { closed: 1, left: new Map([[3, "failed"], [4, "skipped"]]) } })
    expect([...closing().chosen]).toEqual([[3, version(3)]])
    expect(session.send(3, { text: "hello", quote: "auto" })).toBe(true)
  })

  it.each(["closed and reopened", "pinned and unpinned"])("skips a chat that was %s while the answer was lost", async () => {
    const { built, session, asked, closing } = await managing([2, 3])
    const done = session.closeChats([])
    asked[0]!.reject(new ApiError("offline", "Lost"))
    await built.flush()
    again(built, [buffer(1), chat(2, { stateVersion: 7 }), chat(3)])
    await done
    expect(closing()).toMatchObject({ result: { closed: 0, left: new Map([[2, "skipped"], [3, "failed"]]) } })
    expect([...closing().chosen.keys()]).toEqual([3])
  })

  it("forgets the selection and a late answer after signing out", async () => {
    const { built, session, answer, closing } = await managing([2, 3])
    const done = session.closeChats([])
    await session.signOut()
    answer(0)
    await done
    await built.flush()
    expect(closing()).toEqual({ stage: "choosing", chosen: new Map(), result: null })
  })

  it("follows the new state of a chat that was pinned and unpinned", async () => {
    const { built, session, asked } = await managing([])
    built.emit({ type: "conversationsOrdered", order: { pinned: [], channels: [], direct: [2, 3, 4], states: [{ id: 3, stateVersion: 8 }] } })
    session.chooseChats([2, 3], true)
    void session.closeChats([])
    expect(asked[0]!.chats).toEqual([version(2), { ...version(3), stateVersion: 8 }])
  })

  it("closes the chat that was open when the person selected it and goes to its network", async () => {
    const home = buffer(5, { kind: "server", name: "North" })
    const { built, session, asked, answer, closing } = await managing([], [buffer(1), home, chat(2), chat(3)])
    session.open(2)
    session.chooseChats([2, 3], true)
    const done = session.closeChats([])
    expect(asked[0]!.ids).toEqual([2, 3])
    built.emit(closed(2))
    built.emit(closed(3))
    answer(0)
    await done
    expect(closing().result).toEqual({ closed: 2, left: new Map() })
    expect(session.getState().active).toBe(5)
  })

  it("leaves a chat that opened after it was selected until the person selects it again", async () => {
    const { session, asked, closing } = await managing([2])
    session.open(2)
    await session.closeChats([])
    expect(asked).toEqual([])
    expect(closing().result?.left).toEqual(new Map([[2, "skipped"]]))
    session.chooseChats([2], true)
    void session.closeChats([])
    expect(asked[0]!.ids).toEqual([2])
  })

  it("takes exceptions as they were selected and keeps them out once they change", async () => {
    const exceptions = [chat(2, { pinned: true, muted: true }), chat(3, { unread: 2, mentions: 1, readUpTo: 1 }), chat(4)]
    const { built, session, asked, closing } = await managing([2, 3], [buffer(1), ...exceptions])
    const [, unread] = closing().chosen.values()
    built.emit({ type: "message", message: message(9, { buffer: 3 }) })
    session.chooseChats([2, 3, 4], true)
    expect(closing().chosen.get(3)).toBe(unread)
    void session.closeChats([])
    expect(asked[0]!.chats).toEqual([{ ...version(2), pinned: true }, { ...version(3), unread: 2, mentions: 1, readUpTo: 1 }, version(4)])
  })

  it("closes only the drafts that the person confirmed", async () => {
    const { session, asked, answer, closing } = await managing([2, 3, 4])
    const done = session.closeChats([2, 3], [2])
    expect(asked[0]!.ids).toEqual([2, 4])
    answer(0)
    await done
    expect(closing().result).toEqual({ closed: 2, left: new Map([[3, "skipped"]]) })
  })

  it("never selects a chat with unsent work", async () => {
    const { built, session, closing } = await managing([])
    session.send(2, { text: "waiting", quote: "auto" })
    session.send(3, { text: "refused", quote: "auto" })
    built.sends[1]!.reject(new ApiError("rejected", "no"))
    void session.attach(4, [{ name: "a.png", size: 3, file: null }], () => {})
    await built.flush()
    session.chooseChats([2, 3, 4], true)
    expect(closing().chosen.size).toBe(0)
  })

  it("never selects a chat with a failed upload that waits for an answer", async () => {
    const { built, session, closing } = await managing([])
    void session.attach(4, [{ name: "a.txt", size: 3, file: new File(["abc"], "a.txt") }], () => {})
    await built.flush()
    built.uploads[0]!.reject(new ApiError("malformed", "reply lost"))
    await built.flush()
    expect(session.getState().uploads.get(4)).toMatchObject({ failure: "unconfirmed" })
    session.chooseChats([3, 4], true)
    expect([...closing().chosen.keys()]).toEqual([3])
  })

  it("keeps a chat whose draft starts before its part is sent", async () => {
    const many = Array.from({ length: 204 }, (_, index) => chat(index + 10))
    const { built, session, asked, answer, closing } = await managing(many.map(({ id }) => id), [buffer(1), ...many])
    const done = session.closeChats([212], [212])
    for (const id of [10, 211, 212]) session.drafting(id)
    answer(0)
    await built.flush()
    expect(asked[1]!.ids).toEqual([210, 212, 213])
    answer(1)
    await done
    expect(closing().result).toEqual({ closed: 203, left: new Map([[211, "skipped"]]) })
  })

  it("takes the activity time from the newest message by number", async () => {
    const built = await started([], { ...all, buffers: [buffer(1), chat(2, { newestAt: 9000 }), chat(3, { newest: 0 })] })
    const at = () => built.session.getState().buffers.slice(1).map(({ newest, newestAt }) => [newest, newestAt])
    built.emit({ type: "message", message: message(5, { buffer: 2, ts: 100 }) })
    built.emit({ type: "message", message: message(6, { buffer: 3, ts: 100 }) })
    built.emit({ type: "message", message: message(5, { buffer: 2, ts: 700 }) })
    expect(at()).toEqual([[5, 100], [6, 100]])
    built.emit({ type: "buffer", buffer: chat(2, { newest: 3, newestAt: 50, historyVersion: 3 }) })
    built.emit({ type: "buffer", buffer: chat(3, { newest: 0, historyVersion: 3 }) })
    expect(at()).toEqual([[3, 50], [0, undefined]])
  })

  it("compares chats without their activity time", async () => {
    const { built, session, asked, closing } = await managing([2])
    const done = session.closeChats([])
    expect(asked[0]!.chats).toEqual([version(2)])
    asked[0]!.reject(new ApiError("offline", "Lost"))
    await built.flush()
    again(built, [buffer(1), chat(2, { newestAt: 1 })])
    await done
    expect(closing().result?.left).toEqual(new Map([[2, "failed"]]))
  })

  it("sends nothing to a server that cannot close chats together", async () => {
    const built = await started([], { ...all, features: [] }, {
      support: createApi({ exchange: () => Promise.reject(new Error("Unexpected request")) }).support,
      closeChats: () => Promise.reject(new Error("An older server got the new request")),
    })
    built.session.manageChats()
    built.session.chooseChats([2], true)
    await built.session.closeChats([])
    expect(built.session.getState().support["conversation-close"]).toBe(false)
    expect(built.session.getState().closing.result).toBeNull()
  })
})
