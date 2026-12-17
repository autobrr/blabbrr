import type { UploadProgress } from "@/protocol"

export const attachment = {
  label: "Attach a file",
  hint: "Attach a file, or paste or drop one",
} as const

export type { UploadProgress }

export function uploadNote(progress: UploadProgress, compact = false): string {
  if ("failure" in progress) {
    if (progress.failure === "prepare") return `Couldn’t prepare ${progress.name}. Choose the file again.`
    const warning = `${progress.name} may be public.`
    return compact ? warning : `Couldn’t confirm the upload of ${progress.name}. It may be public.`
  }
  return progress.total === 1
    ? `Uploading ${progress.name}…`
    : `Uploading ${progress.name} (${progress.index} of ${progress.total})…`
}

export function insertLink(text: string, caret: number, link: string): { text: string; caret: number } {
  const at = Math.max(0, Math.min(Math.trunc(caret), text.length))
  const before = text.slice(0, at)
  const after = text.slice(at)
  const lead = before === "" || /\s$/.test(before) ? "" : " "
  const trail = /^\s/.test(after) ? "" : " "
  const start = `${before}${lead}${link}${trail}`
  return { text: start + after, caret: start.length }
}
