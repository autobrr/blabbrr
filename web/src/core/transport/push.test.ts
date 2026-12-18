import { expect, it } from "vitest"

import { createApi } from "./http"

it("keeps the mobile record size and session while accepting earlier push keys", async () => {
  for (const key of [{ publicKey: "key" }, { publicKey: "key", session: "tag", recordSize: 2048 }]) {
    const api = createApi({ exchange: (method, path) => {
      expect([method, path]).toEqual(["GET", "/api/push"])
      return Promise.resolve({ status: 200, payload: key })
    } })
    await expect(api.pushKey()).resolves.toEqual(key)
  }
})
