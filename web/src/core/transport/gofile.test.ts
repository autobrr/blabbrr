import { expect, it } from "vitest"

import { ApiError, createApi } from "./http"

const version = { id: "guest", configuration: "fixed", credential: "one" }
const endpoint = { version, service: "gofile", uploadBase: "https://upload.gofile.io/", readBase: "https://gofile.io/d/" }
const destination = { ...endpoint, name: "Quick share", allowed: true, credential: "none" as const }
const file = { name: "photo.webp", size: 3, cleaned: "image/webp" as const, file: new Blob(["png"]) }
const marker = "synthetic-guest-marker"
const page = endpoint.readBase + "AB12cd34"
const success = { status: "ok", data: { downloadPage: page, parentFolderCode: "AB12cd34", guestToken: marker } }
const path = "/api/upload-destinations/guest/"

it("uploads only the file in a new Gofile folder and saves the first token privately before the next grant", async () => {
  const calls: string[] = []
  let token: string | undefined
  const api = createApi({ site: () => "https://chat.test/", fetch: (input, init) => {
    calls.push(input as string)
    if (input === path + "grant") {
      expect(JSON.parse(init?.body as string)).toEqual({ version, size: 3, mediaType: "image/webp" })
      return Promise.resolve(Response.json({ ...endpoint, token }))
    }
    if (input === path + "guest") {
      expect(init).toMatchObject({ method: "POST", cache: "no-store", mode: "same-origin", redirect: "error" })
      expect(JSON.parse(init?.body as string)).toEqual({ version, token: marker })
      token = marker
      return Promise.resolve(new Response(null, { status: 204 }))
    }
    expect(init).toMatchObject({ credentials: "omit", redirect: "error", referrerPolicy: "no-referrer", cache: "no-store" })
    expect([...new Headers(init?.headers)]).toEqual(token ? [["authorization", "Bearer " + marker]] : [])
    expect([...(init?.body as FormData).keys()]).toEqual(["file"])
    return Promise.resolve(Response.json(success))
  } })
  for (let i = 0; i < 2; i++) {
    expect(await api.upload(file, undefined, undefined, { destination, current: () => true })).toEqual({ name: file.name, size: 3, url: page })
  }
  expect(calls).toEqual([path + "grant", endpoint.uploadBase + "uploadfile", path + "guest", path + "grant", endpoint.uploadBase + "uploadfile"])
})

it("keeps a confirmed link on save failure and ignores a stale or unreadable result", async () => {
  let current = true
  let response: unknown = success
  let save = 500
  let saves = 0
  let grant: typeof endpoint & { token?: string } = endpoint
  let received = 0
  let beforeReturn = () => {}
  const api = createApi({ site: () => "https://chat.test/", exchange: (_, target) => {
    if (target === path + "grant") return Promise.resolve({ status: 200, payload: grant })
    if (target === path + "guest") {
      saves++
      if (save === 0) return Promise.reject(new ApiError("offline", marker))
      return Promise.resolve({ status: save, payload: { error: marker } })
    }
    received++
    beforeReturn()
    return Promise.resolve({ status: 200, payload: response })
  } })
  const send = () => api.upload(file, undefined, undefined, { destination, current: () => current })
  const saved = await send()
  expect(saved.url).toBe(page)
  expect(saved.notice).toMatch(/Could not save/)
  save = 0
  const unknown = await send()
  expect(unknown.url).toBe(page)
  expect(unknown.notice).toMatch(/couldn’t confirm/)
  expect(unknown.notice).not.toContain(marker)
  for (save of [401, 403, 409]) {
    await expect(send()).rejects.toMatchObject({ failure: "malformed", status: save })
  }
  save = 204
  beforeReturn = () => { current = false }
  await expect(send()).rejects.toThrow()
  beforeReturn = () => {}
  current = true
  for (const downloadPage of [page + "\n", page + "?token=" + marker, page + "/edit", "https://gofile.io@wrong.test/d/AB12cd34",
    "https://upload.gofile.io/uploadfile", "http://gofile.io/d/AB12cd34", endpoint.readBase + "other123"]) {
    response = { ...success, data: { ...success.data, downloadPage } }
    await expect(send()).rejects.toMatchObject({ failure: "malformed" })
  }
  expect(saves).toBe(5)
  grant = { ...endpoint, token: marker }
  response = { status: "error-token", data: success.data }
  const count = received
  await expect(send()).rejects.toThrow("Reset guest account")
  expect(received).toBe(count + 1)
  response = { status: "error-limits" }
  await expect(send()).rejects.toThrow("storage")
  expect(saves).toBe(5)
})

it("refuses a substituted Gofile host, missing saved token or stale version before dispatch", async () => {
  let grant: unknown
  let transfers = 0
  const api = createApi({ site: () => "https://chat.test/", exchange: (_, target) => {
    if (target !== path + "grant") transfers++
    return Promise.resolve({ status: 200, payload: grant })
  } })
  for (grant of [endpoint, { ...endpoint, token: marker, version: { ...version, credential: "reset" } },
    { ...endpoint, token: marker, version: { ...version, configuration: "new" } },
    { ...endpoint, token: marker, uploadBase: "https://wrong.test/" }]) {
    const saved = { ...destination, credential: "saved" as const }
    await expect(api.upload(file, undefined, undefined, { destination: saved, current: () => true })).rejects.toThrow()
  }
  expect(transfers).toBe(0)
})

it("keeps both links in a first-upload race and ignores a late guest save response", async () => {
  let current = true
  const winner = Promise.withResolvers<undefined>()
  let saved = ""
  const api = createApi({ site: () => "https://chat.test/", exchange: async (_, target, options) => {
    if (target === path + "grant") return { status: 200, payload: { ...endpoint, token: saved || undefined } }
    if (target === path + "guest") {
      const { token } = options.body as { token: string }
      if (!saved) saved = token
      else winner.resolve(undefined)
      await winner.promise
      if (token.endsWith("CCC00003")) current = false
      return { status: 204, payload: null }
    }
    const code = options.provider && "name" in options.provider ? options.provider.name : ""
    return { status: 200, payload: { status: "ok", data: {
      parentFolderCode: code, downloadPage: endpoint.readBase + code, guestToken: marker + code,
    } } }
  } })
  const send = (name: string) => api.upload({ ...file, name }, undefined, undefined, { destination, current: () => current })
  const names = ["AAA00001", "BBB00002"] as const
  expect(await Promise.all(names.map(send))).toEqual(names.map(name => ({ name, size: 3, url: endpoint.readBase + name })))
  expect(saved).toBe(marker + names[0])
  saved = ""
  await expect(send("CCC00003")).rejects.toThrow()
})
