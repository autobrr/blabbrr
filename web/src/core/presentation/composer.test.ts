import { expect, it, vi } from "vitest"

import { buffer, message, networkPhases, type Message } from "@/protocol"

import { composerPanel, createComposer, draftReply, replyBar, replyExplanation } from "./composer"

const room = { kind: "channel", name: "#harbor", closed: false } as const
const ready = { name: "North", phase: "ready" } as const

it("offers a single way back to a conversation before accepting a draft", () => {
  for (const phase of networkPhases) {
    for (const closed of [true, false]) {
      for (const running of [true, false]) {
        for (const text of ["", " \n", "hello", "/join #lounge"]) {
          const view = composerPanel({ ...room, closed }, { ...ready, phase }, text, running)
          if (phase === "stopped") {
            expect(view).toMatchObject({ kind: "connect", note: "North is disconnected.", action: "Connect", disabled: running })
          } else if (closed) {
            expect(view).toMatchObject({ kind: "rejoin", command: "/join #harbor", action: "Join again", disabled: running })
          } else {
            expect(view).toMatchObject({ kind: "write", action: "Send message", disabled: running || !text.trim() })
            expect(view.note === null).toBe(phase === "ready")
          }
        }
      }
    }
  }
})

it("reopens private history without joining a channel or sending text", () => {
  expect(composerPanel({ kind: "query", name: "zeph", closed: true }, ready, "", false))
    .toMatchObject({ kind: "rejoin", action: "Reopen chat", command: "/query" })
})

it("distinguishes server commands from ordinary drafts while a network reconnects", () => {
  const network = { ...ready, phase: "waiting" } as const
  for (const text of ["hello", "/me waves", "//join"]) {
    expect(composerPanel(room, network, text, false)).toMatchObject({ command: false, disabled: false, note: "North is reconnecting. What you send now goes out when it is back." })
    expect(composerPanel({ ...room, kind: "server" }, network, text, false)).toMatchObject({ command: true, label: "Command for North", action: "Run command" })
  }
  expect(composerPanel(room, ready, " /join #help", false)).toMatchObject({ command: true })
  expect(composerPanel(room, network, "/motd", false).note).toBe("North is reconnecting. Commands won’t be retried.")
  expect(composerPanel(room, null, "hello", false).note).toContain("is connecting")
})

it("offers to attach a file only where a message can carry its link", () => {
  const taking = { access: "ready", progress: null } as const
  expect(composerPanel(room, ready, "", false).attach).toBeNull()
  expect(composerPanel(room, ready, "", false, { access: "off", progress: null }).attach).toBeNull()
  expect(composerPanel(room, ready, "", false, taking).attach).toEqual({ label: "Attach a file", hint: "Attach a file, or paste or drop one" })
  expect(composerPanel({ ...room, kind: "query" }, ready, "", true, taking).attach).not.toBeNull()
  expect(composerPanel({ ...room, kind: "server" }, ready, "", false, taking).attach).toBeNull()
})

it("keeps cancel and dismiss available while IRC is stopped without enabling chat", () => {
  const network = { ...ready, phase: "stopped" } as const
  expect(composerPanel(room, network, "", false, { access: "ready", progress: { name: "a.txt", index: 1, total: 1 } }))
    .toMatchObject({ kind: "connect", action: "Connect", transfer: { note: "Uploading a.txt…", stop: "Cancel upload" } })
  expect(composerPanel(room, network, "", false, { access: "ready", progress: { attempt: 7, name: "a.txt", failure: "unconfirmed" } }))
    .toMatchObject({ kind: "connect", transfer: { compact: "a.txt may be public.", stop: "Dismiss", retry: null } })
})

it("keeps the file name and exposure warning in the compact upload notice", () => {
  expect(composerPanel(room, ready, "", false, { access: "ready", progress: { attempt: 7, name: "cat.png", failure: "unconfirmed" } }))
    .toMatchObject({
      note: "Couldn’t confirm the upload of cat.png. It may be public.",
      transfer: { retry: "Choose again", stop: "Dismiss", compact: "cat.png may be public." },
    })
})

it("points to the Public file URL setting when Zipline returns a link outside it", () => {
  expect(composerPanel(room, ready, "", false, { access: "ready", progress: { attempt: 7, name: "cat.png", failure: "publicUrlMismatch" } }))
    .toMatchObject({
      note: "Zipline accepted cat.png, but the link did not match the Public file URL. The file can already be public. Update the Public file URL in Settings.",
      transfer: { retry: "Choose again", stop: "Dismiss", compact: null },
    })
})

it("names the file on its way up ahead of any word on the connection", () => {
  const upload = (index: number, total: number) => ({ access: "ready" as const, progress: { name: "cat.png", index, total } })
  expect(composerPanel(room, ready, "", false, upload(1, 1)).note).toBe("Uploading cat.png…")
  expect(composerPanel(room, ready, "", false, upload(2, 3)).note).toBe("Uploading cat.png (2 of 3)…")
  expect(composerPanel(room, { ...ready, phase: "waiting" }, "", false, upload(1, 1)).note).toBe("Uploading cat.png…")
  expect(composerPanel(room, { ...ready, phase: "waiting" }, "", false, { access: "ready", progress: null }).note).toContain("is reconnecting")
})

it("keeps the message being answered without quoting its own reply prefix", () => {
  const line: Message = { id: 4, buffer: 1, ts: 1, kind: "message", nick: "Lake", text: "River: yes", self: false, highlight: false }
  const answer = { to: 4, nick: "Lake", snippet: "River: yes" }
  expect(draftReply(line)).toEqual(answer)
  const reply = { to: 3, nick: "River", snippet: "Ready?", certainty: "explicit" } as const
  expect(draftReply({ ...line, reply })).toEqual(answer)
  expect(draftReply({ ...line, reply: { ...reply, body: "yes" } })).toEqual({ ...answer, snippet: "yes" })
  expect(replyBar(draftReply(line)).target).toBe("Replying to")
  expect(replyBar(null).choices.map((choice) => choice.mode)).toEqual(["auto", "always", "never"])
})

it("holds the draft while the chosen message cannot be answered", async () => {
  const line = message.parse({ id: 4, buffer: 1, ts: 1, kind: "message", nick: "Lake", text: "ops only", audienceUnknown: true })
  const replyTo = draftReply(line)
  const chat = buffer.parse({ ...room, id: 1, network: 1, readUpTo: 0, newest: 0, unread: 0, mentions: 0 })
  const send = vi.fn(() => true)
  const command = vi.fn(() => Promise.resolve(true))
  const clear = vi.fn()
  const composer = createComposer({ send, command, setConnected: vi.fn(), drafting: vi.fn() })
  for (const text of ["", "hello", "/me waves", "/join #lounge"]) {
    expect(composerPanel(room, ready, text, false, undefined, replyTo)).toMatchObject({
      kind: "write", disabled: true,
      blocked: "You can’t reply because soju didn’t save who could read this message. Close this bar to send a new message.",
    })
    await composer.submit(chat, null, { text, quote: "always", replyTo }, clear)
  }
  expect(send).not.toHaveBeenCalled()
  expect(command).not.toHaveBeenCalled()
  expect(clear).not.toHaveBeenCalled()

  expect(replyBar(replyTo).target).toBe("Message from")
  const answerable = draftReply({ ...line, audienceUnknown: undefined })
  for (const reply of [null, answerable, draftReply({ ...line, audienceUnknown: false })]) {
    expect(composerPanel(room, ready, "hello", false, undefined, reply)).toMatchObject({ blocked: null, disabled: false })
  }
  for (const draft of [{ text: "hello", quote: "auto" }, { text: "hello", quote: "auto", replyTo: answerable }] as const) {
    await composer.submit(chat, null, draft, clear)
    expect(send).toHaveBeenLastCalledWith(chat.id, draft)
  }
  expect(clear).toHaveBeenCalledTimes(2)
})

it("allows one command per conversation and applies its result only to the submitted draft", async () => {
  const first = buffer.parse({ ...room, id: 3, network: 1, readUpTo: 0, newest: 0, unread: 0, mentions: 0 })
  const second = { ...first, id: 4 }
  const draft = { text: "/join #coffee", quote: "auto" } as const
  const pending = Promise.withResolvers<boolean>()
  const other = Promise.withResolvers<boolean>()
  const command = vi.fn((id: number) => id === first.id ? pending.promise : other.promise)
  const composer = createComposer({ send: () => true, command, setConnected: vi.fn(), drafting: vi.fn() })
  const clear = vi.fn()
  const clearOther = vi.fn()
  const a = composer.submit(first, null, draft, clear)
  const b = composer.submit(second, null, draft, clearOther)
  await composer.submit(first, null, draft, clear)
  expect(command).toHaveBeenCalledTimes(2)
  composer.edited(first.id)
  expect(composer.state(first.id).running).toBe(true)
  pending.reject(new Error("Too late"))
  await a
  expect(composer.state(first.id)).toEqual({ running: false, refusal: null })
  expect(clear).not.toHaveBeenCalled()
  expect(composer.state(second.id).running).toBe(true)
  other.resolve(true)
  await b
  expect(clearOther).toHaveBeenCalledOnce()
})

it("keeps a cancelled departure in the composer and out of sent history", async () => {
  const first = buffer.parse({ ...room, id: 1, network: 1, readUpTo: 0, newest: 0, unread: 0, mentions: 0 })
  const command = vi.fn().mockResolvedValueOnce(false).mockResolvedValueOnce(true)
  const composer = createComposer({ send: () => true, command, setConnected: vi.fn(), drafting: vi.fn() })
  const clear = vi.fn()
  const draft = { text: "/leave #harbor away for dinner", quote: "auto" } as const
  await composer.submit(first, null, draft, clear)
  expect(composer.state(first.id)).toEqual({ running: false, refusal: null })
  expect(clear).not.toHaveBeenCalled()
  expect(composer.recall(first.id, "", -1)).toBeNull()
  await composer.submit(first, null, draft, clear)
  expect(clear).toHaveBeenCalledOnce()
  expect(composer.recall(first.id, "", -1)).toBe(draft.text)
})

it("keeps the draft when the session refuses the message", async () => {
  const chat = buffer.parse({ ...room, id: 1, network: 1, readUpTo: 0, newest: 0, unread: 0, mentions: 0 })
  const composer = createComposer({ send: () => false, command: vi.fn(), setConnected: vi.fn(), drafting: vi.fn() })
  const clear = vi.fn()
  await composer.submit(chat, null, { text: "not sent", quote: "auto" }, clear)
  expect(clear).not.toHaveBeenCalled()
  expect(composer.recall(1, "", -1)).toBeNull()
})

it("skips private service commands and multiline sends without trapping the history cursor", async () => {
  const service = buffer.parse({ kind: "query", name: "NickServ", closed: false, id: 2, network: 1, readUpTo: 0, newest: 0, unread: 0, mentions: 0 })
  const composer = createComposer({ send: () => true, command: vi.fn(), setConnected: vi.fn(), drafting: vi.fn() })
  for (const text of ["help", "  IdEntify sample", "AUTH nick sample", "register sample", "SET PASSWORD sample", "a\nb", "trailing\n"]) {
    await composer.submit(service, null, { text, quote: "auto" }, () => {})
  }
  expect(composer.recall(2, "draft", -1)).toBe("help")
  expect(composer.recall(2, "help", 1)).toBe("draft")
})

it("recalls local input in order and restores unfinished text without replaying secret commands", async () => {
  const first = buffer.parse({ ...room, id: 1, network: 1, readUpTo: 0, newest: 0, unread: 0, mentions: 0 })
  const command = vi.fn().mockResolvedValue(true)
  const composer = createComposer({ send: () => true, command, setConnected: vi.fn(), drafting: vi.fn() })
  const send = (text: string) => composer.submit(first, null, { text, quote: "auto" }, () => {})
  for (const line of ["hello", "hello", "/join #blue", "/join #blue pass", "/msg service pass", "/MODE +k pass", "/quote PASS pass", "/query nick pass", "/XTest private", "/oper name"]) await send(line)
  await send("\u0085/oper simop")
  expect(command).toHaveBeenLastCalledWith(1, "\u0085/oper simop")
  command.mockRejectedValueOnce(new Error("refused"))
  await send("/join #red")
  expect(composer.recall(2, "", -1)).toBeNull()
  expect(composer.recall(1, "unfinished", -1)).toBe("/join #blue")
  expect(composer.recall(1, "/join #blue", -1)).toBe("hello")
  expect(composer.recall(1, "hello", -1)).toBeNull()
  expect(composer.recall(1, "hello", 1)).toBe("/join #blue")
  expect(composer.recall(1, "/join #blue", 1)).toBe("unfinished")
  expect(composer.recall(1, "unfinished", 1)).toBeNull()
  expect(composer.recall(1, "two\nlines", -1)).toBeNull()
  expect(composer.recall(1, "", -1)).toBe("/join #blue")
  composer.edited(1)
  expect(composer.recall(1, "changed", 1)).toBeNull()
})

it("never consumes a draft when the room needs to be joined again", async () => {
  const closed = buffer.parse({ ...room, closed: true, id: 3, network: 1, readUpTo: 0, newest: 0, unread: 0, mentions: 0 })
  const command = vi.fn().mockResolvedValue(true)
  const composer = createComposer({ send: () => true, command, setConnected: vi.fn(), drafting: vi.fn() })
  const clear = vi.fn()
  await composer.submit(closed, null, { text: "/join #other", quote: "auto" }, clear)
  expect(command).not.toHaveBeenCalled()
  await composer.submit(closed, null, null, clear)
  expect(command).toHaveBeenCalledWith(closed.id, "/join #harbor")
  expect(clear).not.toHaveBeenCalled()
})

it("only describes a prefix that the channel will see", () => {
  for (const value of [undefined, "", "  "]) expect(replyExplanation(value)).toBeNull()
  const plan = replyExplanation("maple: ")
  expect(plan?.prefix).toBe("maple:")
  expect([plan?.before, plan?.prefix, plan?.after].join("")).toBe("Recipients see maple: before your text.")
})
