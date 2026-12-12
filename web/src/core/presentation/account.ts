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
