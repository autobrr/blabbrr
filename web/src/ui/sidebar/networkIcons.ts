import { ArrowDown, ArrowUp, Bell, BellOff, CheckCheck, ChevronsDownUp, ChevronsUpDown, Pencil, Plug, SquareTerminal, Trash2, Unplug, type LucideIcon } from "lucide-react"

import type { NetworkCommand } from "@/core/presentation"

export const networkIcons: Record<NetworkCommand, LucideIcon> = {
  server: SquareTerminal, expand: ChevronsUpDown, collapse: ChevronsDownUp, read: CheckCheck, mute: BellOff, unmute: Bell,
  up: ArrowUp, down: ArrowDown, edit: Pencil, connect: Plug, disconnect: Unplug, remove: Trash2,
}
