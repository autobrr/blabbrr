import { useMemo } from "react"

import { nickFinder, type NickFinder } from "@/core/roster"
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

export function useMembers(buffer: Buffer | null, me: string): { members: Members; nicks: NickFinder } {
  const members = useRoster()
  const { list } = members
  const names =
    buffer?.kind === "query"
      ? buffer.name
      : (list ?? [])
          .map((member) => member.nick)
          .sort()
          .join(" ")
  const nicks = useMemo(() => nickFinder(names === "" ? [] : names.split(" "), me), [names, me])
  return { members, nicks }
}
