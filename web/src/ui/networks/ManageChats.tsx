import { X } from "lucide-react"
import { useEffect, useRef, useState, useSyncExternalStore } from "react"

import { type ChatView, directChats, everyChat, toolLabels } from "@/core/presentation"
import type { BufferId } from "@/protocol"

import { dayLabel, Panel, SheetForm, TextInput, useSession, useSessionState } from "../kit"
import { AlertDialog, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogTitle, Button, Checkbox, dialogFocus, dialogOf, Label, ToggleGroup, ToggleGroupItem } from "../primitives"

type Drafts = { readonly subscribe: (listener: () => void) => () => void; readonly drafted: () => readonly BufferId[] }
type Filter = Omit<ChatView, "accepted">
type Asking = { readonly accepted: readonly BufferId[] } | null
type Props = { readonly open: boolean; readonly drafts: Drafts; readonly onClose: () => void }

export function ManageChats({ open, drafts, onClose }: Props) {
  const [asking, setAsking] = useState<Asking>(null)
  const [filter, setFilter] = useState<Filter>(everyChat)
  if (!open && asking) setAsking(null)
  if (!open && filter !== everyChat) setFilter(everyChat)
  return (
    <Panel open={open} onClose={onClose} name="chats" title={toolLabels.manageDirect}>
      <ChatPicker drafts={drafts} filter={filter} onFilter={setFilter} asking={asking} onAsk={setAsking} onClose={onClose} />
    </Panel>
  )
}

type PickerProps = Omit<Props, "open"> & {
  readonly filter: Filter
  readonly onFilter: (filter: Filter) => void
  readonly asking: Asking
  readonly onAsk: (asking: Asking) => void
}

function ChatPicker({ drafts, filter: { network, text }, onFilter, asking, onAsk, onClose }: PickerProps) {
  const session = useSession()
  const state = useSessionState((current) => current)
  const drafted = useSyncExternalStore(drafts.subscribe, drafts.drafted)
  const action = useRef<HTMLButtonElement>(null)
  const [now] = useState(() => Date.now())
  const accepted = asking?.accepted ?? everyChat.accepted
  const panel = directChats(state, session.unfinished, drafted, (ts) => dayLabel(ts, now), { network, text, accepted })
  const stale = asking && !panel?.prompt
  useEffect(() => {
    if (panel === null) onClose()
    else if (stale) onAsk(null)
  }, [panel, stale, onAsk, onClose])
  if (panel === null) return null
  const { title, hint, list, empty, find, networks, none, hidden, rows, all, clear, prompt, result, disabled } = panel

  return (
    <>
      <header className="sheet-head">
        <p className="sheet-title" aria-hidden>{title}</p>
        <Button type="button" variant="ghost" size="icon" aria-label="Close" onClick={onClose}>
          <X aria-hidden />
        </Button>
      </header>
      <SheetForm
        onSubmit={() => { if (!disabled) onAsk({ accepted: [] }) }}
        error={null}
        note={result}
        actions={<Button ref={action} type="submit" disabled={disabled}>{panel.action}</Button>}
      >
        {empty ? <p className="setup-hint">{empty}</p> : (
          <>
            <p className="setup-hint">{hint}</p>
            <TextInput
              role="searchbox" aria-label={find} placeholder={find} enterKeyHint="search" value={text}
              onChange={(event) => onFilter({ network, text: event.target.value })}
              onKeyDown={(event) => { if (event.key === "Enter") event.preventDefault() }}
            />
            {networks && (
              <ToggleGroup
                type="single" className="moderate-reach w-full" spacing={1.5} aria-label={networks.label}
                value={String(networks.choices.find((choice) => choice.checked)?.id)}
                onValueChange={(value) => {
                  const choice = networks.choices.find(({ id }) => String(id) === value)
                  if (choice) onFilter({ network: choice.id, text })
                }}
              >
                {networks.choices.map(({ id, label }) => (
                  <ToggleGroupItem key={String(id)} value={String(id)} className="moderate-choice max-w-full"><span className="truncate">{label}</span></ToggleGroupItem>
                ))}
              </ToggleGroup>
            )}
            <div className="flex flex-wrap gap-2">
              <Button type="button" variant="outline" size="sm" disabled={all.disabled} onClick={() => session.chooseChats(all.rooms, true)}>{all.label}</Button>
              <Button type="button" variant="outline" size="sm" disabled={clear.disabled} onClick={() => session.chooseChats(clear.rooms, false)}>{clear.label}</Button>
            </div>
            {hidden && <p className="setup-hint" data-hidden-chats="">{hidden}</p>}
            {none && <p className="setup-hint">{none}</p>}
            {rows.length > 0 && <ul className="soju-list" aria-label={list}>
              {rows.map((row) => (
                <li key={row.id} className="soju-choice">
                  <label className="soju-network" data-added={row.disabled ? "" : undefined}>
                    <Checkbox checked={row.checked} disabled={row.disabled} onCheckedChange={(checked) => session.chooseChats([row.id], checked === true)} />
                    <span className="soju-name">{row.name}</span>
                    <span className="soju-detail">{[row.network, row.activity].filter(Boolean).join(" · ")}</span>
                    {row.detail && <span className="soju-detail">{row.detail}</span>}
                  </label>
                </li>
              ))}
            </ul>}
          </>
        )}
      </SheetForm>
      <ConfirmClose
        prompt={asking ? prompt : null}
        returnTo={() => action.current?.disabled ? dialogOf(action.current) : action.current}
        onAccept={(rooms) => onAsk({ accepted: rooms })}
        onCancel={() => onAsk(null)}
        onConfirm={() => {
          onAsk(null)
          void session.closeChats(drafts.drafted(), accepted)
        }}
      />
    </>
  )
}

type ConfirmProps = {
  readonly prompt: NonNullable<ReturnType<typeof directChats>>["prompt"]
  readonly returnTo: () => HTMLElement | null
  readonly onAccept: (rooms: readonly BufferId[]) => void
  readonly onCancel: () => void
  readonly onConfirm: () => void
}

function ConfirmClose({ prompt, returnTo, onAccept, onCancel, onConfirm }: ConfirmProps) {
  return (
    <AlertDialog open={prompt !== null} onOpenChange={(next) => !next && onCancel()}>
      <AlertDialogContent data-panel="close-chats" {...dialogFocus(returnTo)}>
        {prompt && (
          <>
            <AlertDialogTitle>{prompt.title}</AlertDialogTitle>
            <AlertDialogDescription asChild>
              <div className="grid gap-4">
                <p>{prompt.warning}</p>
                <p className="text-foreground">{prompt.counts}</p>
              </div>
            </AlertDialogDescription>
            {prompt.drafts && (
              <Label className="form-check">
                <Checkbox checked={prompt.drafts.checked} onCheckedChange={(checked) => onAccept(checked === true && prompt.drafts ? prompt.drafts.rooms : [])} />
                <span>{prompt.drafts.label}</span>
              </Label>
            )}
            <AlertDialogFooter>
              <AlertDialogCancel>{prompt.cancel}</AlertDialogCancel>
              <Button type="button" disabled={prompt.disabled} onClick={onConfirm}>{prompt.confirm}</Button>
            </AlertDialogFooter>
          </>
        )}
      </AlertDialogContent>
    </AlertDialog>
  )
}
