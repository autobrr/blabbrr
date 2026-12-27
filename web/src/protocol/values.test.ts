import { expect, it } from "vitest"
import { z } from "zod"

import { account, destination, linkCard, listedBuffer, member, message, needsUpdate, networkSettings, networkStatus, setupState, sojuReview } from "./index"
import { known, recognized, strict } from "./values"

const line = { id: 1, buffer: 1, ts: 1, kind: "message", nick: "zeph", text: "hi", self: false, highlight: false }
const room = { id: 1, network: 1, name: "#chat", kind: "channel", readUpTo: 0, newest: 0, unread: 0, mentions: 0 }

it("reads an unknown value as the safest one this client has", () => {
  expect(message.parse({ ...line, kind: "poll", role: "helper", reply: { to: 1, nick: "ivy", snippet: "", certainty: "sure" } })).toMatchObject({ kind: "notice", reply: { certainty: "addressed" } })
  expect(message.parse({ ...line, role: "helper" }).role).toBeUndefined()
  expect(networkStatus.parse({ id: 1, name: "Simnet", phase: "paused", nick: "silt", revision: 1, detail: "Back soon" })).toMatchObject({ phase: "waiting", detail: "Back soon" })
  expect(listedBuffer.parse({ ...room, kind: "thread" })).toBeNull()
  expect(linkCard.parse({ link: "https://trail.test/", site: "trail.test", kind: "video", title: "Trail" })).toBeNull()
  expect(setupState.parse({ setupRequired: false, mode: "passkey" }).mode).toBe("unknown")
  expect(account.parse({ username: "silt", uploadLimit: 0, method: "passkey" }).method).toBe("unknown")
  expect(sojuReview.shape.targets.element.shape.channels.element.shape.state.parse("frozen")).toBe("unknown")
  expect(networkSettings.shape.accountPasswordState.parse("vaulted")).toBe("unreadable")
  expect(destination.shape.credential.parse("vaulted")).toBe("unreadable")
  expect(member.parse({ nick: "ivy", role: "helper" })).toEqual({ nick: "ivy" })
})

it("reads a user ID only where the server sends a usable one", () => {
  const answer = { username: "silt", uploadLimit: 0 }
  expect(account.parse({ ...answer, userId: "9f1c" }).userId).toBe("9f1c")
  for (const userId of [undefined, null, "", 7, { id: "9f1c" }]) expect(account.parse({ ...answer, userId }).userId).toBeUndefined()
})

it("leaves out an item only when its kind is unknown", () => {
  const item = recognized(z.object({ kind: strict(z.enum(["a", "b"])), size: z.number() }))
  expect(item.parse({ kind: "a", size: 1 })).toEqual({ kind: "a", size: 1 })
  expect(item.parse({ kind: "c", shape: "round" })).toBeNull()
  for (const damaged of [{ kind: "a" }, { size: 1 }, { kind: 7, size: 1 }, null]) {
    const read = item.safeParse(damaged, { reportInput: true })
    expect(read.success).toBe(false)
  }
})

it("asks for an update only when a strict answer has an unknown value", () => {
  const answer = z.object({
    state: strict(z.enum(["on", "off"])),
    rules: strict(z.partialRecord(z.enum(["join"]), z.boolean())),
    route: strict(z.union([z.object({ kind: z.literal("a"), size: z.number() }), z.object({ kind: z.literal("b") })])),
    tone: known(["dark"], undefined).optional(),
  })
  const usual = { state: "on", rules: { join: true }, route: { kind: "a", size: 1 } }
  const outdated = (change: object) => needsUpdate(answer.safeParse({ ...usual, ...change }, { reportInput: true }).error)
  expect(answer.parse({ ...usual, tone: "sepia" })).toEqual(usual)
  expect([{ state: "paused" }, { rules: { knock: true } }, { route: { kind: "c" } }].map(outdated)).toEqual([true, true, true])
  expect([{ state: undefined }, { rules: { join: "yes" } }, { route: { kind: "a" } }, { route: undefined }].map(outdated)).toEqual([false, false, false, false])
  expect(needsUpdate(new Error("offline"))).toBe(false)
})
