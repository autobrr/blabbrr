import { ListChecks, Download, Ellipsis, ExternalLink, Image as ImageIcon, Info, Link, ZoomIn, ZoomOut, UserRoundSearch, UserRoundMinus, UserRoundPlus, Clock, Pin, PinOff, Hash, AtSign, MessageSquare, Search, ArrowDown, ArrowDownAZ, ArrowUp, X, Bell, BellOff, CheckCheck, Eye, EyeOff, Globe, LogOut, SlidersHorizontal, ChevronsDownUp, ChevronsUpDown, Pencil, Plug, SquareTerminal, Trash2, Unplug, Unlink, Waypoints, type LucideIcon } from "lucide-react"

import type { NickCommand, NetworkCommand, PreviewCommand, RoomCommand, ViewerCommand } from "@/core/presentation"

export function relayIcon(enable: boolean) {
  return enable ? Waypoints : Unlink
}

export const networkIcons: Record<NetworkCommand, LucideIcon> = {
  join: Hash, chat: MessageSquare, server: SquareTerminal, expand: ChevronsUpDown, collapse: ChevronsDownUp, read: CheckCheck, mute: BellOff, unmute: Bell, notices: AtSign,
  up: ArrowUp, down: ArrowDown, manage: ListChecks, reset: ArrowDownAZ, edit: Pencil, connect: Plug, disconnect: Unplug, remove: Trash2,
}

export const previewIcons: Record<PreviewCommand, LucideIcon> = {
  site: Globe, room: EyeOff,
}

export const viewerIcons: Record<ViewerCommand, LucideIcon> = {
  zoom: ZoomIn, fit: ZoomOut, download: Download, browser: ExternalLink, more: Ellipsis, close: X, image: ImageIcon, link: Link, details: Info,
}

export const nickIcons: Record<NickCommand, LucideIcon> = { mention: AtSign, message: MessageSquare, search: Search, whois: UserRoundSearch, ignore: UserRoundMinus, unignore: UserRoundPlus }

export const roomIcons: Record<RoomCommand, LucideIcon> = {
  pause: Clock, pin: Pin, unpin: PinOff, up: ArrowUp, down: ArrowDown,
  read: CheckCheck, mute: BellOff, unmute: Bell, show: Eye, hide: EyeOff, exclude: AtSign, include: AtSign, settings: SlidersHorizontal, leave: LogOut, close: X, delete: Trash2,
}
