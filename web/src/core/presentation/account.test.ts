import { expect, it } from "vitest"

import { accountPanel, gatePanel, gateProblem } from "./account"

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
  expect(gatePanel("locked", false, { mode: "both", oidcAvailable: true }).oidc?.action).toBe("Sign in with OpenID Connect")
  expect(gatePanel("locked", false).oidc).toBeUndefined()
  expect(gatePanel("setup", false, { mode: "both", oidcAvailable: true }).oidc).toBeUndefined()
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

it("keeps unavailable OpenID Connect separate from password sign-in", () => {
  for (const oidcAvailable of [false, true]) {
    const only = gatePanel("locked", false, { mode: "oidc", oidcAvailable })
    expect(only.fields).toEqual([])
    expect(only.action).toBeUndefined()
    expect(only.oidc?.action).toBe(oidcAvailable ? "Sign in with OpenID Connect" : "Try again")
    expect(gatePanel("locked", false, { mode: "both", oidcAvailable }).fields).toHaveLength(2)
  }
  expect(gatePanel("locked", false, { mode: "none", oidcAvailable: false }).action).toBeUndefined()
})

it("shows password changes only to a device signed in with an allowed password", () => {
  for (const method of ["password", "oidc"] as const) {
    for (const mode of ["password", "both", "oidc"] as const) {
      const account = accountPanel("silt", method, mode)
      expect(account.fields).toHaveLength(method === "password" && mode !== "oidc" ? 3 : 0)
      expect(account.signedIn).toContain(method === "password" ? "password" : "OpenID Connect")
      expect(account.logout).toBe("Sign out")
    }
  }
})

it("warns before sign-out without showing a filename or carrying anything into the next account", () => {
  const account = accountPanel("silt", "password", "password", 1)
  expect(account.signedIn).toContain("Files may stay public after you sign out.")
  expect(accountPanel("mira", "password", "password", 0).signedIn).not.toContain("public")
})

it("asks for an update instead of showing a form for an unknown sign-in mode", () => {
  for (const mode of ["locked", "setup"] as const) {
    const panel = gatePanel(mode, false, { mode: "unknown", oidcAvailable: true })
    expect(panel).toMatchObject({ fields: [], action: undefined, remember: undefined, oidc: undefined })
    expect(panel.hint).toBe("This server’s sign-in needs a newer version of blabbrr. Update or reload blabbrr.")
  }
})

it("hides the password form when it cannot tell how you signed in", () => {
  expect(accountPanel("silt", "unknown", "both")).toMatchObject({ fields: [], signedIn: "You are signed in as silt.", logout: "Sign out" })
  expect(accountPanel("silt", "password", "unknown")).toMatchObject({ fields: [], signedIn: "You are signed in as silt with your password." })
})
