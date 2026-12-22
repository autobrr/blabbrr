import { copyTranscript, type TranscriptLine } from "@/core/presentation"

export function copySelection(parts: readonly [string, string][], relayOf: (message: number) => string | undefined) {
  const lines: TranscriptLine[] = []
  let line: TranscriptLine = {}
  for (const [index, [key, text]] of parts.entries()) {
    const marked = index < parts.length - 1 ? /^author-(\d+)$/.exec(key) : null
    const relay = marked && relayOf(Number(marked[1]))
    if (relay) line.via = `via ${relay}`
    if (key.startsWith("message-time-") || key.startsWith("pending-time-")) line.time = text
    else if (key.startsWith("author-") || key.startsWith("pending-nick-")) line.author = (line.author ?? "") + text
    else if (key.startsWith("via-")) line.via = text
    else if (key === "reply-nick") line.replyNick = text
    else if (key === "reply-snippet") line.replyText = text
    else {
      line.body = text
      lines.push(line)
      line = {}
    }
  }
  lines.push(line)
  return copyTranscript(lines)
}
