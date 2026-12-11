import { Bell, MessagesSquare, PanelsTopLeft, Server, UserRound } from "lucide-react"

export const sections = [
  { id: "chat", title: "Chat", icon: MessagesSquare },
  { id: "interface", title: "Interface", icon: PanelsTopLeft },
  { id: "notifications", title: "Notifications", icon: Bell },
  { id: "networks", title: "Networks", icon: Server },
  { id: "account", title: "Account", icon: UserRound },
] as const

export type SettingsSection = (typeof sections)[number]["id"]

export function titleOf(section: SettingsSection): string {
  return sections.find((entry) => entry.id === section)?.title ?? ""
}
