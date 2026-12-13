import { useId, useState, type SubmitEvent } from "react"

import type { AccountMasks, Buffer, BufferId, Member } from "@/protocol"

import { TextInput, useSession } from "../kit"
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogTitle,
  Button,
  Checkbox,
  Label,
  toast,
  ToggleGroup,
  ToggleGroupItem,
  useReturnFocus,
} from "../primitives"
import { moderationPrompt, type Asked, type ModerationDraft } from "@/core/presentation"

export type Asking = { readonly kind: Asked; readonly member: Member }

type Props = { readonly asking: Asking | null; readonly buffer: BufferId; readonly channel: string; readonly byAccount: AccountMasks; readonly onClose: () => void }

export function useModeration(buffer: Buffer | null, channel: string, byAccount: AccountMasks) {
  const [pending, setPending] = useState<(Asking & { readonly buffer: BufferId }) | null>(null)
  const asking = pending?.buffer === buffer?.id ? pending : null
  if (pending !== asking) setPending(null)

  return {
    onAsk: (question: Asking) => {
      if (buffer) setPending({ ...question, buffer: buffer.id })
    },
    dialog: buffer && <ModerateDialog key={buffer.id} asking={asking} buffer={buffer.id} channel={channel} byAccount={byAccount} onClose={() => setPending(null)} />,
  }
}

function ModerateDialog({ asking, buffer, channel, byAccount, onClose }: Props) {
  const focus = useReturnFocus()
  return (
    <AlertDialog open={asking !== null} onOpenChange={(next) => !next && onClose()}>
      <AlertDialogContent
        {...focus}
        data-panel="moderate"
        onOpenAutoFocus={(event) => {
          focus.onOpenAutoFocus(event)
          const first = event.target instanceof HTMLElement ? event.target.querySelector<HTMLElement>("[data-first-field]") : null
          if (first !== null) {
            event.preventDefault()
            first.focus()
          }
        }}
      >
        {asking !== null && (
          <Ask
            key={`${asking.kind} ${asking.member.nick}`}
            asking={asking}
            buffer={buffer}
            channel={channel}
            accountMask={asking.kind === "kick" ? undefined : byAccount[asking.kind]}
            onDone={onClose}
          />
        )}
      </AlertDialogContent>
    </AlertDialog>
  )
}

type Step = { readonly kind: "asking" } | { readonly kind: "working" } | { readonly kind: "failed"; readonly reason: string }

type AskProps = { readonly asking: Asking; readonly buffer: BufferId; readonly channel: string; readonly accountMask: string | undefined; readonly onDone: () => void }

function Ask({ asking, buffer, channel, accountMask, onDone }: AskProps) {
  const session = useSession()
  const formId = useId()
  const { kind, member } = asking
  const [draft, setDraft] = useState<ModerationDraft>({})
  const [step, setStep] = useState<Step>({ kind: "asking" })
  const { title, about, act, acting, scope, reason, kick, request } = moderationPrompt(kind, member, channel, accountMask, draft)
  const working = step.kind === "working"

  const submit = async (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (working || request === null) return
    setStep({ kind: "working" })
    try {
      const result = await session.moderate(buffer, request)
      onDone()
      if (result.note !== undefined) {
        toast(result.note)
      }
    } catch (error) {
      setStep({ kind: "failed", reason: error instanceof Error ? error.message : "That did not work. Try again." })
    }
  }

  return (
    <form className="moderate-form" onSubmit={(event) => void submit(event)}>
      <AlertDialogTitle>{title}</AlertDialogTitle>
      <AlertDialogDescription>{about}</AlertDialogDescription>
      {scope && (
        <div className="form-field">
          <span id={`${formId}-reach`}>{scope.label}</span>
          <ToggleGroup
            type="single"
            className="moderate-reach w-full"
            spacing={1.5}
            aria-labelledby={`${formId}-reach`}
            value={scope.reach}
            onValueChange={(next) => {
              if (next === "nick" || next === "host" || next === "account") {
                setDraft({ ...draft, reach: next })
              }
            }}
          >
            {scope.choices.map((choice) => (
              <ToggleGroupItem key={choice.value} value={choice.value} className="moderate-choice" disabled={working || !choice.enabled}>
                {choice.label}
              </ToggleGroupItem>
            ))}
          </ToggleGroup>
          <small>{scope.mask === null ? scope.unknown : <code className="moderate-mask">{scope.mask}</code>}</small>
          {scope.note && <small>{scope.note}</small>}
        </div>
      )}
      {reason && (
        <div className="form-field">
          <Label htmlFor={`${formId}-reason`}>{reason.label}</Label>
          <TextInput
            id={`${formId}-reason`}
            data-first-field=""
            value={draft.reason ?? ""}
            maxLength={reason.limit}
            disabled={working}
            placeholder={reason.placeholder}
            onChange={(event) => setDraft({ ...draft, reason: event.target.value })}
          />
        </div>
      )}
      {kick && (
        <Label className="form-check">
          <Checkbox checked={kick.checked} disabled={working} onCheckedChange={(checked) => setDraft({ ...draft, kick: checked === true })} />
          <span>{kick.label}</span>
        </Label>
      )}
      {step.kind === "failed" && (
        <p className="text-sm text-destructive" role="alert">
          {step.reason}
        </p>
      )}
      <AlertDialogFooter>
        <AlertDialogCancel disabled={working}>Cancel</AlertDialogCancel>
        <Button type="submit" variant="destructive" disabled={working || request === null}>
          {working ? acting : act}
        </Button>
      </AlertDialogFooter>
    </form>
  )
}
