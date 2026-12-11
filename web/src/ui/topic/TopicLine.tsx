import { SlidersHorizontal } from "lucide-react"
import { useId, useState } from "react"

import type { Buffer } from "@/protocol"

import { Button, cn, Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle, Tooltip, TooltipContent, TooltipTrigger, useReturnFocus } from "../primitives"
import { RichText } from "../timeline"
import { topicView } from "./topic"

type Props = {
  readonly buffer: Pick<Buffer, "kind" | "topic">
  readonly place: string
  readonly onSettings?: () => void
}

export function TopicLine({ buffer, place, onSettings }: Props) {
  const [open, setOpen] = useState(false)
  const [now, setNow] = useState(() => Date.now())
  const focus = useReturnFocus()
  const creditId = useId()
  const text = buffer.topic?.text ?? ""
  const [seen, setSeen] = useState({ text, changes: 0 })
  if (seen.text !== text) {
    setSeen({ text, changes: seen.changes + 1 })
  }
  const view = topicView(buffer.kind, place, buffer.topic, now)
  if (view === null || buffer.topic === undefined) {
    return null
  }
  return (
    <>
      <span className="topic-sep" aria-hidden>
        ·
      </span>
      <Tooltip onOpenChange={(shown) => shown && setNow(Date.now())}>
        <TooltipTrigger asChild>
          <button
            key={seen.changes}
            type="button"
            className="topic-line"
            data-fresh={seen.changes > 0 ? "" : undefined}
            onClick={() => {
              setNow(Date.now())
              setOpen(true)
            }}
          >
            {view.line}
          </button>
        </TooltipTrigger>
        <TooltipContent side="bottom" align="start" className="topic-tip">
          {!view.motd && (
            <p aria-hidden className="topic-tip-text">
              {view.line}
            </p>
          )}
          {view.credit !== "" && <p className="topic-tip-credit">{view.credit}</p>}
          {view.motd && <p>Click to read it.</p>}
        </TooltipContent>
      </Tooltip>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent {...focus} data-panel="topic" aria-describedby={view.credit === "" ? undefined : creditId} className={cn("topic-dialog", view.motd && "sm:max-w-3xl")}>
          <DialogHeader>
            <DialogTitle>{view.title}</DialogTitle>
            {view.credit !== "" && <DialogDescription id={creditId}>{view.credit}</DialogDescription>}
          </DialogHeader>
          <div className="topic-full" data-motd={view.motd ? "" : undefined}>
            <RichText text={buffer.topic.text} style={buffer.topic.style} />
          </div>
          {onSettings !== undefined && (
            <div className="topic-actions">
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => {
                  setOpen(false)
                  onSettings()
                }}
              >
                <SlidersHorizontal aria-hidden />
                Edit the topic and settings
              </Button>
            </div>
          )}
        </DialogContent>
      </Dialog>
    </>
  )
}
