import { useEffect, useState } from "react"

import { actionLabels, orderReset } from "@/core/presentation"
import type { NetworkId } from "@/protocol"

import { useSession, useSessionState } from "../kit"
import { AlertDialog, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogTitle, Button, dialogFocus } from "../primitives"

type Props = { readonly open: boolean; readonly channelsOf: NetworkId | null; readonly onClose: () => void }

export function ResetOrder({ open, channelsOf, onClose }: Props) {
  const focus = dialogFocus()
  return (
    <AlertDialog open={open} onOpenChange={(next) => !next && onClose()}>
      <AlertDialogContent {...focus} data-panel="reset-order">{open && <Confirm channelsOf={channelsOf} onClose={onClose} />}</AlertDialogContent>
    </AlertDialog>
  )
}

type Step = { readonly kind: "asking" } | { readonly kind: "working" } | { readonly kind: "failed"; readonly reason: string }

function Confirm({ channelsOf, onClose }: { channelsOf: NetworkId | null; onClose: () => void }) {
  const session = useSession()
  const networks = useSessionState((state) => state.networks)
  const buffers = useSessionState((state) => state.buffers)
  const support = useSessionState((state) => state.support)
  const [step, setStep] = useState<Step>({ kind: "asking" })
  const prompt = orderReset({ networks, buffers, support }, channelsOf)
  useEffect(() => {
    if (prompt === null) onClose()
  }, [prompt, onClose])
  if (prompt === null) return null

  const run = async () => {
    setStep({ kind: "working" })
    try {
      await session.submitForm(session.resetConversations(channelsOf))
      onClose()
    } catch (error) {
      setStep({ kind: "failed", reason: error instanceof Error ? error.message : actionLabels.failed })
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
        <Button type="button" disabled={step.kind === "working"} onClick={() => void run()}>
          {step.kind === "working" ? prompt.confirm.pending : prompt.confirm.label}
        </Button>
      </AlertDialogFooter>
    </>
  )
}
