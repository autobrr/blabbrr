import { UserRoundSearch, UserRoundMinus, Clock, Pin, PinOff, Hash, AtSign, MessageSquare, Search, ArrowDown, ArrowUp, X, Bell, BellOff, CheckCheck, Eye, EyeOff, Globe, KeyRound, LogOut, SlidersHorizontal, ChevronsDownUp, ChevronsUpDown, Pencil, Plug, SquareTerminal, Trash2, Unplug, Unlink, Waypoints, type LucideIcon } from "lucide-react"

import type { NickCommand, NetworkCommand, PreviewCommand, RoomCommand } from "@/core/presentation"

export function relayIcon(enable: boolean) {
  return enable ? Waypoints : Unlink
}

export const networkIcons: Record<NetworkCommand, LucideIcon> = {
  join: Hash, chat: MessageSquare, server: SquareTerminal, expand: ChevronsUpDown, collapse: ChevronsDownUp, read: CheckCheck, mute: BellOff, unmute: Bell,
  up: ArrowUp, down: ArrowDown, edit: Pencil, connect: Plug, disconnect: Unplug, remove: Trash2,
}

export const previewIcons: Record<PreviewCommand, LucideIcon> = {
  site: Globe, room: EyeOff,
}

export const nickIcons: Record<NickCommand, LucideIcon> = { mention: AtSign, message: MessageSquare, search: Search, whois: UserRoundSearch, ignore: UserRoundMinus }

export const roomIcons: Record<RoomCommand, LucideIcon> = {
  pause: Clock, pin: Pin, unpin: PinOff, up: ArrowUp, down: ArrowDown,
  read: CheckCheck, mute: BellOff, unmute: Bell, show: Eye, hide: EyeOff, settings: SlidersHorizontal, blowfish: KeyRound, leave: LogOut, close: X,
}
