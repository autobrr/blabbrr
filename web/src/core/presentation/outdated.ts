import { unavailable } from "./account"

type Comparison = {
  readonly side: "client" | "server"
  readonly client: string
  readonly server: string | null
  readonly needs: string
  readonly signedIn: boolean
  readonly checking: boolean
  readonly unanswered: boolean
}

const release = (version: string) => version.replace(/\+.*$/, "")

function reason({ side, server, needs }: Comparison): string {
  if (side === "client") return "This version of blabbrr is too old for this server. Update blabbrr to keep using it here."
  const action = "The server needs an update before you can use it here."
  if (server === null) return `This server is too old for this version of blabbrr. ${action}`
  return `This server runs ${release(server)}. This version of blabbrr needs ${release(needs)} or newer. ${action}`
}

export function outdatedPanel(comparison: Comparison) {
  const { side, client, server, needs, signedIn, checking, unanswered } = comparison
  const needed = side === "client" ? "Needed" : server === null ? "Needed server" : null
  return {
    side,
    message: reason(comparison),
    versions: [
      { label: "This app", version: client },
      ...(needed === null ? [] : [{ label: needed, version: `${release(needs)} or newer` }]),
      ...(server === null ? [] : [{ label: "Server", version: server }]),
    ],
    retry: checking ? "Checking" : unavailable.retry,
    checking,
    signOut: signedIn ? "Sign out" : null,
    problem: unanswered ? unavailable.message : null,
  }
}
