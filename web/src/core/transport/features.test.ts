import { describe, expect, it } from "vitest"

import { createApi } from "./http"

const needs = {
  pins: ["setRelay"],
  fullQuotes: ["send.1.quote=always"],
  silentMessages: ["send.1.follow=true"],
  invites: ["editNetwork.1.invites.*.text"],
  imageEdge: ["changePreferences.0.imageEdge=1024"],
  hover: ["changePreferences.0.gifPlayback"],
}
const refused = "Update the blabbrr server to use this."
const edit = { name: "", address: "", tls: true, nick: "", account: "", website: "" }

function rig() {
  const requests: [string, unknown][] = []
  const api = createApi({
    needs,
    exchange: (_, path, { body }) => {
      requests.push([path, body])
      return Promise.reject(new Error("sent"))
    },
  })
  return { api, requests }
}

describe("requests that need a server feature", () => {
  it("sends everything while no list applies", async () => {
    const { api, requests } = rig()
    expect(Object.values(api.support(null))).toEqual(Object.keys(needs).map(() => true))
    await expect(api.setRelay(1, "relay", true)).rejects.toThrow("sent")
    await expect(api.send(1, { text: "hi", clientTag: "a", quote: "always" })).rejects.toThrow("sent")
    expect(requests).toHaveLength(2)
  })

  it("answers with a plain yes or no for each feature", () => {
    const { api } = rig()
    expect(api.support(["pins", "unknown"])).toEqual({ pins: true, fullQuotes: false, silentMessages: false, invites: false, imageEdge: false, hover: false })
  })

  it("names the one list that a reset sorts", async () => {
    const { api, requests } = rig()
    await expect(api.resetConversations(null)).rejects.toThrow("sent")
    await expect(api.resetConversations(7)).rejects.toThrow("sent")
    expect(requests).toEqual([
      ["/api/conversations/reset", { list: "direct" }],
      ["/api/conversations/reset", { list: "channels", network: 7 }],
    ])
  })

  it("changes a pin through the request that moves conversations", async () => {
    const { api, requests } = rig()
    await expect(api.pinConversation(4, { from: "direct", to: "pinned", restore: true })).rejects.toThrow("sent")
    await expect(api.pinConversation(4, { from: "pinned", to: "direct", view: "direct", before: 5 })).rejects.toThrow("sent")
    expect(requests).toEqual([
      ["/api/buffers/4/place", { from: "direct", to: "pinned", restore: true }],
      ["/api/buffers/4/place", { from: "pinned", to: "direct", view: "direct", before: 5 }],
    ])
  })

  it("refuses a method, choice or nested field before anything is sent", async () => {
    const { api, requests } = rig()
    api.support([])
    await expect(api.setRelay(1, "relay", true)).rejects.toThrow(refused)
    await expect(api.send(1, { text: "hi", clientTag: "a", quote: "always" })).rejects.toMatchObject({ failure: "rejected", retryable: false })
    await expect(api.send(1, { text: "hi", clientTag: "a", follow: true })).rejects.toThrow(refused)
    await expect(api.editNetwork(1, { ...edit, invites: [{ id: "1" }, { text: "/join" }] })).rejects.toThrow(refused)
    expect(requests).toEqual([])
  })

  it("still sends the older part of the same method", async () => {
    const { api, requests } = rig()
    api.support([])
    await expect(api.send(1, { text: "hi", clientTag: "a", quote: "never", follow: undefined })).rejects.toThrow("sent")
    await expect(api.editNetwork(1, { ...edit, invites: [{ id: "1" }] })).rejects.toThrow("sent")
    expect(requests).toHaveLength(2)
  })

  it("saves the older settings of a change that also holds a newer one", async () => {
    const { api, requests } = rig()
    api.support([])
    await expect(api.changePreferences({ linkPreviews: false, gifPlayback: "automatic", imageEdge: 1024 })).rejects.toThrow("sent")
    await expect(api.changePreferences({ imageEdge: 2048 })).rejects.toThrow("sent")
    await expect(api.changePreferences({ gifPlayback: "automatic" })).rejects.toThrow(refused)
    expect(requests).toEqual([["/api/preferences", { linkPreviews: false }], ["/api/preferences", { imageEdge: 2048 }]])
  })

  it("treats a newer request as offline until a new server has sent its list", async () => {
    const { api, requests } = rig()
    api.support(["pins", "hover"])
    api.awaitSupport()
    const offline = { failure: "offline", retryable: true, message: "The server cannot be reached." }
    await expect(api.setRelay(1, "relay", true)).rejects.toMatchObject(offline)
    await expect(api.changePreferences({ linkPreviews: false, gifPlayback: "automatic" })).rejects.toMatchObject(offline)
    expect(requests).toEqual([])
    await expect(api.changePreferences({ linkPreviews: false })).rejects.toThrow("sent")
    api.support(["pins"])
    await expect(api.setRelay(1, "relay", true)).rejects.toThrow("sent")
  })

  it("follows a new list", async () => {
    const { api } = rig()
    api.support([])
    await expect(api.setRelay(1, "relay", true)).rejects.toThrow(refused)
    api.support(["pins"])
    await expect(api.setRelay(1, "relay", true)).rejects.toThrow("sent")
  })
})

describe("reading the version of a server", () => {
  const answering = (status: number, payload: unknown) => createApi({ exchange: () => Promise.resolve({ status, payload }) }).serverVersion()

  it("reads the version, the minimum client version and the features", async () => {
    const version = { version: "1.4.0", minimumClientVersion: "1.0.0", features: ["pins"] }
    expect(await answering(200, version)).toEqual(version)
  })

  it("recognizes a blabbrr server from before the endpoint", async () => {
    expect(await answering(404, { error: "no such endpoint" })).toBeNull()
  })

  it.each([[404, null], [404, { error: "not found" }], [404, { error: "no such endpoint", service: "gateway" }], [502, null], [504, null], [401, { error: "no such endpoint" }], [200, {}]])("makes no claim about the version on %s %j", async (status, payload) => {
    await expect(answering(status, payload)).rejects.toMatchObject({ name: "ApiError" })
  })
})
