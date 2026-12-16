import { spawn } from "node:child_process"
import { once } from "node:events"
import { mkdtempSync, openSync, readFileSync, rmSync } from "node:fs"
import https from "node:https"
import net from "node:net"
import { tmpdir } from "node:os"
import path from "node:path"
import { fileURLToPath } from "node:url"

import { openPage, openSettings, withMessageActions } from "./browser.mjs"
import { makePhone, readVapid, workerOf } from "./push.mjs"

const ergo = process.env.BLABBRR__ERGO
const ergoHome = process.env.BLABBRR__ERGO_HOME
const blabbrr = process.env.BLABBRR__BIN
const trusted = process.env.BLABBRR__ERGO_CERT
if ([ergo, ergoHome, blabbrr, trusted].some((value) => value === undefined || value === "")) {
  console.log("Set BLABBRR__ERGO (the ergo binary), BLABBRR__ERGO_HOME (the folder of its ircd.yaml), BLABBRR__ERGO_CERT (its certificate) and BLABBRR__BIN (the blabbrr binary).")
  process.exit(2)
}

const trustedKey = process.env.BLABBRR__ERGO_KEY ?? path.join(path.dirname(trusted), "key.pem")
const plainPort = Number(process.env.BLABBRR__ERGO_PLAIN ?? 16670)
const tlsPort = Number(process.env.BLABBRR__ERGO_TLS ?? 16671)
const webPort = Number(process.env.BLABBRR__WEB_PORT ?? 7480)
const pushPort = Number(process.env.BLABBRR__PUSH_PORT ?? 16672)
const floodLines = Number(process.env.BLABBRR__FLOOD ?? 30_000)
const account = { nick: "blabbrrtest", password: "correct-horse-battery" }
const origin = `http://127.0.0.1:${webPort}`
const pushOrigin = `https://127.0.0.1:${pushPort}`
const stepLimit = 20_000
const roundLines = 400
const voices = ["mossy", "kestrel", "dandelion", "quartz", "halvard", "pixel_ann", "old_tom", "brr_fan"]
const words =
  "the upload is done and seeding fine but tracker says unregistered again after restart qbittorrent cross seed hardlink reflink category tag ratio freeleech announce irc bouncer history search scroll phone notification works now thanks anyone else seeing this try again later maybe tomorrow æsj blåbær ønsker 你好 ok 👍 lol".split(
    " ",
  )

const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

const topicOf = (buffer) => {
  const bytes = Buffer.alloc(9)
  bytes.write("b")
  bytes.writeBigUInt64BE(BigInt(buffer), 1)
  return bytes.toString("base64url")
}

async function until(test, label, limit = stepLimit, every = 50) {
  const deadline = Date.now() + limit
  for (;;) {
    const value = await test()
    if (value) {
      return value
    }
    if (Date.now() > deadline) {
      throw new Error(`gave up waiting for ${label}`)
    }
    await pause(every)
  }
}

const listens = (port) =>
  new Promise((resolve) => {
    const socket = net.connect({ host: "127.0.0.1", port })
    socket.once("connect", () => {
      socket.destroy()
      resolve(true)
    })
    socket.once("error", () => resolve(false))
  })

const children = []
function start(command, args, options) {
  const child = spawn(command, args, { stdio: "ignore", ...options })
  children.push(child)
  return child
}

function stop(child) {
  return new Promise((resolve) => {
    if (child.exitCode !== null || child.signalCode !== null) {
      resolve()
      return
    }
    const force = setTimeout(() => child.kill("SIGKILL"), 5000)
    child.once("exit", () => {
      clearTimeout(force)
      resolve()
    })
    child.kill("SIGTERM")
  })
}

async function peer(nick, caps = [], { deaf = false } = {}) {
  const socket = net.connect({ host: "127.0.0.1", port: plainPort })
  const lines = []
  let rest = ""
  let listening = true
  socket.setEncoding("utf8")
  socket.on("data", (chunk) => {
    const parts = (rest + chunk).split("\r\n")
    rest = parts.pop()
    for (const line of parts) {
      const ping = /^PING (.*)$/.exec(line)
      if (ping !== null) {
        socket.write(`PONG ${ping[1]}\r\n`)
      }
      if (listening) {
        lines.push(line)
      }
    }
  })
  socket.on("error", () => {})
  const send = (line) => socket.write(`${line}\r\n`)
  const saw = (pattern, label) => until(() => lines.find((line) => pattern.test(line)), `${nick} to see ${label}`)
  await new Promise((resolve, reject) => {
    socket.once("connect", resolve)
    socket.once("error", reject)
  })
  if (caps.length > 0) {
    send(`CAP REQ :${caps.join(" ")}`)
    await saw(/ CAP \S+ (ACK|NAK) /, "the answer to its capability request")
    send("CAP END")
  }
  send(`NICK ${nick}`)
  send(`USER ${nick} 0 * :${nick}`)
  await saw(/ 001 /, "the welcome")
  const join = async (channel) => {
    send(`JOIN ${channel}`)
    await saw(new RegExp(` 366 \\S+ ${channel} `), `the end of the names of ${channel}`)
    listening = !deaf
  }
  return { nick, lines, send, saw, join, close: () => socket.destroy() }
}

async function startErgo() {
  const child = start(ergo, ["run", "--conf", "ircd.yaml"], { cwd: ergoHome })
  await until(() => listens(plainPort), "Ergo to listen")
  return child
}

function dice(seed) {
  let state = seed
  return () => {
    state = (state + 0x6d2b79f5) | 0
    let mixed = Math.imul(state ^ (state >>> 15), 1 | state)
    mixed = (mixed + Math.imul(mixed ^ (mixed >>> 7), 61 | mixed)) ^ mixed
    return ((mixed ^ (mixed >>> 14)) >>> 0) / 4294967296
  }
}

function talk(roll, speaker) {
  const wanted = 2 + Math.floor(roll() ** 3 * 70)
  let text = words[Math.floor(roll() * words.length)]
  for (let count = 1; count < wanted; count++) {
    const next = `${text} ${words[Math.floor(roll() * words.length)]}`
    if (Buffer.byteLength(next) > 300) {
      break
    }
    text = next
  }
  const kind = roll()
  if (kind < 0.04) {
    return { kind: "action", text, wire: `PRIVMSG #blabbrr :\u0001ACTION ${text}\u0001` }
  }
  if (kind < 0.06) {
    return { kind: "notice", text, wire: `NOTICE #blabbrr :${text}` }
  }
  if (kind < 0.11) {
    text = `${account.nick}: ${text}`
  } else if (kind < 0.26) {
    const others = voices.filter((voice) => voice !== speaker)
    text = `${others[Math.floor(roll() * others.length)]}: ${text}`
  } else if (kind < 0.31) {
    text = `${text} https://example.invalid/t/${Math.floor(roll() * 1e6)}`
  } else if (kind < 0.34 && text.includes(" ")) {
    const cut = text.indexOf(" ")
    return { kind: "message", text, wire: `PRIVMSG #blabbrr :\u0002${text.slice(0, cut)}\u0002 \u000304${text.slice(cut + 1)}\u0003` }
  }
  return { kind: "message", text, wire: `PRIVMSG #blabbrr :${text}` }
}

let signedIn = null

const api = async (route) => {
  const answer = await signedIn.get(`${origin}${route}`)
  if (!answer.ok()) {
    throw new Error(`${route} answered ${answer.status()}`)
  }
  return answer.json()
}

const newest = async (buffer) => (await api(`/api/buffers/${buffer}/messages?limit=1`)).messages[0]

const pushed = []
const pushService = https.createServer({ cert: readFileSync(trusted), key: readFileSync(trustedKey) }, (request, response) => {
  const chunks = []
  request.on("data", (chunk) => chunks.push(chunk))
  request.on("end", () => {
    pushed.push({ url: request.url, method: request.method, headers: request.headers, body: Buffer.concat(chunks) })
    response.writeHead(201)
    response.end()
  })
})

const kept = process.env.BLABBRR__KEEP
const data = kept ?? mkdtempSync(path.join(tmpdir(), "blabbrr-real-"))
let browser = null
let chatter = null
try {
  pushService.listen(pushPort, "127.0.0.1")
  await once(pushService, "listening")
  rmSync(path.join(ergoHome, "ircd.db"), { force: true })
  const [made] = await once(start(ergo, ["initdb", "--conf", "ircd.yaml"], { cwd: ergoHome }), "exit")
  if (made !== 0) {
    throw new Error(`ergo initdb ended with ${made}`)
  }
  let server = await startErgo()

  const owner = await peer(account.nick)
  owner.send(`PRIVMSG NickServ :REGISTER ${account.password}`)
  await owner.saw(/NickServ.*(Account created|already registered)/i, "its account registered")
  owner.send("QUIT")
  owner.close()

  const log = process.env.BLABBRR__LOG === undefined ? "ignore" : openSync(process.env.BLABBRR__LOG, "w")
  start(blabbrr, ["serve", "--listen", `127.0.0.1:${webPort}`, "--data-dir", data], { env: { ...process.env, SSL_CERT_FILE: trusted }, stdio: ["ignore", log, log] })
  await until(() => listens(webPort), "blabbrr to listen")

  const phone = makePhone(`${pushOrigin}/push/e2e-phone`)
  const opened = await openPage(
    { width: 1280, height: 800 },
    { serviceWorkers: "allow", permissions: ["notifications"] },
    { url: `${origin}/`, ready: "text=Add a network", prepare: phone.install },
  )
  browser = opened.browser
  const { context, page, problems } = opened
  signedIn = context.request

  await page.getByRole("button", { name: "Add a network" }).first().click()
  await page.waitForSelector("[data-panel='setup']")
  await page.getByRole("button", { name: /Another network/ }).click()
  const server_field = page.getByLabel("Server", { exact: true })
  check(await server_field.isVisible(), "a network that is not in the list asks for its server first")
  await server_field.fill(`localhost:${tlsPort}`)
  await page.getByLabel("Nick", { exact: true }).fill(account.nick)
  await page.getByLabel("Channels", { exact: true }).fill("#blabbrr")
  await page.locator("[data-panel='setup'] summary").click()
  await page.getByLabel("Account", { exact: true }).fill(account.nick)
  await page.getByLabel("Account password", { exact: true }).fill(account.password)
  await page.getByRole("button", { name: "Connect", exact: true }).click()
  await page.waitForSelector("[data-panel='setup']", { state: "detached", timeout: stepLimit })
  await page.waitForSelector(".network-head[data-phase='ready']", { timeout: stepLimit })
  check(true, "blabbrr connects to a real IRC server over TLS and reaches the ready state")
  await page.locator(".room", { hasText: "#blabbrr" }).click()
  await page.waitForSelector(".room[aria-current='page']")
  const channel = await page.evaluate(() => Number(localStorage.getItem("snug.lastRoom")))

  let friend = await peer("friend", ["echo-message", "message-tags", "server-time"])
  friend.send("JOIN #blabbrr")
  const names = await friend.saw(/ 353 friend . #blabbrr :/, "who is in #blabbrr")
  check(names.includes(account.nick), "blabbrr joined the channel it was given", names)
  friend.send(`WHOIS ${account.nick}`)
  const login = await friend.saw(new RegExp(` 330 friend ${account.nick} ${account.nick} `), "the account of blabbrr's user")
  check(login !== undefined, "the server says blabbrr is signed in to its account")

  friend.send("PRIVMSG #blabbrr :hello from a real server")
  await page.waitForSelector(".row:has-text('hello from a real server')", { timeout: stepLimit })
  check(true, "a line said on the server shows in blabbrr")
  const echoed = await friend.saw(/msgid=\S+.* PRIVMSG #blabbrr :hello from a real server/, "its own line with an id")
  const helloId = /msgid=([^ ;]+)/.exec(echoed)[1]

  const box = page.locator(".composer textarea")
  await box.fill("hi friend")
  await box.press("Enter")
  const heard = await friend.saw(new RegExp(`:${account.nick}!\\S+ PRIVMSG #blabbrr :hi friend$`), "the line that blabbrr sent")
  check(heard !== undefined, "a line typed in blabbrr reaches the server as typed")
  await page.waitForSelector(".row[data-self]:not([data-pending]):has-text('hi friend')", { timeout: stepLimit })
  check(true, "the sent line is confirmed in blabbrr")

  const row = page.locator(".row", { hasText: "hello from a real server" }).first()
  await withMessageActions(row, (target) => target.getByRole("button", { name: "Reply to friend" }).click())
  await box.fill("thanks, it works")
  await box.press("Enter")
  const reply = await friend.saw(/PRIVMSG #blabbrr :friend: thanks, it works$/, "the reply")
  check(reply.includes(`+draft/reply=${helloId}`), "the reply names the nick and carries the id of the line it answers", reply.slice(0, 160))

  await openSettings(page, "notifications")
  await page.getByRole("button", { name: "Notify me on this device" }).click()
  await page.waitForSelector("[data-panel='settings'] .alerts[data-standing='on']", { timeout: stepLimit })
  await page.keyboard.press("Escape")
  await page.waitForSelector("[data-panel='settings']", { state: "detached" })
  check(true, "this device signs up for notifications")

  friend.send(`PRIVMSG #blabbrr :${account.nick}: are you reading this?`)
  await page.waitForSelector(".row[data-highlight]:has-text('are you reading this?')", { timeout: stepLimit })
  friend.send(`PRIVMSG ${account.nick} :psst, got a minute?`)
  await until(() => pushed.length > 0, "blabbrr to call the push service", stepLimit)
  const [call] = pushed
  const vapid = readVapid(call.headers.authorization)
  const serverKey = (await api("/api/push")).publicKey.replace(/=+$/, "")
  check(
    call.method === "POST" && call.url === "/push/e2e-phone" && call.headers["content-encoding"] === "aes128gcm" && call.headers.ttl === "43200" && call.headers.urgency === "high",
    "a private message makes blabbrr call the push service of the device",
    `${call.method} ${call.url} ttl ${call.headers.ttl} urgency ${call.headers.urgency}`,
  )
  check(
    vapid !== null && vapid.signed && vapid.key === serverKey && vapid.claims.aud === pushOrigin && vapid.claims.exp * 1000 > Date.now(),
    "the call is signed with blabbrr's own key for that push service",
    vapid === null ? "no signature" : `aud ${vapid.claims.aud}, sub ${vapid.claims.sub}`,
  )
  let note = null
  try {
    note = JSON.parse(phone.read(call.body))
  } catch (cause) {
    check(false, "the device can decrypt the notification", String(cause))
  }
  if (note !== null) {
    check(note.title === "friend" && note.body === "psst, got a minute?", "only the device can read it, and it names who wrote and what", JSON.stringify(note))
    check(call.headers.topic === topicOf(note.buffer) && note.buffer !== channel, "the mention that was read on screen did not notify, so the first call is the private message", `topic ${call.headers.topic}`)
    const worker = await workerOf(context, page, origin)
    await worker.push(JSON.stringify(note))
    const shown = await worker.shown()
    check(shown !== null && shown.title === "friend" && shown.body === "psst, got a minute?", "the service worker shows it as a notification", JSON.stringify(shown))
    await worker.tap()
    await page.waitForSelector(`.row[data-row="m${note.message}"]`, { timeout: stepLimit })
    const title = await page.locator(".stage-title h1").textContent()
    check(title === "friend" && (await worker.left()) === 0, "tapping it opens the private conversation at that line", String(title))
  }
  await page.locator(".room", { hasText: "#blabbrr" }).click()
  await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#blabbrr")

  await stop(server)
  friend.close()
  await page.waitForSelector(".network-head:not([data-phase='ready'])", { timeout: stepLimit })
  check(true, "blabbrr notices that the server went away")
  await box.fill("sent while the server was down")
  await box.press("Enter")
  await page.waitForSelector(".row[data-pending]:has-text('sent while the server was down')", { timeout: stepLimit })
  check(true, "a line sent while the server is down waits on screen")

  server = await startErgo()
  friend = await peer("friend", ["echo-message", "message-tags", "server-time", "batch", "draft/chathistory"])
  friend.send("JOIN #blabbrr")
  await page.waitForSelector(".network-head[data-phase='ready']", { timeout: 60_000 })
  check(true, "blabbrr signs in again by itself when the server is back")
  await page.waitForSelector(".row[data-self]:not([data-pending]):has-text('sent while the server was down')", { timeout: 60_000 })
  friend.send("CHATHISTORY LATEST #blabbrr * 20")
  const late = await friend.saw(new RegExp(`:${account.nick}!\\S+ PRIVMSG #blabbrr :sent while the server was down$`), "the line that waited").catch(() => undefined)
  const copies = friend.lines.filter((line) => /PRIVMSG #blabbrr :sent while the server was down$/.test(line) && !/ BATCH /.test(line))
  check(late !== undefined, "the waiting line goes out after blabbrr is back in the channel", `${copies.length} seen by the other client`)
  friend.send("PRIVMSG #blabbrr :welcome back")
  await page.waitForSelector(".row:has-text('welcome back')", { timeout: stepLimit })
  check(true, "blabbrr is back in the channel and hears new lines")
  friend.close()

  const crowd = []
  for (const voice of voices) {
    const member = await peer(voice, [], { deaf: true })
    await member.join("#blabbrr")
    crowd.push(member)
  }
  const drifter = await peer("drifter", [], { deaf: true })
  await drifter.join("#blabbrr")
  const said = new Map(voices.map((voice) => [voice, []]))
  const calls = new Map()
  const tally = (request) => {
    const route = `${request.method()} ${new URL(request.url()).pathname.replace(/\d+/g, "N")}`
    calls.set(route, (calls.get(route) ?? 0) + 1)
  }
  page.on("request", tally)
  const roll = dice(20261210)
  const before = (await newest(channel)).id
  const began = Date.now()
  let sent = 0
  for (let round = 0; sent < floodLines; round++) {
    for (let count = 0; count < roundLines && sent < floodLines; count++, sent++) {
      const member = crowd[Math.floor(roll() * crowd.length)]
      const line = talk(roll, member.nick)
      said.get(member.nick).push(line)
      member.send(line.wire)
    }
    if (round % 6 === 5) {
      drifter.send("PART #blabbrr :back in a bit")
      drifter.send("JOIN #blabbrr")
    }
    if (round % 20 === 19) {
      drifter.send(`NICK drifter_${round}`)
    }
    const want = before + sent
    await until(async () => (await newest(channel)).id >= want, `blabbrr to store ${sent} lines`, 60_000, 5)
  }
  const seconds = (Date.now() - began) / 1000
  for (const member of crowd) {
    const line = { kind: "message", text: `that is all from ${member.nick}` }
    said.get(member.nick).push(line)
    member.send(`PRIVMSG #blabbrr :${line.text}`)
  }
  const kept = new Map(voices.map((voice) => [voice, []]))
  const kinds = new Map()
  const closing = new Set(voices)
  const deadline = Date.now() + stepLimit
  let cursor = before
  let ordered = true
  let last = before
  while (closing.size > 0) {
    const answer = await api(`/api/buffers/${channel}/messages?after=${cursor}&limit=200`)
    if (answer.messages.length === 0) {
      if (Date.now() > deadline) {
        throw new Error(`gave up waiting for the last lines of ${[...closing].join(", ")}`)
      }
      await pause(50)
      continue
    }
    for (const message of answer.messages) {
      ordered &&= message.id > cursor
      cursor = message.id
      kinds.set(message.kind, (kinds.get(message.kind) ?? 0) + 1)
      if (kept.has(message.nick) && ["message", "action", "notice"].includes(message.kind)) {
        kept.get(message.nick).push(message)
        last = message.id
        if (message.text === `that is all from ${message.nick}`) {
          closing.delete(message.nick)
        }
      }
    }
  }
  let wrong = ""
  for (const voice of voices) {
    const expected = said.get(voice)
    const stored = kept.get(voice)
    const at = expected.findIndex((line, index) => stored[index]?.text !== line.text || stored[index]?.kind !== line.kind)
    if (at !== -1 || stored.length !== expected.length) {
      wrong = `${voice}: ${stored.length} stored of ${expected.length} said; first difference at ${at}: said ${JSON.stringify(expected[at]?.text)}, stored ${JSON.stringify(stored[at]?.text)}`
      break
    }
  }
  check(
    wrong === "" && ordered,
    "every line that went through the IRC server is stored once, as said, and in each speaker's order",
    wrong === "" ? `${sent} lines in ${seconds.toFixed(1)} s, ${Math.round(sent / seconds)} a second; ${[...kinds].map(([kind, count]) => `${count} ${kind}`).join(", ")}` : wrong,
  )
  const mentioned = [...said.values()].flat().filter((line) => line.kind !== "notice" && line.text.toLowerCase().includes(account.nick)).length
  const flagged = [...kept.values()].flat().filter((message) => message.highlight).length
  check(flagged === mentioned && mentioned > 0, "the lines that name the user are marked as mentions, and no other line is", `${flagged} marked, ${mentioned} said`)

  const look = () =>
    page.evaluate(() => {
      const scroller = document.querySelector(".scroller")
      const rows = [...scroller.querySelectorAll("[data-row^='m']")]
      return {
        rows: rows.length,
        first: rows[0]?.dataset.row,
        last: rows.at(-1)?.dataset.row,
        scrollTop: scroller.scrollTop,
        pills: [...document.querySelectorAll("[class*='pill']")].map((pill) => pill.textContent),
        settling: document.querySelector(".content")?.hasAttribute("data-settling") ?? null,
        phase: document.querySelector(".network-head")?.getAttribute("data-phase"),
      }
    })
  const followed = await page
    .waitForSelector(`.row[data-row="m${last}"]`, { timeout: stepLimit })
    .then(() => true)
    .catch(() => false)
  const after = await look()
  page.off("request", tally)
  const traffic = [...calls].map(([route, count]) => `${count} ${route}`).join(", ")
  check(
    followed && after.rows <= 800 && after.scrollTop === 0,
    "the open page followed the flood to the newest line and kept a bounded number of rows",
    followed ? `${after.rows} rows; ${traffic}` : `wanted m${last}, page shows ${JSON.stringify(after)}; ${traffic}; ${problems.slice(0, 3).join(" | ")}`,
  )
  if (!followed) {
    if (process.env.BLABBRR__SHOTS !== undefined) {
      await page.screenshot({ path: path.join(process.env.BLABBRR__SHOTS, "after-flood.png"), timeout: 10_000 }).catch(() => console.log("the page was too busy for a screenshot"))
    }
    const waited = Date.now()
    const late = await page
      .waitForSelector(`.row[data-row="m${last}"]`, { timeout: 60_000 })
      .then(() => true)
      .catch(() => false)
    console.log(late ? `the page caught up ${((Date.now() - waited) / 1000).toFixed(1)} s later` : `the page still does not show it 60 s later: ${JSON.stringify(await look())}`)
  }
  friend = await peer("friend", ["echo-message", "message-tags", "server-time"])
  await friend.join("#blabbrr")
  await box.fill("still here after the flood")
  await box.press("Enter")
  const alive = await friend.saw(new RegExp(`:${account.nick}!\\S+ PRIVMSG #blabbrr :still here after the flood$`), "a line from blabbrr after the flood")
  check(alive !== undefined, "the page still sends after the flood")

  const found = await api(`/api/search?q=${encodeURIComponent("from:mossy blåbær 你好")}&limit=40`)
  const fitting = found.hits.every((hit) => hit.nick === "mossy" && hit.text.includes("blåbær") && hit.text.includes("你好"))
  const expected = said.get("mossy").filter((line) => line.text.includes("blåbær") && line.text.includes("你好")).length
  check(found.hits.length > 0 && fitting && found.hits.length === Math.min(expected, 40), "search finds the lines of one nick by Norwegian and Chinese words", `${found.hits.length} hits of ${expected}`)

  const notified = pushed.length
  let turn = 0
  chatter = setInterval(() => {
    const member = crowd[turn++ % crowd.length]
    member.send(talk(roll, member.nick).wire)
  }, 700)
  const here = path.dirname(fileURLToPath(import.meta.url))
  for (const args of process.env.BLABBRR__SCROLL === "0" ? [] : [[], ["--phone"]]) {
    console.log(`-- scroll check on this history${args.length === 0 ? "" : " (phone)"}`)
    const run = spawn(process.execPath, [path.join(here, "scroll.mjs"), ...args], { stdio: "inherit", env: { ...process.env, BLABBRR__URL: `${origin}/`, BLABBRR__ROOM: "#blabbrr" } })
    children.push(run)
    const [code] = await once(run, "exit")
    check(code === 0, `scrolling back through the history of the real server passes${args.length === 0 ? "" : " on a phone screen"}`, `exit ${code}`)
  }
  clearInterval(chatter)
  chatter = null
  console.log(`push calls: ${notified} before the scroll runs, ${pushed.length} after`)
  friend.close()
  drifter.close()
  for (const member of crowd) {
    member.close()
  }

  const real = problems.filter((problem) => !problem.includes("status of 503") && !problem.includes("net::ERR"))
  check(real.length === 0, "no console errors", real.slice(0, 5).join(" | "))
} catch (error) {
  check(false, "the run finished", error instanceof Error ? error.message : String(error))
} finally {
  if (chatter !== null) {
    clearInterval(chatter)
  }
  if (browser !== null) {
    await browser.close()
  }
  await Promise.all(children.map(stop))
  pushService.closeAllConnections()
  pushService.close()
  if (kept === undefined) {
    rmSync(data, { recursive: true, force: true })
  }
}
console.log(failures.length === 0 ? "real-server check passed" : `real-server check failed: ${failures.length}`)
process.exit(failures.length === 0 ? 0 : 1)
