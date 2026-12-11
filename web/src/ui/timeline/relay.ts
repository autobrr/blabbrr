import { Unlink, Waypoints } from "lucide-react"

import type { Message } from "@/protocol"

import type { Actions } from "../kit"

const relayedLook = /^(?:\[[^\]\s]{1,32}\] +(?:<[^>\s]{1,32}> +)?|<[^>\s]{1,32}> +|\([^)\s]{1,32}\) +)\S/

export function relayActions(message: Message, setRelay: (nick: string, relay: boolean) => void): Actions {
  if (message.via !== undefined) {
    return [[{ label: `${message.via} is not a relay`, icon: Unlink, run: () => setRelay(message.via ?? "", false) }]]
  }
  if (message.kind !== "message" || message.self || !relayedLook.test(message.text)) {
    return []
  }
  return [[{ label: `Treat ${message.nick} as a relay`, icon: Waypoints, run: () => setRelay(message.nick, true) }]]
}
