import assert from "node:assert/strict"
import { once } from "node:events"
import { connect } from "node:net"
import { createInterface } from "node:readline"
import { Readable } from "node:stream"
import { setTimeout as sleep } from "node:timers/promises"

import { documentStore } from "@/core/appearance"
import { createSession } from "@/core/session"
import { messagesOf } from "@/core/timeline"
import { createApi, openStream } from "@/core/transport"
import { fetchEventSource } from "@/native"

import compat from "../internal/compat/compat.json"

const build = { version: process.env.BLABBRR__VERSION, minimumServerVersion: compat.minimumServerVersion }
const account = { username: "silt", password: "correct horse battery" }
const channel = "#script"
const annex = "#annex"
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
  const holders = new Map()
  const appearance = documentStore({})
  const record = (name, value) => {
    note(name, value)
    if (/ \/api\/auth\/(setup|login|me) 20[01]$/.test(name)) holders.set(name, value.userId)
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
  const start = (looks = appearance) => {
    const api = watched(createApi({ root, fetch: wire.fetch }), { online: wire.online, failures: unreadable, calls })
    const session = createSession({
      api, build, appearance: looks,
      uploadDevice: { site: root + "/", approval: () => false },
      shownAppearance: (choices) => ({ theme: "meridian", ...choices }),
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

    session.chooseAppearance({ font: "inter" })
    session.stop()
    ;({ api, session } = start())
    await live()
    assert.deepEqual(state().appearance.choices, { font: "inter" }, "The restored session lost its local appearance")
    assert.equal(state().appearance.offer, null, "The restored session offered its own appearance")
    assert.equal(holders.size, 3, "Setup, sign-in and restore did not all answer: " + [...holders.keys()].join(", "))
    const ids = new Set(holders.values())
    assert.equal(ids.size, 1, "Setup, sign-in and restore named different users")
    assert.equal(typeof [...ids][0], state().support["user-identity"] ? "string" : "undefined", "The user ID does not match the feature list")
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

    if (state().support["mention-controls"]) {
      const everyMention = async () => (await api.search("is:mention", null, null)).hits.map((hit) => hit.text)
      const server = () => state().buffers.find((buffer) => buffer.kind === "server")
      assert((await everyMention()).includes("only for you"), "Mentions did not find the private message")
      session.excludeMentions(conversation().id, true)
      await until(() => conversation().mentionsExcluded, "a private conversation to leave Mentions")
      assert(!(await everyMention()).includes("only for you"), "Mentions still finds the private message")
      peer.say("nothing urgent", "silt")
      await until(() => conversation().unread === 1, "an ordinary unread message")
      assert.equal(conversation().mentions, 0, "A conversation outside Mentions counted a mention")
      await api.muteBuffer(conversation().id, true)
      await until(() => conversation().muted, "a mute that another device chose")
      assert(conversation().mentionsExcluded, "Muting the conversation put it back in Mentions")
      await api.muteBuffer(conversation().id, false)
      await api.excludeMentions(conversation().id, false)
      await until(() => !conversation().mentionsExcluded && conversation().mentions === 1, "the mention to return")
      await api.markRead(conversation().id, conversation().newest, conversation().readVersion ?? 0)
      await until(() => conversation().unread === 0, "the returned mention to be read")
      assert.equal(server().mentionsExcluded, true, "Mentions included network notices from the start")
      session.excludeMentions(server().id, false)
      await until(() => !server().mentionsExcluded, "network notices in Mentions")
      assert.equal(alerts.length, 2, "A message outside Mentions sent an alert")
    }

    for (const pinned of [room, conversation]) {
      session.orderBuffer(pinned().id, true)
      await until(() => pinned().pinned, "a pinned conversation")
    }
    const pinsSwapped = () => conversation().place > room().place
    if (state().support["conversation-order"]) {
      assert(!pinsSwapped(), "The newest pin did not go first")
      const past = { from: "pinned", to: "pinned", view: "mixed", after: room().id }
      session.moveConversation(conversation().id, past)
      await until(pinsSwapped, "a private chat to move below a channel")
      await api.moveConversation(conversation().id, { from: "pinned", to: "pinned", view: "mixed", visible: [room().id, conversation().id], before: room().id })
      await until(() => !pinsSwapped(), "a move that another device made")
      await api.moveConversation(conversation().id, { from: "pinned", to: "pinned", view: "mixed", edge: "end" })
      await until(pinsSwapped, "a move to the end")
      await until(() => answers["event conversations-ordered"] && answers["event buffers-ordered"], "the orders for newer and older clients")
      session.stop()
      ;({ api, session } = start())
      await live()
      assert(pinsSwapped(), "The order was lost on the way back")
      session.open(room().id)
      await line("line " + chatter, "the newest page after the move")
      await members()
    }
    for (const pinned of [room, conversation]) {
      session.orderBuffer(pinned().id, false)
      await until(() => !pinned().pinned, "an unpinned conversation")
    }

    if (state().support["conversation-pins"]) {
      const pins = () => state().buffers.filter((buffer) => buffer.pinned && !buffer.closed).sort((left, right) => left.place - right.place).map((buffer) => buffer.name)
      const shows = (wanted, step) => until(() => pins().join() === wanted.map((pinned) => pinned().name).join(), step)
      await shows([], "no pins")
      await api.pinConversation(conversation().id, { from: "direct", to: "pinned", view: "mixed", visible: [], edge: "end" })
      await shows([conversation], "a pin placed in an empty view")
      await api.pinConversation(room().id, { from: "channels", to: "pinned", view: "mixed", after: conversation().id })
      await shows([conversation, room], "a pin placed below another")
      session.orderBuffer(conversation().id, false)
      await shows([room], "an unpinned private chat")
      session.orderBuffer(conversation().id, true)
      await shows([conversation, room], "a private chat to return to its place among the pins")
      session.stop()
      ;({ api, session } = start())
      await live()
      await shows([conversation, room], "the remembered pins after a reconnect")
      session.open(room().id)
      await line("line " + chatter, "the newest page after the pins")
      await members()
      await api.pinConversation(conversation().id, { from: "pinned", to: "direct", view: "direct", edge: "start" })
      await api.pinConversation(room().id, { from: "pinned", to: "channels", restore: true })
      await shows([], "the unpinned conversations of another device")
    }

    if (state().support["conversation-order"]) {
      const listed = (kind) => state().buffers.filter((buffer) => buffer.kind === kind && !buffer.closed && !buffer.pinned)
        .sort((left, right) => left.place - right.place).map((buffer) => buffer.name)
      const swapped = async (kind, move) => {
        const before = listed(kind)
        const [first, last] = before.map((name) => state().buffers.find((buffer) => buffer.name === name))
        await move(last.id, first)
        await until(() => listed(kind).join() === before.toReversed().join(), "a move inside the list of kind " + kind)
      }
      const ordinary = { channel: { from: "channels", to: "channels", view: "network", network: room().network }, query: { from: "direct", to: "direct", view: "direct" } }
      for (const [text, kind] of [["/join " + annex, "channel"], ["/query ash", "query"]]) {
        await session.command(room().id, text)
        await until(() => listed(kind).length === 2, "a second conversation after " + text)
      }
      for (const [kind, list] of Object.entries(ordinary)) {
        await swapped(kind, (id, first) => session.moveConversation(id, { ...list, before: first.id }))
        await swapped(kind, (id, first) => api.moveConversation(id, { ...list, visible: [first.id, id], before: first.id }))
      }
      if (state().support["conversation-reset"]) {
        const sorted = { channel: [annex, channel], query: ["ash", "zeph"] }
        for (const [kind, reset] of [["channel", () => session.resetConversations(room().network)], ["query", () => api.resetConversations(null)]]) {
          const [other] = Object.keys(ordinary).filter((name) => name !== kind)
          for (const list of [kind, other]) {
            if (listed(list).join() === sorted[list].join()) await swapped(list, (id, first) => session.moveConversation(id, { ...ordinary[list], before: first.id }))
          }
          const kept = listed(other)
          await reset()
          await until(() => listed(kind).join() === sorted[kind].join(), "the automatic order of kind " + kind)
          assert.deepEqual(listed(other), kept, "A reset changed the other list")
        }
      }
      const orders = Object.keys(ordinary).map(listed)
      await settled()
      session.stop()
      ;({ api, session } = start())
      await live()
      assert.deepEqual(Object.keys(ordinary).map(listed), orders, "The order was lost on the way back")
      session.open(room().id)
      await line("line " + chatter, "the newest page after the moves")
      await members()
    }

    if (state().support["conversation-close"]) {
      const chat = (name) => state().buffers.find((buffer) => buffer.kind === "query" && buffer.name === name)
      const results = () => state().closing.result
      const readAll = async (name) => {
        await until(() => chat(name).unread, "an unread line in " + name)
        await api.markRead(chat(name).id, chat(name).newest, chat(name).readVersion ?? 0)
        await until(() => chat(name).unread === 0, name + " to be read")
      }
      session.manageChats()
      session.chooseChats([chat("ash").id, chat("zeph").id], true)
      peer.say("one more thing", "silt")
      await until(() => chat("zeph").unread === 1, "a line that arrives before the confirmation")
      await session.closeChats([])
      assert.deepEqual(results(), { closed: 1, left: new Map([[chat("zeph").id, "skipped"]]) }, "Closing did not skip exactly the chat with a new line")
      await until(() => chat("ash").closed, "the event of a closed chat")
      assert(!chat("zeph").closed && chat("zeph").unread === 1, "Closing changed the chat that it skipped")

      await readAll("zeph")
      const version = ({ id, newest, historyVersion = 0, readUpTo, readVersion = 0, unread, mentions, pinned = false, stateVersion = 0 }) =>
        ({ id, newest, historyVersion, readUpTo, readVersion, unread, mentions, pinned, stateVersion })
      const stale = version(chat("zeph"))
      for (const pinned of [true, false]) {
        session.orderBuffer(chat("zeph").id, pinned)
        await until(() => !!chat("zeph").pinned === pinned, "a pin before closing")
      }
      assert.deepEqual(await api.closeChats([stale]), [{ id: stale.id, outcome: "changed" }], "The server closed a chat that was pinned and unpinned")
      await until(() => chat("zeph").stateVersion > (stale.stateVersion ?? 0), "the new state after a pin")
      assert.deepEqual(await api.closeChats([version(chat("zeph"))]), [{ id: stale.id, outcome: "closed" }], "Another device could not close the chat")
      await until(() => chat("zeph").closed, "a chat that another device closed")
      peer.say("one last thing", "silt")
      await until(() => !chat("zeph").closed, "a new line to bring the chat back")
      await readAll("zeph")

      const drafted = chat("zeph").id
      for (const accepted of [[], [drafted]]) {
        session.manageChats()
        session.chooseChats([drafted], true)
        await session.closeChats([drafted], accepted)
        assert.deepEqual(results(), { closed: accepted.length, left: new Map(accepted.length ? [] : [[drafted, "skipped"]]) }, "Closing did not follow the confirmed drafts")
      }
      await until(() => chat("zeph").closed, "a chat with a confirmed draft to close")
      peer.say("and one more", "silt")
      await until(() => !chat("zeph").closed, "a second line to bring the chat back")
      await readAll("zeph")
      session.stop()
      ;({ api, session } = start())
      await live()
      if (chat("zeph").newestAt !== undefined) {
        const { messages } = await api.page(chat("zeph").id, { latest: true }, 10)
        assert.equal(chat("zeph").newestAt, messages.at(-1).ts, "The activity time is not that of the newest line")
      }
      session.open(room().id)
      await line("line " + chatter, "the newest page after closing chats")
      await members()
    }

    const emoticons = !state().preferences.emoticons
    session.changePreferences({ emoticons })
    await until(() => state().savedPreferences.emoticons === emoticons, "the saved preference")
    assert.equal(state().preferencesProblem, null)
    await api.changePreferences({ emoticons: !emoticons })
    await until(() => state().savedPreferences.emoticons === !emoticons, "a preference that another device changed")
    if (state().support.activity) {
      session.noteActivity("active")
      await until(() => answers["PUT /api/activity 204"], "the server to hear about activity")
      session.changePreferences({ alertTiming: "always" })
      await until(() => state().savedPreferences.alertTiming === "always", "the saved alert timing")
    }

    if (state().support.margin) {
      session.changePreferences({ statusMessages: "margin" })
      await until(() => state().savedPreferences.statusMessages === "margin", "the saved margin")
      await api.changePreferences({ statusMessages: "grouped" })
      await until(() => state().savedPreferences.statusMessages === "grouped", "the events back in the chat")
    }

    if (state().support["shared-appearance"]) {
      const [userId] = ids
      const shared = () => state().savedPreferences.appearance
      const other = { theme: "nord", variations: { "a-later-theme": "a-later-accent" } }
      const sharedBy = async (choices, holder = userId, write = "shareAppearance") => (await wire.unrecorded(root + "/api/preferences", {
        method: "PATCH", headers: { "Content-Type": "application/json", "X-Requested-With": "blabbrr-script" }, body: JSON.stringify({ [write]: { userId: holder, choices } }), signal: AbortSignal.timeout(stepLimitMs),
      })).status
      await until(() => state().appearance.sharing === "ready", "the choice to share an appearance")
      assert.equal(shared(), undefined, "The server had an appearance before anyone shared one")
      assert.equal(await sharedBy(other, "someone-else"), 403, "The server took an appearance for another user")
      session.chooseAppearance({ variations: { "a-later-theme": "a-later-accent" } })
      let choices = { font: "inter", variations: { "a-later-theme": "a-later-accent" } }
      session.shareAppearance()
      await until(() => state().appearance.sharing === "saved", "the shared appearance")
      assert.deepEqual(shared(), choices)
      assert.equal(await sharedBy(other), 409, "A second device replaced the shared appearance")
      assert.deepEqual((await api.preferences()).appearance, choices)
      await api.changePreferences({ emoticons })
      await until(() => state().savedPreferences.emoticons === emoticons, "a preference saved without the appearance")
      assert.deepEqual(shared(), choices, "An older request dropped the shared appearance")
      await api.changePreferences({ emoticons: !emoticons })
      await until(() => state().savedPreferences.emoticons === !emoticons, "the preference to return")
      await settled()
      session.stop()
      ;({ api, session } = start(documentStore({})))
      await live()
      await until(() => state().appearance.sharing === "shared", "the shared appearance on a new device")
      assert.deepEqual(state().appearance.choices, choices, "A new device did not follow the shared appearance")
      session.scopeAppearance("theme", "device")
      session.chooseAppearance({ theme: "dracula" })
      assert.deepEqual(state().appearance.choices, { ...choices, theme: "dracula" })
      assert.deepEqual((await api.preferences()).appearance, choices, "A local choice changed the shared appearance")
      if (state().support["shared-appearance-edits"]) {
        const revision = () => state().savedPreferences.revision
        const before = revision()
        session.chooseAppearance({ size: "large", variations: { nord: "frost" } })
        await until(() => state().appearance.sharing === "shared" && revision() > before, "the edited appearance")
        const edited = { ...choices, size: "large", variations: { ...choices.variations, nord: "frost" } }
        assert.deepEqual(shared(), edited, "An edit of two settings changed the rest of the shared appearance")
        assert.deepEqual(state().appearance.choices, { ...edited, theme: "dracula" })
        assert.equal(await sharedBy({ font: "theme" }, "someone-else", "changeAppearance"), 403, "The server took an edit for another user")
        await api.changeAppearance(userId, { font: "fira-code" })
        await until(() => shared().font === "fira-code", "an edit that another device made")
        assert.deepEqual(state().appearance.choices, { ...edited, font: "fira-code", theme: "dracula" })
        await api.changePreferences({ emoticons })
        await until(() => state().savedPreferences.emoticons === emoticons, "a preference saved without the edited appearance")
        assert.deepEqual(shared(), { ...edited, font: "fira-code" }, "An older request dropped an edit of the shared appearance")
        await api.changePreferences({ emoticons: !emoticons })
        await until(() => state().savedPreferences.emoticons === !emoticons, "the preference to return again")
        session.scopeAppearance("theme", "shared")
        assert.deepEqual(state().appearance.choices, { ...edited, font: "fira-code" })
        choices = { ...edited, font: "fira-code" }
      }
      await settled()
      session.stop()
      ;({ api, session } = start())
      await live()
      assert.deepEqual(state().appearance.choices, choices, "The first device lost the shared appearance")
      session.open(room().id)
      await line("line " + chatter, "the newest page after sharing")
      await members()
    }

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
