import { Bell, HardDrive, MessagesSquare, Palette, PanelsTopLeft, Server, Upload, UserRound } from "lucide-react"

import { sections as choices } from "@/core/presentation"

const icons = { chat: MessagesSquare, appearance: Palette, interface: PanelsTopLeft, notifications: Bell, networks: Server, uploads: Upload, storage: HardDrive, account: UserRound }
export const sections = choices.map((choice) => ({ ...choice, icon: icons[choice.id] }))

export type { SettingsSection } from "@/core/presentation"
