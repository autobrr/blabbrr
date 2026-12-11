import { useQuery, useQueryClient } from "@tanstack/react-query"
import { useMemo, useState } from "react"

import type { MentionPreview } from "@/protocol"

import { useLookups, useSession } from "../kit"
import { createSaver } from "./words"

const wordsKey = ["mention-words"] as const

export type PingWords = {
  readonly words: readonly string[] | undefined
  readonly failed: boolean
  readonly problem: string | null
  readonly change: (words: readonly string[]) => void
  readonly current: () => readonly string[]
  readonly explain: (problem: string | null) => void
}

export function usePingWords(): PingWords {
  const lookups = useLookups()
  const session = useSession()
  const client = useQueryClient()
  const [problem, setProblem] = useState<string | null>(null)
  const query = useQuery({ queryKey: wordsKey, queryFn: ({ signal }) => lookups.mentionWords(signal), staleTime: 60_000, retry: false })
  const saver = useMemo(
    () =>
      createSaver((words) => session.saveMentionWords(words), {
        saved: (words) => client.setQueryData(wordsKey, [...words]),
        failed: (error) => {
          setProblem(error instanceof Error ? `Not saved: ${error.message}` : "Not saved. Try again.")
          void client.invalidateQueries({ queryKey: wordsKey })
        },
      }),
    [client, session],
  )
  return {
    words: query.data,
    failed: query.isError,
    problem,
    explain: setProblem,
    current: () => client.getQueryData<string[]>(wordsKey) ?? [],
    change: (words) => {
      setProblem(null)
      void client.cancelQueries({ queryKey: wordsKey })
      client.setQueryData(wordsKey, [...words])
      saver.want(words)
    },
  }
}

export function usePingSummary(): string {
  const lookups = useLookups()
  const query = useQuery({ queryKey: wordsKey, queryFn: ({ signal }) => lookups.mentionWords(signal), staleTime: 60_000, retry: false })
  const count = query.data?.length
  if (count === undefined || count === 0) {
    return "Pings on your nick"
  }
  return `Pings on your nick and ${count === 1 ? "1 word" : `${count} words`}`
}

export function usePreview(words: readonly string[]): { readonly preview: MentionPreview | undefined; readonly loading: boolean } {
  const lookups = useLookups()
  const query = useQuery({
    queryKey: ["mention-preview", ...words],
    queryFn: ({ signal }) => lookups.previewMentions(words, signal),
    enabled: words.length > 0,
    staleTime: 30_000,
    retry: false,
    placeholderData: (previous) => previous,
  })
  return { preview: words.length > 0 ? query.data : undefined, loading: query.isFetching }
}
