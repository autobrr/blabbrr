import assert from "node:assert/strict"
import { once } from "node:events"
import { connect } from "node:net"
import { createInterface } from "node:readline"
import { Readable } from "node:stream"
import { setTimeout as sleep } from "node:timers/promises"

import { createSession } from "@/core/session"
import { messagesOf } from "@/core/timeline"
import { createApi, openStream } from "@/core/transport"
import { fetchEventSource } from "@/native"

import compat from "../internal/compat/compat.json"

const build = { version: process.env.BLABBRR__VERSION, minimumServerVersion: compat.minimumServerVersion }
const account = { username: "silt", password: "correct horse battery" }
const channel = "#script"
const chatter = 130
const stepLimitMs = 15_000

async function until(test, step) {
  const deadline = Date.now() + stepLimitMs
  for (;;) {
    const value = await test()
    if (value) return value
    assert(Date.now() < deadline, "Gave up waiting for " + step)
    await sleep(20)
  }
}

function kindOf(value) {
  if (value === null) return "null"
  return Array.isArray(value) ? "array" : typeof value
}

function variantOf(value) {
  if (typeof value.kind !== "string") return ""
  return "<" + [value.kind, value.self && "self", value.reply && "reply"].filter(Boolean).join(" ") + ">"
}

function recorder() {
  const answers = {}
  const objects = {}
  const note = (fields, path, kind) => {
    const kinds = fields[path] ??= []
    if (!kinds.includes(kind)) kinds.push(kind)
  }
  const add = (name, value, path) => {
    const kind = kindOf(value)
    note(answers[name] ??= {}, path, kind)
    if (kind === "array") for (const entry of value) add(name, entry, path + "[]")
    if (kind !== "object") return
    addFields(name, value, path)
    const variant = variantOf(value)
    if (!variant) return
    note(answers[name], path + variant, kind)
    addFields(name, value, path + variant)
  }
  const addFields = (name, value, path) => {
    const fields = answers[name]
    const keys = Object.keys(value).map((key) => /^\d+$/.test(key) ? "*" : key)
    const known = (objects[name] ??= {})[path]
    for (const key of known ?? []) if (!keys.includes(key)) note(fields, path + "." + key, "missing")
    for (const key of keys) if (known && !known.has(key)) note(fields, path + "." + key, "missing")
    objects[name][path] = new Set([...known ?? [], ...keys])
    for (const [index, entry] of Object.values(value).entries()) add(name, entry, path + "." + keys[index])
  }
  return { answers, record: (name, value) => add(name, value, "") }
}

function watched(api, { online, failures, calls }) {
  return Object.fromEntries(Object.entries(api).map(([name, method]) => [name, (...args) => {
    const connected = online()
    const result = method(...args)
    if (result instanceof Promise) {
      const call = result.catch((error) => {
        const cut = error.failure === "offline" && !(connected && online())
        if (error.failure && !cut && !(name === "me" && error.failure === "unauthorized")) failures.push(name + ": " + error.message)
      }).finally(() => calls.delete(call))
      calls.set(call, name)
    }
    return result
  }]))
}

async function readEvents(body, record) {
  let type = "message"
  let text = ""
  for await (const line of createInterface({ input: Readable.fromWeb(body) })) {
    if (line.startsWith("event:")) type = line.slice(6).trim()
    else if (line.startsWith("data:")) text += line.slice(5)
    else if (line === "") {
      if (text) record("event " + type, JSON.parse(text))
      type = "message"
      text = ""
    }
  }
}

function network(record, failures) {
  const jar = new Map()
  const streams = []
  let connected = true
  let leaving = false
  const request = async (url, init = {}) => {
    const headers = new Headers(init.headers)
    headers.set("Blabbrr-Client", "rune/" + build.version)
    if (jar.size) headers.set("Cookie", [...jar].map((pair) => pair.join("=")).join("; "))
    const response = await fetch(url, { ...init, headers })
    for (const cookie of response.headers.getSetCookie()) {
      const [, name, value] = /^([^=]+)=([^;]*)/.exec(cookie)
      if (value) jar.set(name, value)
      else jar.delete(name)
    }
    return response
  }
  const recorded = async (input, init = {}) => {
    if (!connected) throw new TypeError("The script is offline")
    const url = new URL(input)
    const response = await request(url, init)
    const query = [...url.searchParams.keys()].sort().join("&")
    const name = (init.method ?? "GET") + " " + url.pathname.replace(/\/\d+(?=\/|$)/g, "/*") + (query && "?" + query) + " " + response.status
    if (response.headers.get("Content-Type")?.startsWith("text/event-stream")) {
      streams.push(url.search)
      const [body, copy] = response.body.tee()
      readEvents(copy, record).catch((error) => { if (error.name !== "AbortError") failures.push(error.message) })
      return new Response(body, response)
    }
    const text = await response.text()
    if (leaving && !url.pathname.startsWith("/api/auth/")) return new Response(text || null, response)
    let value = null
    try {
      if (text) value = JSON.parse(text)
    } catch {
      failures.push("The answer of " + name + " is not JSON")
    }
    record(name, value)
    return new Response(text || null, response)
  }
  return { streams, online: () => connected, connect: (online) => { connected = online }, leave: () => { leaving = true }, fetch: recorded, unrecorded: request }
}

async function neighbour(nick, address) {
  const [host, port] = address.split(":")
  const socket = connect(Number(port), host)
  await once(socket, "connect")
  const send = (line) => socket.write(line + "\r\n")
  const heard = []
  createInterface({ input: socket }).on("line", (line) => {
    heard.push(line)
    if (line.startsWith("PING")) send(line.replace("PING", "PONG"))
  })
  const answered = (code) => until(() => heard.some((line) => line.split(" ")[1] === code), "the simulator to answer " + nick + " with " + code)
  send("NICK " + nick)
  send("USER " + nick + " 0 * :" + nick)
  await answered("001")
  send("JOIN " + channel)
  await answered("366")
  return { say: (text, target = channel) => send("PRIVMSG " + target + " :" + text), close: () => socket.destroy() }
}

export async function play({ root, irc, version }) {
  const { answers, record: note } = recorder()
  const heard = new Set()
  const record = (name, value) => {
    note(name, value)
    if (name === "event message") heard.add(value.text)
  }
  const unreadable = []
  const calls = new Map()
  const wire = network(record, unreadable)
  const warn = console.warn
  console.warn = (...parts) => unreadable.push(parts.join(" "))
  const refused = () => Object.keys(answers).filter((name) => / [45]\d\d$/.test(name) && name !== "GET /api/auth/me 401")
  const alerts = []
  let wake
  const platform = {
    open: fetchEventSource(root, wire.fetch),
    visible: () => true,
    onShow: () => () => {},
    onNetworkChange: (listener) => { wake = listener; return () => {} },
  }
  const start = () => {
    const api = watched(createApi({ root, fetch: wire.fetch }), { online: wire.online, failures: unreadable, calls })
    const session = createSession({
      api, build,
      uploadDevice: { site: root + "/", approval: () => false },
      openStream: (handlers) => openStream({ ...handlers, onNotification: (alert) => alerts.push(alert) }, platform),
    })
    session.start()
    return { api, session }
  }
  let { api, session } = start()
  let peer
  const state = () => session.getState()
  const live = () => until(() => {
    assert.equal(state().outdated, null, "The client and the server turned each other away: " + JSON.stringify(state().outdated))
    return state().auth === "open" && state().link === "live" && state().synced
  }, "the first snapshot")
  const room = () => state().buffers.find((buffer) => buffer.name === channel)
  const lines = () => {
    const timeline = room() && state().timelines.get(room().id)
    return timeline?.status === "ready" ? messagesOf(timeline) : []
  }
  const settled = async () => {
    try {
      await until(() => !calls.size, "the answers of the server")
    } catch (error) {
      error.message += ": " + [...calls.values()].join(", ")
      throw error
    }
  }
  const oldMessages = async () => {
    const login = { address: irc, tls: false, ...account }
    const ended = async (network) => {
      await until(() => ["done", "failed", "unavailable"].includes(state().sojuJobs.get(network)?.state), "the end of the job for old messages")
      const { state: end, added } = state().sojuJobs.get(network)
      assert.equal(end, "done")
      return added
    }
    assert.equal(await session.importSoju(login, ["Lantern"], true), 1)
    const { id } = state().networks.find((entry) => entry.name === "Lantern")
    assert(await ended(id) > 400, "The old messages did not arrive")
    const workshop = await until(() => state().buffers.find((buffer) => buffer.network === id && buffer.name === "#workshop"), "the channel from soju")
    assert.equal(workshop.unread, 0)
    const page = await api.page(workshop.id, { latest: true }, 50)
    assert(page.messages.some((line) => line.audienceUnknown), "The client lost the warning on channel messages from soju text logs")
    const [lantern] = await api.sojuNetworks(login)
    assert.equal(lantern.history, "available")
    await session.bringOldMessages(id)
    assert(await ended(id) > 400, "Asking again changed the count")
    return id
  }
  const leaveSoju = async (network) => {
    const plan = await api.planMove(network)
    assert.deepEqual([plan.name, plan.nick, plan.channels.map((entry) => entry.name)], ["Lantern", "silt", ["#workshop"]])
    await session.startMove({
      network, address: irc.replace("127.0.0.1", "localhost"), tls: false, nick: "silted", username: "", realname: "",
      channels: plan.channels.map(({ name }) => ({ name })), oldMessages: true,
    })
    const move = await until(() => [state().sojuMoves.get(network)].find((entry) => ["moved", "failed"].includes(entry?.state)), "the end of the move off soju")
    assert.deepEqual(move, { network, state: "moved", paused: true, channels: [] })
    await until(() => state().networks.find((entry) => entry.id === network)?.phase === "ready", "the network without soju")
    const workshop = state().buffers.find((buffer) => buffer.network === network && buffer.name === "#workshop")
    session.send(workshop.id, { text: "hello from the other side", quote: "never" })
    await until(() => answers["POST /api/buffers/*/messages 200"] && !state().timelines.get(workshop.id)?.pending.length, "a message after the move")
  }
  const setUpFromSoju = async (before) => {
    const login = { address: irc, tls: false, ...account }
    const [here] = await api.previewSoju(login)
    assert.deepEqual([here.name, here.network, here.direct], ["Lantern", before, true])
    await session.removeNetwork(before)
    const [offer] = await api.previewSoju(login)
    assert.deepEqual([offer.name, offer.network, offer.direct, offer.paused, offer.history], ["Lantern", 0, undefined, true, "available"])
    await session.moveFromSoju(login, [{
      soju: offer.soju, network: 0, address: irc.replace("127.0.0.1", "localhost"), tls: false, nick: "silted", username: "", realname: "",
      channels: offer.channels.map(({ name }) => ({ name })), oldMessages: true,
    }])
    const [network, move] = await until(() => [...state().sojuMoves].find(([, entry]) => ["moved", "failed"].includes(entry.state)), "the end of the move of a new network")
    assert.deepEqual(move, { network, state: "moved", paused: true, channels: [] })
    await until(() => ["done", "failed"].includes(state().sojuJobs.get(network)?.state), "the old messages of a new network")
    assert(state().sojuJobs.get(network).added > 400, "The old messages did not arrive")
  }
  const members = () => until(() => state().roster.state === "ready", "the members of the channel")
  const delivered = (wanted, name) => until(() => {
    const sent = lines().find((message) => message.self && wanted(message))
    return !state().timelines.get(room().id).pending.length && sent
  }, "the server's copy of " + name + " to replace the waiting one")
  const stored = (text) => {
    const signal = AbortSignal.timeout(stepLimitMs)
    const newest = async () => (await (await wire.unrecorded(root + "/api/buffers/" + room().id + "/messages?limit=5", { signal })).json()).messages
    return until(() => newest().then((messages) => messages.some((message) => message.text === text), () => false), "the server to store the line: " + text)
  }
  const line = (text, step) => until(() => lines().find((message) => message.text === text), step)
  const chat = async (text) => {
    await settled()
    peer.say(text)
    await line(text, "a line of a neighbour in the open channel: " + text)
    await until(() => heard.has(text), "the event of a line: " + text)
    await settled()
  }

  try {
    await until(() => state().auth === "setup", "a server without an account")
    await session.setUp({ ...account, lasting: true })
    await live()
    await settled()
    await session.signOut()
    await until(() => state().auth === "locked", "the sign-in form")
    await session.signIn({ ...account, rememberMe: true, lasting: true })
    await live()

    await session.addNetwork({
      preset: "custom", name: "Script", values: { nick: "silt" }, secrets: {}, joinAnnounce: false,
      address: irc, tls: false, channels: [channel],
    })
    await until(() => state().networks[0]?.phase === "ready" && room() && !room().closed, "the channel")
    peer = await neighbour("zeph", irc)
    for (let count = 1; count <= chatter; count++) peer.say("line " + count)
    await stored("line " + chatter)
    session.open(room().id)
    await line("line " + chatter, "the lines of a neighbour")
    await members()
    await chat("still there?")

    session.stop()
    ;({ api, session } = start())
    await live()
    assert.equal((await api.serverVersion())?.version, version, "The server did not report its version")
    session.open(room().id)
    await line("line " + chatter, "the newest page")
    await members()
    assert(!lines().some((message) => message.text === "line 1"), "The first page already holds every line, so paging proves nothing")
    const first = await until(() => {
      if (!state().timelines.get(room().id).hasOlder) return lines().find((message) => message.text === "line 1")
      session.pageOnce(room().id, "older")
    }, "the earlier pages")
    session.follow(room().id, true)

    session.send(room().id, { text: "a needle in the haystack", quote: "never" })
    const sent = await delivered((message) => message.text === "a needle in the haystack", "a sent line")
    session.send(room().id, { text: "an answer", quote: "never", replyTo: { to: first.id, nick: first.nick, snippet: first.text } })
    await delivered((message) => message.reply?.to === first.id, "a reply")
    peer.say("silt: did you find it?")
    await until(() => alerts.length === 1, "the alert for a mention")
    await until(() => room().readUpTo >= sent.id && answers["PUT /api/buffers/*/read 200"], "the read marker")
    peer.say("only for you", "silt")
    const conversation = () => state().buffers.find((buffer) => buffer.kind === "query")
    await until(() => conversation()?.unread, "a private conversation")
    await until(() => alerts.length === 2, "the alert for a private message")
    await api.markRead(conversation().id, conversation().newest, conversation().readVersion ?? 0)
    await until(() => conversation().unread === 0, "a conversation that another device read")

    const { hits } = await api.search("needle", room().id, null)
    assert.deepEqual(hits.map((hit) => hit.id), [sent.id], "Search did not find the sent line")
    if (state().support["search-zone"]) {
      const [ahead, behind] = ["Pacific/Kiritimati", "Pacific/Pago_Pago"]
      const day = new Intl.DateTimeFormat("sv-SE", { timeZone: ahead }).format(sent.ts)
      const foundIn = async (zone) => (await api.search(`needle after:${day} before:${day}`, room().id, null, undefined, zone)).hits.map((hit) => hit.id)
      assert.deepEqual(await foundIn(ahead), [sent.id], "Search did not find the sent line on its day in " + ahead)
      assert.deepEqual(await foundIn(behind), [], "Search ignored the time zone " + behind)
    }

    const emoticons = !state().preferences.emoticons
    session.changePreferences({ emoticons })
    await until(() => state().savedPreferences.emoticons === emoticons, "the saved preference")
    assert.equal(state().preferencesProblem, null)
    await api.changePreferences({ emoticons: !emoticons })
    await until(() => state().savedPreferences.emoticons === !emoticons, "a preference that another device changed")

    await chat("back in a minute")
    wire.connect(false)
    wake()
    await until(() => state().link !== "live", "the connection to drop")
    peer.say("said while you were away")
    await stored("said while you were away")
    session.send(room().id, { text: "written offline", quote: "never" })
    wire.connect(true)
    wake()
    await line("said while you were away", "the missed line")
    await delivered((message) => message.text === "written offline", "a line that waited for the reconnect")
    await live()
    assert.match(wire.streams.at(-1), /[?&]after=\d+/, "The reconnect started over instead of resuming")
    assert.equal(state().savedPreferences.emoticons, !emoticons, "The reconnect lost the saved preference")

    if (state().support["soju-history"]) {
      const network = await oldMessages()
      if (state().support["soju-move"]) await leaveSoju(network)
      if (state().support["soju-setup"]) await setUpFromSoju(network)
    }

    await chat("good night")
    assert.deepEqual(refused(), [], "The server turned a request down")
    assert.deepEqual(unreadable, [], "The client hid a failure")
    wire.leave()
    await session.signOut()
    await until(() => state().auth === "locked", "the sign-in form after the last sign-out")
    await settled()
    return answers
  } catch (error) {
    error.message += [...new Set([...refused().map((name) => "The server answered " + name), ...unreadable])].map((text) => "\n  " + text).join("")
    throw error
  } finally {
    session.stop()
    peer?.close()
    console.warn = warn
  }
}
