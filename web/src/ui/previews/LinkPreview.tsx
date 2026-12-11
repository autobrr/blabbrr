import { useQuery } from "@tanstack/react-query"
import { EyeOff, Globe } from "lucide-react"
import { useEffect, useRef, useState, type CSSProperties } from "react"

import type { BufferId, LinkPreview as Preview, PreviewChoice } from "@/protocol"

import { ActionMenu, ActionMenuButton, useLookups, useSession, useSessionState, type Actions } from "../kit"
import { toast } from "../primitives"
import { choiceFor, previewsShown, shapeOf, withoutSite, withSite } from "@/core/presentation"

const nearMargin = "600px 0px"
const keptMs = 10 * 60_000
const forgottenMs = 30 * 60_000

type Props = { readonly buffer: BufferId; readonly link: string }

export function LinkPreview({ buffer, link }: Props) {
  const shown = useSessionState((state) =>
    previewsShown(
      state.preferences,
      state.buffers.find((entry) => entry.id === buffer),
    ),
  )
  return shown ? <Fetched buffer={buffer} link={link} /> : null
}

function useNear(): [React.RefObject<HTMLDivElement | null>, boolean] {
  const spot = useRef<HTMLDivElement>(null)
  const [near, setNear] = useState(false)
  useEffect(() => {
    const target = spot.current
    if (near || target === null) {
      return
    }
    const watch = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setNear(true)
        }
      },
      { rootMargin: nearMargin },
    )
    watch.observe(target)
    return () => watch.disconnect()
  }, [near])
  return [spot, near]
}

function Fetched({ buffer, link }: Props) {
  const lookups = useLookups()
  const [spot, near] = useNear()
  const read = useQuery({
    queryKey: ["link-preview", link],
    queryFn: ({ signal }) => lookups.linkPreview(buffer, link, signal),
    enabled: near,
    staleTime: keptMs,
    gcTime: forgottenMs,
    retry: false,
  })
  const preview = read.data
  const hidden = useSessionState((state) => preview !== undefined && state.preferences.neverPreview.includes(preview.site))
  if (preview === undefined || hidden) {
    return <div ref={spot} className="link-preview-spot" aria-hidden />
  }
  return <Card buffer={buffer} preview={preview} />
}

function Card({ buffer, preview }: { readonly buffer: BufferId; readonly preview: Preview }) {
  const session = useSession()
  const [broken, setBroken] = useState(false)
  const shape = shapeOf(preview)
  const look = broken ? "words" : shape.look
  const picture =
    preview.picture === undefined || look === "words" ? null : (
      <img
        className="link-preview-picture"
        src={`api/previews/${preview.picture.token}`}
        alt=""
        width={shape.width}
        height={shape.height}
        loading="lazy"
        decoding="async"
        draggable={false}
        onError={() => setBroken(true)}
      />
    )
  if (look === "picture" && broken) {
    return null
  }

  const hideSite = () => {
    const before = session.getState().preferences.neverPreview
    session.changePreferences({ neverPreview: withSite(before, preview.site) })
    toast(`Links to ${preview.site} stay plain now`, {
      action: { label: "Undo", onClick: () => session.changePreferences({ neverPreview: withoutSite(session.getState().preferences.neverPreview, preview.site) }) },
    })
  }
  const hideHere = () => {
    const state = session.getState()
    const chat = state.buffers.find((entry) => entry.id === buffer)
    if (chat === undefined) {
      return
    }
    const before: PreviewChoice = chat.previews
    session.choosePreviews(buffer, choiceFor(state.preferences, chat, false))
    toast(`Link previews are off in ${chat.name}`, { action: { label: "Undo", onClick: () => session.choosePreviews(buffer, before) } })
  }
  const chatName = session.getState().buffers.find((entry) => entry.id === buffer)?.name ?? "this chat"
  const actions: Actions = [
    [
      { label: `Never preview ${preview.site}`, icon: Globe, run: hideSite },
      { label: `Hide link previews in ${chatName}`, icon: EyeOff, run: hideHere },
    ],
  ]
  const size = { "--preview-width": `${shape.width}px`, "--preview-height": `${shape.height}px` } as CSSProperties

  return (
    <div className="link-preview" data-look={look} style={size}>
      <ActionMenu actions={actions}>
        <a className="link-preview-card" href={preview.link} target="_blank" rel="noreferrer noopener">
          {look !== "thumb" && picture}
          {look !== "picture" && (
            <span className="link-preview-words">
              <span className="link-preview-site">{preview.name ?? preview.site}</span>
              {preview.title !== undefined && <span className="link-preview-title">{preview.title}</span>}
              {preview.description !== undefined && <span className="link-preview-description">{preview.description}</span>}
            </span>
          )}
          {look === "thumb" && picture}
        </a>
      </ActionMenu>
      <ActionMenuButton actions={actions} label={`Options for the preview of ${preview.site}`} className="link-preview-menu" />
    </div>
  )
}
