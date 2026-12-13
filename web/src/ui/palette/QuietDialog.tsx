import { X } from "lucide-react"
import { useId } from "react"

import { quietPanel } from "@/core/presentation"
import type { BufferId } from "@/protocol"

import { Panel, useSession, useSessionState } from "../kit"
import { Button } from "../primitives"

export function QuietDialog({ room, onClose }: { room: BufferId | null; onClose: () => void }) {
  const id = useId()
  const session = useSession()
  const name = useSessionState((state) => state.buffers.find((entry) => entry.id === room)?.name)
  const until = useSessionState((state) => state.preferences.doNotDisturbUntil)
  const { title, hint, choices } = quietPanel(room === null ? null : name ?? "this conversation", until)
  return (
    <Panel name="quiet" open onClose={onClose} title={title}>
      <header className="sheet-head">
        <p className="sheet-title" aria-hidden>{title}</p>
        <Button type="button" variant="ghost" size="icon" aria-label="Close" onClick={onClose}><X aria-hidden /></Button>
      </header>
      <div className="sheet-body flex flex-col gap-2 p-4" role="group" aria-labelledby={id}>
        <p id={id} className="text-muted-foreground text-sm wrap-anywhere">{hint}</p>
        {choices.map(({ minutes, label }) => (
          <Button key={minutes} type="button" className="shrink-0" variant={minutes === 0 ? "default" : "outline"} onClick={() => {
            session.pause(room, minutes)
            onClose()
          }}>{label}</Button>
        ))}
      </div>
    </Panel>
  )
}
