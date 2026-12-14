import { useMemo, useState } from "react"

import { statusExample } from "@/core/presentation"
import type { StatusMode } from "@/protocol"

import { ChunkView } from "./ChunkView"

const noNicks = { index: new Map<string, string>(), self: "" }
const ignore = () => undefined

export function StatusPreview({ mode }: { readonly mode: StatusMode }) {
  const [now] = useState(() => Date.now())
  const chunk = useMemo(() => ({ key: "example", messages: statusExample(now) }), [now])
  return (
    <div className="status-example" inert>
      <ChunkView noHover={false} chunk={chunk} previous={null} divider={null} flash={null} now={now} statusMode={mode} nicks={noNicks} onReply={ignore} onJump={ignore} />
    </div>
  )
}
