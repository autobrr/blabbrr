import { describe, expect, it } from "vitest"

import { topicView } from "./topic"

const now = new Date(2026, 11, 11, 15, 30).getTime()
const at = (day: number, hour: number, minute: number) => new Date(2026, 11, day, hour, minute).getTime()

describe("topicView", () => {
  it("shows a channel topic on one line and says who set it and when", () => {
    const view = topicView("channel", "#lounge", { text: "Be kind.\n  Rules: https://simnet.test/rules", by: "mira", at: at(11, 9, 5) }, now)
    expect(view).toEqual({ line: "Be kind. Rules: https://simnet.test/rules", title: "Topic of #lounge", credit: "Set by mira today at 09:05", motd: false })
  })

  it("names yesterday and older days", () => {
    expect(topicView("channel", "#help", { text: "Ask away", by: "ops", at: at(10, 23, 59) }, now)?.credit).toBe("Set by ops yesterday at 23:59")
    expect(topicView("channel", "#help", { text: "Ask away", by: "ops", at: at(2, 8, 0) }, now)?.credit).toMatch(/^Set by ops on .+ at 08:00$/)
  })

  it("leaves out what the server did not say", () => {
    expect(topicView("channel", "#help", { text: "Ask away", by: "ops" }, now)?.credit).toBe("Set by ops")
    expect(topicView("channel", "#help", { text: "Ask away", at: at(11, 12, 0) }, now)?.credit).toBe("Set today at 12:00")
    expect(topicView("channel", "#help", { text: "Ask away", by: "", at: 0 }, now)?.credit).toBe("")
  })

  it("calls the server buffer topic the message of the day", () => {
    const view = topicView("server", "Simnet", { text: "Welcome\nRules", by: "irc.simnet.test", at: at(11, 15, 0) }, now)
    expect(view).toEqual({ line: "Message of the day", title: "Message of the day on Simnet", credit: "Sent by irc.simnet.test today at 15:00", motd: true })
  })

  it("shows nothing for a missing or blank topic, or in a private chat", () => {
    expect(topicView("channel", "#help", undefined, now)).toBeNull()
    expect(topicView("channel", "#help", { text: " \n " }, now)).toBeNull()
    expect(topicView("query", "mira", { text: "hello" }, now)).toBeNull()
  })
})
