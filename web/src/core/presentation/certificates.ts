export const pinField = {
  key: "pinText", label: "SHA-256 certificate fingerprints", placeholder: "Separate fingerprints with spaces",
  hint: "Saving fingerprints trusts only those certificates, regardless of issuer, expiration or hostname. Remove them all for normal TLS verification.",
} as const

export function fingerprints(text = "") {
  const values = text.trim().split(/\s+/).filter(Boolean)
  const invalid = values.some(value => !/^(?:[\da-f]{64}|(?:[\da-f]{2}:){31}[\da-f]{2})$/i.test(value))
  return {
    pins: [...new Set(values.map(value => value.replaceAll(":", "").toLowerCase()))],
    invalid: invalid ? { field: pinField.key, reason: "Use 64 hex characters per SHA-256 fingerprint, with optional colons." } : undefined,
  }
}

export const trustLabel = "Trust this certificate"
export const certificateWarning = (address: string, pin: string) =>
  `The TLS certificate for ${address} is not trusted.\nSHA-256 fingerprint\n${pin}`
export const verifyCertificate = (address: string, pin: string) =>
  `Verify this fingerprint with the server admin${address ? " for " + address : ""}.\nSHA-256 fingerprint\n${pin}`
