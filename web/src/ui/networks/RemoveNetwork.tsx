import { useState } from "react"

import { networkControls, actionLabels } from "@/core/presentation"
import type { NetworkStatus } from "@/protocol"

import { useSession } from "../kit"
import { AlertDialog, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogTitle, Button, dialogFocus } from "../primitives"

type Props = { readonly open: boolean; readonly network: NetworkStatus | null; readonly onClose: () => void }

export function RemoveNetwork({ open, network, onClose }: Props) {
  const focus = dialogFocus()
  return (
    <AlertDialog open={open} onOpenChange={(next) => !next && onClose()}>
      <AlertDialogContent {...focus} data-panel="remove-network">{network !== null && <Confirm key={network.id} network={network} onDone={onClose} />}</AlertDialogContent>
    </AlertDialog>
  )
}

type Step = { readonly kind: "asking" } | { readonly kind: "working"; readonly action: "remove" | "disconnect" } | { readonly kind: "failed"; readonly reason: string }

function Confirm({ network, onDone }: { network: NetworkStatus; onDone: () => void }) {
  const session = useSession()
  const [step, setStep] = useState<Step>({ kind: "asking" })
  const { title, warning, cancel, disconnect, remove } = networkControls(network).removal

  const run = async (action: "remove" | "disconnect") => {
    setStep({ kind: "working", action })
    try {
      await session.submitForm(action === "remove" ? session.removeNetwork(network.id) : session.setConnected(network.id, false))
      onDone()
    } catch (error) {
      setStep({ kind: "failed", reason: error instanceof Error ? error.message : actionLabels.failed })
    }
  }

  return (
    <>
      <AlertDialogTitle>{title}</AlertDialogTitle>
      <AlertDialogDescription>{warning}</AlertDialogDescription>
      {step.kind === "failed" && (
        <p className="text-sm text-destructive" role="alert">
          {step.reason}
        </p>
      )}
      <AlertDialogFooter>
        <AlertDialogCancel disabled={step.kind === "working"}>{cancel}</AlertDialogCancel>
        {disconnect && (
          <Button type="button" variant="outline" disabled={step.kind === "working"} onClick={() => void run("disconnect")}>
            {step.kind === "working" && step.action === "disconnect" ? disconnect.pending : disconnect.label}
          </Button>
        )}
        <Button type="button" variant="destructive" disabled={step.kind === "working"} onClick={() => void run("remove")}>
          {step.kind === "working" && step.action === "remove" ? remove.pending : remove.label}
        </Button>
      </AlertDialogFooter>
    </>
  )
}
