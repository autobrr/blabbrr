import { useState } from "react"

import type { NetworkStatus } from "@/protocol"

import { useSession } from "../kit"
import { AlertDialog, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogTitle, Button, useReturnFocus } from "../primitives"

type Props = { readonly open: boolean; readonly network: NetworkStatus | null; readonly onClose: () => void }

export function RemoveNetwork({ open, network, onClose }: Props) {
  const focus = useReturnFocus()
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
  const connected = network.phase !== "stopped"

  const run = async (action: "remove" | "disconnect") => {
    setStep({ kind: "working", action })
    try {
      await (action === "remove" ? session.removeNetwork(network.id) : session.setConnected(network.id, false))
      onDone()
    } catch (error) {
      setStep({ kind: "failed", reason: error instanceof Error ? error.message : "That did not work. Try again." })
    }
  }

  return (
    <>
      <AlertDialogTitle>Remove {network.name}?</AlertDialogTitle>
      <AlertDialogDescription>
        blabbrr leaves {network.name} and deletes its channels and all their history. You cannot undo this.
        {connected && " To keep the history, disconnect instead."}
      </AlertDialogDescription>
      {step.kind === "failed" && (
        <p className="text-sm text-destructive" role="alert">
          {step.reason}
        </p>
      )}
      <AlertDialogFooter>
        <AlertDialogCancel disabled={step.kind === "working"}>Cancel</AlertDialogCancel>
        {connected && (
          <Button type="button" variant="outline" disabled={step.kind === "working"} onClick={() => void run("disconnect")}>
            {step.kind === "working" && step.action === "disconnect" ? "Disconnecting" : "Disconnect instead"}
          </Button>
        )}
        <Button type="button" variant="destructive" disabled={step.kind === "working"} onClick={() => void run("remove")}>
          {step.kind === "working" && step.action === "remove" ? "Removing" : "Remove"}
        </Button>
      </AlertDialogFooter>
    </>
  )
}
