import {
  ALargeSmall,
  AtSign,
  Bell,
  BellOff,
  Bookmark,
  Keyboard,
  KeyRound,
  Mail,
  Moon,
  Hash,
  HardDrive,
  ImageIcon,
  MessageCircle,
  MessagesSquare,
  MousePointerClick,
  PanelLeft,
  Palette as PaletteIcon,
  Plus,
  Search,
  Server,
  Settings,
  SlidersHorizontal,
  Users,
} from "lucide-react"

import type { Action } from "@/core/presentation"
import type { Buffer } from "@/protocol"

export const paletteIcons = {
  channel: Hash, query: MessageCircle, server: Server,
  quiet: Moon, unread: Mail, bookmarks: Bookmark, shortcuts: Keyboard,
  search: Search, history: Search, mentions: AtSign, modes: SlidersHorizontal, blowfish: KeyRound, add: Plus,
  appearance: PaletteIcon, settings: Settings, notifications: Bell, storage: HardDrive, status: MessagesSquare,
  size: ALargeSmall, muted: BellOff, network: MousePointerClick, icons: ImageIcon, channels: PanelLeft, people: Users,
} satisfies Record<Buffer["kind"] | Action["key"], typeof Hash>
