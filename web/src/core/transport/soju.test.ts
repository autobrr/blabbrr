import { expect, it } from "vitest"

import { createApi } from "./http"

it("uses the same server and username for discovery and import, keeping the password intact", async () => {
  const requests: unknown[] = []
  const api = createApi({
    exchange: (_method, path, { body }) => {
      requests.push({ path, body })
      return Promise.resolve({ status: 200, payload: { networks: [] } })
    },
  })
  const padding = ["", " ", "\t", "\u00a0"]
  for (const prefix of padding) {
    for (const suffix of padding) {
      for (const tls of [false, true]) {
        const password = prefix + "two words" + suffix
        const login = { address: prefix + "example.test:6697" + suffix, username: suffix + "silt" + prefix, password, tls }
        await api.sojuNetworks(login)
        await api.importSoju(login, ["Harbor"])
        const expected = { address: "example.test:6697", username: "silt", password, tls }
        expect(requests.splice(0)).toEqual([
          { path: "/api/soju/networks", body: expected },
          { path: "/api/soju/imports", body: { ...expected, names: ["Harbor"] } },
        ])
      }
    }
  }
})
