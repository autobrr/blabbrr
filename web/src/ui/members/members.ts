import { useMemo } from "react"

import { transcriptNames, type TranscriptNames } from "@/core/roster"
import type { AccountMasks, Buffer, Member, ModerationKind } from "@/protocol"

import { useSession, useSessionState } from "../kit"

const nothing: readonly ModerationKind[] = []
const noAccounts: AccountMasks = { ban: undefined, quiet: undefined }

export type Members = {
  readonly list: readonly Member[] | undefined
  readonly may: readonly ModerationKind[]
  readonly byAccount: AccountMasks
  readonly state: "none" | "loading" | "ready" | "failed"
  readonly retry: () => void
}

export function useMembers(buffer: Buffer | null, me: string): { members: Members; nicks: TranscriptNames } {
  const { retryMembers: retry } = useSession()
  const { state, data, names } = useSessionState((session) => session.roster)
  const members = { list: data?.members, may: data?.may ?? nothing, byAccount: data?.byAccount ?? noAccounts, state, retry }
  const kind = buffer?.kind
  const name = buffer?.name
  const index = useMemo(() => transcriptNames(kind && name !== undefined ? { kind, name } : null, names), [kind, name, names])
  const nicks = useMemo(() => ({ index, self: me }), [index, me])
  return { members, nicks }
}
