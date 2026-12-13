import { roleMark } from "@/core/roster"
import type { Role } from "@/protocol"

export function RoleSymbol({ role }: { readonly role: Role | undefined }) {
  const mark = roleMark(role)
  if (mark === null) {
    return null
  }
  return (
    <span className="role" data-role={role} data-accent={mark.accent ? "" : undefined} title={mark.title}>
      <span aria-hidden>{mark.symbol}</span>
      <span className="sr-only">{mark.title} </span>
    </span>
  )
}
