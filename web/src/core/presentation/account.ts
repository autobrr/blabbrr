export const minPasswordLength = 8

const fields = [
  { name: "current", label: "Current password", autoComplete: "current-password", minLength: 1, hint: undefined },
  {
    name: "next", label: "New password", autoComplete: "new-password", minLength: minPasswordLength,
    hint: `At least ${minPasswordLength} characters. Changing it signs out every other device.`,
  },
  { name: "again", label: "New password again", autoComplete: "new-password", minLength: minPasswordLength, hint: undefined },
] as const

export function accountPanel(username: string | null) {
  return {
    fields,
    password: "Password",
    change: "Change password",
    changing: "Changing the password",
    device: "This device",
    signedIn: username === null ? "You are signed in." : `You are signed in as ${username}.`,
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

export function gatePanel(mode: GateMode, checking: boolean, provider = false) {
  const { busy, action, ...panel } = mode === "setup" ? setup : login
  const oidc = mode === "locked" && provider ? {
    action: "Sign in with OpenID Connect",
    failed: "OpenID Connect sign-in failed. Try again.",
  } : undefined
  return { ...panel, oidc, action: checking ? busy : action, disabled: checking }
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
