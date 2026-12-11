import { Bell, MessagesSquare, PanelsTopLeft, Server, UserRound } from "lucide-react"

import { sections as choices } from "@/core/presentation"

const icons = { chat: MessagesSquare, interface: PanelsTopLeft, notifications: Bell, networks: Server, account: UserRound }
export const sections = choices.map((choice) => ({ ...choice, icon: icons[choice.id] }))

export type SettingsSection = (typeof sections)[number]["id"]

export function titleOf(section: SettingsSection): string {
  return sections.find((entry) => entry.id === section)?.title ?? ""
}
