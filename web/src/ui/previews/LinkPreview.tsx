import { useQuery } from "@tanstack/react-query"
import { useEffect, useRef, useState, type CSSProperties } from "react"

import type { BufferId, LinkPreview as Preview } from "@/protocol"

import { ActionMenu, ActionMenuButton, previewIcons, useLookups, useSession, useSessionState, type Actions } from "../kit"
import { toast } from "../primitives"
import { hiddenSite, previewMenuLabel, previewOptions, previewsShown, shapeOf, withoutSite, withSite, type PreviewCommand } from "@/core/presentation"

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
  const hidden = useSessionState((state) => preview !== undefined && hiddenSite(state.preferences, preview))
  if (preview === undefined || hidden) {
    return <div ref={spot} className="link-preview-spot" aria-hidden />
  }
  return <Card buffer={buffer} preview={preview} />
}

function Card({ buffer, preview }: { readonly buffer: BufferId; readonly preview: Preview }) {
  const session = useSession()
  const [broken, setBroken] = useState(false)
  const chat = useSessionState((state) => state.buffers.find((entry) => entry.id === buffer))
  const linkPreviews = useSessionState((state) => state.preferences.linkPreviews)
  if (!chat) return null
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
  const menu = previewOptions({ linkPreviews }, chat, preview.site)
  const hideSite = () => {
    const before = session.getState().preferences.neverPreview
    session.changePreferences({ neverPreview: withSite(before, preview.site) })
    toast(menu.siteNotice, {
      action: { label: menu.undo, onClick: () => session.changePreferences({ neverPreview: withoutSite(session.getState().preferences.neverPreview, preview.site) }) },
    })
  }
  const hideHere = () => {
    session.choosePreviews(buffer, menu.choice)
    toast(menu.roomNotice, { action: { label: menu.undo, onClick: () => session.choosePreviews(buffer, menu.before) } })
  }
  const run: Record<PreviewCommand, () => void> = { site: hideSite, room: hideHere }
  const actions: Actions = menu.groups.map((group) =>
    group.map(({ command, ...item }) => ({ ...item, icon: previewIcons[command], run: run[command] })),
  )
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
      <ActionMenuButton actions={actions} label={previewMenuLabel(preview.site)} className="link-preview-menu" />
    </div>
  )
}
