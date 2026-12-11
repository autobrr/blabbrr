import { Eye, EyeOff, X } from "lucide-react"
import { useId } from "react"

import type { Buffer } from "@/protocol"

import { useSession, useSessionState } from "../kit"
import { withoutSite } from "../previews"
import { ToggleGroup, ToggleGroupItem } from "../primitives"

function chosenChats(buffers: readonly Buffer[]): readonly Buffer[] {
  return buffers.filter((buffer) => buffer.previews !== undefined && buffer.kind !== "server" && !buffer.closed)
}

export function PreviewSettings() {
  const session = useSession()
  const on = useSessionState((state) => state.preferences.linkPreviews)
  const sites = useSessionState((state) => state.preferences.neverPreview)
  const buffers = useSessionState((state) => state.buffers)
  const networks = useSessionState((state) => state.networks)
  const chosen = chosenChats(buffers)
  const headingId = useId()
  const hintId = useId()
  const sitesId = useId()
  const chatsId = useId()
  const placeOf = (buffer: Buffer) => networks.find((network) => network.id === buffer.network)?.name ?? ""
  return (
    <div className="setting" role="group" aria-labelledby={headingId} aria-describedby={hintId}>
      <h3 id={headingId}>Link previews</h3>
      <p id={hintId} className="settings-hint">
        With previews on, the blabbrr server opens each link to show its title and picture. It never opens your networks’ own sites or links with a passkey, and announce channels stay plain.
      </p>
      <ToggleGroup
        type="single"
        variant="outline"
        className="w-full"
        aria-label="Link previews"
        value={on ? "on" : "off"}
        onValueChange={(value) => {
          if (value !== "") {
            session.changePreferences({ linkPreviews: value === "on" })
          }
        }}
      >
        <ToggleGroupItem value="off" className="flex-1">
          Plain links
        </ToggleGroupItem>
        <ToggleGroupItem value="on" className="flex-1">
          Show previews
        </ToggleGroupItem>
      </ToggleGroup>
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
    </div>
  )
}

export function usePreviewSummary(): string {
  return useSessionState((state) => state.preferences.linkPreviews) ? "Link previews on" : "Plain links"
}
