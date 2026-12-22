import { expect, it } from "vitest"

import { createApi } from "./http"

const answering = (status: number, payload: unknown) => createApi({ exchange: () => Promise.resolve({ status, payload }) })
const update = { failure: "outdated", message: "This needs a newer version of blabbrr. Update or reload blabbrr." }

it("asks for an update when a strict answer has an unknown value, and not when it is damaged", async () => {
  await expect(answering(200, { state: "queued" }).cleanupStatus()).rejects.toMatchObject(update)
  await expect(answering(200, { total: 1 }).cleanupStatus()).rejects.toMatchObject({ failure: "malformed" })
  await expect(answering(200, null).storage()).rejects.toMatchObject({ failure: "malformed" })
})

const edit = { name: "Other", address: "irc.example.invalid:6697", tls: true, nick: "silt", account: "", website: "" }

it("refuses a warning it does not know before a network edit or a leave", async () => {
  const revoke = { code: "autobrr_revoke", network: "Simnet", revision: "A".repeat(32) }
  await expect(answering(409, revoke).editNetwork(1, edit)).rejects.toMatchObject({ name: "ApiError", network: "Simnet", failure: "rejected" })
  await expect(answering(409, { ...revoke, code: "history_erase" }).editNetwork(1, edit)).rejects.toMatchObject(update)
  await expect(answering(409, { error: "the network changed" }).editNetwork(1, edit)).rejects.toMatchObject({ failure: "rejected", message: "the network changed" })
})

it("gives no card for a link preview of an unknown kind", async () => {
  await expect(answering(200, { link: "https://trail.test/", site: "trail.test", kind: "video", title: "Trail" }).linkPreview(1, "https://trail.test/")).resolves.toBeNull()
})
