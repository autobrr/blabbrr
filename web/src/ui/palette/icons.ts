import {
  ALargeSmall,
  AtSign,
  BadgeInfo,
  Bell,
  BellOff,
  Bookmark,
  CheckCheck,
  Keyboard,
  ListChecks,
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
  Type,
  Upload,
  UserRound,
  Users,
} from "lucide-react"

import type { Action } from "@/core/presentation"
import type { Buffer } from "@/protocol"

export const paletteIcons = {
  channel: Hash, query: MessageCircle, server: Server,
  quiet: Moon, chats: ListChecks, unread: Mail, markall: CheckCheck, bookmarks: Bookmark, shortcuts: Keyboard,
  search: Search, history: Search, mentions: AtSign, modes: SlidersHorizontal, add: Plus,
  appearance: PaletteIcon, settings: Settings, notifications: Bell, networks: Server, uploads: Upload, storage: HardDrive, account: UserRound, status: MessagesSquare,
  size: ALargeSmall, font: Type, muted: BellOff, network: MousePointerClick, icons: ImageIcon, badges: BadgeInfo, channels: PanelLeft, people: Users,
} satisfies Record<Buffer["kind"] | Action["key"], typeof Hash>
