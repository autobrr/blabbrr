import { expect, it } from "vitest"

import { delivery } from "./pending"

it("only offers manual actions once automatic attempts stop", () => {
  for (const error of [undefined, "offline", "bad input"]) {
    expect(delivery({ status: "sending", error })).toEqual({ status: "sending", note: "Sending" })
    expect(delivery({ status: "waiting", error })).toEqual({ status: "waiting", note: "Waiting for the connection. This sends by itself." })
    expect(delivery({ status: "sent", error })).toEqual({ status: "sent" })
    const failed = delivery({ status: "failed", error })
    expect(failed.note).toBe(error === undefined ? "Not sent" : `Not sent: ${error}`)
    expect(failed.actions?.map((action) => action.command)).toEqual(["retry", "edit", "discard"])
  }
})
