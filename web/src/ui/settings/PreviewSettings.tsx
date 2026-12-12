import { X } from "lucide-react"
import { useId } from "react"

import { previewExceptions } from "@/core/presentation"

import { roomIcons, useSession, useSessionState } from "../kit"
import { withoutSite } from "../previews"

export function PreviewExceptions() {
  const session = useSession()
  const sites = useSessionState((state) => state.preferences.neverPreview)
  const buffers = useSessionState((state) => state.buffers)
  const networks = useSessionState((state) => state.networks)
  const id = useId()
  return previewExceptions(sites, buffers, networks).map(({ title, help, items }, i) => (
    <section key={title} className="preview-exceptions" aria-labelledby={`${id}-${i}`}>
      <h4 id={`${id}-${i}`}>{title}</h4>
      <ul className="word-chips">
        {items.map(({ name, remove, target }) => {
          const chat = target.kind === "chat" ? target : null
          const Icon = chat && roomIcons[chat.icon]
          return (
            <li key={chat?.buffer ?? name} className="word-chip" data-choice={chat?.icon}>
              {Icon && <Icon size={13} aria-hidden />}
              <span title={chat?.network}>{name}</span>
              {chat && <span className="sr-only">{chat.description}</span>}
              <button
                type="button"
                aria-label={remove}
                title={help}
                onClick={() => {
                  if (chat) session.choosePreviews(chat.buffer, undefined)
                  else session.changePreferences({ neverPreview: withoutSite(session.getState().preferences.neverPreview, name) })
                }}
              >
                <X size={14} aria-hidden />
              </button>
            </li>
          )
        })}
      </ul>
    </section>
  ))
}
