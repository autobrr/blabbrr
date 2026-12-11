import type { Buffer } from "@/protocol"

export const behind = (buffer: Buffer) => buffer.mentions > 0 || buffer.unread > 0

export const waiting = (buffer: Buffer) => !buffer.muted && behind(buffer)
