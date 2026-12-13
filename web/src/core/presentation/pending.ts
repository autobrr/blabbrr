import type { Pending } from "@/core/timeline"

const actions = [
  { command: "retry", label: "Try again" },
  { command: "edit", label: "Edit" },
  { command: "discard", label: "Discard" },
] as const

export function delivery({ status, error }: Pick<Pending, "status" | "error">) {
  switch (status) {
    case "sending": return { status, note: "Sending" } as const
    case "waiting": return { status, note: "Waiting for the connection. This sends by itself." } as const
    case "sent": return { status } as const
    case "failed": return { status, note: error === undefined ? "Not sent" : `Not sent: ${error}`, actions } as const
  }
}
