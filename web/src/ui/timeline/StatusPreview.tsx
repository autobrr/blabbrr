import { useMemo, useState } from "react"

import { noNicks } from "@/core/roster"
import type { Message, StatusMode } from "@/protocol"

import { ChunkView } from "./ChunkView"

const firstId = Number.MAX_SAFE_INTEGER - 100
const ignore = () => undefined

const script: ReadonlyArray<Pick<Message, "kind" | "nick" | "text">> = [
  { kind: "message", nick: "zeph", text: "anyone tried the new build yet?" },
  { kind: "join", nick: "orbitmoth", text: "" },
  { kind: "join", nick: "glintfin", text: "" },
  { kind: "quit", nick: "bitowl", text: "Ping timeout" },
  { kind: "nick", nick: "puff", text: "puff_away" },
  { kind: "message", nick: "orbitmoth", text: "works here, upgraded this morning" },
]

function example(now: number): Message[] {
  return script.map((line, index) => ({ ...line, id: firstId + index, buffer: 0, ts: now - (script.length - index) * 40_000, self: false, highlight: false }))
}

export function StatusPreview({ mode }: { readonly mode: StatusMode }) {
  const [now] = useState(() => Date.now())
  const chunk = useMemo(() => ({ key: "example", messages: example(now) }), [now])
  return (
    <div className="status-example" inert>
      <ChunkView chunk={chunk} previous={null} divider={null} flash={null} now={now} statusMode={mode} nicks={noNicks} onReply={ignore} onJump={ignore} />
    </div>
  )
}
