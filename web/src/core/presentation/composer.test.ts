import { expect, it } from "vitest"

import { networkPhases, type Message } from "@/protocol"

import { composerPanel, draftReply, replyBar } from "./composer"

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

it("distinguishes server commands from ordinary drafts while a network reconnects", () => {
  const network = { ...ready, phase: "waiting" } as const
  for (const text of ["hello", "/me waves", "//join"]) {
    expect(composerPanel(room, network, text, false)).toMatchObject({ command: false, disabled: false, note: "North is reconnecting. What you send now goes out when it is back." })
    expect(composerPanel({ ...room, kind: "server" }, network, text, false)).toMatchObject({ command: true, label: "Command for North", action: "Run command" })
  }
  expect(composerPanel(room, ready, " /join #help", false)).toMatchObject({ command: true })
  expect(composerPanel(room, null, "hello", false).note).toContain("is connecting")
})

it("keeps the message being answered without quoting its own reply prefix", () => {
  const line: Message = { id: 4, buffer: 1, ts: 1, kind: "message", nick: "Lake", text: "River: yes", self: false, highlight: false }
  const answer = { to: 4, nick: "Lake", snippet: "River: yes" }
  expect(draftReply(line)).toEqual(answer)
  const reply = { to: 3, nick: "River", snippet: "Ready?", certainty: "explicit" } as const
  expect(draftReply({ ...line, reply })).toEqual(answer)
  expect(draftReply({ ...line, reply: { ...reply, body: "yes" } })).toEqual({ ...answer, snippet: "yes" })
  expect(replyBar.choices.map((choice) => choice.mode)).toEqual(["auto", "always", "never"])
})
