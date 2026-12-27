import { describe, expect, it } from "vitest"

import { defaultPreferences, type Account, type Preferences, type SharedAppearance } from "@/protocol"

import { mergedChoices, type AppearanceChoices, type AppearanceStore } from "../appearance"
import { ApiError, createApi, type StreamHandlers } from "../transport"
import { createSession, type SessionOptions } from "./session"

const site = "https://chat.example/"
const listed = ["user-identity", "shared-appearance"]
const editable = [...listed, "shared-appearance-edits"]
const ada: Account = { username: "ada", userId: "a1", uploadLimit: 1 }
const bryn: Account = { username: "bryn", userId: "b1", uploadLimit: 1 }
const build = { version: "1.4.0", minimumServerVersion: "1.0.0" }

const knownThemes = ["blabbrr", "nord", "dracula", "phosphor", "catppuccin"]
const knownAccents: Readonly<Record<string, readonly string[]>> = { nord: ["frost", "aurora"], catppuccin: ["mauve", "peach"] }
const shown = ({ theme = "", mode = "", font = "", size = "", variations = {} }: AppearanceChoices): AppearanceChoices => ({
  theme: knownThemes.includes(theme) ? theme : "blabbrr",
  mode: ["light", "dark"].includes(mode) ? mode : "system",
  font: ["inter", "fira-code", "jetbrains-mono"].includes(font) ? font : "theme",
  size: ["small", "large", "larger"].includes(size) ? size : "default",
  variations: Object.fromEntries(Object.entries(knownAccents).map(([id, accents]) => [id, accents.find((accent) => accent === variations[id]) ?? accents[0]!])),
})

const flush = async () => {
  for (let turn = 0; turn < 30; turn++) await Promise.resolve()
}

type Write = { readonly choices: SharedAppearance; readonly arrive: () => void; readonly answer: (failure?: ApiError) => Promise<void> }

function chatServer() {
  const saved = new Map<string, Preferences>()
  const streams = new Set<{ readonly user: string; readonly handlers: StreamHandlers }>()
  const host = {
    features: listed as readonly string[],
    minimumClientVersion: "1.0.0",
    writes: [] as Write[],
    reads: 0,
    held: false,
    preferences: (user: string): Preferences => saved.get(user) ?? defaultPreferences,
    save(user: string, change: Partial<Preferences>) {
      const next = { ...host.preferences(user), ...change, revision: host.preferences(user).revision + 1 }
      saved.set(user, next)
      for (const stream of streams) if (stream.user === user) stream.handlers.onEvent({ type: "preferences", preferences: next })
      return next
    },
    streams,
  }
  return host
}

function browser(host: ReturnType<typeof chatServer>, legacy: unknown = null) {
  const values = new Map<string, string>(legacy === null ? [] : [["legacy", JSON.stringify(legacy)]])
  const tabs = new Map<object, () => void>()
  const jar: { account: Account | null } = { account: null }

  const open = (more: Partial<SessionOptions> = {}) => {
    const self = {}
    let stream: { user: string; readonly handlers: StreamHandlers } | undefined
    const store: AppearanceStore = {
      read: (key) => JSON.parse(values.get(key) ?? "null") as unknown,
      write(key, value) {
        if (value === null) values.delete(key)
        else values.set(key, JSON.stringify(value))
        for (const [tab, changed] of [...tabs]) if (tab !== self) changed()
        return true
      },
      follow(changed) {
        tabs.set(self, changed)
        return () => tabs.delete(self)
      },
    }
    const reply = () => jar.account ? Promise.resolve(jar.account) : Promise.reject(new ApiError("unauthorized", "Sign in.", 401))
    const receive = (userId: string, choices: SharedAppearance): Preferences | ApiError => {
      if (!jar.account) return new ApiError("unauthorized", "Sign in.", 401)
      if (jar.account.userId !== userId) return new ApiError("rejected", "Another user is signed in.", 403)
      if (host.preferences(userId).appearance) return new ApiError("rejected", "Already shared.", 409)
      return host.save(userId, { appearance: choices })
    }
    const change = (userId: string, choices: SharedAppearance): Preferences | ApiError => {
      if (!jar.account) return new ApiError("unauthorized", "Sign in.", 401)
      if (jar.account.userId !== userId) return new ApiError("rejected", "Another user is signed in.", 403)
      const { appearance } = host.preferences(userId)
      if (!appearance) return new ApiError("rejected", "Nothing is shared.", 409)
      return host.save(userId, { appearance: mergedChoices(appearance, choices) })
    }
    const writing = (write: typeof receive) => (userId: string, choices: SharedAppearance) => new Promise<Preferences>((resolve, reject) => {
      const sent = structuredClone(choices)
      let result: Preferences | ApiError | undefined
      const arrive = () => { result ??= write(userId, sent) }
      const answer = async (failure?: ApiError) => {
        if (!failure) arrive()
        const outcome = failure ?? result
        if (outcome instanceof ApiError) reject(outcome)
        else if (outcome) resolve(outcome)
        await flush()
      }
      host.writes.push({ choices: sent, arrive, answer })
      if (!host.held) void Promise.resolve().then(() => answer())
    })
    const session = createSession({
      appearance: store,
      shownAppearance: shown,
      api: {
        me: reply, signIn: reply,
        setupState: () => Promise.resolve({ setupRequired: false }),
        serverVersion: () => Promise.resolve({ version: "1.4.0", minimumClientVersion: host.minimumClientVersion, features: host.features }),
        support: createApi({ site: () => site }).support,
        awaitSupport: () => undefined,
        signOut: () => { jar.account = null; return Promise.resolve(undefined) },
        preferences: () => {
          host.reads++
          return Promise.resolve(host.preferences(jar.account?.userId ?? ""))
        },
        shareAppearance: writing(receive),
        changeAppearance: writing(change),
      } as unknown as SessionOptions["api"],
      uploadDevice: { site, approval: () => true },
      openStream: (handlers) => {
        const opened = stream = { user: jar.account?.userId ?? "", handlers }
        return { close: () => host.streams.delete(opened), probe: () => undefined }
      },
      later: () => () => undefined,
      ...more,
    })
    const snapshot = () => {
      if (!stream) return
      host.streams.add(stream)
      stream.handlers.onStatus("live")
      stream.handlers.onEvent({ type: "snapshot", resumed: false, snapshot: { networks: [], buffers: [], head: 0, features: [...host.features], preferences: host.preferences(stream.user) } })
    }
    const look = () => session.getState().appearance
    const looks: unknown[] = []
    session.subscribe(() => { looks.push(look().choices) })
    const tab = {
      session, look, looks,
      auth: () => session.getState().auth,
      async enter() {
        session.start()
        await flush()
        return tab
      },
      async sync() {
        snapshot()
        await flush()
        return tab
      },
      async authenticate(account: Account) {
        jar.account = account
        await session.signIn({ username: account.username, password: "correct horse", rememberMe: true })
        await flush()
      },
      async signIn(account: Account) {
        await tab.authenticate(account)
        await tab.sync()
      },
      drop() {
        if (!stream) return
        host.streams.delete(stream)
        stream.handlers.onStatus("reconnecting")
      },
      async reconnect() {
        await stream?.handlers.hold?.()
        if (stream && jar.account?.userId) stream.user = jar.account.userId
        snapshot()
        await flush()
      },
    }
    return tab
  }
  return {
    values, jar,
    async open(account: Account | null = ada, more?: Partial<SessionOptions>) {
      jar.account = account
      return (await open(more).enter()).sync()
    },
    enter(account: Account, more?: Partial<SessionOptions>) {
      jar.account = account
      return open(more).enter()
    },
    profile: (user = "a1") => JSON.parse(values.get(`user:${site}#${user}`) ?? "null") as unknown,
  }
}

const lost = () => new ApiError("timeout", "The server took too long to answer.")
const none: unknown = expect.toSatisfy((choices: object) => Object.keys(choices).length === 0)
const mono = { theme: "phosphor", mode: "system", font: "jetbrains-mono", variations: { nord: "frost", catppuccin: "peach" } }

describe("sharing the appearance of a device", () => {
  it("stays local until it is shared, and a new device then follows it", async () => {
    const host = chatServer()
    const desk = browser(host)
    const [left, right] = [await desk.open(), await browser(host).open()]
    left.session.chooseAppearance(mono)
    expect(host.writes).toEqual([])
    expect([left.look().sharing, right.look().sharing, right.look().choices]).toEqual(["ready", "ready", {}])
    left.looks.splice(0)
    left.session.shareAppearance()
    expect(left.look()).toMatchObject({ sharing: "pending", choices: mono })
    await flush()
    expect(host.preferences("a1")).toMatchObject({ revision: 1, appearance: mono })
    expect(left.look()).toMatchObject({ sharing: "saved", choices: mono, own: none })
    expect(left.looks).not.toContainEqual({})
    expect(desk.profile()).toBeNull()
    expect(right.look()).toMatchObject({ sharing: "shared", choices: mono, own: none })
    expect((await browser(host).open()).look()).toMatchObject({ sharing: "shared", choices: mono, own: none })
    left.session.shareAppearance()
    expect(host.writes).toHaveLength(1)
  })

  it("keeps later edits on the device that made them", async () => {
    const host = chatServer()
    const desk = browser(host)
    const tab = await desk.open()
    tab.session.chooseAppearance(mono)
    tab.session.shareAppearance()
    await flush()
    tab.session.chooseAppearance({ size: "large", variations: { nord: "aurora" } })
    expect(host.preferences("a1").revision).toBe(1)
    const again = await desk.open()
    expect(again.look()).toMatchObject({ choices: { ...mono, size: "large", variations: { nord: "aurora", catppuccin: "peach" } }, own: { size: "large", variations: { nord: "aurora" } } })
  })

  it("resolves every setting and every accent on its own", async () => {
    const host = chatServer()
    const tab = await browser(host).open()
    tab.session.chooseAppearance({ size: "larger", variations: { nord: "aurora" } })
    host.save("a1", { appearance: mono })
    expect(tab.look().choices).toEqual({ ...mono, size: "larger", variations: { nord: "aurora", catppuccin: "peach" } })
    host.save("a1", { appearance: { ...mono, theme: "nord", font: undefined } })
    expect(tab.look().choices).toEqual({ theme: "nord", mode: "system", size: "larger", variations: { nord: "aurora", catppuccin: "peach" } })
  })

  it("shares choices that this version does not know as they are", async () => {
    const host = chatServer()
    const desk = browser(host)
    const newer = { theme: "tomorrow", mode: "sepia", font: "future", size: "huge", variations: { tomorrow: "teal" } }
    desk.values.set(`user:${site}#a1`, JSON.stringify({ choices: newer }))
    const tab = await desk.open()
    tab.session.shareAppearance()
    await flush()
    expect(host.preferences("a1").appearance).toEqual(newer)
    expect(tab.look().choices).toEqual(newer)
  })

  it("shares an untouched appearance as the defaults", async () => {
    const host = chatServer()
    const [left, right] = [await browser(host).open(), await browser(host).open()]
    left.session.shareAppearance()
    await flush()
    expect(host.preferences("a1").appearance).toEqual({})
    expect([left.look().sharing, right.look().sharing]).toEqual(["saved", "shared"])
  })

  it.each(["web", "native"])("offers nothing on a server without it, and leaves a %s client’s look alone when the server goes back", async (kind) => {
    const host = chatServer()
    const desk = browser(host)
    const more = kind === "native" ? { build, signedIn: true } : {}
    host.features = ["user-identity"]
    const tab = await desk.open(ada, more)
    expect(tab.look().sharing).toBeNull()
    tab.session.shareAppearance()
    expect(host.writes).toEqual([])
    tab.drop()
    host.features = listed
    host.save("a1", { appearance: mono })
    const offered: unknown[] = []
    const stop = tab.session.subscribe(() => { offered.push(tab.look().sharing) })
    await tab.reconnect()
    stop()
    expect(offered).not.toContain("ready")
    expect(tab.look()).toMatchObject({ sharing: "shared", choices: mono })
    host.features = ["user-identity"]
    const back = await desk.open(ada, more)
    expect(back.look()).toMatchObject({ sharing: null, choices: mono })
    expect(back.looks).not.toContainEqual({})
    back.session.chooseAppearance({ size: "large" })
    expect(back.look().choices).toEqual({ ...mono, size: "large" })
  })
})

describe("two devices that share first at the same time", () => {
  it.each([[0, 1], [1, 0]])("has one winner when write %i arrives first and both arrived before an answer", async (first, second) => {
    const host = chatServer()
    host.held = true
    const devices = [browser(host), browser(host)]
    const tabs = [await devices[0]!.open(), await devices[1]!.open()]
    const picks = [mono, { font: "fira-code", size: "large" }]
    tabs.forEach((tab, index) => { tab.session.chooseAppearance(picks[index]!) })
    for (const tab of tabs) tab.session.shareAppearance()
    expect(host.writes).toHaveLength(2)
    host.writes[first]!.arrive()
    host.writes[second]!.arrive()
    await host.writes[second]!.answer()
    await host.writes[first]!.answer()
    expect(host.preferences("a1")).toMatchObject({ revision: 1, appearance: picks[first] })
    expect(tabs[first]!.look()).toMatchObject({ sharing: "saved", own: none, choices: picks[first] })
    expect(tabs[second]!.look()).toMatchObject({ sharing: "conflict", own: picks[second], choices: { ...picks[first], ...picks[second] } })
    expect(devices[second]!.profile()).toEqual({ choices: picks[second], held: {}, deferred: false })
    tabs[second]!.session.shareAppearance()
    expect(host.writes).toHaveLength(2)
    const later = await devices[second]!.open()
    expect(later.look()).toMatchObject({ sharing: "shared", own: picks[second] })
  })

  it("fetches the winner’s look when the refusal arrives before the event", async () => {
    const host = chatServer()
    const tab = await browser(host).open()
    tab.session.chooseAppearance({ size: "large" })
    const handlers = [...host.streams]
    host.streams.clear()
    host.save("a1", { appearance: mono })
    for (const stream of handlers) host.streams.add(stream)
    tab.session.shareAppearance()
    await flush()
    expect(host.reads).toBe(1)
    expect(tab.look()).toMatchObject({ sharing: "conflict", own: { size: "large" }, choices: { ...mono, size: "large" } })
  })

  it.each([
    ["the same choices", mono, "the event"],
    ["the same choices", mono, "the refusal"],
    ["untouched defaults", {}, "the event"],
    ["untouched defaults", {}, "the refusal"],
  ])("tells the device that lost when both share %s (%j) and %s arrives first", async (_, choices, first) => {
    const host = chatServer()
    host.held = true
    const [desk, laptop] = [browser(host), browser(host)]
    const winner = await desk.open()
    winner.session.chooseAppearance(choices)
    const [listening] = host.streams
    const loser = await laptop.open()
    const [late] = [...host.streams].filter((stream) => stream !== listening)
    loser.session.chooseAppearance(choices)
    winner.session.shareAppearance()
    loser.session.shareAppearance()
    if (first === "the refusal") host.streams.delete(late!)
    host.writes[0]!.arrive()
    if (first === "the event") expect(loser.look()).toMatchObject({ sharing: "pending", own: choices, choices })
    await host.writes[1]!.answer()
    late!.handlers.onEvent({ type: "preferences", preferences: host.preferences("a1") })
    await host.writes[0]!.answer()
    expect(winner.look()).toMatchObject({ sharing: "saved", own: none, choices })
    expect(loser.look()).toEqual({ owner: loser.look().owner, sharing: "conflict", own: choices, choices, offer: null })
    expect(laptop.profile()).toEqual(choices === mono ? { choices, held: {}, deferred: false } : null)
    loser.drop()
    await loser.reconnect()
    expect(loser.look()).toMatchObject({ sharing: "conflict", own: choices })
    expect((await laptop.open()).look()).toMatchObject({ sharing: "shared", own: choices })
    expect(host.writes).toHaveLength(2)
  })

  it("keeps the choices of the device that lost when it has a second tab open", async () => {
    const host = chatServer()
    host.held = true
    const [desk, laptop] = [browser(host), browser(host)]
    const winner = await desk.open()
    const loser = await laptop.open()
    const second = await laptop.open()
    winner.session.chooseAppearance(mono)
    loser.session.chooseAppearance(mono)
    winner.session.shareAppearance()
    loser.session.shareAppearance()
    await host.writes[0]!.answer()
    await host.writes[1]!.answer()
    expect(loser.look()).toMatchObject({ sharing: "conflict", own: mono })
    expect(second.look()).toMatchObject({ sharing: "shared", own: mono })
    expect(laptop.profile()).toEqual({ choices: mono, held: {}, deferred: false })
  })

  it("keeps edits that a device made before it heard of the other one", async () => {
    const host = chatServer()
    const desk = browser(host)
    const tab = await desk.open()
    tab.drop()
    tab.session.chooseAppearance({ theme: "nord" })
    host.save("a1", { appearance: mono })
    await tab.reconnect()
    expect(tab.look()).toMatchObject({ sharing: "shared", own: { theme: "nord" }, choices: { ...mono, theme: "nord" } })
  })
})

describe("while an appearance is being saved", () => {
  const sharing = async () => {
    const host = chatServer()
    host.held = true
    const desk = browser(host)
    const tab = await desk.open()
    tab.session.chooseAppearance({ ...mono, size: "large" })
    tab.session.shareAppearance()
    const [write] = host.writes
    return { host, desk, tab, write: write! }
  }

  it("keeps what was edited meanwhile and follows the rest", async () => {
    const { host, tab, write } = await sharing()
    tab.session.chooseAppearance({ size: "small", variations: { nord: "aurora" } })
    tab.session.shareAppearance()
    expect(host.writes).toHaveLength(1)
    await write.answer()
    expect(host.preferences("a1").appearance).toEqual({ ...mono, size: "large" })
    expect(tab.look()).toMatchObject({ sharing: "saved", own: { size: "small", variations: { nord: "aurora" } } })
    expect(tab.look().choices).toEqual({ ...mono, size: "small", variations: { nord: "aurora", catppuccin: "peach" } })
  })

  it("follows the newest defaults when they changed before the answer came", async () => {
    const { host, tab, write } = await sharing()
    write.arrive()
    host.save("a1", { appearance: { ...mono, theme: "nord", size: "large" } })
    await write.answer()
    expect(tab.look()).toMatchObject({ sharing: "saved", own: none, choices: { ...mono, theme: "nord", size: "large" } })
  })

  it("keeps everything after a failure and shares again only when asked", async () => {
    const { host, tab, write } = await sharing()
    await write.answer(lost())
    expect(tab.look()).toMatchObject({ sharing: "failed", own: { ...mono, size: "large" } })
    tab.drop()
    await tab.reconnect()
    expect([tab.look().sharing, host.writes.length]).toEqual(["failed", 1])
    tab.session.shareAppearance()
    await host.writes[1]!.answer()
    expect(tab.look()).toMatchObject({ sharing: "saved", own: none })
  })

  it.each(["at once", "after a second try", "after an edit and a second try", "after a restart"])("recognizes its own look when only the answer was lost, %s", async (when) => {
    const { host, desk, tab, write } = await sharing()
    tab.drop()
    write.arrive()
    await write.answer(lost())
    expect(tab.look().sharing).toBe("failed")
    if (when === "after a restart") {
      const next = await desk.open()
      expect(next.look()).toMatchObject({ sharing: "shared", own: none, choices: { ...mono, size: "large" } })
      expect(desk.profile()).toBeNull()
      return
    }
    if (when === "after a second try") {
      tab.session.shareAppearance()
      await host.writes[1]!.answer()
      expect(tab.look()).toMatchObject({ sharing: "saved", own: none, choices: { ...mono, size: "large" } })
      return
    }
    if (when === "after an edit and a second try") {
      tab.session.chooseAppearance({ size: "small" })
      tab.session.shareAppearance()
      await host.writes[1]!.answer()
      expect(tab.look()).toMatchObject({ sharing: "saved", own: { size: "small" } })
      return
    }
    await tab.reconnect()
    expect(tab.look()).toMatchObject({ sharing: "saved", own: none, choices: { ...mono, size: "large" } })
    expect(host.writes).toHaveLength(1)
  })

  it("explains the conflict when another device won during a lost connection", async () => {
    const { host, tab, write } = await sharing()
    tab.drop()
    host.save("a1", { appearance: { theme: "nord" } })
    await write.answer(lost())
    await tab.reconnect()
    expect(tab.look()).toMatchObject({ sharing: "conflict", own: { ...mono, size: "large" } })
    expect(host.writes).toHaveLength(1)
  })

  it.each([
    ["its own look", "saved", none],
    ["another look", "conflict", { ...mono, size: "large" }],
  ] as const)("stops waiting when the connection returns with %s and the answer never comes", async (whose, outcome, own) => {
    const { host, tab, write } = await sharing()
    tab.drop()
    if (whose === "its own look") write.arrive()
    else host.save("a1", { appearance: { theme: "nord" } })
    await tab.reconnect()
    expect(tab.look()).toMatchObject({ sharing: "pending", own: { ...mono, size: "large" } })
    await write.answer(lost())
    expect(tab.look()).toMatchObject({ sharing: outcome, own })
  })

  it("stops waiting when the answer comes after the server had asked for an update", async () => {
    const host = chatServer()
    host.held = true
    const tab = await browser(host).open(ada, { build, signedIn: true })
    tab.session.chooseAppearance(mono)
    tab.session.shareAppearance()
    host.minimumClientVersion = "9.0.0"
    tab.drop()
    await tab.reconnect()
    expect(tab.auth()).toBe("outdated")
    host.minimumClientVersion = "1.0.0"
    tab.session.recheck()
    await flush()
    await tab.sync()
    expect(tab.auth()).toBe("open")
    await host.writes[0]!.answer(lost())
    expect(tab.look()).toMatchObject({ sharing: "failed", own: mono })
    tab.session.shareAppearance()
    await host.writes[1]!.answer()
    expect(tab.look()).toMatchObject({ sharing: "saved", own: none })
  })

  it.each([
    ["another user was signed in", "sign in", undefined],
    ["the sign-in had ended", "sign out", undefined],
    ["the server refused it", "stay", new ApiError("rejected", "That is not an appearance choice.", 400)],
  ] as const)("does not take the same look of another device for its own after %s", async (_, step, failure) => {
    const { host, desk, tab, write } = await sharing()
    if (step !== "stay") desk.jar.account = step === "sign in" ? bryn : null
    await write.answer(failure)
    host.save("a1", { appearance: { ...mono, size: "large" } })
    if (step !== "stay") await tab.signIn(ada)
    expect(tab.look()).toMatchObject({ sharing: "shared", own: { ...mono, size: "large" } })
    expect(desk.profile()).toEqual({ choices: { ...mono, size: "large" }, held: {}, deferred: false })
  })

  it("does not take the look of another device for its own when the refusal came after a sign-out", async () => {
    const { host, desk, tab, write } = await sharing()
    host.save("a1", { appearance: { ...mono, size: "large" } })
    write.arrive()
    await tab.session.signOut()
    await write.answer()
    await tab.signIn(ada)
    expect(tab.look()).toMatchObject({ sharing: "shared", own: { ...mono, size: "large" } })
    expect(desk.profile()).toEqual({ choices: { ...mono, size: "large" }, held: {}, deferred: false })
  })

  it.each(["before", "after"])("ignores the answer after a sign-out, when the write arrived %s it", async (when) => {
    const { host, desk, tab, write } = await sharing()
    if (when === "before") {
      tab.drop()
      write.arrive()
    }
    await tab.session.signOut()
    expect(tab.look()).toMatchObject({ sharing: null, own: none, choices: none })
    await write.answer()
    expect(tab.look()).toMatchObject({ sharing: null, own: none, choices: none })
    await tab.signIn(bryn)
    expect(tab.look()).toMatchObject({ sharing: "ready", choices: none })
    await tab.session.signOut()
    expect(desk.profile()).toMatchObject({ choices: { ...mono, size: "large" } })
    await tab.signIn(ada)
    expect(host.preferences("b1").appearance).toBeUndefined()
    if (when === "before") expect(tab.look()).toMatchObject({ sharing: "shared", own: none, choices: { ...mono, size: "large" } })
    else expect(tab.look()).toMatchObject({ sharing: "ready", own: { ...mono, size: "large" } })
  })

  it("ends the session when another tab signed in someone else before the write arrived", async () => {
    const { host, desk, tab, write } = await sharing()
    const steps: unknown[] = []
    tab.session.subscribe(() => { steps.push(tab.look().sharing) })
    desk.jar.account = bryn
    await write.answer()
    expect(steps).not.toContain("failed")
    expect(host.preferences("b1").appearance).toBeUndefined()
    expect(host.preferences("a1").appearance).toBeUndefined()
    expect(tab.auth()).toBe("locked")
    expect(tab.look()).toMatchObject({ sharing: null, choices: none })
    expect(desk.profile()).toMatchObject({ choices: { ...mono, size: "large" } })
  })

  it("does not write for the previous user once another tab has signed in", async () => {
    const host = chatServer()
    const desk = browser(host)
    const left = await desk.open()
    left.session.chooseAppearance(mono)
    const right = await desk.open()
    await right.signIn(bryn)
    left.session.shareAppearance()
    expect(host.writes).toEqual([])
    expect(right.look()).toMatchObject({ choices: none, sharing: "ready" })
    expect(left.look().choices).toEqual({})
  })

  it("settles once in two tabs of one browser", async () => {
    const { desk, tab, write } = await sharing()
    const other = await desk.open()
    expect(other.look()).toMatchObject({ sharing: "ready", own: { ...mono, size: "large" } })
    for (const { looks } of [tab, other]) looks.splice(0)
    await write.answer()
    expect(tab.look()).toMatchObject({ sharing: "saved", own: none, choices: { ...mono, size: "large" } })
    expect(other.look()).toMatchObject({ sharing: "shared", own: none, choices: { ...mono, size: "large" } })
    expect([...tab.looks, ...other.looks]).not.toContainEqual({})
  })
})

describe("a server that loses the shared defaults", () => {
  const lostDefaults = async () => {
    const host = chatServer()
    const desk = browser(host)
    const follower = browser(host)
    const tab = await desk.open()
    tab.session.chooseAppearance(mono)
    tab.session.shareAppearance()
    await flush()
    await follower.open()
    host.features = ["user-identity"]
    return { host, desk, follower, tab }
  }

  it.each(["in an open tab", "after a restart", "after a sign-out"])("returns the look to the device that shared it %s, and to no other", async (when) => {
    const { host, desk, follower, tab } = await lostDefaults()
    tab.drop()
    await tab.reconnect()
    expect(tab.look()).toMatchObject({ sharing: null, choices: mono })
    host.save("a1", { emoticons: false, appearance: undefined })
    if (when === "after a sign-out") await tab.session.signOut()
    host.features = listed
    tab.looks.splice(0)
    if (when === "in an open tab") {
      tab.drop()
      await tab.reconnect()
    } else if (when === "after a sign-out") await tab.signIn(ada)
    const back = when === "after a restart" ? await desk.open() : tab
    expect(back.look()).toMatchObject({ sharing: "ready", own: mono, choices: mono })
    expect(desk.profile()).toBeNull()
    if (when !== "after a sign-out") expect(back.looks).not.toContainEqual({})
    expect((await follower.open()).look()).toMatchObject({ sharing: "ready", own: none, choices: none })
    expect(follower.profile()).toBeNull()
    expect(host.writes).toHaveLength(1)
    back.session.shareAppearance()
    await flush()
    expect(host.preferences("a1").appearance).toEqual(mono)
    expect(back.look()).toMatchObject({ sharing: "saved", own: none, choices: mono })
    expect((await follower.open()).look()).toMatchObject({ sharing: "shared", own: none, choices: mono })
  })

  it("keeps what an older client saved on the device meanwhile", async () => {
    const { host, desk, tab } = await lostDefaults()
    tab.drop()
    host.save("a1", { appearance: undefined })
    desk.values.set(`user:${site}#a1`, JSON.stringify({ choices: { theme: "dracula", variations: { nord: "aurora" } }, held: {}, deferred: false }))
    host.features = listed
    const back = await desk.open()
    const kept = { ...mono, theme: "dracula", variations: { nord: "aurora", catppuccin: "peach" } }
    expect(back.look()).toMatchObject({ sharing: "ready", own: kept, choices: kept })
    back.session.chooseAppearance({ font: "inter" })
    expect((await desk.open()).look().own).toEqual({ ...kept, font: "inter" })
  })

  it("keeps the look when an older snapshot follows the answer, and then follows the account again", async () => {
    const host = chatServer()
    const desk = browser(host)
    const tab = await desk.open()
    const before = host.preferences("a1")
    const [stream] = host.streams
    tab.session.chooseAppearance(mono)
    host.streams.clear()
    tab.session.shareAppearance()
    await flush()
    tab.looks.splice(0)
    stream!.handlers.onEvent({ type: "snapshot", resumed: false, snapshot: { networks: [], buffers: [], head: 0, features: [...listed], preferences: before } })
    stream!.handlers.onEvent({ type: "preferences", preferences: host.preferences("a1") })
    expect(tab.looks).not.toContainEqual({})
    expect(tab.look()).toMatchObject({ sharing: "shared", own: none, choices: mono })
    expect((await desk.open()).look()).toMatchObject({ sharing: "shared", own: none, choices: mono })
    expect(desk.profile()).toBeNull()
  })
})

describe("defaults that already exist", () => {
  it("saves nothing when the server lists the same accents in another order", async () => {
    const host = chatServer()
    host.save("a1", { appearance: mono })
    const desk = browser(host)
    const tab = await desk.open()
    const before = JSON.stringify([...desk.values])
    host.save("a1", { appearance: { ...mono, variations: { catppuccin: "peach", nord: "frost" } } })
    expect(JSON.stringify([...desk.values])).toBe(before)
    expect(tab.look().choices).toEqual(mono)
  })

  it("shows them at once and offline on the next visit, and never to another user", async () => {
    const host = chatServer()
    host.save("a1", { appearance: mono })
    const desk = browser(host)
    await desk.open()
    const offline = await desk.open(ada, { api: { me: () => Promise.reject(lost()), support: createApi().support } as unknown as SessionOptions["api"] })
    expect(offline.look().choices).toEqual(mono)
    const next = await desk.open()
    expect(next.looks).not.toContainEqual({})
    await next.session.signOut()
    expect(next.look().choices).toEqual({})
    await next.signIn(bryn)
    expect(next.look()).toMatchObject({ choices: none, sharing: "ready" })
    expect([...desk.values.values()].join()).not.toContain("phosphor")
  })

  it.each(["web", "native"])("keeps them from the next user of a %s client until the first snapshot and beyond", async (kind) => {
    const more = kind === "native" ? { build, signedIn: true } : {}
    const host = chatServer()
    host.save("a1", { appearance: { ...mono, size: "large" } })
    const desk = browser(host)
    await desk.open(ada, more)
    const next = await desk.enter(bryn, more)
    expect(next.auth()).toBe("open")
    expect(next.look()).toMatchObject({ choices: none, own: none, sharing: null })
    next.session.paintedAppearance({ theme: "blabbrr" })
    expect([...desk.values].join()).not.toMatch(/phosphor|jetbrains-mono|large/)
    const offline = await desk.enter(bryn, { ...more, api: { me: () => Promise.reject(lost()), serverVersion: () => Promise.reject(lost()), awaitSupport: () => undefined, support: createApi().support } as unknown as SessionOptions["api"] })
    expect(offline.look().choices).toEqual({})
    await next.sync()
    expect(next.look()).toMatchObject({ choices: none, sharing: "ready" })
    expect((await desk.open(ada, more)).look()).toMatchObject({ choices: { ...mono, size: "large" }, sharing: "shared" })
  })

  it("keeps them for the same user before the first snapshot, also after signing in again", async () => {
    const host = chatServer()
    host.save("a1", { appearance: mono })
    const desk = browser(host)
    await desk.open()
    const again = await desk.enter(ada)
    expect(again.look().choices).toEqual(mono)
    again.looks.splice(0)
    await again.authenticate(ada)
    again.session.chooseAppearance({ size: "large" })
    expect(again.look()).toMatchObject({ choices: { ...mono, size: "large" }, own: { size: "large" } })
    await again.sync()
    expect(again.look()).toMatchObject({ choices: { ...mono, size: "large" }, sharing: "shared" })
    expect(again.looks).not.toContainEqual({})
  })

  it.each([
    ["keep", { ...mono, theme: "darcula", size: "large" }],
    ["decline", mono],
  ] as const)("offers the previous appearance of an upgraded device first, and %s settles it before chat", async (answer, choices) => {
    const host = chatServer()
    host.save("a1", { appearance: mono })
    const desk = browser(host, { choices: { theme: "darcula", size: "large" } })
    const tab = await desk.open()
    expect(tab.look()).toMatchObject({ offer: { gate: true }, choices: mono })
    const answered = tab.session.answerAppearance(answer)
    expect(tab.look()).toMatchObject({ offer: null, choices })
    await answered
    expect(host.preferences("a1")).toMatchObject({ revision: 1, appearance: mono })
    expect((await browser(host).open()).look().choices).toEqual(mono)
  })

  it("accepts the previous appearance before the defaults arrive", async () => {
    const host = chatServer()
    host.save("a1", { appearance: mono })
    const tab = await browser(host, { choices: { theme: "darcula" } }).open(null)
    await tab.signIn(ada)
    await tab.session.answerAppearance("keep")
    expect(tab.look()).toMatchObject({ own: { theme: "darcula" }, choices: { ...mono, theme: "darcula" } })
  })
})

describe("editing the shared defaults", () => {
  const followed = async (appearance: AppearanceChoices = mono) => {
    const host = chatServer()
    host.features = editable
    host.save("a1", { appearance })
    const [desk, laptop] = [browser(host), browser(host)]
    return { host, desk, laptop, left: await desk.open(), right: await laptop.open() }
  }

  it("keeps a larger text size here while the theme and font follow another device, until it is given back", async () => {
    const { host, desk, laptop, left, right } = await followed()
    right.session.scopeAppearance("size", "device")
    expect(right.look()).toMatchObject({ own: { size: "default" }, choices: { ...mono, size: "default" } })
    right.session.chooseAppearance({ size: "large" })
    expect(host.writes).toEqual([])
    left.session.chooseAppearance({ theme: "nord" })
    left.session.chooseAppearance({ font: "inter", size: "small" })
    expect(left.look()).toMatchObject({ sharing: "saving", own: none, choices: { ...mono, theme: "nord", font: "inter", size: "small" } })
    await flush()
    expect(host.writes.map(({ choices }) => choices)).toEqual([{ theme: "nord" }, { font: "inter", size: "small" }])
    expect(left.look()).toMatchObject({ sharing: "shared", own: none })
    expect(right.look()).toMatchObject({ sharing: "shared", own: { size: "large" }, choices: { ...mono, theme: "nord", font: "inter", size: "large" } })
    expect((await laptop.open()).look()).toMatchObject({ own: { size: "large" }, choices: { theme: "nord", font: "inter", size: "large" } })
    right.session.scopeAppearance("size", "shared")
    expect(right.look()).toMatchObject({ own: none, choices: { size: "small" } })
    expect([laptop.profile(), desk.profile()]).toEqual([null, null])
    expect(host.writes).toHaveLength(2)
  })

  it("copies what is shown into every setting that becomes local, also for values it does not know", async () => {
    const newer = { theme: "tomorrow", mode: "sepia", font: "future", variations: { nord: "aurora", tomorrow: "teal" } }
    const { host, right } = await followed(newer)
    for (const setting of ["theme", "mode", "font", "size", { accent: "nord" }, { accent: "catppuccin" }, { accent: "unheard-of" }] as const) right.session.scopeAppearance(setting, "device")
    expect(right.look().own).toEqual({ theme: "tomorrow", mode: "sepia", font: "future", size: "default", variations: { nord: "aurora", catppuccin: "mauve" } })
    host.save("a1", { appearance: { theme: "nord" } })
    right.session.scopeAppearance({ accent: "nord" }, "shared")
    expect(right.look().own).toEqual({ theme: "tomorrow", mode: "sepia", font: "future", size: "default", variations: { catppuccin: "mauve" } })
    expect(host.writes).toEqual([])
  })

  it("shares and resets each accent on its own", async () => {
    const { host, left, right } = await followed()
    right.session.scopeAppearance({ accent: "nord" }, "device")
    right.session.chooseAppearance({ theme: "nord", variations: { nord: "aurora", catppuccin: "mauve" } })
    await flush()
    expect(host.preferences("a1").appearance).toEqual({ ...mono, theme: "nord", variations: { nord: "frost", catppuccin: "mauve" } })
    expect(right.look()).toMatchObject({ own: { variations: { nord: "aurora" } }, choices: { variations: { nord: "aurora", catppuccin: "mauve" } } })
    left.session.chooseAppearance({ variations: { catppuccin: "peach" } })
    await flush()
    right.session.scopeAppearance({ accent: "nord" }, "shared")
    expect(right.look()).toMatchObject({ own: none, choices: { variations: { nord: "frost", catppuccin: "peach" } } })
  })

  it.each([
    ["different settings", { theme: "nord" }, { size: "large" }, [0, 1], { ...mono, theme: "nord", size: "large" }],
    ["the same setting", { theme: "nord" }, { theme: "dracula" }, [0, 1], { ...mono, theme: "dracula" }],
    ["the same setting in the other order", { theme: "nord" }, { theme: "dracula" }, [1, 0], { ...mono, theme: "nord" }],
    ["two accents", { variations: { nord: "aurora" } }, { variations: { catppuccin: "mauve" } }, [1, 0], { ...mono, variations: { nord: "aurora", catppuccin: "mauve" } }],
  ])("keeps the latest accepted choice when two devices edit %s at once", async (_, one, two, order, expected) => {
    const { host, left, right } = await followed()
    host.held = true
    left.session.chooseAppearance(one)
    right.session.chooseAppearance(two)
    for (const index of order) host.writes[index]!.arrive()
    for (const { answer } of [...host.writes].reverse()) await answer()
    expect(host.preferences("a1")).toMatchObject({ revision: 3, appearance: expected })
    for (const tab of [left, right]) expect(tab.look()).toMatchObject({ sharing: "shared", own: none, choices: expected })
  })

  it("sends one edit at a time and only the newest choice of what waited", async () => {
    const { host, left } = await followed()
    host.held = true
    for (const change of [{ size: "small" }, { size: "large" }, { mode: "dark" }, { size: "larger" }]) left.session.chooseAppearance(change)
    expect(host.writes).toHaveLength(1)
    await host.writes[0]!.answer()
    expect(left.look()).toMatchObject({ sharing: "saving", choices: { size: "larger", mode: "dark" } })
    expect(host.writes.map(({ choices }) => choices)).toEqual([{ size: "small" }, { mode: "dark", size: "larger" }])
    await host.writes[1]!.answer()
    expect(left.look()).toMatchObject({ sharing: "shared", choices: { size: "larger", mode: "dark" } })
  })

  it("never sends back a fallback for a value it does not know, and shows the value once it can", async () => {
    const { host, laptop, right } = await followed({ theme: "tomorrow", mode: "sepia", font: "future", size: "huge", variations: { nord: "midnight" } })
    right.session.chooseAppearance({ theme: "blabbrr", mode: "system", font: "theme", size: "default", variations: { nord: "frost" } })
    expect(host.writes).toEqual([])
    right.session.chooseAppearance({ size: "large" })
    await flush()
    const kept = { theme: "tomorrow", mode: "sepia", font: "future", size: "large", variations: { nord: "midnight" } }
    expect(host.preferences("a1").appearance).toEqual(kept)
    expect((await laptop.open(ada, { shownAppearance: (choices) => choices })).look().choices).toEqual(kept)
  })

  it("shows a refused edit as unsaved, goes back to the shared value and keeps what is local", async () => {
    const { host, laptop, left, right } = await followed()
    right.session.scopeAppearance("size", "device")
    right.session.chooseAppearance({ size: "large" })
    host.held = true
    right.session.chooseAppearance({ theme: "nord", size: "larger" })
    const waiting = await laptop.open()
    expect(waiting.look()).toMatchObject({ choices: { ...mono, size: "larger" } })
    expect(right.look()).toMatchObject({ sharing: "saving", choices: { theme: "nord", size: "larger" } })
    await host.writes[0]!.answer(lost())
    expect(right.look()).toMatchObject({ sharing: "unsaved", own: { size: "larger" }, choices: { ...mono, size: "larger" } })
    expect(right.session.getState().notice).toMatch(/other devices/)
    right.drop()
    await right.reconnect()
    expect([host.writes.length, left.look().choices]).toEqual([1, mono])
    expect(right.look().sharing).toBe("unsaved")
    host.held = false
    right.session.chooseAppearance({ theme: "nord" })
    await flush()
    expect(right.look()).toMatchObject({ sharing: "shared", choices: { theme: "nord" } })
  })

  it.each(["before", "after"])("does not call an edit unsaved when the server took it and the news came %s the failure", async (when) => {
    const { host, right } = await followed()
    host.held = true
    right.drop()
    right.session.chooseAppearance({ theme: "nord" })
    host.writes[0]!.arrive()
    if (when === "before") await right.reconnect()
    await host.writes[0]!.answer(lost())
    if (when === "after") {
      expect(right.look()).toMatchObject({ sharing: "unsaved", choices: mono })
      await right.reconnect()
    } else expect(right.session.getState().notice).toBeNull()
    expect(right.look()).toMatchObject({ sharing: "shared", choices: { theme: "nord" } })
  })

  it("catches up with edits made while it was away and publishes nothing by itself", async () => {
    const { host, laptop, left, right } = await followed()
    right.session.scopeAppearance("size", "device")
    right.drop()
    left.session.chooseAppearance({ theme: "nord", size: "small" })
    await flush()
    await right.reconnect()
    expect(right.look()).toMatchObject({ own: { size: "default" }, choices: { theme: "nord", size: "default" } })
    await laptop.open()
    expect(host.writes).toHaveLength(1)
  })

  it("keeps the edits of a device with a customized older profile local until each is given back", async () => {
    const host = chatServer()
    host.features = editable
    host.save("a1", { appearance: mono })
    const desk = browser(host)
    desk.values.set(`user:${site}#a1`, JSON.stringify({ choices: { theme: "dracula" }, held: {}, deferred: false }))
    const tab = await desk.open()
    tab.session.chooseAppearance({ theme: "nord" })
    expect(host.writes).toEqual([])
    tab.session.scopeAppearance("theme", "shared")
    expect(tab.look()).toMatchObject({ own: none, choices: mono })
  })

  it("edits locally without scopes on a server that only shares", async () => {
    const { host, desk } = await followed()
    host.features = listed
    const tab = await desk.open()
    tab.session.scopeAppearance("size", "device")
    expect(tab.look().own).toEqual({})
    tab.session.chooseAppearance({ theme: "nord" })
    expect(host.writes).toEqual([])
    host.features = editable
    tab.drop()
    await tab.reconnect()
    expect(tab.look()).toMatchObject({ own: { theme: "nord" } })
    tab.session.chooseAppearance({ size: "large" })
    await flush()
    expect(host.writes.map(({ choices }) => choices)).toEqual([{ size: "large" }])
  })

  it("stays local before the first publication and starts sharing edits after it", async () => {
    const host = chatServer()
    host.features = editable
    const tab = await browser(host).open()
    tab.session.scopeAppearance("theme", "device")
    expect(tab.look().own).toEqual({})
    tab.session.chooseAppearance(mono)
    host.held = true
    tab.session.shareAppearance()
    tab.session.chooseAppearance({ size: "large" })
    expect(host.writes).toHaveLength(1)
    host.held = false
    await host.writes[0]!.answer()
    expect(tab.look()).toMatchObject({ sharing: "saved", own: { size: "large" } })
    tab.session.chooseAppearance({ theme: "nord", size: "small" })
    await flush()
    expect(host.writes.map(({ choices }) => choices)).toEqual([mono, { theme: "nord" }])
    expect(tab.look()).toMatchObject({ sharing: "shared", own: { size: "small" }, choices: { theme: "nord" } })
  })

  it.each(["signs out", "is replaced in another tab"])("drops waiting edits and late answers when the user %s", async (how) => {
    const { host, laptop, right } = await followed()
    host.held = true
    right.session.chooseAppearance({ theme: "nord" })
    right.session.chooseAppearance({ size: "large" })
    if (how === "signs out") await right.session.signOut()
    else await (await laptop.open()).signIn(bryn)
    await host.writes[0]!.answer()
    expect(host.writes).toHaveLength(1)
    expect(host.preferences("b1").appearance).toBeUndefined()
    expect(right.look()).toMatchObject({ sharing: null, choices: none })
    expect(right.session.getState().notice).toBeNull()
    expect([...laptop.values.values()].join()).not.toMatch(/"size":"large"/)
  })

  it("sends the next user's edits alone and ignores the answer that the previous user waited for", async () => {
    const { host, right } = await followed()
    host.save("b1", { appearance: { font: "inter" } })
    host.held = true
    right.session.chooseAppearance({ theme: "nord" })
    right.session.chooseAppearance({ size: "large" })
    await right.session.signOut()
    await right.signIn(bryn)
    right.session.chooseAppearance({ mode: "dark" })
    expect(host.writes.map(({ choices }) => choices)).toEqual([{ theme: "nord" }, { mode: "dark" }])
    await host.writes[0]!.answer(lost())
    expect(right.look()).toMatchObject({ sharing: "saving", choices: { font: "inter", mode: "dark" } })
    expect(right.session.getState().notice).toBeNull()
    await host.writes[1]!.answer()
    expect(right.look()).toMatchObject({ sharing: "shared", own: none })
    expect(host.preferences("b1").appearance).toEqual({ font: "inter", mode: "dark" })
    expect(host.preferences("a1").appearance).toEqual(mono)
  })

  it("reports only the newest choice when an earlier one for the same setting fails", async () => {
    const { host, right } = await followed()
    host.held = true
    right.session.chooseAppearance({ size: "large" })
    right.session.chooseAppearance({ size: "larger" })
    await host.writes[0]!.answer(lost())
    expect(right.look()).toMatchObject({ sharing: "saving", choices: { size: "larger" } })
    await host.writes[1]!.answer()
    expect(right.look()).toMatchObject({ sharing: "shared", choices: { size: "larger" } })
    expect(right.session.getState().notice).toBeNull()
  })

  it("has nothing left to save when a failed choice became local while it waited", async () => {
    const { host, right } = await followed()
    host.held = true
    right.session.chooseAppearance({ size: "large" })
    right.session.scopeAppearance("size", "device")
    await host.writes[0]!.answer(lost())
    expect(right.look()).toMatchObject({ sharing: "shared", own: { size: "large" }, choices: { size: "large" } })
    expect(right.session.getState().notice).toBeNull()
  })

  it.each([
    ["keep", { font: "fira-code", size: "larger" }],
    ["decline", none],
  ] as const)("holds edits made after an upgrade until the previous appearance is settled with %s", async (answer, own) => {
    const host = chatServer()
    host.features = []
    const desk = browser(host)
    const tab = await desk.open({ username: "ada", uploadLimit: 1 })
    tab.session.chooseAppearance({ font: "fira-code" })
    tab.drop()
    desk.jar.account = ada
    host.features = editable
    host.save("a1", { appearance: mono })
    await tab.reconnect()
    expect(tab.look()).toMatchObject({ sharing: null, offer: { gate: false } })
    tab.session.chooseAppearance({ size: "larger" })
    expect(tab.look()).toMatchObject({ own: { font: "fira-code", size: "larger" }, choices: { ...mono, font: "fira-code", size: "larger" } })
    await tab.session.answerAppearance(answer)
    expect(tab.look()).toMatchObject({ sharing: "shared", offer: null, own })
    tab.session.chooseAppearance({ mode: "light" })
    await flush()
    expect(host.writes.map(({ choices }) => choices)).toEqual([{ mode: "light" }])
    expect(host.preferences("a1").appearance).toEqual({ ...mono, mode: "light" })
    expect(tab.look()).toMatchObject({ sharing: "shared", own })
  })

  it.each([
    ["here", "stays local", "size"],
    ["here", "is given back", "size"],
    ["in another tab", "stays local", "size"],
    ["in another tab", "is given back", "size"],
    ["here", "stays local", { accent: "nord" }],
    ["here", "is given back", { accent: "nord" }],
    ["in another tab", "is given back", { accent: "nord" }],
  ] as const)("drops a waiting choice that becomes local %s and %s (%j)", async (where, then, setting) => {
    const { host, laptop, right } = await followed()
    const editor = where === "here" ? right : await laptop.open()
    host.held = true
    right.session.chooseAppearance({ mode: "dark" })
    right.session.chooseAppearance({ font: "inter", size: "larger", variations: { nord: "aurora", catppuccin: "mauve" } })
    editor.session.scopeAppearance(setting, "device")
    if (then === "is given back") editor.session.scopeAppearance(setting, "shared")
    host.held = false
    await host.writes[0]!.answer()
    await flush()
    const sent: AppearanceChoices = setting === "size"
      ? { font: "inter", variations: { nord: "aurora", catppuccin: "mauve" } }
      : { font: "inter", size: "larger", variations: { catppuccin: "mauve" } }
    expect(host.writes.map(({ choices }) => choices)).toEqual([{ mode: "dark" }, sent])
    expect(host.preferences("a1").appearance).toEqual(mergedChoices({ ...mono, mode: "dark" }, sent))
    if (then === "is given back") expect(right.look()).toMatchObject({ sharing: "shared", own: none, choices: mergedChoices({ ...mono, mode: "dark" }, sent) })
    else expect(right.look()).toMatchObject({ sharing: "shared", own: setting === "size" ? { size: where === "here" ? "larger" : "default" } : { variations: { nord: "aurora" } } })
  })

  it("checks what another tab made local before it sends what waited", async () => {
    const { host, laptop, right } = await followed()
    host.held = true
    right.session.chooseAppearance({ mode: "dark" })
    right.session.chooseAppearance({ font: "inter", size: "larger" })
    laptop.values.set(`user:${site}#a1`, JSON.stringify({ choices: { size: "small" }, held: {}, deferred: false }))
    await host.writes[0]!.answer(lost())
    expect(host.writes.map(({ choices }) => choices)).toEqual([{ mode: "dark" }, { font: "inter" }])
    expect(right.look()).toMatchObject({ own: { size: "small" }, choices: { font: "inter", size: "small" } })
  })

  it("drops a waiting choice that the previous appearance makes local", async () => {
    const host = chatServer()
    host.features = editable
    host.save("a1", { appearance: mono })
    const tab = await browser(host, { choices: { size: "large" } }).open()
    await tab.session.answerAppearance("later")
    host.held = true
    tab.session.chooseAppearance({ mode: "dark" })
    tab.session.chooseAppearance({ size: "larger", font: "inter" })
    await tab.session.answerAppearance("keep")
    await host.writes[0]!.answer()
    expect(host.writes.map(({ choices }) => choices)).toEqual([{ mode: "dark" }, { font: "inter" }])
    expect(tab.look()).toMatchObject({ own: { size: "large" }, choices: { mode: "dark", font: "inter", size: "large" } })
  })

  it.each(["here", "in another tab"])("clears the failure of a setting that becomes local %s and keeps the others", async (where) => {
    const { host, laptop, right } = await followed()
    const editor = where === "here" ? right : await laptop.open()
    host.held = true
    right.session.chooseAppearance({ mode: "dark" })
    right.session.chooseAppearance({ size: "larger", variations: { nord: "aurora" } })
    await host.writes[0]!.answer(lost())
    await host.writes[1]!.answer(lost())
    for (const setting of ["size", { accent: "nord" }] as const) {
      expect(right.look().sharing).toBe("unsaved")
      editor.session.scopeAppearance(setting, "device")
    }
    expect(right.look().sharing).toBe("unsaved")
    editor.session.scopeAppearance("mode", "device")
    expect(right.look().sharing).toBe("shared")
    editor.session.scopeAppearance("mode", "shared")
    expect(right.look().sharing).toBe("shared")
    expect(host.writes).toHaveLength(2)
  })

  it("reports a failed edit only while the server can take another one", async () => {
    const { host, right } = await followed()
    host.held = true
    right.session.chooseAppearance({ size: "larger" })
    await host.writes[0]!.answer(lost())
    for (const [features, sharing] of [[editable, "unsaved"], [listed, "shared"], [editable, "unsaved"]] as const) {
      right.drop()
      host.features = features
      await right.reconnect()
      expect(right.look()).toMatchObject({ sharing, own: none, choices: mono })
    }
    right.drop()
    host.features = listed
    await right.reconnect()
    right.session.chooseAppearance({ size: "large" })
    right.drop()
    host.features = editable
    await right.reconnect()
    expect(right.look()).toMatchObject({ sharing: "shared", own: { size: "large" } })
    expect(host.writes).toHaveLength(1)
  })

  it("keeps edits here while its first publication waits and another device was first", async () => {
    const host = chatServer()
    host.features = editable
    const [left, right] = [await browser(host).open(), await browser(host).open()]
    right.session.chooseAppearance({ theme: "nord" })
    host.held = true
    right.session.shareAppearance()
    host.save("a1", { appearance: mono })
    right.session.chooseAppearance({ size: "large" })
    expect(host.writes).toHaveLength(1)
    await host.writes[0]!.answer()
    expect(right.look()).toMatchObject({ sharing: "conflict", own: { theme: "nord", size: "large" } })
    expect(left.look()).toMatchObject({ sharing: "shared", choices: mono })
  })

  it("ends the session when another user holds the cookie, without a claim about the edit", async () => {
    const { host, laptop, right } = await followed()
    laptop.jar.account = bryn
    right.session.chooseAppearance({ theme: "nord" })
    await flush()
    expect(right.auth()).toBe("locked")
    expect(right.look()).toMatchObject({ sharing: null, choices: none })
    expect(host.preferences("a1").appearance).toEqual(mono)
    expect(host.preferences("b1").appearance).toBeUndefined()
  })

  it("sends nothing more to a server that asks for an update", async () => {
    const { host, laptop } = await followed()
    const tab = await laptop.open(ada, { build, signedIn: true })
    host.held = true
    tab.session.chooseAppearance({ theme: "nord" })
    tab.session.chooseAppearance({ size: "large" })
    host.minimumClientVersion = "9.0.0"
    tab.drop()
    await tab.reconnect()
    expect(tab.auth()).toBe("outdated")
    await host.writes[0]!.answer()
    expect(host.writes).toHaveLength(1)
  })

  it("settles two tabs of one browser without writing storage in turns", async () => {
    const { host, laptop, right } = await followed()
    const other = await laptop.open()
    host.held = true
    right.session.chooseAppearance({ theme: "nord" })
    expect([right.look().choices.theme, other.look().choices.theme]).toEqual(["nord", "phosphor"])
    other.session.scopeAppearance("size", "device")
    expect(right.look()).toMatchObject({ own: { size: "default" }, choices: { theme: "nord", size: "default" } })
    await host.writes[0]!.answer()
    for (const tab of [right, other]) expect(tab.look()).toMatchObject({ sharing: "shared", choices: { theme: "nord", size: "default" } })
  })
})

describe("the copy that a device keeps for a server that goes back", () => {
  const goBack = async (host: ReturnType<typeof chatServer>) => {
    host.save("a1", { appearance: undefined })
    await flush()
  }

  it.each(["the device that shared it", "another device"])("holds the newest shared look after an edit by %s", async (who) => {
    const host = chatServer()
    host.features = editable
    const [desk, laptop, phone] = [browser(host), browser(host), browser(host)]
    const [left, right, follower] = [await desk.open(), await laptop.open(), await phone.open()]
    left.session.chooseAppearance(mono)
    left.session.shareAppearance()
    await flush()
    const editor = who === "another device" ? right : left
    editor.session.chooseAppearance({ theme: "nord", size: "large" })
    await flush()
    const newest = { ...mono, theme: "nord", size: "large" }
    await goBack(host)
    expect(left.look()).toMatchObject({ sharing: "ready", own: newest })
    expect(right.look()).toMatchObject({ sharing: "ready", own: who === "another device" ? newest : none })
    expect(follower.look()).toMatchObject({ sharing: "ready", own: none })
    left.session.shareAppearance()
    await flush()
    expect(host.preferences("a1").appearance).toEqual(newest)
  })

  it("keeps an edit here when the defaults were gone by the time it arrived", async () => {
    const host = chatServer()
    host.features = editable
    host.save("a1", { appearance: mono })
    const tab = await browser(host).open()
    host.held = true
    tab.session.chooseAppearance({ theme: "nord" })
    tab.session.chooseAppearance({ size: "large" })
    const streams = [...host.streams]
    host.streams.clear()
    await goBack(host)
    for (const stream of streams) host.streams.add(stream)
    await host.writes[0]!.answer()
    expect(host.reads).toBe(1)
    expect(tab.look()).toMatchObject({ sharing: "ready", own: { theme: "nord", size: "large" }, choices: { theme: "nord", size: "large" } })
    expect(host.writes).toHaveLength(1)
  })
})
