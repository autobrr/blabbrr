export type TranscriptLine = {
  time?: string
  author?: string
  via?: string
  replyNick?: string
  replyText?: string
  body?: string
}

export function copyTranscript(lines: readonly TranscriptLine[]): string {
  return lines.map((line) => {
    const author = [line.author, line.via].filter(Boolean).join(" ")
    const reply = [line.replyNick, line.replyText].filter(Boolean).join(" ")
    return [line.time, author, reply, line.body].filter(Boolean).join("\t")
  }).filter(Boolean).join("\n")
}

export function createCopyFeedback() {
  const pending = new Map<number, number>()
  let next = 0
  return {
    begin(message: number) {
      pending.set(message, ++next)
      return next
    },
    finish(message: number, attempt: number, accepted: boolean) {
      if (pending.get(message) !== attempt) return null
      pending.delete(message)
      return accepted
    },
    clear: () => pending.clear(),
  }
}
