import { afterEach, expect, it, vi } from "vitest"

import { defaultPreferences } from "@/protocol"

import { createApi, openStream, type StreamFrame } from "../transport"
import { uploadAccess } from "./routes"
import { createSession } from "./session"

const network = { id: 1, name: "Simnet", phase: "ready", nick: "silt", revision: 5 }
const room = { id: 1, network: 1, name: "#chat", kind: "channel", readUpTo: 0, newest: 0, unread: 0, mentions: 0 }
const line = { id: 9, buffer: 1, ts: 9000, kind: "message", nick: "zeph", text: "morning", self: false, highlight: false }
const photos = {
  version: { id: "p", configuration: "first", credential: "one" }, service: "chibisafe", name: "Photos", credential: "saved", allowed: true,
  uploadBase: "https://photos.test/", readBase: "https://public.test/",
}
const readable = { services: ["chibisafe"], destinations: [photos] }
const unreadable = { services: ["chibisafe"], destinations: [{ ...photos, version: { by: "a newer server" } }] }
const signedIn = { username: "silt", uploadLimit: 0, mode: "password", method: "password" }
const notes = { name: "notes.txt", size: 3, file: null }

afterEach(() => { vi.restoreAllMocks() })

type Reply = { status: number; payload: unknown }

async function started({ account = {}, snapshot = {}, answer }: {
  account?: object
  snapshot?: object
  answer?: (method: string, path: string, body: unknown) => Reply | Promise<Reply> | undefined
} = {}) {
  const warnings = vi.spyOn(console, "warn").mockImplementation(() => undefined)
  const requests: { method: string; path: string; body: unknown }[] = []
  const pages: string[] = []
  const listeners = new Map<string, (frame: StreamFrame) => void>()
  let dropLink = () => {}
  const api = createApi({
    site: () => "https://chat.example/",
    exchange: (method, path, { body }) => {
      const known = path === "/api/auth/me" ? { status: 200, payload: { ...signedIn, ...account } }
        : path.includes("/messages?") ? { status: 200, payload: { messages: [], head: 8, hasOlder: false, hasNewer: false } }
        : path.endsWith("/members") ? { status: 200, payload: { members: [] } } : undefined
      const reply = answer?.(method, path, body) ?? known
      if (path.includes("/messages?")) pages.push(path)
      if (!known) requests.push({ method, path, body })
      return Promise.resolve(reply ?? { status: 404, payload: {} })
    },
  })
  const session = createSession({
    api, newTag: () => "tag", uploadDevice: { site: "https://chat.example/", approval: () => true },
    openStream: handlers => openStream(handlers, {
      open: () => ({ addEventListener: (type, listener) => { listeners.set(type, listener) }, close: () => undefined }),
      visible: () => true, onShow: () => () => undefined,
      onNetworkChange: changed => { dropLink = changed; return () => undefined },
    }),
  })
  const settle = () => new Promise(resolve => setTimeout(resolve, 0))
  const deliver = async (type: string, data: string) => {
    listeners.get(type)?.({ type, data })
    await settle()
  }
  const emit = (type: string, data: unknown) => deliver(type, JSON.stringify(data))
  session.start()
  await settle()
  await emit("snapshot", { networks: [network], buffers: [room, { ...room, id: 2, name: "#help" }], head: 8, preferences: defaultPreferences, ...snapshot })
  return { session, requests, pages, warnings, emit, deliver, settle, dropLink: () => dropLink(), state: session.getState }
}

it("opens chat for a saved sign-in with an unknown mode and an unknown method", async () => {
  const { state } = await started({ account: { mode: "passkey", method: "passkey" } })
  expect(state()).toMatchObject({ auth: "open", synced: true, method: "unknown", access: { mode: "unknown" } })
  expect(state().buffers).toHaveLength(2)
})

it("turns uploads off for an unreadable destination list and never picks another destination", async () => {
  const { session, state, emit, deliver, settle, requests, warnings } = await started({
    account: { localHosting: { status: "enabled", limit: 256, readBase: "chat" } },
    snapshot: { uploads: unreadable },
  })
  expect(state()).toMatchObject({ auth: "open", synced: true, destinations: null, localHosting: { status: "enabled" } })
  const refused = async () => {
    expect(uploadAccess(state())).toBe("off")
    await session.attach(1, [notes], () => {})
    expect(state()).toMatchObject({ notice: "Uploads are off. Update or reload blabbrr.", uploads: new Map() })
    session.dismissNotice()
  }
  await refused()
  await emit("upload-destinations", readable)
  expect(uploadAccess(state())).toBe("ready")
  await emit("upload-destinations", unreadable)
  await refused()
  await emit("snapshot", { networks: [network], buffers: [room], head: 8, preferences: defaultPreferences })
  await refused()
  await emit("upload-destinations", readable)
  expect(uploadAccess(state())).toBe("ready")
  await emit("message", line)
  expect(state().buffers[0]).toMatchObject({ newest: 9 })
  await settle()
  expect(requests).toEqual([])
  expect(warnings).not.toHaveBeenCalled()
  await emit("upload-destinations", readable)
  await deliver("upload-destinations", "{")
  await refused()
  expect(requests).toEqual([])
})

const enabled = { status: "enabled", limit: 256, readBase: "chat" }
const bucket = { ...photos, service: "s3", uploadBase: "https://s3.test/", bucket: "travel", region: "auto" }

it.each([
  ["a saved key in an unknown state", "Built-in hosting", enabled, { ...photos, credential: "vaulted" }],
  ["no saved key state", "Built-in hosting", enabled, { ...photos, credential: undefined }],
  ["an unknown upload service", "Built-in hosting", enabled, { ...photos, service: "tape" }],
  ["an unknown upload service without a saved key", "Built-in hosting", enabled, { ...photos, service: "tape", credential: "none" }],
  ["a Gofile address it does not know", "Built-in hosting", enabled, { ...photos, service: "gofile", credential: "none" }],
  ["an unknown bucket address style", "Built-in hosting", enabled, { ...bucket, addressing: "accelerate" }],
  ["an unknown status", "Photos", { status: "metered", limit: 256, readBase: "chat" }, photos],
  ["an unknown public address", "Photos", { ...enabled, readBase: "proxy" }, photos],
])("asks where to upload when the other destination has %s", async (_, only, localHosting, destination) => {
  const { session, state, requests, emit } = await started({
    account: { localHosting },
    snapshot: { uploads: { services: ["chibisafe", "gofile", "s3", "tape"], destinations: [destination], default: "" } },
  })
  const waiting = session.attach(1, [notes], () => {})
  await emit("preferences", defaultPreferences)
  expect(state().uploads.get(1)).toMatchObject({ prompt: { kind: "route", choices: [{ name: only }] } })
  expect(requests).toEqual([])
  session.stop()
  await waiting
})

it("stops a waiting upload when the destination list becomes unreadable", async () => {
  const { session, state, emit, requests } = await started({
    account: { localHosting: { status: "enabled", limit: 256, readBase: "chat" } },
    snapshot: { uploads: readable },
  })
  const waiting = session.attach(1, [notes], () => {})
  await emit("preferences", defaultPreferences)
  expect(state().uploads.get(1)).toMatchObject({ prompt: { kind: "route" } })
  await emit("upload-destinations", unreadable)
  await waiting
  expect(state()).toMatchObject({ uploads: new Map(), notice: "Upload settings changed. Uploads were stopped." })
  expect(requests).toEqual([])
})

it("leaves out a conversation of an unknown kind without an error or a notification", async () => {
  const thread = { ...room, id: 3, name: "a thread", kind: "thread", unread: 4, mentions: 2 }
  const { session, state, emit, pages, warnings } = await started({ snapshot: { buffers: [room, thread, { ...room, id: 2, name: "#help" }] } })
  const before = state()
  expect(before.buffers.map(({ id }) => id)).toEqual([1, 2])
  await emit("buffer", { ...thread, newest: 9 })
  await emit("message", { ...line, buffer: 3, highlight: true })
  session.queueNotification(3, 9)
  session.open(3)
  session.jump(3, 9)
  expect(session.followNotification()).toBe(false)
  expect(state()).toMatchObject({ buffers: before.buffers, active: before.active, notice: null })
  expect(state().timelines.has(3)).toBe(false)
  expect(pages.filter(path => path.startsWith("/api/buffers/3/"))).toEqual([])
  await emit("message", { ...line, id: 10 })
  expect(state().buffers[0]).toMatchObject({ id: 1, newest: 10 })
  expect(warnings).not.toHaveBeenCalled()
})

it("closes the open conversation when its kind becomes unknown", async () => {
  const { session, state, emit, warnings } = await started()
  session.open(2)
  await emit("message", { ...line, buffer: 2 })
  await emit("buffer", { ...room, id: 2, name: "#help", kind: "thread", newest: 9 })
  expect(state()).toMatchObject({ active: 1, buffers: [{ id: 1 }], notice: null })
  expect(state().timelines.has(2)).toBe(false)
  await emit("message", { ...line, id: 10, buffer: 2, highlight: true })
  session.queueNotification(2, 10)
  expect(session.followNotification()).toBe(false)
  expect(state().buffers).toHaveLength(1)
  expect(warnings).not.toHaveBeenCalled()
})


it("sends nothing to a conversation whose kind became unknown", async () => {
  const { session, state, emit, requests, pages } = await started()
  session.open(2)
  await emit("buffer", { ...room, id: 2, name: "#help", kind: "thread" })
  pages.length = 0
  expect(session.send(2, { text: "late line", quote: "auto" })).toBe(false)
  expect(await session.command(2, "/topic late")).toBe(false)
  await session.attach(2, [notes], () => {})
  session.mute({ buffer: 2 }, true)
  session.pause(2, 60)
  session.markUnread(2, 1)
  session.choosePreviews(2, "on")
  await expect(session.deleteConversation(2)).rejects.toThrow("no longer available")
  await expect(session.moderate(2, { kind: "op", nick: "zeph" })).rejects.toThrow("no longer available")
  await expect(session.setRelay(2, "zeph", true)).rejects.toThrow("no longer available")
  expect(state().timelines.has(2)).toBe(false)
  expect([...requests, ...pages]).toEqual([])
})

it.each([
  { kind: "thread", sent: 1 },
  { kind: "channel", sent: 2 },
])("sends a waiting message $sent time(s) when the room comes back as a $kind", async ({ kind, sent }) => {
  const { session, state, dropLink, emit, requests, settle } = await started({
    answer: (method, path) => method === "POST" && path.endsWith("/messages") ? { status: 503, payload: {} } : undefined,
  })
  session.send(2, { text: "hold on", quote: "auto" })
  await settle()
  expect(state().timelines.get(2)?.pending[0]?.status).toBe("waiting")
  dropLink()
  await settle()
  await emit("snapshot", { networks: [network], buffers: [room, { ...room, id: 2, name: "#help", kind }], head: 8, preferences: defaultPreferences })
  expect(requests).toHaveLength(sent)
  session.stop()
})

it("closes the question about leaving a conversation whose kind became unknown", async () => {
  const { session, state, emit, requests, settle } = await started({
    answer: (method, path) => method === "POST" && path.endsWith("/messages")
      ? { status: 409, payload: { code: "autobrr_revoke", network: "Simnet", revision: "A".repeat(32) } } : undefined,
  })
  const leaving = session.command(2, "/part")
  await settle()
  expect(state().autobrr).toMatchObject({ kind: "leave" })
  await emit("buffer", { ...room, id: 2, name: "#help", kind: "thread" })
  expect(state().autobrr).toBeNull()
  session.answerAutobrr(true)
  expect(await leaving).toBe(false)
  expect(requests).toHaveLength(1)
})

it.each([
  ["preview choice", { previews: "private" }],
  ["kind", { kind: "thread" }],
])("drops a queued preview choice when the first answer has an unknown %s", async (_, unknown) => {
  const first = Promise.withResolvers<Reply>()
  const { session, state, requests, settle } = await started({
    answer: (method, path) => method === "PUT" && path.endsWith("/previews") ? first.promise : undefined,
  })
  session.choosePreviews(1, "off")
  session.choosePreviews(1, undefined)
  first.resolve({ status: 200, payload: { ...room, previews: "off", ...unknown } })
  await settle()
  expect(requests).toHaveLength(1)
  expect(state().pendingPreviews.size).toBe(0)
  expect(state().buffers.find(entry => entry.id === 1)?.previews).toBe("kind" in unknown ? undefined : "unknown")
})

it("keeps a newer preview choice from the stream over an older answer it cannot read", async () => {
  const first = Promise.withResolvers<Reply>()
  const { session, state, emit, requests, settle } = await started({
    answer: (method, path) => method === "PUT" && path.endsWith("/previews") ? first.promise : undefined,
  })
  session.choosePreviews(1, "off")
  await emit("buffer", { ...room, previews: "on" })
  first.resolve({ status: 200, payload: { ...room, previews: "private" } })
  await settle()
  expect(requests).toHaveLength(1)
  expect(state().buffers.find(entry => entry.id === 1)?.previews).toBe("on")
})

it("drops a queued preview choice when the answer to a mute has one it cannot read", async () => {
  const first = Promise.withResolvers<Reply>()
  const { session, state, requests, settle } = await started({
    answer: (method, path) => method !== "PUT" ? undefined : path.endsWith("/previews") ? first.promise
      : { status: 200, payload: { ...room, muted: true, previews: "private" } },
  })
  session.choosePreviews(1, "off")
  session.choosePreviews(1, undefined)
  session.mute({ buffer: 1 }, true)
  await settle()
  first.resolve({ status: 200, payload: { ...room, previews: "off" } })
  await settle()
  expect(requests.map(request => request.path)).toEqual(["/api/buffers/1/previews", "/api/buffers/1/muted"])
  expect(state().buffers.find(entry => entry.id === 1)?.previews).toBe("unknown")
})

it.each(["mute", "pause"] as const)("reads what an answer to %s says about a room before the stream returns", async change => {
  const ask = (session: Awaited<ReturnType<typeof started>>["session"]) => change === "mute" ? session.mute({ buffer: 2 }, true) : session.pause(2, 60)
  let payload: object = { ...room, id: 2, name: "#help", previews: "private" }
  const { session, state, dropLink, emit, requests, settle } = await started({
    answer: (method, path) => method === "PUT" && path.endsWith("/muted") ? { status: 200, payload } : undefined,
  })
  const help = () => state().buffers.find(entry => entry.id === 2)
  dropLink()
  await settle()
  ask(session)
  await settle()
  expect(help()?.previews).toBe("unknown")
  session.choosePreviews(2, "on")
  expect(requests).toHaveLength(1)
  payload = { ...payload, kind: "thread" }
  ask(session)
  await emit("buffer", { ...room, id: 2, name: "#help" })
  expect(help()?.previews).toBeUndefined()
  ask(session)
  await settle()
  expect(help()).toBeUndefined()
  await expect(session.deleteConversation(2)).rejects.toThrow("no longer available")
  expect(requests).toHaveLength(3)
  session.stop()
})

it("never writes a preview choice over one it cannot read", async () => {
  const held = Promise.withResolvers<Reply>()
  const secret = { ...room, previews: "private" }
  const { session, state, emit, settle, requests } = await started({
    answer: (method, path) => method === "PUT" && path.endsWith("/previews") ? held.promise : undefined,
  })
  const plain = () => state().buffers[0]?.previews
  session.choosePreviews(1, "off")
  await emit("buffer", secret)
  expect(plain()).toBe("unknown")
  held.resolve({ status: 200, payload: secret })
  await settle()
  expect(state()).toMatchObject({ notice: null, pendingPreviews: new Map() })
  for (const choice of ["on", "off", undefined] as const) session.choosePreviews(1, choice)
  expect(plain()).toBe("unknown")
  expect(requests.map(({ body }) => body)).toEqual([{ previews: "off" }])
})

it("keeps previews off when the answer to a preview choice is one it cannot read", async () => {
  const { session, state, settle } = await started({
    answer: (method, path) => method === "PUT" && path.endsWith("/previews") ? { status: 200, payload: { ...room, previews: "private" } } : undefined,
  })
  session.choosePreviews(1, "on")
  await settle()
  expect(state()).toMatchObject({ pendingPreviews: new Map(), buffers: [{ previews: "unknown" }, {}] })
})

it("shows a network in an unknown phase as waiting, with the server’s detail", async () => {
  const { state } = await started({ snapshot: { networks: [{ ...network, phase: "paused", detail: "Paused until noon" }, { ...network, id: 2 }] } })
  expect(state().networks).toMatchObject([{ id: 1, phase: "waiting", detail: "Paused until noon" }, { id: 2, phase: "ready" }])
})

it("saves one setting without sending the value it could not read in another", async () => {
  const saved = { ...defaultPreferences, statusMessages: "digest", imageMode: "vector" }
  const { session, state, requests, settle } = await started({
    snapshot: { preferences: saved },
    answer: (method) => method === "PATCH" ? { status: 200, payload: { ...saved, linkPreviews: false } } : undefined,
  })
  session.changePreferences({ linkPreviews: false })
  await settle()
  expect(requests).toEqual([{ method: "PATCH", path: "/api/preferences", body: { linkPreviews: false } }])
  expect(state()).toMatchObject({ notice: null, preferences: { linkPreviews: false, statusMessages: defaultPreferences.statusMessages } })
})

it("says a file was not uploaded when the upload grant needs a newer client", async () => {
  const { session, state, requests } = await started({
    snapshot: { uploads: readable },
    answer: (_, path) => path.endsWith("/grant") ? { status: 200, payload: { ...photos, service: "tape", reel: 4 } } : undefined,
  })
  await session.attach(1, [notes], () => {})
  expect(requests.map(({ path }) => path)).toEqual(["/api/upload-destinations/p/grant"])
  expect(state()).toMatchObject({ uploads: new Map(), notice: "notes.txt was not uploaded. Update or reload blabbrr to use this destination." })
})
