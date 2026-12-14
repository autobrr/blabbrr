import { useMemo } from "react"

import { nickIndex, transcriptNames, type TranscriptNames } from "@/core/roster"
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

function useRoster(): Members {
  const { retryMembers: retry } = useSession()
  const { state, data } = useSessionState((session) => session.roster)
  return { list: data?.members, may: data?.may ?? nothing, byAccount: data?.byAccount ?? noAccounts, state, retry }
}

export function useMembers(buffer: Buffer | null, me: string): { members: Members; nicks: TranscriptNames } {
  const members = useRoster()
  const { list } = members
  const kind = buffer?.kind
  const name = buffer?.name
  const index = useMemo(() => nickIndex(transcriptNames(kind && name !== undefined ? { kind, name } : null, list)), [kind, name, list])
  const nicks = useMemo(() => ({ index, self: me }), [index, me])
  return { members, nicks }
}
