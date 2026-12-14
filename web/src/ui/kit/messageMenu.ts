import { Bookmark, BookmarkMinus, Copy, Link, Mail } from "lucide-react"

import { messageActions, messageLabels } from "@/core/presentation"
import type { Session } from "@/core/session"
import type { Message } from "@/protocol"

import { toast } from "../primitives"
import type { Actions } from "./ActionMenu"

async function copy(text: string, success: string, failure: string) {
  try {
    await navigator.clipboard.writeText(text)
    toast(success)
  } catch {
    toast.error(failure)
  }
}

export function messageMenu(session: Session, message: Message, touch: boolean): Actions {
  const tools = messageActions(message, false)
  return [[
    ...(touch ? [{ label: messageLabels.idle, icon: Copy, run: () => void copy(message.text, messageLabels.copied, "Could not copy the message text.") }] : []),
    { label: tools.bookmark, icon: tools.save ? Bookmark : BookmarkMinus, run: () => session.bookmark(message.id, tools.save) },
    { label: messageLabels.link, icon: Link, run: () => void copy(new URL(tools.link, document.baseURI).href, messageLabels.linked, messageLabels.copyFailed) },
    ...(tools.unread ? [{ label: tools.unread, icon: Mail, run: () => session.markUnread(message.buffer, message.id) }] : []),
  ]]
}
