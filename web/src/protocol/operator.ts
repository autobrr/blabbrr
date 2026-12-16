export const operatorHint = "Use /oper and enter the password in the sign-in form."

export function operatorCommand(text: string) {
  const line = text.trim()
  if (!line.startsWith("/") || line.startsWith("//")) return null
  const [verb, ...args] = line.split(/\s+/)
  const raw = /^\/(?:raw|quote)$/i.test(verb ?? "")
  let start = 0
  if (raw) {
    const command = args.findIndex((word) => !word.startsWith("@") && !word.startsWith(":"))
    if (command < 0 || !/^\/?oper$/i.test(args[command] ?? "")) return null
    start = command + 1
  } else if (verb?.toLowerCase() !== "/oper") return null

  const name = args[start] ?? ""
  const invalid = /[\r\n]/.test(text) || text.includes("\0") || name.startsWith(":")
  const inline = invalid || args.length > start + 1
  return { name: invalid ? "" : name, blocked: raw || inline, inline }
}

export function guardDraft(text: string) {
  const operator = operatorCommand(text)
  if (!operator?.inline) return null
  return operator.name ? `/oper ${operator.name} ` : "/oper "
}
