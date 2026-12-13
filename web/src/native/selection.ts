import { copyTranscript, type TranscriptLine } from "@/core/presentation"

export function copySelection(parts: readonly [string, string][]) {
  const lines: TranscriptLine[] = []
  let line: TranscriptLine = {}
  for (const [key, text] of parts) {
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
