import { Eye, EyeOff, X } from "lucide-react"
import { useId } from "react"

import type { Buffer } from "@/protocol"

import { useSession, useSessionState } from "../kit"
import { withoutSite } from "../previews"

function chosenChats(buffers: readonly Buffer[]): readonly Buffer[] {
  return buffers.filter((buffer) => buffer.previews !== undefined && buffer.kind !== "server" && !buffer.closed)
}

export function PreviewExceptions() {
  const session = useSession()
  const sites = useSessionState((state) => state.preferences.neverPreview)
  const buffers = useSessionState((state) => state.buffers)
  const networks = useSessionState((state) => state.networks)
  const chosen = chosenChats(buffers)
  const sitesId = useId()
  const chatsId = useId()
  const placeOf = (buffer: Buffer) => networks.find((network) => network.id === buffer.network)?.name ?? ""
  return (
    <>
      {sites.length > 0 && (
        <section className="preview-exceptions" aria-labelledby={sitesId}>
          <h4 id={sitesId}>Sites that stay plain</h4>
          <ul className="word-chips">
            {sites.map((site) => (
              <li key={site} className="word-chip">
                <span>{site}</span>
                <button
                  type="button"
                  aria-label={`Preview ${site} again`}
                  title="Preview again"
                  onClick={() => session.changePreferences({ neverPreview: withoutSite(session.getState().preferences.neverPreview, site) })}
                >
                  <X size={14} aria-hidden />
                </button>
              </li>
            ))}
          </ul>
        </section>
      )}
      {chosen.length > 0 && (
        <section className="preview-exceptions" aria-labelledby={chatsId}>
          <h4 id={chatsId}>Chats with their own choice</h4>
          <ul className="word-chips">
            {chosen.map((buffer) => (
              <li key={buffer.id} className="word-chip" data-choice={buffer.previews}>
                {buffer.previews === "on" ? <Eye size={13} aria-hidden /> : <EyeOff size={13} aria-hidden />}
                <span title={placeOf(buffer)}>{buffer.name}</span>
                <span className="sr-only">{buffer.previews === "on" ? ", previews shown" : ", plain links"}</span>
                <button type="button" aria-label={`Let ${buffer.name} follow this setting`} title="Follow this setting" onClick={() => session.choosePreviews(buffer.id, undefined)}>
                  <X size={14} aria-hidden />
                </button>
              </li>
            ))}
          </ul>
        </section>
      )}
    </>
  )
}

export function usePreviewSummary(): string {
  return useSessionState((state) => state.preferences.linkPreviews) ? "Link previews on" : "Plain links"
}
