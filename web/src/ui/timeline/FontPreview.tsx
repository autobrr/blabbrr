import { useMemo, useState, type CSSProperties } from "react"

import { buildRows, chatFontFor, fontPreview, messageBody, type ChatFont } from "@/core/presentation"
import { trackNicks, transcriptNames } from "@/core/roster"
import { messagesOf } from "@/core/timeline"

import { useSessionState } from "../kit"
import { MessageRow } from "./MessageRow"

const ignore = () => undefined

export function FontPreview({ font }: { readonly font: ChatFont["id"] }) {
  const [now] = useState(() => Date.now())
  const room = useSessionState(({ buffers, active }) => buffers.find((buffer) => buffer.id === active))
  const timeline = useSessionState(({ timelines, active }) => (active === null ? undefined : timelines.get(active)))
  const me = useSessionState(({ networks }) => networks.find((network) => network.id === room?.network)?.nick ?? "")
  const names = useSessionState((state) => state.roster.names)
  const rows = useMemo(() => {
    const nicks = trackNicks(transcriptNames(room, names), me).find
    return buildRows(fontPreview(timeline ? messagesOf(timeline) : [], now), null, null, "hidden")
      .flatMap((row) => row.kind === "message" ? [{ ...row, body: { ...messageBody(row.message, row.showReply, nicks), previews: [] } }] : [])
  }, [timeline, now, room, names, me])
  const style = { "--chat-font": chatFontFor(font).family ?? "initial" } as CSSProperties
  return (
    <div className="font-preview" style={style} inert>
      {rows.map(({ key, message, lead, showReply, body }) => (
        <MessageRow key={key} message={message} lead={lead} showReply={showReply} body={body} flash={false} noHover={false} onReply={ignore} onJump={ignore} />
      ))}
    </div>
  )
}
