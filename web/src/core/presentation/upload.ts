export const attachment = {
  label: "Attach a file",
  hint: "Attach a file, or paste or drop one",
} as const

export type UploadProgress = { readonly name: string; readonly index: number; readonly total: number }

export function uploadNote(progress: UploadProgress): string {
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
