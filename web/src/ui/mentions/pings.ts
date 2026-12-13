import { useEffect, useMemo } from "react"

import { createPingEditor } from "@/core/presentation"

import { useLookups, useSession } from "../kit"

export function usePingEditor(open: boolean) {
  const lookups = useLookups()
  const session = useSession()
  const editor = useMemo(() => createPingEditor({
    read: () => lookups.mentionWords(),
    save: (words) => session.saveMentionWords(words),
    formFailure: session.formFailure,
    preview: (words) => lookups.previewMentions(words),
  }), [lookups, session])
  useEffect(() => {
    if (open) editor.dispatch({ kind: "refresh" })
  }, [editor, open])
  return editor
}
