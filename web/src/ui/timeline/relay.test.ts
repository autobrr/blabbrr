import { describe, expect, it } from "vitest"

import type { Message } from "@/protocol"

import { relayActions } from "./relay"

function line(text: string, extra: Partial<Message> = {}): Message {
  return { id: 1, buffer: 1, ts: 0, kind: "message", nick: "Bridge", text, self: false, highlight: false, ...extra }
}

const offered = (message: Message) =>
  relayActions(message, () => {})
    .flat()
    .map((action) => action.label)

describe("relayActions", () => {
  it("offers to undo a relay on a relayed line", () => {
    const calls: Array<[string, boolean]> = []
    const actions = relayActions(line("hi", { nick: "ivy", via: "Bridge" }), (nick, relay) => calls.push([nick, relay]))
    expect(actions.flat().map((action) => action.label)).toEqual(["Bridge is not a relay"])
    actions[0]?.[0]?.run()
    expect(calls).toEqual([["Bridge", false]])
  })

  it("offers to treat a nick as a relay only when its line starts with a name", () => {
    expect(offered(line("[ivy] hi"))).toEqual(["Treat Bridge as a relay"])
    expect(offered(line("<ivy> hi"))).toEqual(["Treat Bridge as a relay"])
    expect(offered(line("(ivy) hi"))).toEqual(["Treat Bridge as a relay"])
    expect(offered(line("[discord] <ivy> hi"))).toEqual(["Treat Bridge as a relay"])
    expect(offered(line("[SB] ivy: hi"))).toEqual(["Treat Bridge as a relay"])
    expect(offered(line("just talking"))).toEqual([])
    expect(offered(line("[ 2026 ] [ Episode ]"))).toEqual([])
    expect(offered(line("[ivy]"))).toEqual([])
  })

  it("never offers it for your own lines or for actions and notices", () => {
    expect(offered(line("[ivy] hi", { self: true }))).toEqual([])
    expect(offered(line("[ivy] waves", { kind: "action" }))).toEqual([])
    expect(offered(line("[ivy] note", { kind: "notice" }))).toEqual([])
  })

  it("passes the nick on when asked to treat it as a relay", () => {
    const calls: Array<[string, boolean]> = []
    relayActions(line("[ivy] hi"), (nick, relay) => calls.push([nick, relay]))[0]?.[0]?.run()
    expect(calls).toEqual([["Bridge", true]])
  })
})
