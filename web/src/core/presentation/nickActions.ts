import { sameNick } from "@/core/roster"

import { validNick } from "./command"

export type NickCommand = "mention" | "message" | "search" | "whois" | "ignore" | "unignore"

export function nickActions(nick: string, ignored: readonly string[] = []): { command: NickCommand; label: string; value: string }[] {
  if (!validNick(nick)) return []
  const drops = ignored.some((mask) => sameNick(mask, `${nick}!*@*`))
  return [
    { command: "mention", label: "Mention", value: nick },
    { command: "message", label: "Message", value: `/query ${nick}` },
    { command: "search", label: "Search messages", value: `from:${nick}` },
    { command: "whois", label: "Whois", value: `/whois ${nick}` },
    drops
      ? { command: "unignore", label: "Unignore", value: `/unignore ${nick}` }
      : { command: "ignore", label: "Ignore", value: `/ignore ${nick}` },
  ]
}
