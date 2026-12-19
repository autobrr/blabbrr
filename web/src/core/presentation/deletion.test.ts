import { describe, expect, it } from "vitest"

import { buffer, type NetworkStatus } from "@/protocol"

import { conversationDeletion, deletionFor } from "./deletion"

describe("conversationDeletion", () => {
  const room = buffer.parse({ id: 2, network: 4, name: "#lounge", kind: "channel", readUpTo: 0, newest: 0, unread: 0, mentions: 0 })

  it("names the conversation, its network and how many messages go, and says it cannot be undone", () => {
    const hidden = conversationDeletion({ ...room, closed: true }, "Coast", 1234)
    expect(hidden).toEqual({
      title: "Delete #lounge and its history?",
      warning: "blabbrr deletes #lounge on Coast with all 1,234 of its messages. You cannot undo this.",
      cancel: "Cancel",
      confirm: { label: "Delete", pending: "Deleting" },
      ready: true,
    })
    expect(conversationDeletion({ ...room, closed: true }, "Coast", 1).warning).toBe("blabbrr deletes #lounge on Coast with its 1 message. You cannot undo this.")
    expect(conversationDeletion({ ...room, closed: true }, "Coast", 0).warning).toBe("blabbrr deletes #lounge on Coast. You cannot undo this.")
  })

  it("says that it leaves an open channel and closes an open private chat first", () => {
    expect(conversationDeletion(room, "Coast", 3).warning).toBe("blabbrr leaves the channel and deletes #lounge on Coast with all 3 of its messages. You cannot undo this.")
    expect(conversationDeletion({ ...room, kind: "query", name: "zeph" }, "Coast", 3).warning).toBe("blabbrr closes the chat and deletes zeph on Coast with all 3 of its messages. You cannot undo this.")
  })

  it("waits for the count before it can delete", () => {
    expect(conversationDeletion(room, "Coast", null)).toMatchObject({ warning: "Counting the messages in #lounge on Coast…", ready: false })
  })

  it("has nothing to confirm for a server conversation or one that is gone", () => {
    const network: NetworkStatus = { id: 4, name: "Coast", phase: "ready", nick: "owl", muted: false, revision: 1 }
    expect(deletionFor([room], [network], 2, 5)?.title).toBe("Delete #lounge and its history?")
    expect(deletionFor([room], [network], 3, 5)).toBeNull()
    expect(deletionFor([{ ...room, kind: "server" }], [network], 2, 5)).toBeNull()
  })
})
