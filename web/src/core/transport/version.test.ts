import { expect, it } from "vitest"

import { createApi } from "./http"

it("reads the versions and features of the server, and sends no client version from the web", async () => {
  const requests: { path: unknown; headers: unknown }[] = []
  const answer = { version: "1.2.0", minimumClientVersion: "1.1.0", features: ["edits", "a feature this client does not know"] }
  const api = createApi({ root: "/chat", fetch: (path, init) => {
    requests.push({ path, headers: init?.headers })
    return Promise.resolve(Response.json(answer))
  } })
  await expect(api.serverVersion()).resolves.toEqual(answer)
  expect(requests).toEqual([{ path: "/chat/api/version", headers: { "X-Requested-With": "blabbrr" } }])
})

it("reads the minimum client version before sign-in, and accepts a server that leaves it out", async () => {
  for (const setup of [{ setupRequired: false, minimumClientVersion: "1.1.0" }, { setupRequired: false }]) {
    const api = createApi({ exchange: () => Promise.resolve({ status: 200, payload: setup }) })
    await expect(api.setupState()).resolves.toEqual(setup)
  }
})
