import { ArrowDown, ArrowUp, Bell, BellOff, CheckCheck, Eye, EyeOff, LogOut, SlidersHorizontal, ChevronsDownUp, ChevronsUpDown, Pencil, Plug, SquareTerminal, Trash2, Unplug, type LucideIcon } from "lucide-react"

import type { NetworkCommand, RoomCommand } from "@/core/presentation"

export const networkIcons: Record<NetworkCommand, LucideIcon> = {
  server: SquareTerminal, expand: ChevronsUpDown, collapse: ChevronsDownUp, read: CheckCheck, mute: BellOff, unmute: Bell,
  up: ArrowUp, down: ArrowDown, edit: Pencil, connect: Plug, disconnect: Unplug, remove: Trash2,
}

export const roomIcons: Record<RoomCommand, LucideIcon> = {
  read: CheckCheck, mute: BellOff, unmute: Bell, show: Eye, hide: EyeOff, settings: SlidersHorizontal, leave: LogOut,
}
