import { X } from "lucide-react"
import { useId, useState } from "react"

import { conversationForm } from "@/core/presentation"
import type { NetworkStatus } from "@/protocol"

import { Panel, SecretInput, SheetForm, TextInput, useSession, useSessionState } from "../kit"
import { Button, Label } from "../primitives"

type Props = { network: NetworkStatus; privateChat: boolean; onClose: () => void }

export function ConversationDialog({ network, privateChat, onClose }: Props) {
  const session = useSession()
  const server = useSessionState((state) => state.buffers.find((room) => room.network === network.id && room.kind === "server"))
  const id = useId()
  const [name, setName] = useState("")
  const [key, setKey] = useState("")
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const form = conversationForm(network.name, privateChat, name, key, saving)

  const submit = async () => {
    if (!server || !form.command) return
    setSaving(true)
    setError(null)
    try {
      await session.submitForm(session.command(server.id, form.command))
      onClose()
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "Could not open this conversation.")
      setSaving(false)
    }
  }

  return (
    <Panel name="conversation" open onClose={onClose} title={form.title}>
      <header className="sheet-head">
        <p className="sheet-title" aria-hidden>{form.title}</p>
        <Button type="button" variant="ghost" size="icon" aria-label="Close" onClick={onClose}><X aria-hidden /></Button>
      </header>
      <SheetForm
        onSubmit={() => void submit()}
        error={form.error ?? error}
        actions={<Button type="submit" disabled={!server || !form.command}>{form.action}</Button>}
      >
        <div className="form-field">
          <Label htmlFor={id}>{form.label}</Label>
          <TextInput id={id} placeholder={form.placeholder} value={name} disabled={saving} onChange={(event) => {
            setName(event.target.value)
            setError(null)
          }} />
        </div>
        {form.keyLabel && (
          <div className="form-field">
            <Label htmlFor={id + "-key"}>{form.keyLabel}</Label>
            <SecretInput id={id + "-key"} value={key} disabled={saving} onChange={(event) => {
              setKey(event.target.value)
              setError(null)
            }} />
          </div>
        )}
      </SheetForm>
    </Panel>
  )
}
