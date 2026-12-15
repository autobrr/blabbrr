import { Bell, HardDrive, MessagesSquare, PanelsTopLeft, Server, UserRound } from "lucide-react"

import { sections as choices } from "@/core/presentation"

const icons = { chat: MessagesSquare, interface: PanelsTopLeft, notifications: Bell, networks: Server, storage: HardDrive, account: UserRound }
export const sections = choices.map((choice) => ({ ...choice, icon: icons[choice.id] }))

export type { SettingsSection } from "@/core/presentation"
