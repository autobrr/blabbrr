import { useQuery } from "@tanstack/react-query"
import { ArrowLeft, X } from "lucide-react"
import { Fragment, useId, useState, type ReactNode } from "react"

import type { Preset } from "@/protocol"

import { Panel, SecretInput, SheetForm, TextInput, useLookups, useSession } from "../kit"
import { Button, Checkbox, Label } from "../primitives"
import { inviteCommand, inviteDraft, inviteParts, inviteSegments, partValue } from "@/core/presentation"
import { SojuImport } from "./SojuImport"
import { TrackerPicker } from "./TrackerPicker"

type Field = Preset["fields"][number]

type View = { readonly kind: "catalog" } | { readonly kind: "preset"; readonly preset: Preset } | { readonly kind: "soju" }

function viewTitle(view: View): string {
  switch (view.kind) {
    case "catalog":
      return "Add a network"
    case "soju":
      return "Import from soju"
    case "preset":
      return view.preset.address === "" ? "Add another network" : `Connect to ${view.preset.name}`
  }
}

type Props = { readonly open: boolean; readonly onClose: () => void }

export function SetupDialog({ open, onClose }: Props) {
  return (
    <Panel open={open} onClose={onClose} name="setup" title="Add a network" phone="drawer" className="w-[min(34rem,calc(100vw-2rem))]">
      <SetupBody onDone={onClose} />
    </Panel>
  )
}

function SetupBody({ onDone }: { onDone: () => void }) {
  const lookups = useLookups()
  const [view, setView] = useState<View>({ kind: "catalog" })
  const catalog = useQuery({ queryKey: ["presets"], queryFn: ({ signal }) => lookups.presets(signal), staleTime: Infinity, retry: false })

  return (
    <>
      <header className="sheet-head">
        {view.kind !== "catalog" && (
          <Button type="button" variant="ghost" size="icon" aria-label="Back to the tracker list" onClick={() => setView({ kind: "catalog" })}>
            <ArrowLeft aria-hidden />
          </Button>
        )}
        <p className="sheet-title" aria-hidden>
          {viewTitle(view)}
        </p>
        <Button type="button" variant="ghost" size="icon" aria-label="Close" onClick={onDone}>
          <X aria-hidden />
        </Button>
      </header>
      {view.kind === "preset" ? (
        <PresetForm preset={view.preset} onDone={onDone} />
      ) : view.kind === "soju" ? (
        <SojuImport onDone={onDone} />
      ) : catalog.isPending ? (
        <p className="search-message">Loading the tracker list</p>
      ) : catalog.isError ? (
        <div className="search-message" role="alert">
          <p>The tracker list could not be loaded.</p>
          <Button type="button" variant="outline" onClick={() => void catalog.refetch()}>
            Load it again
          </Button>
        </div>
      ) : (
        <>
          <TrackerPicker trackers={catalog.data.presets} onPick={(preset) => setView({ kind: "preset", preset })} />
          <div className="sheet-bar">
            <Button type="button" variant="ghost" className="w-full justify-between" onClick={() => setView({ kind: "preset", preset: catalog.data.custom })}>
              {catalog.data.custom.name}
              <span className="text-xs font-normal text-muted-foreground">{catalog.data.custom.network}</span>
            </Button>
            <Button type="button" variant="ghost" className="w-full justify-between" onClick={() => setView({ kind: "soju" })}>
              Import from soju
              <span className="text-xs font-normal text-muted-foreground">Every network at once</span>
            </Button>
          </div>
        </>
      )}
    </>
  )
}

function PresetForm({ preset, onDone }: { preset: Preset; onDone: () => void }) {
  const session = useSession()
  const [values, setValues] = useState<Record<string, string>>(() => Object.fromEntries(preset.fields.filter((field) => field.default !== undefined).map((field) => [field.name, field.default ?? ""])))
  const [address, setAddress] = useState(preset.address)
  const [tls, setTls] = useState(preset.tls)
  const [channels, setChannels] = useState(preset.chat.join(", "))
  const [joinAnnounce, setJoinAnnounce] = useState(false)
  const [typed, setTyped] = useState<Record<string, string>>({})
  const [whole, setWhole] = useState<Record<string, string>>({})
  const [state, setState] = useState<{ kind: "idle" } | { kind: "saving" } | { kind: "failed"; reason: string }>({ kind: "idle" })

  const formId = useId()
  const unlisted = preset.address === ""
  const required = preset.fields.filter((field) => field.required)
  const plain = required.filter((field) => field.fill.length === 0)
  const announceInvite = preset.fields.find((field) => field.name === announceInviteField)
  const invites = preset.fields.filter((field) => field.fill.length > 0 && field !== announceInvite)
  const optional = preset.fields.filter((field) => !field.required && field.fill.length === 0 && field !== announceInvite)
  const asked = new Set(invites.filter((field) => whole[field.name] === undefined).flatMap((field) => field.fill))
  const nick = values["nick"] ?? ""
  const segments = (field: Field) => inviteSegments(field.default ?? "", inviteParts(field.fill), (part) => partValue(part, typed, nick))

  const sent = () => {
    const built = new Map(
      preset.fields
        .filter((field) => field.fill.length > 0 && (joinAnnounce || field !== announceInvite))
        .map((field) => [field.name, (whole[field.name] ?? inviteCommand(segments(field)) ?? "").trim()]),
    )
    const kept = Object.entries(values).filter(([name]) => !built.has(name) && name !== announceInviteField)
    return Object.fromEntries([...kept, ...[...built].filter(([, command]) => command !== "")])
  }

  const submit = () => {
    if (state.kind === "saving") {
      return
    }
    setState({ kind: "saving" })
    session
      .addNetwork({
        preset: preset.id,
        values: sent(),
        channels: channels.split(/[\s,]+/).filter((name) => name !== ""),
        joinAnnounce,
        address,
        tls,
      })
      .then(onDone, (error: unknown) => setState({ kind: "failed", reason: error instanceof Error ? error.message : "The network could not be added." }))
  }

  const control: Control = (id, required, secret, value, onChange) => {
    const props = { id, required, value, onChange: (event: { target: { value: string } }) => onChange(event.target.value) }
    return secret ? <SecretInput {...props} /> : <TextInput {...props} />
  }

  const input = (field: Field, needed = field.required, alreadyAsked: ReadonlySet<string> = new Set()) => {
    const id = `${formId}-f${preset.fields.indexOf(field)}`
    const typedWhole = whole[field.name]
    if (field.fill.length > 0 && typedWhole === undefined) {
      return (
        <InviteField
          key={field.name}
          field={field}
          id={id}
          needed={needed}
          asked={alreadyAsked}
          keyPage={preset.keyPage}
          nick={nick}
          control={control}
          typed={typed}
          onTyped={setTyped}
          onWhole={(command) => setWhole({ ...whole, [field.name]: command })}
        />
      )
    }
    return (
      <div key={field.name} className="form-field">
        <Label htmlFor={id}>{field.label}</Label>
        {control(id, needed, field.secret, typedWhole ?? values[field.name] ?? "", (value) =>
          typedWhole === undefined ? setValues({ ...values, [field.name]: value }) : setWhole({ ...whole, [field.name]: value }),
        )}
        {field.help !== undefined && <small>{field.help}</small>}
        {typedWhole !== undefined && (
          <Button
            type="button"
            variant="link"
            className="h-auto justify-self-start p-0 font-normal"
            onClick={() => setWhole(Object.fromEntries(Object.entries(whole).filter(([name]) => name !== field.name)))}
          >
            Fill in the parts instead
          </Button>
        )}
      </div>
    )
  }

  const server = (
    <>
      <div className="form-field">
        <Label htmlFor={`${formId}-host`}>Server</Label>
        <TextInput id={`${formId}-host`} value={address} required placeholder="irc.example.net:6697" onChange={(event) => setAddress(event.target.value)} />
      </div>
      <Label className="form-check">
        <Checkbox checked={tls} onCheckedChange={(checked) => setTls(checked === true)} />
        <span>Encrypt the connection (TLS)</span>
      </Label>
    </>
  )
  const rooms = (
    <div className="form-field">
      <Label htmlFor={`${formId}-channels`}>Channels</Label>
      <TextInput id={`${formId}-channels`} value={channels} placeholder="#channel, #another" onChange={(event) => setChannels(event.target.value)} />
      {!unlisted && (
        <small>{preset.checked !== undefined && preset.chat.length > 0 ? `A member checked these on ${checkedDay(preset.checked)}.` : "Your tracker's IRC page lists its chat channels."}</small>
      )}
    </div>
  )

  return (
    <SheetForm
      onSubmit={submit}
      error={state.kind === "failed" ? state.reason : null}
      actions={
        <Button type="submit" disabled={state.kind === "saving"}>
          {state.kind === "saving" ? "Connecting" : unlisted ? "Connect" : `Connect to ${preset.name}`}
        </Button>
      }
    >
      <p className="setup-hint">
        {!invites.some((field) => field.name !== onceField)
          ? "blabbrr signs in and joins the channels for you, and does it again after every reconnect."
          : "blabbrr signs in, sends the invite command and joins the channels for you, and does it again after every reconnect."}
      </p>
      {unlisted && server}
      {plain.map((field) => input(field))}
      {rooms}
      {invites.map((field) => input(field))}
      <details>
        <summary>More options</summary>
        {optional.map((field) => input(field))}
        {!unlisted && server}
        {preset.announce.length > 0 && (
          <Label className="form-check">
            <Checkbox checked={joinAnnounce} onCheckedChange={(checked) => setJoinAnnounce(checked === true)} />
            <span>Also join {preset.announce.join(", ")}, muted. These are bot feeds, not chat.</span>
          </Label>
        )}
        {joinAnnounce && announceInvite !== undefined && input(announceInvite, true, asked)}
      </details>
    </SheetForm>
  )
}

const announceInviteField = "announce_invite"
const onceField = "once_command"

function pageName(address: string): string {
  return URL.canParse(address) ? new URL(address).host : address
}

function checkedDay(day: string): string {
  const date = new Date(`${day}T12:00:00`)
  return Number.isNaN(date.getTime()) ? day : date.toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric" })
}

type Control = (id: string, required: boolean, secret: boolean, value: string, onChange: (value: string) => void) => ReactNode

type InviteProps = {
  readonly field: Field
  readonly id: string
  readonly needed: boolean
  readonly asked: ReadonlySet<string>
  readonly keyPage: string | undefined
  readonly nick: string
  readonly control: Control
  readonly typed: Readonly<Record<string, string>>
  readonly onTyped: (typed: Record<string, string>) => void
  readonly onWhole: (command: string) => void
}

function InviteField({ field, id, needed, asked, keyPage, nick, control, typed, onTyped, onWhole }: InviteProps) {
  const parts = inviteParts(field.fill)
  const segments = inviteSegments(field.default ?? "", parts, (part) => partValue(part, typed, nick))
  return (
    <fieldset className="form-field invite">
      <legend>{field.label}</legend>
      {field.help !== undefined && <small>{field.help}</small>}
      <p className="invite-preview">
        <span className="sr-only">The command: </span>
        <code>
          {segments.map((segment, index) => (
            <Fragment key={index}>
              {segment.kind === "text" ? (
                segment.text
              ) : (
                <mark data-empty={segment.value === "" ? "" : undefined}>{segment.value === "" ? segment.part.label : segment.part.secret ? "••••••" : segment.value}</mark>
              )}
            </Fragment>
          ))}
        </code>
      </p>
      {parts
        .filter((part) => !asked.has(part.token))
        .map((part) => (
          <div key={part.token} className="form-field">
            <Label htmlFor={`${id}-p${parts.indexOf(part)}`}>{part.label}</Label>
            {control(`${id}-p${parts.indexOf(part)}`, needed, part.secret, partValue(part, typed, nick), (next) => onTyped({ ...typed, [part.token]: next }))}
            {part.secret && keyPage !== undefined && (
              <small>
                Find it on{" "}
                <a href={keyPage} target="_blank" rel="noreferrer">
                  {pageName(keyPage)}
                </a>
                .
              </small>
            )}
          </div>
        ))}
      <Button type="button" variant="link" className="h-auto justify-self-start p-0 font-normal" onClick={() => onWhole(inviteDraft(segments))}>
        Type the whole command instead
      </Button>
    </fieldset>
  )
}
