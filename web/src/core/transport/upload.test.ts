import { expect, it, vi } from "vitest"

import { ApiError, createApi } from "./http"

const saved = { url: "uploads/k3wq9d2mzp7abc5x/cat%20nap.png", name: "cat nap.png", size: 3 }

it("sends the file as it is, under its name, and reads the link against the address of this client", async () => {
  const requests: Array<{ url: string; method?: string; headers: unknown; body: unknown; timed: boolean }> = []
  const file = new Blob(["png"])
  const api = createApi({
    root: "/blabbrr",
    site: () => "https://chat.example/blabbrr/",
    fetch: (input, init) => {
      requests.push({ url: input as string, method: init?.method, headers: init?.headers, body: init?.body, timed: init?.signal instanceof AbortSignal })
      return Promise.resolve(Response.json(saved, { status: 201 }))
    },
  })
  expect(await api.upload({ name: "cat nap & co.png", size: 3, file })).toEqual({
    ...saved,
    url: "https://chat.example/blabbrr/uploads/k3wq9d2mzp7abc5x/cat%20nap.png",
  })
  expect(requests).toEqual([{
    url: "/blabbrr/api/uploads?name=cat+nap+%26+co.png&readBase=unverified&configuration=unverified",
    method: "POST",
    headers: { "X-Requested-With": "blabbrr", "Content-Type": "application/octet-stream" },
    body: file,
    timed: true,
  }])
})

it("keeps the link the server gives when it is already a whole address", async () => {
  for (const url of ["https://files.example/uploads/k3wq9d2mzp7abc5x/a.txt", "HTTP://files.example/uploads/k3wq9d2mzp7abc5x/a.txt"]) {
    const api = createApi({
      site: () => "https://chat.example/",
      exchange: () => Promise.resolve({ status: 201, payload: { ...saved, url } }),
    })
    expect((await api.upload({ name: "a.txt", size: 3, file: 7 })).url).toBe(url)
  }
})

it("hands the file to the platform and waits longer than for other requests", async () => {
  const seen: unknown[] = []
  const api = createApi({
    exchange: (method, path, options, timeoutMs) => {
      seen.push({ method, path, file: options.file, body: options.body, timeoutMs })
      return Promise.resolve({ status: 413, payload: { error: "the file is larger than the 25 MB this server takes" } })
    },
  })
  const refused = await api.upload({ name: "big.iso", size: 9, file: 41 }).catch((error: unknown) => error)
  expect(refused).toBeInstanceOf(ApiError)
  expect(refused).toMatchObject({ failure: "rejected", status: 413, message: "the file is larger than the 25 MB this server takes" })
  expect(seen).toEqual([{ method: "POST", path: "/api/uploads?name=big.iso&readBase=unverified&configuration=unverified", file: 41, body: undefined, timeoutMs: 600_000 }])
})

it("gives a large file more time, enough for a slow line", async () => {
  const waits: number[] = []
  const api = createApi({
    exchange: (_method, _path, _options, timeoutMs) => {
      waits.push(timeoutMs)
      return Promise.resolve({ status: 201, payload: saved })
    },
  })
  for (const size of [1, 19_200_000, 19_200_001, 2_000_000_000]) await api.upload({ name: "film.mkv", size, file: 1 })
  expect(waits).toEqual([600_000, 600_000, 601_000, 62_500_000])
})

it("keeps local hosting distinct from a legacy limit and fails closed on unknown policy", async () => {
  const read = (localHosting?: unknown) => createApi({
    exchange: () => Promise.resolve({ status: 200, payload: { username: "silt", uploadLimit: 256, localHosting } }),
  }).me()
  expect((await read()).localHosting).toBeUndefined()
  for (const readBase of ["chat", "https://example.test/irc/"]) {
    const policy = { status: "enabled", limit: 32, readBase }
    expect((await read(policy)).localHosting).toEqual(policy)
  }
  for (const invalid of [null, { status: "enabled", limit: 32 }, { status: "unknown", limit: 32 }]) {
    expect((await read(invalid)).localHosting).toEqual({ status: "unavailable", limit: 0 })
  }
})

it("binds built-in uploads to approval and distinguishes a changed destination from other conflicts", async () => {
  const approval = { readBase: "https://files.test/pub/", configuration: "first" }
  let code = "destination_changed"
  const api = createApi({
    exchange: (_, path) => {
      expect(path).toBe("/api/uploads?name=note&readBase=https%3A%2F%2Ffiles.test%2Fpub%2F&configuration=first")
      return Promise.resolve({ status: 409, payload: { code } })
    },
  })
  const send = () => api.upload({ name: "note", size: 3, file: 1 }, undefined, approval)
  await expect(send()).rejects.toMatchObject({ failure: "destinationChanged" })
  code = "other"
  await expect(send()).rejects.toMatchObject({ failure: "rejected" })
})

it("accepts only the expected public read address and aborts the browser request", async () => {
  let url = "https://files.test/pub/" + saved.url
  let signal: AbortSignal | null | undefined
  let cancel: (() => void) | undefined
  const api = createApi({
    site: () => "https://chat.test/",
    fetch: (_, init) => {
      signal = init?.signal
      expect(init?.redirect).toBe("error")
      return Promise.resolve(Response.json({ ...saved, url }, { status: 201 }))
    },
  })
  const file = { name: saved.name, size: 3, file: new Blob(["png"]) }
  const transfer = () => api.upload(file, abort => { cancel = abort }, { readBase: "https://files.test/pub/" })
  expect((await transfer()).url).toBe(url)
  cancel?.()
  expect(signal?.aborted).toBe(true)
  for (url of [saved.url, "https://other.test/" + saved.url, "https://files.test/pub/api/uploads", "https://files.test/pub/" + saved.url + "\nmore"]) {
    await expect(transfer()).rejects.toMatchObject({ failure: "malformed" })
  }
})

it("checks the bytes to send and the size the server accepted", async () => {
  let requests = 0
  const api = createApi({
    fetch: () => {
      requests++
      return Promise.resolve(Response.json({ ...saved, size: 4 }, { status: 201 }))
    },
  })
  const file = { name: saved.name, size: 3, file: new Blob(["png"]) }
  await expect(api.upload({ ...file, size: 2 }, undefined, { readBase: "chat" })).rejects.toMatchObject({ failure: "rejected" })
  expect(requests).toBe(0)
  await expect(api.upload(file, undefined, { readBase: "chat" })).rejects.toMatchObject({ failure: "malformed" })
  expect(requests).toBe(1)
})

it.each(["https://put.test/", "https://[::ffff:192.0.2.1]/"])("grants one prepared upload to %s and shares only Chibisafe's stored filename, including duplicates", async uploadBase => {
  const version = { id: "photos", configuration: "endpoint", credential: "first" }
  const destination = { version, service: "chibisafe", name: "Photos", uploadBase, readBase: "https://get.test/files/", allowed: true, credential: "saved" as const }
  const file = { name: "photo.png", size: 3, type: "image/png", file: new Blob(["png"]) }
  let filename = "random.png"
  let status = 201
  let transfers = 0
  const api = createApi({ site: () => "https://chat.test/", fetch: async (url, init) => {
    if (url === "/api/upload-destinations/photos/grant") {
      expect(JSON.parse(init?.body as string)).toEqual({ version, size: 3, mediaType: "image/png" })
      return Response.json({ ...destination, apiKey: "marker" })
    }
    transfers++
    expect(url).toBe(uploadBase + "api/v1/upload")
    expect(init).toMatchObject({ credentials: "omit", redirect: "error", referrerPolicy: "no-referrer", cache: "no-store" })
    expect(init?.headers).toEqual({ "X-API-Key": "marker" })
    expect(await ((init?.body as FormData).get("file") as Blob).text()).toBe("png")
    return Response.json({ filename, url: "https://put.test/management" }, { status })
  } })
  let current = true
  const send = () => api.upload(file, undefined, undefined, { destination, current: () => current })
  expect((await send()).url).toBe("https://get.test/files/random.png")
  status = 200
  expect((await send()).url).toBe("https://get.test/files/random.png")
  current = false
  await expect(send()).rejects.toThrow()
  expect(transfers).toBe(2)
  current = true
  for (filename of ["", "../key", "x%2Fy", "https://bad.test/", "x?a", "a\n", "marker.png", "a".repeat(65536)]) await expect(send()).rejects.toThrow()
  status = 401
  await expect(send()).rejects.toMatchObject({ failure: "rejected" })
})

it.each(["web", "Rune"])("protects key saves and grants on the current chat connection in %s", async client => {
  const version = { id: "p", configuration: "first", credential: "one" }
  const change = { name: "Photos", service: "chibisafe", uploadBase: "https://put.test/", readBase: "https://get.test/" }
  const destination = { ...change, version, credential: "saved" as const, allowed: true }
  const calls: string[] = []
  const reply = (path: string) => {
    calls.push(path)
    if (path.endsWith("/grant")) return { ...destination, apiKey: "marker" }
    if (path.startsWith(change.uploadBase)) return { filename: "saved.png" }
    return destination
  }
  let site = "http://chat.test/team/"
  const api = createApi({
    site: () => site,
    ...(client === "web"
      ? { fetch: url => Promise.resolve(Response.json(reply(url as string))) }
      : { exchange: (_, path) => Promise.resolve({ status: 200, payload: reply(path) }) }),
  })
  const save = () => api.saveDestination({ ...change, apiKey: "marker" })
  const file = { name: "a.png", size: 3, file: client === "web" ? new Blob(["png"]) : 42 }
  const upload = () => api.upload(file, undefined, undefined, { destination, current: () => true })
  await expect(save()).rejects.toThrow("HTTPS before saving")
  await expect(api.saveDestination({ ...change, version, apiKey: "replacement" })).rejects.toThrow("HTTPS")
  await expect(upload()).rejects.toThrow("HTTPS before uploading")
  expect(calls).toEqual([])
  await api.saveDestination({ ...change, version, apiKey: "" })
  expect(calls.splice(0)).toEqual(["/api/upload-destinations/p"])
  for (site of ["https://chat.test/team/", "http://127.0.0.1:7478/", "http://[::1]:7478/team/"]) {
    expect(await save()).toEqual(destination)
    expect((await upload()).url).toBe("https://get.test/saved.png")
    expect(calls.splice(0)).toEqual(["/api/upload-destinations", "/api/upload-destinations/p/grant", "https://put.test/api/v1/upload"])
  }
})

it("only gives Zipline the approved token and accepts one public file under its read base", async () => {
  const version = { id: "team", configuration: "first", credential: "one" }
  const uploadBase = "https://put.test/zip/"
  const readBase = "https://get.test/files/"
  const destination = { version, service: "zipline", name: "Team", uploadBase, readBase, allowed: true, credential: "saved" as const }
  const file = { name: "photo.webp", size: 3, cleaned: "image/webp" as const, file: new Blob(["png"]) }
  const grant = { version, service: "zipline", uploadBase, readBase, token: "secret-marker" }
  let answer: unknown = grant
  let filename = "abc.webp"
  let url = readBase + filename
  let status = 200
  let current = true
  let transfers = 0
  let requests = 0
  let site = "http://chat.test/"
  const api = createApi({ site: () => site, fetch: async (target, init) => {
    requests++
    if (target === "/api/upload-destinations/team/grant") {
      expect(JSON.parse(init?.body as string)).toEqual({ version, size: 3, mediaType: "image/webp" })
      return Response.json(answer)
    }
    transfers++
    expect(target).toBe(uploadBase + "api/upload")
    expect(init).toMatchObject({ method: "POST", credentials: "omit", redirect: "error", referrerPolicy: "no-referrer", cache: "no-store" })
    expect(init?.headers).toEqual({ Authorization: grant.token })
    expect(await ((init?.body as FormData).get("file") as Blob).text()).toBe("png")
    return Response.json({ files: [{ name: filename, url }], error: grant.token }, { status })
  } })
  const send = () => api.upload(file, undefined, undefined, { destination, current: () => current })
  await expect(api.saveDestination({ ...destination, apiKey: grant.token })).rejects.toThrow("HTTPS")
  await expect(send()).rejects.toThrow("HTTPS")
  expect(requests).toBe(0)
  site = "https://chat.test/"
  expect(await send()).toEqual({ name: file.name, size: 3, url })
  current = false
  await expect(send()).rejects.toThrow()
  current = true
  for (answer of [{ ...grant, version: { ...version, credential: "two" } }, { ...grant, version: { ...version, configuration: "two" } },
    { ...grant, uploadBase: readBase }, { ...grant, readBase: uploadBase }, { ...grant, service: "chibisafe", apiKey: "wrong" }]) {
    await expect(send()).rejects.toThrow()
  }
  expect(transfers).toBe(1)
  answer = grant
  for (url of ["http://get.test/files/abc.webp", "https://put.test/zip/api/upload", "https://user@get.test/files/abc.webp",
    "https://get.test/files/%2e%2e/abc.webp", readBase + "abc.webp?token=secret-marker", readBase + "abc.webp#x", readBase + "abc.webp\n", readBase + "other.webp"]) {
    await expect(send()).rejects.toMatchObject({ failure: "malformed" })
  }
  for (url of ["https://get.test/files2/abc.webp", "https://get.test/u/abc.webp", "https://get.test/files/sub/abc.webp"]) {
    await expect(send()).rejects.toMatchObject({ failure: "publicUrlMismatch" })
  }
  for (filename of ["2026-12-17_22:14:44.txt", "A cute cat.txt", "猫.png"]) {
    url = "https://GET.test/files/" + encodeURIComponent(filename)
    expect((await send()).url).toBe(url)
  }
  for (filename of ["secret-marker.txt", "../photo.jpg", "a%2fb", "a\\b", "a\nb", ".", ".."]) {
    url = readBase + encodeURIComponent(filename)
    await expect(send()).rejects.toMatchObject({ failure: "malformed" })
  }
  destination.readBase = grant.readBase = "https://get.test/"
  filename = "abc.webp"
  for (url of ["https://get.test/api/abc.webp", "https://get.test/dashboard/abc.webp"]) {
    await expect(send()).rejects.toMatchObject({ failure: "malformed" })
  }
  url = "https://get.test/other/abc.webp"
  await expect(send()).rejects.toMatchObject({ failure: "publicUrlMismatch" })
  url = "https://get.test/u/abc"
  expect((await send()).url).toBe(url)
  status = 201
  await expect(send()).rejects.toMatchObject({ failure: "malformed" })
  status = 401
  await expect(send()).rejects.toThrow("Zipline token")
  status = 400
  await expect(send()).rejects.toThrow("file type")
  status = 413
  await expect(send()).rejects.toThrow("size limit")
})

it("reports a public file URL mismatch when Zipline returns a valid link on another domain", async () => {
  const endpoint = {
    version: { id: "tailnet", configuration: "first", credential: "one" },
    service: "zipline",
    uploadBase: "https://zipline.example.ts.net/",
    readBase: "https://zipline.example.ts.net/",
  }
  const grant = { ...endpoint, token: "synthetic-token" }
  const destination = { ...endpoint, name: "Zipline", allowed: true, credential: "saved" as const }
  let url = "https://files.example.com/u/photo.webp"
  const api = createApi({
    site: () => "https://chat.example.com/",
    fetch: target => {
      if (target === "/api/upload-destinations/tailnet/grant") return Promise.resolve(Response.json(grant))
      return Promise.resolve(Response.json({ files: [{ name: "photo.webp", url }] }))
    },
  })
  const file = { name: "photo.webp", size: 3, file: new Blob(["abc"]) }
  const send = () => api.upload(file, undefined, undefined, { destination, current: () => true })
  for (url of [
    "https://files.example.com/u/photo.webp",
    "https://files.example.com/u/photo",
    "https://files.example.com/photo.webp",
  ]) {
    await expect(send()).rejects.toMatchObject({ failure: "publicUrlMismatch" })
  }
  for (url of [
    "http://files.example.com/u/photo.webp",
    "https://files.example.com/api/photo.webp",
    "https://files.example.com/dashboard/photo.webp",
    "https://files.example.com/u/other.webp",
    "https://files.example.com/u/photo.webp?token=synthetic-token",
  ]) {
    await expect(send()).rejects.toMatchObject({ failure: "malformed" })
  }
})

it.each([
  ["abc.txt", "abc.txt"],
  ["Bob's photo.txt", "u/Bob's%20photo.txt"],
  ["#1 + new! 🐈.txt", "%231%20%2B%20new!%20%F0%9F%90%88.txt"],
])("accepts Zipline’s signed-out link for %s on the approved origin", async (name, path) => {
  const endpoint = {
    version: { id: "p", configuration: "first", credential: "one" },
    service: "zipline", uploadBase: "https://put.test/", readBase: "https://get.test:443/",
  }
  const grant = { ...endpoint, token: "synthetic-token" }
  const destination = { ...endpoint, name: "Team", allowed: true, credential: "saved" as const }
  const url = "https://get.test/" + path
  const api = createApi({ site: () => "https://chat.test/", fetch: target => {
    if (target === "/api/upload-destinations/p/grant") return Promise.resolve(Response.json(grant))
    expect(target).toBe("https://put.test/api/upload")
    return Promise.resolve(Response.json({ files: [{ name, url }] }))
  } })
  const file = { name, size: 3, file: new Blob(["abc"]) }
  expect(await api.upload(file, undefined, undefined, { destination, current: () => true })).toEqual({ name, size: 3, url })
})

it("sends one raw PUT to the approved bucket, keeping its query out of the draft", async () => {
  const version = { id: "s", configuration: "v1", credential: "c1" }
  const uploadBase = "https://put.test/"
  const readBase = "https://get.test/photos/"
  const destination = { version, service: "s3", name: "Team", uploadBase, readBase, allowed: true, credential: "saved" as const, bucket: "team", region: "auto", addressing: "virtual" }
  const file = { name: "photo.webp", size: 3, cleaned: "image/webp" as const, file: new Blob(["png"]) }
  const key = "ABCDEFGHIJKLMNOPQRSTUVWXYZ.webp"
  const target = "https://team.put.test/" + key + "?X-Amz-Signature=marker"
  const grant = { version, service: "s3", uploadBase, readBase, putUrl: target, expiresIn: 300, disposition: "inline; filename=photo.webp" }
  let puts = 0
  let delay = 0
  let now = Date.now() + 600000
  const clock = vi.spyOn(Date, "now").mockImplementation(() => now)
  let site = "http://chat.test/"
  const api = createApi({ site: () => site, fetch: async (url, init) => {
    if (url === "/api/upload-destinations/s/grant") {
      expect(JSON.parse(init?.body as string)).toEqual({ version, name: file.name, size: 3, mediaType: "image/webp" })
      now += delay
      return Response.json(grant)
    }
    puts++
    expect(url).toBe(target)
    expect(init).toMatchObject({ method: "PUT", credentials: "omit", redirect: "error", referrerPolicy: "no-referrer", cache: "no-store" })
    expect(init?.headers).toEqual({ "Content-Type": "image/webp", "Content-Disposition": grant.disposition })
    expect(init?.body).toBe(file.file)
    expect(await file.file.text()).toBe("png")
    return new Response(null)
  } })
  const send = () => api.upload(file, undefined, undefined, { destination, current: () => true })
  await expect(api.saveDestination({ ...destination, sessionToken: "marker" })).rejects.toThrow("HTTPS")
  await expect(send()).rejects.toThrow("HTTPS")
  site = "https://chat.test/"
  expect(await send()).toEqual({ name: file.name, size: 3, url: readBase + key })
  await expect(api.upload({ ...file, size: 5 * 1024 ** 3 + 1 }, undefined, undefined, { destination, current: () => true })).rejects.toThrow("5 GiB")
  delay = 300000
  await expect(send()).rejects.toThrow("expired")
  clock.mockRestore()
  grant.expiresIn = 0
  await expect(send()).rejects.toThrow()
  grant.expiresIn = 300
  for (grant.putUrl of [target.replace("team.", ""), target.replace(key, "../other"), target.replace(key, key + "/extra"), target.replace("https:", "http:")]) {
    await expect(send()).rejects.toThrow()
  }
  expect(puts).toBe(1)
})
