import { expect, it } from "vitest"

import { ApiError, createApi, type Api } from "./http"

const marker = "disposable-password"
const credentials = { username: "silt", password: marker }

const requests: [name: string, path: string, send: (api: Api) => Promise<unknown>][] = [
  ["sign-in", "/api/auth/login", api => api.signIn({ ...credentials, rememberMe: true })],
  ["setup", "/api/auth/setup", api => api.setUp(credentials)],
  ["password change", "/api/auth/password", api => api.changePassword(marker, "disposable-replacement")],
]

const remote = [
  "http://chat.example.invalid/",
  "http://192.0.2.10:7478/blabbrr/",
  "http://100.64.0.10:7478/",
  "http://127.0.0.1.example.invalid/",
  "http://localhost:7478/",
  "http://[2001:db8::1]/",
  "http://[::ffff:7f00:1]:7478/",
  "",
]

const secure = [
  "https://chat.example.invalid/blabbrr/",
  "https://192.0.2.10:7478/",
  "http://127.0.0.1:7478/",
  "http://127.8.9.10/blabbrr/",
  "http://[::1]:7478/",
]

function connect(site: string) {
  const sent: { path: string; body: unknown }[] = []
  const api = createApi({
    site: () => site,
    exchange: (_method, path, { body }) => {
      sent.push({ path, body })
      return Promise.resolve({ status: 200, payload: { username: "silt", uploadLimit: 0 } })
    },
  })
  return { api, sent }
}

it.each(requests.flatMap(([name, , send]) => remote.map(site => [name, site, send] as const)))("refuses %s at %s before any request", async (_name, site, send) => {
  const { api, sent } = connect(site)
  const refusal = await send(api).catch((error: unknown) => error)
  expect(refusal).toBeInstanceOf(ApiError)
  expect(refusal).toMatchObject({ failure: "rejected", status: 0 })
  expect((refusal as ApiError).message).toMatch(/HTTPS|127\.0\.0\.1/)
  expect((refusal as ApiError).message.includes(marker)).toBe(false)
  expect(api.secure()).toBe(false)
  expect(sent).toEqual([])
})

it.each(requests.flatMap(([name, path, send]) => secure.map(site => [name, site, path, send] as const)))("allows %s at %s", async (_name, site, path, send) => {
  const { api, sent } = connect(site)
  await expect(send(api)).resolves.toMatchObject({ username: "silt" })
  expect(api.secure()).toBe(true)
  expect(sent.map(request => request.path)).toEqual([path])
  expect(JSON.stringify(sent[0]?.body).includes(marker)).toBe(true)
})

it("tells each form how to continue", async () => {
  const reasons = async (site: string) => Promise.all(requests.map(([, , send]) => send(connect(site).api).then(String, (error: unknown) => (error as Error).message)))
  expect(await reasons("http://192.0.2.10:7478/")).toEqual([
    "Connect over HTTPS to sign in with a password. See “Access from other devices” in the README.",
    "Connect over HTTPS to create your account, or run “blabbrr create-user” on the server. See “Access from other devices” in the README.",
    "Connect over HTTPS to change your password. See “Access from other devices” in the README.",
  ])
  expect(await reasons("http://localhost:7478/")).toEqual([
    "Use 127.0.0.1 instead of localhost to sign in with a password.",
    "Use 127.0.0.1 instead of localhost to create your account.",
    "Use 127.0.0.1 instead of localhost to change your password.",
  ])
})

it("asks for a lasting sign-in only when the client does", async () => {
  const { api, sent } = connect("https://chat.example.invalid/")
  const code = { code: "fixture", verifier: "fixture" }
  await api.setUp(credentials)
  await api.signIn({ ...credentials, rememberMe: true })
  await api.setUp({ ...credentials, lasting: true })
  await api.signIn({ ...credentials, rememberMe: true, lasting: true })
  await api.signIn({ ...code, rememberMe: true, lasting: true })
  expect(sent.map(request => request.body)).toEqual([
    credentials,
    { ...credentials, rememberMe: true },
    { ...credentials, lasting: true },
    { ...credentials, rememberMe: true, lasting: true },
    { ...code, rememberMe: true, lasting: true },
  ])
})

it("redeems an OpenID Connect code over plain HTTP", async () => {
  const { api, sent } = connect("http://192.0.2.10:7478/")
  await expect(api.signIn({ code: "fixture", verifier: "fixture", rememberMe: false })).resolves.toMatchObject({ username: "silt" })
  expect(sent.map(request => request.path)).toEqual(["/api/auth/oidc/rune/redeem"])
})

it("checks the request target instead of the page in the browser", async () => {
  let sent = 0
  const answer = () => {
    sent++
    return Promise.resolve(Response.json({ username: "silt", uploadLimit: 0 }))
  }
  const crossed = createApi({ root: "http://192.0.2.10:7478", site: () => "https://chat.example.invalid/", fetch: answer })
  const page = createApi({ root: "/blabbrr", site: () => "http://192.0.2.10:7478/blabbrr/", fetch: answer })
  for (const [, , send] of requests) {
    await expect(send(crossed)).rejects.toThrow("HTTPS")
    await expect(send(page)).rejects.toThrow("HTTPS")
  }
  expect(sent).toBe(0)
})
