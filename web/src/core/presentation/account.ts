import type { Account } from "@/protocol"

type Mode = NonNullable<Account["mode"]>
type Access = { mode: Mode; oidcAvailable: boolean; retrying?: boolean }

const allowsPassword = (mode: Mode) => mode === "password" || mode === "both"

export const minPasswordLength = 8

const fields = [
  { name: "current", label: "Current password", autoComplete: "current-password", minLength: 1, hint: undefined },
  {
    name: "next", label: "New password", autoComplete: "new-password", minLength: minPasswordLength,
    hint: `At least ${minPasswordLength} characters. Changing it signs out every other device.`,
  },
  { name: "again", label: "New password again", autoComplete: "new-password", minLength: minPasswordLength, hint: undefined },
] as const

export function accountPanel(username: string | null, method: Account["method"] | null, mode: Mode, uploads = 0) {
  const how = method === "oidc" ? " with OpenID Connect" : method === "unknown" ? "" : " with your password"
  const who = username === null ? "" : ` as ${username}`
  return {
    fields: method === "password" && allowsPassword(mode) ? fields : [],
    password: "Password",
    change: "Change password",
    changing: "Changing the password",
    device: "This device",
    signedIn: `You are signed in${who}${how}.` + (uploads > 0 ? " Files may stay public after you sign out." : ""),
    logout: "Sign out",
    leaving: "Signing out",
  }
}

type Lengths = Record<(typeof fields)[number]["name"], number>

export function checkPassword(lengths: Lengths, same: boolean) {
  for (const { name, minLength } of fields) {
    if (lengths[name] < minLength) {
      const reason = lengths[name] === 0 ? "Fill in this field." : `Use at least ${minLength} characters.`
      return { kind: "invalid", field: name, reason } as const
    }
  }
  if (!same) return { kind: "invalid", field: "again", reason: "The two new passwords are not the same." } as const
  return { kind: "valid", success: "Password changed. Every other device is signed out." } as const
}

export type GateMode = "locked" | "setup"

const username = { name: "username", label: "Username", autoComplete: "username", minLength: 1, hint: undefined } as const
const login = {
  title: "Sign in",
  hint: undefined,
  fields: [username, { name: "password", label: "Password", autoComplete: "current-password", minLength: 1, hint: undefined }],
  remember: "Stay signed in on this device",
  action: "Sign in",
  busy: "Signing in",
} as const
const setup = {
  title: "Create your account",
  hint: "This is the one account for this blabbrr. You sign in with it on every device.",
  fields: [
    username,
    {
      name: "password", label: "Password", autoComplete: "new-password", minLength: minPasswordLength,
      hint: `At least ${minPasswordLength} characters.`,
    },
    { name: "again", label: "Password again", autoComplete: "new-password", minLength: minPasswordLength, hint: undefined },
  ],
  remember: undefined,
  action: "Create account",
  busy: "Creating the account",
} as const

export const unavailable = { message: "The server did not answer.", retry: "Try again" } as const

export function gatePanel(mode: GateMode, checking: boolean, access: Access = { mode: "password", oidcAvailable: false }) {
  const { busy, action, ...panel } = mode === "setup" ? setup : login
  const outdated = access.mode === "unknown"
  const form = !outdated && (mode === "setup" || allowsPassword(access.mode))
  const oidc = mode === "locked" && (access.mode === "both" || access.mode === "oidc") ? {
    action: access.oidcAvailable ? "Sign in with OpenID Connect" : access.retrying ? "Checking…" : unavailable.retry,
    unavailable: access.oidcAvailable ? undefined : "OpenID Connect is unavailable.",
    failed: "OpenID Connect sign-in failed. Try again.",
    blocked: "Allow pop-ups for blabbrr and try again.",
    waiting: "Use the new tab to finish signing in.",
    cancel: "Cancel",
    browserWaiting: "Finish signing in in your browser.",
  } : undefined
  return {
    ...panel, oidc,
    fields: form ? panel.fields : [],
    hint: outdated ? "This server’s sign-in needs a newer version of blabbrr. Update or reload blabbrr." : !form && !oidc ? "Sign-in is unavailable." : panel.hint,
    remember: form || (oidc && !oidc.unavailable) ? panel.remember : undefined,
    action: form ? (checking ? busy : action) : undefined,
    disabled: checking || access.retrying === true,
  }
}

type GateLengths = Record<(typeof setup.fields)[number]["name"], number>

export function gateProblem(mode: GateMode, lengths: GateLengths, same: boolean) {
  for (const { name, minLength } of gatePanel(mode, false).fields) {
    if (lengths[name] < minLength) {
      return { field: name, reason: lengths[name] === 0 ? "Fill in this field." : `Use at least ${minLength} characters.` }
    }
  }
  return mode === "setup" && !same ? { field: "again", reason: "The two passwords are not the same." } as const : null
}
