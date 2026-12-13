import { messageLabels } from "@/core/presentation"

import { toast } from "../primitives"

export async function copyMessageLink(link: string) {
  try {
    await navigator.clipboard.writeText(new URL(link, document.baseURI).href)
    toast(messageLabels.linked)
  } catch {
    toast.error(messageLabels.copyFailed)
  }
}
