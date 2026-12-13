import { Ban, LogOut, MicOff, Mic, ShieldMinus, ShieldPlus, VolumeX, type LucideIcon } from "lucide-react"

import type { Move } from "@/core/presentation"

export const memberIcons: Record<Move["kind"], LucideIcon> = { op: ShieldPlus, deop: ShieldMinus, voice: Mic, devoice: MicOff, quiet: VolumeX, kick: LogOut, ban: Ban }
