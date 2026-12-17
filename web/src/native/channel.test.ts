import { expect, it } from "vitest"

import type { Session } from "@/core/session"
import type { Api } from "@/core/transport"
import type { Buffer, ChannelSettings, Topic } from "@/protocol"

import { openChannel } from "./channel"

it("says a desktop draft started from an encrypted topic after the topic changed under it", () => {
  let topic: Topic = { text: "the plan", sealed: true }
  const vault = (): Buffer => ({
    id: 7, network: 1, name: "#vault", kind: "channel", muted: false, closed: false,
    readUpTo: 0, newest: 1, unread: 0, mentions: 0, topic,
  })
  const session = {
    getState: () => ({ buffers: [vault()] }),
    onResume: () => () => undefined,
  } as unknown as Session
  const api = { channelSettings: () => new Promise<ChannelSettings>(() => undefined) } as unknown as Api
  const channel = openChannel(7, session, api, () => undefined)
  const drafts = { topic: { base: "the plan", text: "the plan, and more" } }
  expect(channel.panel(drafts)?.topic.request).toEqual({ kind: "topic", text: "the plan, and more", sealed: true })
  topic = { text: "" }
  expect(channel.panel(drafts)?.topic.request).toEqual({ kind: "topic", text: "the plan, and more", sealed: true })
  topic = { text: "open" }
  expect(channel.panel({ topic: { base: "open", text: "open, and more" } })?.topic.request).toEqual({ kind: "topic", text: "open, and more", sealed: false })
})
