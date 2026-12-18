import { Pause, Play } from "lucide-react"
import { useEffect, useRef, useState, useSyncExternalStore, type PointerEvent, type ReactNode } from "react"

import { gifButton, gifState } from "@/core/presentation"
import type { BufferId, LinkPreview, MessageId } from "@/protocol"

import { useMediaQuery, useSession, useSessionState } from "../kit"
import { FirstFrame } from "../viewer"

type Props = {
  readonly buffer: BufferId
  readonly message: MessageId
  readonly link: string
  readonly picture: LinkPreview["picture"]
  readonly width: number
  readonly height: number
  readonly onError: () => void
  readonly children: (image: ReactNode, source: string) => ReactNode
}

export function PreviewPicture({ picture, ...props }: Props) {
  const { width, height, onError, children } = props
  if (picture === undefined) return children(null, "")
  const source = `api/previews/${picture.token}`
  if (picture.animated) return <Gif {...props} picture={picture} source={source} key={source} />
  return children(
    <img className="link-preview-picture" src={source} alt="" width={width} height={height}
      loading="lazy" decoding="async" draggable={false} onError={onError} />,
    source,
  )
}

function watchVisibility(notify: () => void) {
  document.addEventListener("visibilitychange", notify)
  return () => document.removeEventListener("visibilitychange", notify)
}

function Gif({ buffer, message, link, width, height, picture, source, onError, children }: Props & { picture: NonNullable<Props["picture"]>; source: string }) {
  const session = useSession()
  const choice = useSessionState(state => state.preferences.gifPlayback)
  const press = useSessionState(state => state.timelines.get(buffer)?.gifPresses.get(message)?.get(link))
  const reducedMotion = useMediaQuery("(prefers-reduced-motion: reduce)")
  const shown = useSyncExternalStore(watchVisibility, () => !document.hidden)
  const box = useRef<HTMLSpanElement>(null)
  const [inView, setInView] = useState(false)
  const [hovered, setHovered] = useState(false)
  useEffect(() => {
    if (!box.current) return
    const observer = new IntersectionObserver(entries => {
      const last = entries.at(-1)
      if (last) setInView(last.isIntersecting)
    })
    observer.observe(box.current)
    return () => observer.disconnect()
  }, [])
  const state = gifState({ choice, reducedMotion, inView, shown, hovered, press })
  if (hovered && state === "paused") setHovered(false)
  const button = gifButton(state)
  const over = (event: PointerEvent) => setHovered(event.pointerType === "mouse" || event.pointerType === "pen")
  const leave = () => setHovered(false)
  const scale = Math.min(1, 2 * Math.max(width, height) / Math.max(picture.width, picture.height))
  const image = (
    <span ref={box} className="link-preview-picture" style={{ aspectRatio: `${width} / ${height}` }}
      onPointerEnter={over} onPointerLeave={leave}>
      <FirstFrame source={source} width={Math.max(1, Math.round(picture.width * scale))}
        height={Math.max(1, Math.round(picture.height * scale))} hidden={state === "playing"} onError={onError} />
      {state === "playing" && <img src={source} alt="" draggable={false} onError={onError} />}
    </span>
  )
  return (
    <>
      {children(image, source)}
      {button && (
        <button type="button" className="gif-control" data-press={button.press} aria-label={button.label}
          onPointerEnter={over} onPointerLeave={leave}
          onClick={() => session.pressGif(buffer, message, link, button.press)}>
          {button.press === "play" ? <Play aria-hidden /> : <Pause aria-hidden />}
        </button>
      )}
    </>
  )
}
