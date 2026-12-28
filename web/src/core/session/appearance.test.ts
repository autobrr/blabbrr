import { describe, expect, it } from "vitest"

import { defaultPreferences, type Account, type Buffer, type NetworkStatus } from "@/protocol"

import type { AppearanceStore } from "../appearance"
import { ApiError, createApi, type StreamHandlers } from "../transport"
import { createSession, type SessionOptions } from "./session"

const legacyChoices = { theme: "darcula", variations: { nord: "frost" }, size: "large" }
const build = { version: "1.4.0", minimumServerVersion: "1.0.0" }

type Server = { account: Account | null; reachable: boolean; features: readonly string[] | null; replies?: Array<() => void> }

function server(account: Account | null = null): Server {
  return { account, reachable: true, features: null }
}

const modern = (username: string, userId: string): Account => ({ username, userId, uploadLimit: 1 })
const older = (username: string): Account => ({ username, uploadLimit: 1 })

function device(legacy: unknown = null) {
  const values = new Map<string, string>(legacy === null ? [] : [["legacy", JSON.stringify(legacy)]])
  const tabs = new Map<object, (key: string) => void>()
  const waiting: Array<() => void> = []
  let writes = 0
  const full = { on: false }

  const open = (host: Server, site = "https://chat.example/", more: Partial<SessionOptions> = {}, queued = false) => {
    const self = {}
    const unsaved = new Map<string, string>()
    const store: AppearanceStore = {
      read: (key) => JSON.parse(unsaved.get(key) ?? values.get(key) ?? "null") as unknown,
      write(key, value) {
        writes++
        if (full.on && value !== null) {
          unsaved.set(key, JSON.stringify(value))
          return false
        }
        unsaved.delete(key)
        if (value === null) values.delete(key)
        else values.set(key, JSON.stringify(value))
        for (const [tab, changed] of [...tabs]) if (tab !== self) changed(key)
        return true
      },
      follow(changed) {
        tabs.set(self, (key) => {
          unsaved.delete(key)
          changed()
        })
        return () => tabs.delete(self)
      },
      ...(queued ? { exclusive: (run) => new Promise<void>((resolve) => waiting.push(() => { run(); resolve() })) } : {}),
    }
    const reply = () => {
      if (!host.reachable) return Promise.reject(new ApiError("offline", "The server cannot be reached."))
      const answer = host.account ? Promise.resolve(host.account) : Promise.reject(new ApiError("unauthorized", "Sign in.", 401))
      const { replies } = host
      if (!replies) return answer
      answer.catch(() => undefined)
      return new Promise<Account>((resolve) => replies.push(() => resolve(answer)))
    }
    const reads: number[] = []
    const { support } = createApi({ site: () => site })
    const session = createSession({
      appearance: store,
      api: {
        me: reply,
        setupState: () => Promise.resolve({ setupRequired: false }),
        serverVersion: () => Promise.resolve({ version: "1.4.0", minimumClientVersion: "1.0.0", features: host.features ?? [] }),
        support,
        awaitSupport: () => undefined,
        signIn: reply,
        setUp: reply,
        signOut: () => { host.account = null; return Promise.resolve(undefined) },
        page: () => Promise.resolve({ messages: [{ id: 5, buffer: 1, ts: 5, kind: "message", nick: "zeph", text: "hi", self: false, highlight: false }], hasOlder: false, hasNewer: false, head: 5 }),
        markRead: (buffer: number, readUpTo: number) => { reads.push(readUpTo); return Promise.resolve({ buffer, readUpTo, unread: 0, mentions: 0 }) },
        members: () => Promise.resolve({ members: [], may: [], byAccount: { ban: undefined, quiet: undefined } }),
      } as unknown as SessionOptions["api"],
      uploadDevice: { site, approval: () => true },
      openStream: (given) => { stream = given; return { close: () => undefined, probe: () => undefined } },
      later: (run) => { timers.push(run); return () => { timers.splice(timers.indexOf(run), 1) } },
      ...more,
    })
    let stream: StreamHandlers | undefined
    const timers: Array<() => void> = []
    const state = () => session.getState().appearance
    const gates: boolean[] = []
    const themes: unknown[] = []
    session.subscribe(() => {
      if (session.getState().auth === "open") gates.push(state().offer?.gate === true)
      themes.push(state().choices.theme)
    })
    return {
      session, reads, state, gates, themes,
      runTimers: () => { for (const run of timers.splice(0)) run() },
      stream: () => stream,
      choices: () => state().choices,
      offer: () => state().offer,
      async start() {
        session.start()
        await flush()
      },
      async signIn(account: Account) {
        host.account = account
        await session.signIn({ username: account.username, password: "correct horse", rememberMe: true })
        await flush()
      },
    }
  }
  return { values, open, waiting, full, writes: () => writes, saved: (part: string) => [...values.keys()].filter((key) => key.startsWith(part)) }
}

const flush = async () => {
  for (let turn = 0; turn < 20; turn++) await Promise.resolve()
}

describe("appearance for each account", () => {
  it("keeps two users of one server apart and gives each their own back", async () => {
    const desk = device()
    const tab = desk.open(server())
    await tab.start()
    await tab.signIn(modern("ada", "a1"))
    tab.session.chooseAppearance({ theme: "nord", size: "large" })
    await tab.session.signOut()
    expect(tab.choices()).toEqual({})
    await tab.signIn(modern("bryn", "b1"))
    expect([tab.choices(), tab.offer()]).toEqual([{}, null])
    tab.session.chooseAppearance({ mode: "dark" })
    await tab.session.signOut()
    await tab.signIn(modern("ada", "a1"))
    expect(tab.choices()).toEqual({ theme: "nord", size: "large" })
  })

  it.each([
    ["path", "https://chat.example/", "https://chat.example/irc/"],
    ["server", "https://one.example/", "https://two.example/"],
  ])("keeps the same user ID and name apart by %s", async (_, left, right) => {
    const desk = device()
    for (const account of [modern("ada", "a1"), older("ada")]) {
      const first = desk.open(server(account), left)
      await first.start()
      first.session.chooseAppearance({ theme: "nord" })
      const second = desk.open(server(account), right)
      await second.start()
      expect([second.choices(), second.offer()]).toEqual([{}, null])
      second.session.chooseAppearance({ font: "inter" })
      expect(first.choices()).toEqual({ theme: "nord" })
      await first.session.signOut()
      await second.session.signOut()
    }
  })

  it("gives nothing to a new user who took over the name", async () => {
    const desk = device()
    const host = server(modern("ada", "a1"))
    const tab = desk.open(host)
    await tab.start()
    tab.session.chooseAppearance({ theme: "nord" })
    host.account = modern("ada", "a2")
    const again = desk.open(host)
    expect(again.choices()).toEqual({ theme: "nord" })
    await again.start()
    expect([again.choices(), again.offer()]).toEqual([{}, null])
    tab.stream()?.onStatus("live")
    tab.stream()?.onStatus("reconnecting")
    await flush()
    expect(tab.session.getState().auth).toBe("locked")
  })

  it("uses the last look at once and offline, and only while signed in", async () => {
    const desk = device()
    const host = server(modern("ada", "a1"))
    const tab = desk.open(host)
    await tab.start()
    tab.session.chooseAppearance({ theme: "nord" })
    host.reachable = false
    const offline = desk.open(host)
    expect(offline.choices()).toEqual({ theme: "nord" })
    await offline.start()
    expect([offline.session.getState().auth, offline.choices()]).toEqual(["unreachable", { theme: "nord" }])
    expect(desk.open(host, undefined, { signedIn: false }).choices()).toEqual({})
    expect(desk.saved("resume:")).toEqual([])
    host.reachable = true
    host.account = null
    const expired = desk.open(host)
    await expired.start()
    expect([expired.session.getState().auth, expired.choices()]).toEqual(["locked", {}])
  })

  it("drops the resumed look when the sign-in has expired and keeps the user’s own choices", async () => {
    const desk = device()
    const host = server(modern("ada", "a1"))
    const tab = desk.open(host)
    await tab.start()
    tab.session.chooseAppearance({ theme: "nord" })
    host.account = null
    const again = desk.open(host)
    expect(again.choices()).toEqual({ theme: "nord" })
    await again.start()
    expect(again.choices()).toEqual({})
    expect(desk.saved("resume:")).toEqual([])
    again.session.chooseAppearance({ theme: "darcula" })
    again.session.paintedAppearance({ theme: "darcula" })
    expect(desk.saved("resume:")).toEqual([])
    await again.signIn(modern("ada", "a1"))
    expect(again.choices()).toEqual({ theme: "nord" })
  })

  it("keeps a setting that this version does not know", async () => {
    const desk = device()
    const host = server(modern("ada", "a1"))
    desk.values.set("user:https://chat.example/#a1", JSON.stringify({ choices: { theme: "tomorrow", mode: "sepia", variations: { tomorrow: "teal" } } }))
    const tab = desk.open(host)
    await tab.start()
    tab.session.chooseAppearance({ size: "huge" })
    expect(tab.choices()).toEqual({ theme: "tomorrow", mode: "sepia", variations: { tomorrow: "teal" }, size: "huge" })
  })
})

describe("the previous appearance of a device", () => {
  it("stays hidden until it is accepted and is then used up", async () => {
    const desk = device({ choices: legacyChoices })
    const host = server()
    const tab = desk.open(host)
    expect(tab.state()).toMatchObject({ choices: {}, offer: null })
    await tab.start()
    expect(tab.offer()).toBeNull()
    await tab.signIn(modern("ada", "a1"))
    expect(tab.state()).toMatchObject({ choices: {}, offer: { gate: true } })
    expect(desk.saved("user:")).toEqual([])
    await tab.session.answerAppearance("keep")
    expect(tab.state()).toMatchObject({ choices: legacyChoices, offer: null })
    await tab.session.signOut()
    await tab.signIn(modern("bryn", "b1"))
    expect(tab.state()).toMatchObject({ choices: {}, offer: null })
  })

  it("is offered on a restore too, and again until it is answered", async () => {
    const desk = device({ choices: legacyChoices })
    const host = server(modern("ada", "a1"))
    for (let visit = 0; visit < 2; visit++) {
      const tab = desk.open(host)
      await tab.start()
      expect(tab.state()).toMatchObject({ choices: {}, offer: { gate: true } })
    }
  })

  it("moves to Appearance for the user who put it off, while another user is still asked", async () => {
    const desk = device({ choices: legacyChoices })
    const tab = desk.open(server())
    await tab.start()
    await tab.signIn(modern("ada", "a1"))
    await tab.session.answerAppearance("later")
    expect(tab.offer()).toEqual({ gate: false })
    await tab.session.signOut()
    await tab.signIn(modern("bryn", "b1"))
    expect(tab.offer()).toEqual({ gate: true })
    await tab.session.signOut()
    await tab.signIn(modern("ada", "a1"))
    expect(tab.offer()).toEqual({ gate: false })
    tab.session.chooseAppearance({ theme: "nord", font: "inter" })
    await tab.session.answerAppearance("keep")
    expect(tab.state()).toMatchObject({ choices: { ...legacyChoices, font: "inter" }, offer: null })
  })

  it("is gone for everyone once it is declined", async () => {
    const desk = device({ choices: legacyChoices })
    const tab = desk.open(server())
    await tab.start()
    await tab.signIn(modern("ada", "a1"))
    await tab.session.answerAppearance("decline")
    expect(tab.state()).toMatchObject({ choices: {}, offer: null })
    await tab.session.signOut()
    await tab.signIn(modern("bryn", "b1"))
    expect(tab.offer()).toBeNull()
  })

  it.each([
    [{ server: "https://chat.example/", username: "ada" }, true],
    [{ server: "https://chat.example/" }, true],
    [{ server: "https://chat.example/irc/", username: "ada" }, false],
    [{ server: "https://other.example/", username: "ada" }, false],
    [{ server: "https://chat.example/", username: "bryn" }, false],
  ])("is offered only where its owner matches: %j", async (owner, offered) => {
    const desk = device({ ...owner, choices: legacyChoices })
    const tab = desk.open(server(modern("ada", "a1")))
    await tab.start()
    expect(tab.offer() !== null).toBe(offered)
    await tab.session.answerAppearance("decline")
    expect(desk.values.get("legacy")).toBe(offered ? '"retired"' : JSON.stringify({ ...owner, choices: legacyChoices }))
  })

  it("holds back reading and notification jumps until it is answered", async () => {
    const desk = device({ choices: legacyChoices })
    const tab = desk.open(server(modern("ada", "a1")), undefined, { preferred: 1 })
    await tab.start()
    const network: NetworkStatus = { id: 1, name: "Simnet", phase: "ready", nick: "silt", muted: false, revision: 1 }
    const room: Buffer = { id: 1, network: 1, name: "#blabbrr", kind: "channel", muted: false, closed: false, readUpTo: 0, newest: 5, unread: 1, mentions: 0 }
    tab.stream()?.onStatus("live")
    tab.stream()?.onEvent({ type: "snapshot", resumed: false, snapshot: { networks: [network], buffers: [room], head: 5, preferences: defaultPreferences } })
    await flush()
    tab.session.follow(1, true)
    tab.session.queueNotification(1, 5)
    expect(tab.session.followNotification()).toBe(false)
    tab.session.cancelJump(1, 5)
    tab.runTimers()
    expect(tab.reads).toEqual([])
    await tab.session.answerAppearance("later")
    expect(tab.session.followNotification()).toBe(true)
  })
})

describe("two tabs", () => {
  it("shares a choice between them and imports the previous appearance once", async () => {
    const desk = device({ choices: legacyChoices })
    const host = server(modern("ada", "a1"))
    const left = desk.open(host, undefined, {}, true)
    const right = desk.open(host, undefined, {}, true)
    await left.start()
    await right.start()
    const answers = [left.session.answerAppearance("keep"), right.session.answerAppearance("keep")]
    desk.waiting.shift()?.()
    left.session.chooseAppearance({ theme: "nord" })
    desk.waiting.shift()?.()
    await Promise.all(answers)
    for (const tab of [left, right]) expect(tab.state()).toMatchObject({ choices: { ...legacyChoices, theme: "nord" }, offer: null })
  })

  it("keeps a declined offer out of the other tab’s reach", async () => {
    const desk = device({ choices: legacyChoices })
    const host = server(modern("ada", "a1"))
    const left = desk.open(host, undefined, {}, true)
    const right = desk.open(host, undefined, {}, true)
    await left.start()
    await right.start()
    const answers = [left.session.answerAppearance("decline"), right.session.answerAppearance("keep")]
    for (const run of desk.waiting.splice(0)) run()
    await Promise.all(answers)
    expect(right.state()).toMatchObject({ choices: {}, offer: null })
  })

  it("both wait for an answer when they start together and each writes its own session record", async () => {
    const desk = device({ choices: legacyChoices })
    const host: Server = { ...server(modern("ada", "a1")), replies: [] }
    const left = desk.open(host)
    const right = desk.open(host)
    await left.start()
    await right.start()
    const [first, second] = host.replies!.splice(0)
    first!()
    await flush()
    desk.values.delete("resume:https://chat.example/")
    second!()
    await flush()
    left.session.queueNotification(1, 5)
    expect(left.session.followNotification()).toBe(false)
    for (const reply of host.replies!.splice(0)) reply()
    await flush()
    for (const tab of [left, right]) {
      expect(tab.state()).toMatchObject({ choices: {}, offer: { gate: true } })
      expect(tab.gates).not.toContain(false)
    }
    await left.session.answerAppearance("keep")
    for (const tab of [left, right]) expect(tab.state()).toMatchObject({ choices: legacyChoices, offer: null })
  })

  it.each([modern("ada", "a1"), older("ada")])("keep an unanswered question through a new sign-in elsewhere and a reconnect: %j", async (account) => {
    const desk = device({ choices: legacyChoices })
    const host = server(account)
    const left = desk.open(host)
    const right = desk.open(host)
    await left.start()
    await right.start()
    await left.signIn(account)
    right.stream()?.onStatus("live")
    right.stream()?.onStatus("reconnecting")
    right.stream()?.onStatus("live")
    await flush()
    expect(right.offer()).toEqual({ gate: true })
    expect(right.gates).not.toContain(false)
  })

  it("leaves an open chat open when the same user signs in elsewhere", async () => {
    const desk = device({ choices: legacyChoices })
    const host = server(older("ada"))
    const left = desk.open(host)
    const right = desk.open(host)
    await left.start()
    await right.start()
    await right.session.answerAppearance("later")
    await left.signIn(older("ada"))
    await flush()
    expect(left.offer()).toEqual({ gate: true })
    expect(right.offer()).toEqual({ gate: false })
  })

  it.each([true, false])("drops a sign-in that ended elsewhere while the first reply was under way, with a saved look: %s", async (saved) => {
    const desk = device()
    const host: Server = server(modern("ada", "a1"))
    const left = desk.open(host)
    const early = desk.open(host)
    await left.start()
    left.session.chooseAppearance({ theme: "nord" })
    const right = saved ? desk.open(host) : early
    host.replies = []
    await right.start()
    const [stale] = host.replies.splice(0)
    delete host.replies
    await left.session.signOut()
    right.themes.splice(0)
    stale!()
    await flush()
    expect(right.session.getState().auth).toBe("locked")
    expect(right.themes).not.toContain("nord")
    expect(right.stream()).toBeUndefined()
    expect(right.state()).toMatchObject({ choices: {}, offer: null })
    expect(desk.saved("resume:")).toEqual([])
  })

  it("ends the look, a waiting answer and later edits everywhere on sign-out", async () => {
    const desk = device({ choices: legacyChoices })
    const host = server(modern("ada", "a1"))
    const left = desk.open(host, undefined, {}, true)
    const right = desk.open(host, undefined, {}, true)
    await left.start()
    await right.start()
    left.session.chooseAppearance({ mode: "dark" })
    const late = right.session.answerAppearance("keep")
    const before = right.state().owner
    await left.session.signOut()
    await flush()
    expect(right.state()).toMatchObject({ choices: {}, offer: null })
    expect(right.state().owner).toBeGreaterThan(before)
    expect(right.session.getState().auth).toBe("locked")
    await left.signIn(modern("bryn", "b1"))
    for (const run of desk.waiting.splice(0)) run()
    await late
    right.session.chooseAppearance({ theme: "nord" })
    right.session.paintedAppearance({ theme: "nord" })
    expect(left.state()).toMatchObject({ choices: {}, offer: { gate: true } })
    expect(JSON.parse(desk.values.get("user:https://chat.example/#a1") ?? "")).toMatchObject({ choices: { mode: "dark" } })
  })

  it("picks the look up again when the same user signed in anew elsewhere", async () => {
    const desk = device()
    const host = server(modern("ada", "a1"))
    const left = desk.open(host)
    const right = desk.open(host)
    await left.start()
    await right.start()
    left.session.chooseAppearance({ theme: "nord" })
    await left.signIn(modern("ada", "a1"))
    await flush()
    expect(right.session.getState().auth).toBe("open")
    expect(right.choices()).toEqual({ theme: "nord" })
    right.session.chooseAppearance({ mode: "dark" })
    expect(left.choices()).toEqual({ theme: "nord", mode: "dark" })
  })
})

describe("a server without user IDs", () => {
  it("reuses local choices on a resumed session and asks after a fresh sign-in", async () => {
    const desk = device()
    const host = server(older("ada"))
    const tab = desk.open(host)
    await tab.start()
    tab.session.chooseAppearance({ theme: "nord" })
    const resumed = desk.open(host)
    await resumed.start()
    expect(resumed.state()).toMatchObject({ choices: { theme: "nord" }, offer: null })
    await resumed.session.signOut()
    await resumed.signIn(older("ada"))
    expect(resumed.state()).toMatchObject({ choices: {}, offer: { gate: true } })
    await resumed.session.answerAppearance("keep")
    expect(resumed.state()).toMatchObject({ choices: { theme: "nord" }, offer: null })
  })

  it("puts the question off only until the next sign-in", async () => {
    const desk = device({ choices: legacyChoices })
    const host = server(older("ada"))
    const tab = desk.open(host)
    await tab.start()
    await tab.session.answerAppearance("later")
    const resumed = desk.open(host)
    await resumed.start()
    expect(resumed.offer()).toEqual({ gate: false })
    await resumed.session.signOut()
    await resumed.signIn(older("ada"))
    expect(resumed.offer()).toEqual({ gate: true })
  })

  it("asks after a sign-in that returns from a provider", async () => {
    const desk = device()
    const host = server(older("ada"))
    const tab = desk.open(host)
    await tab.start()
    tab.session.chooseAppearance({ theme: "nord" })
    const returned = desk.open(host, undefined, { justSignedIn: true })
    expect(returned.choices()).toEqual({})
    await returned.start()
    expect(returned.state()).toMatchObject({ choices: {}, offer: { gate: true } })
  })

  it("offers local choices once after an upgrade, without a sign-in or a write of its own", async () => {
    const desk = device()
    const hosts = [server(older("ada")), server(older("ada"))]
    const tabs: Array<ReturnType<typeof desk.open>> = []
    const sites = ["https://one.example/", "https://two.example/irc/"]
    for (const [index, host] of hosts.entries()) {
      const tab = desk.open(host, sites[index])
      await tab.start()
      tabs.push(tab)
      if (index === 0) tab.session.chooseAppearance({ theme: "nord" })
    }
    for (const [index, host] of hosts.entries()) host.account = modern("ada", `a${index}`)
    const first = desk.open(hosts[0]!, sites[0])
    const second = desk.open(hosts[1]!, sites[1])
    await first.start()
    await second.start()
    expect(first.state()).toMatchObject({ choices: {}, offer: { gate: true } })
    expect(second.state()).toMatchObject({ choices: {}, offer: null })
    expect(tabs[0]?.state()).toMatchObject({ choices: {}, offer: { gate: false } })
    expect(desk.saved("user:")).toEqual([])
    await first.session.answerAppearance("keep")
    expect(first.state()).toMatchObject({ choices: { theme: "nord" }, offer: null })
    expect(desk.saved("user:")).toEqual(["user:https://one.example/#a0"])
    expect(desk.saved("local:")).toEqual([])
    await first.session.signOut()
    await first.signIn(modern("ada", "a0"))
    expect(first.state()).toMatchObject({ choices: { theme: "nord" }, offer: null })
  })

  it.each(["sign-out", "expiry"])("uses the new account ID when the server updates after %s in a web tab", async (reason) => {
    const desk = device()
    const host = server(older("ada"))
    const tab = desk.open(host)
    await tab.start()
    const snapshot = { networks: [], buffers: [], head: 0, preferences: defaultPreferences }
    tab.stream()?.onStatus("live")
    tab.stream()?.onEvent({ type: "snapshot", resumed: false, snapshot: { ...snapshot, features: [] } })
    tab.session.chooseAppearance({ theme: "nord" })
    if (reason === "sign-out") await tab.session.signOut()
    else {
      host.account = null
      tab.stream()?.onStatus("reconnecting")
      await flush()
    }
    expect(tab.session.getState().auth).toBe("locked")

    await tab.signIn(modern("ada", "a1"))
    expect(tab.state()).toMatchObject({ choices: {}, offer: { gate: true } })
    await tab.session.answerAppearance("keep")
    expect(desk.saved("user:")).toEqual(["user:https://chat.example/#a1"])
    expect(desk.saved("local:")).toEqual([])
    tab.stream()?.onEvent({ type: "snapshot", resumed: false, snapshot: { ...snapshot, features: ["user-identity"] } })
    expect(tab.offer()).toBeNull()
    await tab.session.signOut()
    await tab.signIn(modern("ada", "a1"))
    expect(tab.state()).toMatchObject({ choices: { theme: "nord" }, offer: null })
  })

  it("offers the local look when a reconnect returns the new ID before the feature list", async () => {
    const desk = device()
    const host = server(older("ada"))
    const tab = desk.open(host)
    await tab.start()
    const snapshot = { networks: [], buffers: [], head: 0, preferences: defaultPreferences }
    tab.stream()?.onStatus("live")
    tab.stream()?.onEvent({ type: "snapshot", resumed: false, snapshot: { ...snapshot, features: [] } })
    tab.session.chooseAppearance({ theme: "nord" })
    host.account = modern("ada", "a1")
    tab.stream()?.onStatus("reconnecting")
    await flush()
    expect(tab.offer()).toBeNull()
    tab.stream()?.onEvent({ type: "snapshot", resumed: true, snapshot: { ...snapshot, features: ["user-identity"] } })
    expect(tab.state()).toMatchObject({ choices: { theme: "nord" }, offer: { gate: false } })
    expect(desk.saved("user:")).toEqual([])
  })

  it("does not trust an ID that a native client’s version check did not confirm", async () => {
    const desk = device()
    const host = { ...server(modern("ada", "a1")), features: [] as string[] }
    const native = { build, signedIn: true }
    const tab = desk.open(host, undefined, native)
    await tab.start()
    tab.session.chooseAppearance({ theme: "nord" })
    expect([desk.saved("user:"), desk.saved("local:").length]).toEqual([[], 1])
    host.features = ["user-identity"]
    const upgraded = desk.open(host, undefined, native)
    await upgraded.start()
    expect(upgraded.state()).toMatchObject({ choices: {}, offer: { gate: true } })
  })

  it("moves to a confirmed ID during a session only while nothing is saved", async () => {
    const desk = device()
    const host = { ...server(modern("ada", "a1")), features: [] as string[] }
    const tab = desk.open(host, undefined, { build, signedIn: true })
    await tab.start()
    tab.stream()?.onStatus("live")
    host.features = ["user-identity"]
    tab.stream()?.onStatus("reconnecting")
    await tab.stream()?.hold?.()
    await flush()
    tab.session.chooseAppearance({ theme: "nord" })
    expect([desk.saved("user:").length, desk.saved("local:")]).toEqual([1, []])
  })

  it.each(["web", "native"])("offers local edits in Appearance when IDs arrive during an open %s chat", async (kind) => {
    const desk = device()
    const native = kind === "native"
    const host = { ...server(older("ada")), features: [] as string[] }
    const more = native ? { build, signedIn: true } : {}
    const reconnect = async (tab: ReturnType<typeof desk.open>) => {
      tab.stream()?.onStatus("reconnecting")
      if (native) await tab.stream()?.hold?.()
      tab.stream()?.onStatus("live")
      await flush()
    }
    const upgrade = async () => {
      const tab = desk.open(host, undefined, more)
      host.account = older("ada")
      host.features = []
      await tab.start()
      tab.stream()?.onStatus("live")
      tab.session.chooseAppearance({ theme: "nord" })
      host.account = modern("ada", "a1")
      host.features = ["user-identity"]
      await reconnect(tab)
      expect(tab.state()).toMatchObject({ choices: { theme: "nord" }, offer: { gate: false } })
      expect(tab.gates).not.toContain(true)
      expect(desk.saved("user:")).toEqual([])
      tab.session.chooseAppearance({ mode: "dark" })
      await reconnect(tab)
      expect(tab.state()).toMatchObject({ choices: { theme: "nord", mode: "dark" }, offer: { gate: false } })
      return tab
    }
    const tab = await upgrade()
    const restored = desk.open(host, undefined, more)
    await restored.start()
    expect(restored.state()).toMatchObject({ choices: {}, offer: { gate: true } })
    await restored.session.answerAppearance("keep")
    expect(tab.state()).toMatchObject({ choices: { theme: "nord", mode: "dark" }, offer: null })
    for (const [answer, choices] of [["keep", { theme: "nord", mode: "dark" }], ["decline", {}]] as const) {
      desk.values.clear()
      const next = await upgrade()
      await next.session.answerAppearance(answer)
      expect(next.state()).toMatchObject({ choices, offer: null })
      expect([desk.saved("user:").length, desk.saved("local:")]).toEqual([answer === "keep" ? 1 : 0, []])
      const later = desk.open(host, undefined, more)
      await later.start()
      expect(later.state()).toMatchObject({ choices, offer: null })
    }
  })

  it("keeps asking when IDs arrive before the question is answered", async () => {
    const desk = device()
    const host = server(older("ada"))
    const tab = desk.open(host)
    await tab.start()
    tab.session.chooseAppearance({ theme: "nord" })
    await tab.signIn(older("ada"))
    tab.stream()?.onStatus("live")
    host.account = modern("ada", "a1")
    tab.stream()?.onStatus("reconnecting")
    await flush()
    expect(tab.state()).toMatchObject({ choices: {}, offer: { gate: true } })
    await tab.session.answerAppearance("keep")
    expect(tab.choices()).toEqual({ theme: "nord" })
    expect(desk.saved("user:")).toEqual(["user:https://chat.example/#a1"])
  })

  it.each(["web", "native"])("does not apply deferred choices when a %s client’s server goes back to an older version", async (kind) => {
    const desk = device()
    const host = { ...server(older("ada")), features: [] as string[] }
    const more = kind === "native" ? { build, signedIn: true } : {}
    const visit = async (account: Account, features: string[]) => {
      Object.assign(host, { account, features })
      const tab = desk.open(host, undefined, more)
      await tab.start()
      return tab
    }
    const before = await visit(older("ada"), [])
    before.session.chooseAppearance({ theme: "nord" })
    const upgraded = await visit(modern("ada", "a1"), ["user-identity"])
    await upgraded.session.answerAppearance("later")
    upgraded.session.chooseAppearance({ mode: "dark" })
    const back = await visit(older("ada"), [])
    expect(back.state()).toMatchObject({ choices: { mode: "dark" }, offer: { gate: false } })
    expect(back.themes).not.toContain("nord")
    await back.signIn(older("ada"))
    expect(back.state()).toMatchObject({ choices: {}, offer: { gate: true } })
    await back.session.signOut()
    const again = await visit(modern("ada", "a1"), ["user-identity"])
    expect(again.state()).toMatchObject({ choices: { mode: "dark" }, offer: { gate: false } })
  })
})

describe("a device that is out of space", () => {
  it.each([modern("ada", "a1"), older("ada")])("applies the previous appearance for now and keeps the original: %j", async (account) => {
    const desk = device({ choices: legacyChoices })
    const host = server(account)
    const tab = desk.open(host)
    await tab.start()
    desk.full.on = true
    await tab.session.answerAppearance("keep")
    expect(tab.state()).toMatchObject({ choices: legacyChoices, offer: null })
    tab.session.chooseAppearance({ mode: "dark" })
    expect(tab.state()).toMatchObject({ choices: { ...legacyChoices, mode: "dark" }, offer: null })
    desk.full.on = false
    const next = desk.open(host)
    await next.start()
    expect(next.state()).toMatchObject({ choices: {}, offer: { gate: true } })
    await next.session.answerAppearance("keep")
    expect(next.state()).toMatchObject({ choices: legacyChoices, offer: null })
    expect(desk.values.get("legacy")).toBe('"retired"')
  })

  it("saves the previous appearance before retiring it when a second try has space", async () => {
    const desk = device({ choices: legacyChoices })
    const host = server(modern("ada", "a1"))
    const tab = desk.open(host)
    await tab.start()
    desk.full.on = true
    await tab.session.answerAppearance("keep")
    await tab.session.signOut()
    await tab.signIn(modern("ada", "a1"))
    expect(tab.offer()).toEqual({ gate: true })
    desk.full.on = false
    await tab.session.answerAppearance("keep")
    expect(tab.state()).toMatchObject({ choices: legacyChoices, offer: null })
    const next = desk.open(host)
    await next.start()
    expect(next.state()).toMatchObject({ choices: legacyChoices, offer: null })
  })

  it("keeps the choices from an older server, and a question that was put off stays in Appearance", async () => {
    const desk = device()
    const host = server(older("ada"))
    const before = desk.open(host)
    await before.start()
    before.session.chooseAppearance({ theme: "nord" })
    before.session.stop()
    host.account = modern("ada", "a1")
    const tab = desk.open(host)
    await tab.start()
    desk.full.on = true
    await tab.session.answerAppearance("later")
    expect(tab.state()).toMatchObject({ choices: {}, offer: { gate: false } })
    await tab.session.answerAppearance("keep")
    expect(tab.state()).toMatchObject({ choices: { theme: "nord" }, offer: null })
    expect(desk.saved("user:")).toEqual([])
    expect(desk.saved("local:")).toEqual(["local:https://chat.example/#ada"])
  })
})
