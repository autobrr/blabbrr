import { X } from "lucide-react"
import { useEffect, useId, useImperativeHandle, useState, type Ref } from "react"

import { blowfishForm, blowfishTitle, takesBlowfish, type BlowfishStep, type CipherMode } from "@/core/presentation"
import type { Buffer, BufferId } from "@/protocol"

import { Panel, SecretInput, SheetForm, useSession, useSessionState } from "../kit"
import { Button, Label, ToggleGroup, ToggleGroupItem } from "../primitives"

type Props = { readonly buffer: BufferId | null; readonly onClose: () => void; readonly saving: Ref<boolean> }

export function BlowfishKey({ buffer, onClose, saving }: Props) {
  const room = useSessionState((state) => state.buffers.find((entry) => entry.id === buffer && takesBlowfish(entry, state.blowfish)) ?? null)
  const gone = buffer !== null && room === null
  useEffect(() => {
    if (gone) onClose()
  }, [gone, onClose])
  return room === null ? null : <RoomKey key={room.id} room={room} onClose={onClose} saving={saving} />
}

function RoomKey({ room, onClose, saving }: Pick<Props, "onClose" | "saving"> & { readonly room: Buffer }) {
  const session = useSession()
  const id = useId()
  const [typed, setTyped] = useState("")
  const [chosen, setChosen] = useState<CipherMode | null>(null)
  const [busy, setBusy] = useState<BlowfishStep | null>(null)
  const [error, setError] = useState<string | null>(null)
  useImperativeHandle(saving, () => busy !== null, [busy])
  const form = blowfishForm(room, typed, chosen, busy)
  const { exchange, remove } = form
  const title = blowfishTitle(room.name)
  const wrong = form.error ?? error
  const close = () => {
    if (busy === null) onClose()
  }

  const run = async (step: BlowfishStep, command: string | null) => {
    if (command === null) return
    setBusy(step)
    setError(null)
    try {
      await session.submitForm(session.command(room.id, command))
      onClose()
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "Could not change the Blowfish key.")
      setBusy(null)
    }
  }

  return (
    <Panel open onClose={close} name="blowfish" title={title}>
      <header className="sheet-head">
        <p className="sheet-title" aria-hidden>
          {title}
        </p>
        <Button type="button" variant="ghost" size="icon" aria-label="Close" disabled={form.busy} onClick={close}>
          <X aria-hidden />
        </Button>
      </header>
      <SheetForm
        onSubmit={() => void run("save", form.save.command)}
        error={wrong}
        actions={<Button type="submit" disabled={form.save.command === null}>{form.save.label}</Button>}
      >
        <p className="setup-hint" data-keyed={room.cipher === undefined ? undefined : ""}>{form.status}</p>
        <div className="form-field">
          <Label htmlFor={id}>{form.label}</Label>
          <SecretInput
            id={id}
            placeholder={form.placeholder}
            value={typed}
            readOnly={form.busy}
            aria-invalid={form.error !== null || undefined}
            onChange={(event) => {
              setTyped(event.target.value)
              setError(null)
            }}
          />
        </div>
        <div className="form-field">
          <Label id={id + "-mode"}>{form.modeLabel}</Label>
          <ToggleGroup
            type="single"
            variant="outline"
            className="w-full"
            aria-labelledby={id + "-mode"}
            aria-describedby={id + "-mode-hint"}
            value={form.mode}
            onValueChange={(next) => {
              const choice = form.modes.find((entry) => entry.value === next)
              if (choice === undefined) return
              setTyped(choice.typed)
              setChosen(choice.value)
              setError(null)
            }}
          >
            {form.modes.map((choice) => (
              <ToggleGroupItem key={choice.value} value={choice.value} className="min-w-0 flex-1 px-1.5" disabled={form.busy}>
                {choice.label}
              </ToggleGroupItem>
            ))}
          </ToggleGroup>
          <small id={id + "-mode-hint"}>{form.modeHint}</small>
        </div>
        {(exchange !== null || remove !== null) && (
          <div className="blowfish-more">
            {exchange !== null && (
              <Button type="button" variant="outline" size="sm" disabled={exchange.command === null} aria-describedby={id + "-exchange-hint"} onClick={() => void run("exchange", exchange.command)}>
                {exchange.label}
              </Button>
            )}
            {remove !== null && (
              <Button type="button" variant="outline" size="sm" disabled={remove.command === null} onClick={() => void run("remove", remove.command)}>
                {remove.label}
              </Button>
            )}
            {exchange !== null && <small id={id + "-exchange-hint"}>{exchange.hint}</small>}
          </div>
        )}
        <p className="setup-hint">{form.limits}</p>
      </SheetForm>
    </Panel>
  )
}
