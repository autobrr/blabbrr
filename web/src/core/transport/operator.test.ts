import { expect, it } from "vitest"

import { ApiError, createApi } from "./http"

it.each([
  "http://chat.example.invalid/",
  "http://192.0.2.10:7478/blabbrr/",
  "http://127.0.0.1.example.invalid/",
  "http://localhost:7478/",
  "http://[2001:db8::1]/",
  "",
])("never posts an operator password to %s", async (site) => {
  let requests = 0
  const api = createApi({
    root: "/blabbrr",
    site: () => site,
    fetch: () => { requests++; return Promise.resolve(new Response(null, { status: 204 })) },
  })
  await expect(api.signInOperator(7, "fixture", "simop", "fixture")).rejects.toThrow("HTTPS")
  expect(requests).toBe(0)
})

it("checks the actual request target even with an HTTPS site and an absolute HTTP root", async () => {
  const api = createApi({
    root: "http://chat.example.invalid",
    site: () => "https://chat.example.invalid/",
    fetch: () => { throw new Error("unexpected request") },
  })
  await expect(api.signInOperator(7, "fixture", "simop", "fixture")).rejects.toThrow("HTTPS")
})

it("checks the current endpoint again when submitting from an open prompt", async () => {
  let site = "http://127.0.0.1:7478/blabbrr/"
  let requests = 0
  const api = createApi({
    site: () => site,
    exchange: () => { requests++; return Promise.resolve({ status: 204, payload: null }) },
  })
  api.checkOperatorTransport()
  site = "http://chat.example.invalid/"
  await expect(api.signInOperator(7, "fixture", "simop", "fixture")).rejects.toThrow("HTTPS")
  expect(requests).toBe(0)
})

it("sends the operator password once in the dedicated request body and refuses redirects", async () => {
  let count = 0
  const api = createApi({
    site: () => "https://chat.example.invalid/",
    fetch: (url, init) => {
      count++
      expect(url).toBe("/api/networks/7/operator")
      expect(init?.method).toBe("POST")
      expect(init?.mode).toBe("same-origin")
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
  const api = createApi({ site: () => "http://[::1]:7478/", fetch: () => Promise.resolve(Response.json({ error: marker }, { status: 409 })) })
  const error = await api.signInOperator(7, "fixture", "simop", marker).catch((cause: unknown) => cause)
  expect(error instanceof ApiError && error.status === 409 && !error.message.includes(marker)).toBe(true)
})

it("refuses a saved On connect password before sending a network edit over remote HTTP", async () => {
  const api = createApi({ site: () => "http://chat.example.invalid/", fetch: () => { throw new Error("unexpected request") } })
  await expect(api.editNetwork(7, { name: "local", address: "irc.test", tls: true, nick: "test", account: "", website: "", onConnect: {
    enabled: true, revision: "", destination: undefined, saveOperator: true, operatorPassword: "disposable-password", rows: [{ text: "/oper alex ${secret:oper_password}" }], secrets: {},
  } })).rejects.toThrow("HTTPS")
})

it("allows disabling a bot template over HTTP and blocks sending a hidden message", async () => {
  let requests = 0
  const api = createApi({ site: () => "http://chat.example.invalid/", fetch: () => {
    requests++
    return Promise.resolve(Response.json({ error: "fixture" }, { status: 409 }))
  } })
  const edit = { name: "local", address: "irc.test", tls: true, nick: "test", account: "", website: "", onConnect: {
    enabled: false, revision: "v1", destination: undefined, saveOperator: false, operatorPassword: undefined, rows: [{ text: "/msg Gate login ${secret:bot}" }], secrets: {},
  } }
  await expect(api.editNetwork(7, edit)).rejects.toThrow("fixture")
  edit.onConnect.rows = [{ text: "/msg Gate disposable-hidden" }]
  await expect(api.editNetwork(7, edit)).rejects.toThrow("HTTPS")
  expect(requests).toBe(1)
})
