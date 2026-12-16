import type { Timeline } from "@/core/timeline"

type PageEdge =
  | { readonly kind: "busy" | "quiet"; readonly text: string }
  | { readonly kind: "error"; readonly text: string; readonly action: string }

export type HistoryEdge =
  | PageEdge
  | { readonly kind: "empty"; readonly text: string }
  | { readonly kind: "skeleton"; readonly widths: readonly number[] }

type HistoryPanel = {
  readonly before: HistoryEdge | null
  readonly after: PageEdge | null
  readonly settling: boolean
}

const idle = { before: null, after: null, settling: false } as const
const empty = { kind: "empty", text: "Nothing has been said here yet." } as const
const skeleton = { kind: "skeleton", widths: [62, 38, 81, 45, 70, 28, 56, 74, 33, 60] } as const
const error = (text: string) => ({ kind: "error", text, action: "Try again" }) as const

export function historyPanel(timeline: Timeline | undefined, name: string): HistoryPanel {
  if (!timeline) return idle
  const { status, chunks, failed, inflight, hasOlder, edge, pending } = timeline
  if (status === "failed") {
    return { ...idle, before: error("This conversation could not be loaded.") }
  }
  if (chunks.length === 0) {
    if (status === "loading") return { ...idle, before: skeleton }
    return pending.length === 0 ? { ...idle, before: empty } : idle
  }
  return {
    before: failed.older ? error("Earlier messages could not be loaded.")
      : !hasOlder ? { kind: "quiet", text: `This is where ${name} begins.` }
      : inflight.older ? { kind: "busy", text: "Loading earlier messages" }
      : { kind: "quiet", text: "Scroll up for earlier messages" },
    after: status === "ready" && edge.kind === "detached"
      ? failed.newer ? error("Newer messages could not be loaded.")
        : inflight.newer ? { kind: "busy", text: "Loading newer messages" }
        : { kind: "quiet", text: "Scroll down for newer messages" }
      : null,
    settling: status === "loading",
  }
}
