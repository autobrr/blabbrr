import { isConversational, type Message } from "@/protocol"

const previewId = Number.MAX_SAFE_INTEGER - 200
const previewed = 2

const samples: ReadonlyArray<Pick<Message, "nick" | "text">> = [
  { nick: "zeph", text: "Meet at the café by the station at 10?" },
  { nick: "orbitmoth", text: "See you there. I’ll bring the map." },
]

export function fontPreview(loaded: readonly Message[], now: number): Message[] {
  const lines = loaded.filter((message) => isConversational(message.kind)).slice(-previewed)
  const shown = lines.length > 0
    ? lines
    : samples.map((line, index) => ({ ...line, id: index, buffer: 0, kind: "message" as const, ts: now - (samples.length - index) * 40_000, self: false, highlight: false }))
  return shown.map((line, index) => ({ ...line, id: previewId + index }))
}
