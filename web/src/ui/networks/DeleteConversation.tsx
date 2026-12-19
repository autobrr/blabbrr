import { useEffect, useState } from "react"

import { actionLabels, deletionFor } from "@/core/presentation"
import type { BufferId } from "@/protocol"

import { useLookups, useSession, useSessionState } from "../kit"
import { AlertDialog, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogTitle, Button, dialogFocus } from "../primitives"

type Props = { readonly room: BufferId | null; readonly onClose: () => void; readonly onDeleted?: () => void }

export function DeleteConversation({ room, onClose, onDeleted }: Props) {
  const focus = dialogFocus()
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    if (!busy) return
    const hold = (event: KeyboardEvent) => {
      if (event.ctrlKey || event.metaKey) event.stopImmediatePropagation()
    }
    window.addEventListener("keydown", hold, true)
    return () => window.removeEventListener("keydown", hold, true)
  }, [busy])
  return (
    <AlertDialog open={room !== null} onOpenChange={(next) => !next && !busy && onClose()}>
      <AlertDialogContent {...focus} data-panel="delete-conversation">
        {room !== null && <Confirm key={room} room={room} onBusy={setBusy} onClose={onClose} onDeleted={onDeleted} />}
      </AlertDialogContent>
    </AlertDialog>
  )
}

type Prompt = NonNullable<ReturnType<typeof deletionFor>>

type Step = { readonly kind: "counting" } | { readonly kind: "asking"; readonly messages: number } | { readonly kind: "working"; readonly messages: number; readonly prompt: Prompt } | { readonly kind: "failed"; readonly messages: number | null; readonly reason: string }

function Confirm({ room, onBusy, onClose, onDeleted }: { room: BufferId; onBusy: (busy: boolean) => void; onClose: () => void; onDeleted?: (() => void) | undefined }) {
  const session = useSession()
  const lookups = useLookups()
  const buffers = useSessionState((state) => state.buffers)
  const networks = useSessionState((state) => state.networks)
  const [step, setStep] = useState<Step>({ kind: "counting" })
  useEffect(() => {
    const abort = new AbortController()
    lookups.deletionSize(room, abort.signal).then(
      ({ messages }) => setStep({ kind: "asking", messages }),
      (error: unknown) => {
        if (!abort.signal.aborted) setStep({ kind: "failed", messages: null, reason: error instanceof Error ? error.message : actionLabels.failed })
      },
    )
    return () => abort.abort()
  }, [lookups, room])
  const messages = step.kind === "counting" ? null : step.messages
  const prompt = step.kind === "working" ? step.prompt : deletionFor(buffers, networks, room, messages)
  useEffect(() => onBusy(step.kind === "working"), [onBusy, step.kind])
  useEffect(() => () => onBusy(false), [onBusy])
  useEffect(() => {
    if (prompt === null && step.kind !== "working") onClose()
  }, [prompt, step.kind, onClose])
  if (prompt === null) return null

  const run = async (count: number) => {
    setStep({ kind: "working", messages: count, prompt })
    try {
      await session.submitForm(session.deleteConversation(room))
      onDeleted?.()
      onClose()
    } catch (error) {
      setStep({ kind: "failed", messages: count, reason: error instanceof Error ? error.message : actionLabels.failed })
    }
  }

  return (
    <>
      <AlertDialogTitle>{prompt.title}</AlertDialogTitle>
      <AlertDialogDescription>{prompt.warning}</AlertDialogDescription>
      {step.kind === "failed" && (
        <p className="text-sm text-destructive" role="alert">
          {step.reason}
        </p>
      )}
      <AlertDialogFooter>
        <AlertDialogCancel disabled={step.kind === "working"}>{prompt.cancel}</AlertDialogCancel>
        <Button type="button" variant="destructive" disabled={messages === null || step.kind === "working"} onClick={() => messages !== null && void run(messages)}>
          {step.kind === "working" ? prompt.confirm.pending : prompt.confirm.label}
        </Button>
      </AlertDialogFooter>
    </>
  )
}
