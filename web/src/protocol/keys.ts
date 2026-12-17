const keyParts = ["key", "inipw"]
const keyStarts = ["setk", "delk", "blow"]

export const blowfishUnsupported = "This blabbrr server does not keep Blowfish keys yet. Update the server first."
export const blowfishWaiting = "The connection to blabbrr dropped. Try again once it is back."

export function keyCommand(text: string) {
  const line = text.replace(/^[\p{White_Space}\uFEFF]+/u, "")
  if (!line.startsWith("/") || line.startsWith("//")) return false
  const verb = (/^\/(\P{White_Space}*)/u.exec(line)?.[1] ?? "").toLowerCase()
  return verb === "topic+" || keyParts.some((part) => verb.includes(part)) || keyStarts.some((start) => verb.startsWith(start))
}
