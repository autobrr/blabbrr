import { useQuery } from "@tanstack/react-query"
import { useMemo } from "react"

import { nickFinder, type NickFinder } from "@/core/roster"
import { rosterVersion } from "@/core/session"
import type { AccountMasks, Buffer, Member, ModerationKind } from "@/protocol"

import { useLookups, useSessionState, useThrottled } from "../kit"

const settleMs = 1_000
const nothing: readonly ModerationKind[] = []
const noAccounts: AccountMasks = { ban: undefined, quiet: undefined }
const freshMs = 30_000

export type Members = {
  readonly list: readonly Member[] | undefined
  readonly may: readonly ModerationKind[]
  readonly byAccount: AccountMasks
  readonly state: "none" | "loading" | "ready" | "failed"
  readonly retry: () => void
}

export function useMembers(buffer: Buffer | null): Members {
  const lookups = useLookups()
  const id = buffer?.kind === "channel" && !buffer.closed ? buffer.id : null
  const version = useSessionState((state) => (id === null ? "" : rosterVersion(state.rosters, id)))
  const current = `${id ?? ""}:${version}`
  const settled = useThrottled(current, settleMs)
  const key = settled.startsWith(`${id ?? ""}:`) ? settled : current
  const query = useQuery({
    queryKey: ["members", id, key],
    queryFn: ({ signal }) => lookups.members(id ?? 0, signal),
    enabled: id !== null,
    staleTime: freshMs,
    retry: false,
    placeholderData: (previous, previousQuery) => (previousQuery?.queryKey[1] === id ? previous : undefined),
  })
  const retry = () => void query.refetch()
  if (id === null) {
    return { list: undefined, may: nothing, byAccount: noAccounts, state: "none", retry }
  }
  if (query.data !== undefined) {
    return { list: query.data.members, may: query.data.may, byAccount: query.data.byAccount, state: "ready", retry }
  }
  return { list: undefined, may: nothing, byAccount: noAccounts, state: query.isError ? "failed" : "loading", retry }
}

export function useNickFinder(buffer: Buffer | null, me: string): NickFinder {
  const { list } = useMembers(buffer)
  const names =
    buffer?.kind === "query"
      ? buffer.name
      : (list ?? [])
          .map((member) => member.nick)
          .sort()
          .join(" ")
  return useMemo(() => nickFinder(names === "" ? [] : names.split(" "), me), [names, me])
}
