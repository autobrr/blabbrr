import { useId, useState, type SubmitEvent } from "react"

import type { AccountMasks, BufferId, Member } from "@/protocol"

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
import { maskFor, type Asked, type Reach } from "@/core/presentation"

export type Asking = { readonly kind: Asked; readonly member: Member }

type Props = { readonly asking: Asking | null; readonly buffer: BufferId; readonly channel: string; readonly byAccount: AccountMasks; readonly onClose: () => void }

export function ModerateDialog({ asking, buffer, channel, byAccount, onClose }: Props) {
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

const words: Record<Asked, { readonly title: (nick: string, channel: string) => string; readonly about: (channel: string) => string; readonly act: string; readonly acting: string }> = {
  kick: { title: (nick, channel) => `Kick ${nick} from ${channel}?`, about: () => "They can come back right away.", act: "Kick", acting: "Kicking…" },
  ban: { title: (nick, channel) => `Ban ${nick} from ${channel}?`, about: () => "They cannot come back while the ban is set.", act: "Ban", acting: "Banning…" },
  quiet: { title: (nick, channel) => `Quiet ${nick} in ${channel}?`, about: (channel) => `They stay in ${channel} but cannot talk until you lift it.`, act: "Quiet", acting: "Quieting…" },
}

type Step = { readonly kind: "asking" } | { readonly kind: "working" } | { readonly kind: "failed"; readonly reason: string }

type AskProps = { readonly asking: Asking; readonly buffer: BufferId; readonly channel: string; readonly accountMask: string | undefined; readonly onDone: () => void }

const unknownReach: Record<Reach, string> = {
  nick: "",
  host: "blabbrr does not know where they connect from yet.",
  account: "blabbrr does not know an account for them. They may not be signed in.",
}

function Ask({ asking, buffer, channel, accountMask, onDone }: AskProps) {
  const session = useSession()
  const formId = useId()
  const { kind, member } = asking
  const [reason, setReason] = useState("")
  const [reach, setReach] = useState<Reach>("nick")
  const [kickToo, setKickToo] = useState(true)
  const [step, setStep] = useState<Step>({ kind: "asking" })
  const said = words[kind]
  const listed = kind !== "kick"
  const mask = maskFor(member, reach, accountMask)
  const hostKnown = maskFor(member, "host") !== null
  const accountKnown = maskFor(member, "account", accountMask) !== null
  const working = step.kind === "working"

  const submit = async (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault()
    setStep({ kind: "working" })
    try {
      const result = await session.moderate(buffer, {
        kind,
        nick: member.nick,
        reach: listed ? reach : undefined,
        kick: kind === "ban" ? kickToo : undefined,
        reason: kind === "quiet" ? undefined : reason.trim() || undefined,
      })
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
      <AlertDialogTitle>{said.title(member.nick, channel)}</AlertDialogTitle>
      <AlertDialogDescription>{said.about(channel)}</AlertDialogDescription>
      {listed && (
        <div className="form-field">
          <span id={`${formId}-reach`}>{kind === "ban" ? "Ban" : "Quiet"} by</span>
          <ToggleGroup
            type="single"
            className="moderate-reach"
            aria-labelledby={`${formId}-reach`}
            value={reach}
            onValueChange={(next) => {
              if (next === "nick" || next === "host" || next === "account") {
                setReach(next)
              }
            }}
          >
            <ToggleGroupItem value="nick" className="moderate-choice" disabled={working}>
              Their nick
            </ToggleGroupItem>
            <ToggleGroupItem value="host" className="moderate-choice" disabled={working || !hostKnown}>
              Where they connect from
            </ToggleGroupItem>
            {accountMask !== undefined && (
              <ToggleGroupItem value="account" className="moderate-choice" disabled={working || !accountKnown}>
                Their account
              </ToggleGroupItem>
            )}
          </ToggleGroup>
          <small>{mask === null ? unknownReach[reach] : <code className="moderate-mask">{mask}</code>}</small>
          {accountMask !== undefined && !accountKnown && <small>blabbrr does not know an account for them, so Their account is off.</small>}
        </div>
      )}
      {kind !== "quiet" && (
        <div className="form-field">
          <Label htmlFor={`${formId}-reason`}>Reason</Label>
          <TextInput
            id={`${formId}-reason`}
            data-first-field=""
            value={reason}
            maxLength={300}
            disabled={working}
            placeholder="Optional. Everyone in the channel sees it."
            onChange={(event) => setReason(event.target.value)}
          />
        </div>
      )}
      {kind === "ban" && (
        <Label className="form-check">
          <Checkbox checked={kickToo} disabled={working} onCheckedChange={(checked) => setKickToo(checked === true)} />
          <span>Kick them out now too</span>
        </Label>
      )}
      {step.kind === "failed" && (
        <p className="text-sm text-destructive" role="alert">
          {step.reason}
        </p>
      )}
      <AlertDialogFooter>
        <AlertDialogCancel disabled={working}>Cancel</AlertDialogCancel>
        <Button type="submit" variant="destructive" disabled={working}>
          {working ? said.acting : said.act}
        </Button>
      </AlertDialogFooter>
    </form>
  )
}
