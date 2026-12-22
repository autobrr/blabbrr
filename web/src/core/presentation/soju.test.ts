import { expect, it } from "vitest"

import { initialSojuLogin, sojuLogin, sojuPicker } from "./soju"
import { trackerWording } from "./wording"

const network = { name: "Harbor", state: "connected", nick: "silt", host: "irc.example.test", added: false }

it("starts with TLS and masks only the password", () => {
  expect(initialSojuLogin.tls).toBe(true)
  const form = sojuLogin(false, trackerWording)
  expect(form.fields.filter((field) => field.kind === "input" && field.secret).map((field) => field.key)).toEqual(["password"])
  expect(sojuLogin(true, trackerWording)).toMatchObject({ action: "Asking soju", disabled: true })
})

it("only submits checked networks that have yet to be added", () => {
  const existing = { ...network, name: "Lantern", added: true }
  const rows = [existing, network]
  const skipped = new Set(["Lantern"])
  const choose = sojuPicker(rows, "silt", skipped, false, trackerWording)
  expect(choose.names).toEqual(["Harbor"])
  expect(choose.rows[0]).toMatchObject({ checked: true, added: true })
  expect(sojuPicker(rows, "silt", skipped, true, trackerWording)).toMatchObject({ disabled: true, action: "Importing" })
  skipped.add("Harbor")
  expect(sojuPicker(rows, "silt", skipped, false, trackerWording)).toMatchObject({ disabled: true, names: [] })
  expect(sojuPicker([], "silt", skipped, false, trackerWording)).toMatchObject({ disabled: true, hint: "soju has no networks for this user yet." })
  expect(sojuPicker([existing], "silt", skipped, false, trackerWording)).toMatchObject({ disabled: true, hint: "blabbrr already has every network that soju has." })
})
