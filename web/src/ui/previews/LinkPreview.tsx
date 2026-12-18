import { useQuery } from "@tanstack/react-query"
import { useCallback, useEffect, useRef, useState, type CSSProperties, type ReactNode } from "react"

import type { BufferId, LinkPreview as Preview, MessageId } from "@/protocol"

import { ActionMenu, ActionMenuButton, previewIcons, useLookups, useSession, useSessionState, type Actions } from "../kit"
import { toast } from "../primitives"
import { canLoadPreviews, hiddenSite, imageViewer, previewMenuLabel, previewOptions, shapeOf, withoutSite, withSite, type PreviewCommand } from "@/core/presentation"

import { ImageViewer } from "../viewer"
import { PreviewPicture } from "./PreviewPicture"

const nearMargin = "600px 0px"
const keptMs = 10 * 60_000
const forgottenMs = 30 * 60_000

type Row = { readonly buffer: BufferId; readonly message: MessageId }
type Props = Row & { readonly links: readonly string[] }

export function LinkPreviews({ buffer, message, links }: Props) {
  const shown = useSessionState((state) =>
    canLoadPreviews(
      state,
      state.buffers.find((entry) => entry.id === buffer),
    ),
  )
  return shown ? <Nearby buffer={buffer} message={message} links={links} /> : null
}

function Nearby({ buffer, message, links }: Props) {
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
  if (!near) return <div ref={spot} className="link-preview-spot" aria-hidden />
  return links.map(link => <Fetched key={link} buffer={buffer} message={message} link={link} />)
}

function Fetched({ buffer, message, link }: Row & { readonly link: string }) {
  const lookups = useLookups()
  const read = useQuery({
    queryKey: ["link-preview", link],
    queryFn: ({ signal }) => lookups.linkPreview(buffer, link, signal),
    staleTime: keptMs,
    gcTime: forgottenMs,
    retry: false,
  })
  const preview = read.data
  const hidden = useSessionState((state) => preview !== undefined && hiddenSite(state.preferences, preview))
  if (preview === undefined || hidden) return null
  return <Card buffer={buffer} message={message} link={link} preview={preview} />
}

function Card({ buffer, message, link, preview }: Row & { readonly link: string; readonly preview: Preview }) {
  const session = useSession()
  const [broken, setBroken] = useState(false)
  const failed = useCallback(() => setBroken(true), [])
  const [viewing, setViewing] = useState(false)
  const cardRef = useRef<HTMLAnchorElement>(null)
  const chat = useSessionState((state) => state.buffers.find((entry) => entry.id === buffer))
  const linkPreviews = useSessionState((state) => state.preferences.linkPreviews)
  if (!chat) return null
  const shape = shapeOf(preview)
  const look = broken ? "words" : shape.look
  const viewer = look === "picture" ? imageViewer(preview) : undefined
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

  const card = (picture: ReactNode, source: string) => (
    <>
      <ActionMenu actions={actions}>
        <a
          ref={cardRef}
          className="link-preview-card"
          href={preview.link}
          target="_blank"
          rel="noreferrer noopener"
          onClick={(event) => {
            if (viewer === undefined || event.button !== 0 || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
            event.preventDefault()
            setViewing(true)
          }}
        >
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
      {viewing && viewer !== undefined && <ImageViewer viewer={viewer} link={preview.link} source={source} onClose={() => setViewing(false)} returnFocus={() => cardRef.current?.focus()} />}
    </>
  )
  return (
    <div className="link-preview" data-look={look} style={size}>
      <PreviewPicture buffer={buffer} message={message} link={link} picture={look === "words" ? undefined : preview.picture}
        width={shape.width} height={shape.height} onError={failed}>
        {card}
      </PreviewPicture>
      <ActionMenuButton actions={actions} label={previewMenuLabel(preview.site)} className="link-preview-menu" />
    </div>
  )
}
