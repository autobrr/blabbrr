import { expect, it } from "vitest"

import { ApiError, createApi } from "./http"

it("sends the operator password once in the dedicated request body and refuses redirects", async () => {
  let count = 0
  const api = createApi({
    fetch: (url, init) => {
      count++
      expect(url).toBe("/api/networks/7/operator")
      expect(init?.method).toBe("POST")
      expect(init?.redirect).toBe("error")
      expect(init?.body === JSON.stringify({ connection: "fixture", name: "simop", password: "  sample  " })).toBe(true)
      return Promise.resolve(new Response(null, { status: 204 }))
    },
  })
  await api.signInOperator(7, "fixture", "simop", "  sample  ")
  expect(count).toBe(1)
})

it("keeps a reflected password out of request errors", async () => {
  const marker = "loopback-only"
  const api = createApi({ fetch: () => Promise.resolve(Response.json({ error: marker }, { status: 409 })) })
  const error = await api.signInOperator(7, "fixture", "simop", marker).catch((cause: unknown) => cause)
  expect(error instanceof ApiError && error.status === 409 && !error.message.includes(marker)).toBe(true)
})
