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
