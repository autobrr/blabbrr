import { relayAction } from "@/core/presentation"
import type { Message } from "@/protocol"

import { relayIcon, type Actions } from "../kit"

export function relayActions(message: Message, setRelay: (nick: string, relay: boolean) => void): Actions {
  const action = relayAction(message)
  if (!action) return []
  return [[{ label: action.label, icon: relayIcon(action.enable), run: () => setRelay(action.nick, action.enable) }]]
}
