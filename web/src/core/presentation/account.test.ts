import { expect, it } from "vitest"

import { gatePanel, gateProblem } from "./account"

it("keeps setup fields and the remember choice separate during submission", () => {
  for (const checking of [true, false]) {
    const login = gatePanel("locked", checking)
    expect(login.fields.map((f) => f.name)).toEqual(["username", "password"])
    expect(login.remember).toBe("Stay signed in on this device")
    expect(login.action).toBe(checking ? "Signing in" : "Sign in")
    const setup = gatePanel("setup", checking)
    expect(setup.fields.map((f) => f.name)).toEqual(["username", "password", "again"])
    expect(setup.remember).toBeUndefined()
    expect(setup.action).toBe(checking ? "Creating the account" : "Create account")
    expect([login.disabled, setup.disabled]).toEqual([checking, checking])
  }
})

it("offers OpenID Connect only when signing in to a configured account", () => {
  expect(gatePanel("locked", false, true).oidc?.action).toBe("Sign in with OpenID Connect")
  expect(gatePanel("locked", false).oidc).toBeUndefined()
  expect(gatePanel("setup", false, true).oidc).toBeUndefined()
})

it("checks the first incomplete field and requires matching passwords only for setup", () => {
  for (const username of [0, 3]) for (const password of [0, 1, 7, 8, 9]) {
    for (const again of [0, 7, 8, 9]) for (const same of [true, false]) {
      const lengths = { username, password, again }
      expect(gateProblem("locked", lengths, same)?.field).toBe(!username ? "username" : !password ? "password" : undefined)
      expect(gateProblem("setup", lengths, same)?.field).toBe(!username ? "username" : password < 8 ? "password" : again < 8 || !same ? "again" : undefined)
    }
  }
})
