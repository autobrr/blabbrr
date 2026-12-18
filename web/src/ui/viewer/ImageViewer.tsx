import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type PointerEvent as ReactPointerEvent } from "react"

import { layout, type ImageViewer as Viewer, type ViewerCommand } from "@/core/presentation"

import { IconAction, viewerIcons } from "../kit"
import {
  Button,
  Dialog,
  DialogFrame,
  DialogOverlay,
  DialogPortal,
  DialogTitle,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
  toast,
} from "../primitives"
import { FirstFrame } from "./FirstFrame"
import { centred, fitView, hitsImage, imageRect, measure, panBy, toggle, wheelFactor, zoomAt, type Frame, type Size, type View } from "./zoom"

type Props = {
  readonly viewer: Viewer
  readonly link: string
  readonly source: string
  readonly onClose: () => void
  readonly returnFocus: () => void
}

type Gesture = { readonly kind: "idle" } | { readonly kind: "backdrop" } | { readonly kind: "pan"; readonly backdrop: boolean; readonly moved: boolean; readonly at: Size }

const step = Math.SQRT2
const idle: Gesture = { kind: "idle" }

const scrim: CSSProperties = { background: `rgb(0 0 0 / ${String(layout.viewerScrim)})` }
const frameStyle = {
  "--viewer-inset": String(layout.viewerInset) + "rem",
  "--viewer-pad": String(layout.viewerPad) + "rem",
  "--viewer-gap": String(layout.viewerGap) + "rem",
} as CSSProperties

function rootSize() {
  return Number.parseFloat(getComputedStyle(document.documentElement).fontSize) || 16
}

async function pngOf(picture: HTMLImageElement | null) {
  if (picture === null) throw new Error("the viewer has no picture")
  await picture.decode()
  const canvas = new OffscreenCanvas(picture.naturalWidth, picture.naturalHeight)
  const context = canvas.getContext("2d")
  if (context === null) throw new Error("the browser cannot draw the picture")
  context.drawImage(picture, 0, 0)
  return canvas.convertToBlob({ type: "image/png" })
}

export function ImageViewer({ viewer, link, source, onClose, returnFocus }: Props) {
  const frameRef = useRef<HTMLDivElement>(null)
  const pictureRef = useRef<HTMLImageElement>(null)
  const [size, setSize] = useState<Size>([window.innerWidth, window.innerHeight])
  const [rem, setRem] = useState(16)
  const [view, setView] = useState<View>(fitView)
  const [dragging, setDragging] = useState(false)
  const gesture = useRef<Gesture>(idle)
  const frame: Frame = measure(size, [viewer.width, viewer.height], layout.viewerBand * rem)
  const live = useRef({ frame, view })
  useLayoutEffect(() => {
    live.current = { frame, view }
  })

  useLayoutEffect(() => {
    const node = frameRef.current
    if (node === null) return
    const watch = new ResizeObserver(() => {
      setSize([node.clientWidth, node.clientHeight])
      setRem(rootSize())
    })
    watch.observe(node)
    return () => watch.disconnect()
  }, [])

  useEffect(() => {
    const node = frameRef.current
    if (node === null) return
    const wheel = (event: WheelEvent) => {
      if (event.target instanceof Element && event.target.closest(".image-viewer-tools") !== null) return
      event.preventDefault()
      const { frame, view } = live.current
      const box = node.getBoundingClientRect()
      const at: Size = [event.clientX - box.left, event.clientY - box.top]
      if (event.ctrlKey || event.metaKey) {
        setView(zoomAt(view, view.scale * wheelFactor(event.deltaY), centred(at, frame), frame))
      } else {
        setView(panBy(view, [-event.deltaX, -event.deltaY], frame))
      }
    }
    node.addEventListener("wheel", wheel, { passive: false })
    return () => node.removeEventListener("wheel", wheel)
  }, [])

  const zoomed = view.scale > 1
  const [x, y, w, h] = imageRect(view, frame)
  const pictureStyle = { left: x, top: y, width: w, height: h }

  const local = (event: { clientX: number; clientY: number }): Size => {
    const box = frameRef.current?.getBoundingClientRect()
    return [event.clientX - (box?.left ?? 0), event.clientY - (box?.top ?? 0)]
  }
  const onBody = (at: Size) => {
    const [bx, by, bw, bh] = frame.body
    return at[0] >= bx && at[0] <= bx + bw && at[1] >= by && at[1] <= by + bh
  }
  const outside = (target: EventTarget) =>
    !(target instanceof Element) || !(frameRef.current?.contains(target) ?? false)
  const inTools = (target: EventTarget) =>
    outside(target) || (target instanceof Element && target.closest(".image-viewer-tools") !== null)

  const pointerDown = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (event.button !== 0 || inTools(event.target)) return
    const at = local(event)
    const body = onBody(at)
    const backdrop = !body || !hitsImage(view, at, frame)
    if (zoomed && body) {
      gesture.current = { kind: "pan", backdrop, moved: false, at }
      event.currentTarget.setPointerCapture(event.pointerId)
      setDragging(true)
    } else {
      gesture.current = backdrop ? { kind: "backdrop" } : idle
    }
  }
  const pointerMove = (event: ReactPointerEvent<HTMLDivElement>) => {
    const now = gesture.current
    if (now.kind !== "pan") return
    const at = local(event)
    const delta: Size = [at[0] - now.at[0], at[1] - now.at[1]]
    if (delta[0] === 0 && delta[1] === 0) return
    gesture.current = { kind: "pan", backdrop: false, moved: true, at }
    setView((before) => panBy(before, delta, frame))
  }
  const pointerUp = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (inTools(event.target)) return
    const now = gesture.current
    setDragging(false)
    if (now.kind === "pan") {
      gesture.current = !now.moved && now.backdrop ? { kind: "backdrop" } : idle
    }
    if (gesture.current.kind !== "backdrop") return
    gesture.current = idle
    const at = local(event)
    if (!onBody(at) || !hitsImage(view, at, frame)) onClose()
  }
  const pointerCancel = () => {
    gesture.current = idle
    setDragging(false)
  }

  const keys = (event: React.KeyboardEvent) => {
    const modified = event.ctrlKey || event.metaKey
    if (event.altKey || outside(event.target)) return
    if (event.key === "0" && (modified || !event.shiftKey)) {
      setView(fitView)
    } else if (modified && (event.key === "=" || event.key === "+")) {
      setView(zoomAt(view, view.scale * step, [0, 0], frame))
    } else if (modified && (event.key === "-" || event.key === "_")) {
      setView(zoomAt(view, view.scale / step, [0, 0], frame))
    } else {
      return
    }
    event.preventDefault()
  }

  const copyImage = async () => {
    try {
      await navigator.clipboard.write([new ClipboardItem({ "image/png": pngOf(pictureRef.current) })])
      toast(viewer.notices.image)
    } catch {
      toast.error(viewer.notices.imageFailed)
    }
  }
  const copyLink = async () => {
    try {
      await navigator.clipboard.writeText(link)
      toast(viewer.notices.link)
    } catch {
      toast.error(viewer.notices.linkFailed)
    }
  }
  const download = () => {
    const anchor = document.createElement("a")
    anchor.href = source
    anchor.download = viewer.file
    anchor.click()
  }
  const run: Record<Exclude<ViewerCommand, "more" | "details">, () => void> = {
    zoom: () => setView(toggle(view, [0, 0], frame)),
    fit: () => setView(fitView),
    download,
    browser: () => window.open(link, "_blank", "noopener,noreferrer"),
    close: onClose,
    image: () => void copyImage(),
    link: () => void copyLink(),
  }

  const tool = ({ command, label }: Viewer["tools"][number]) => {
    const Icon = viewerIcons[command]
    if (command === "more") {
      return (
        <DropdownMenu key={command}>
          <DropdownMenuTrigger asChild>
            <Button type="button" variant="ghost" size="icon" aria-label={label} className="relative shrink-0">
              <Icon aria-hidden />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="image-viewer-menu">
            {viewer.menu.map((group, index) => [
              ...(index > 0 ? [<DropdownMenuSeparator key={`gap ${String(index)}`} />] : []),
              ...group.map((entry) => {
                const EntryIcon = viewerIcons[entry.command]
                if (entry.command === "details") {
                  return (
                    <DropdownMenuSub key={entry.command}>
                      <DropdownMenuSubTrigger>
                        <EntryIcon aria-hidden />
                        {entry.label}
                      </DropdownMenuSubTrigger>
                      <DropdownMenuSubContent className="image-viewer-details">
                        {viewer.details.map((line) => (
                          <DropdownMenuLabel key={line}>{line}</DropdownMenuLabel>
                        ))}
                      </DropdownMenuSubContent>
                    </DropdownMenuSub>
                  )
                }
                const action = entry.command === "more" ? undefined : run[entry.command]
                return (
                  <DropdownMenuItem key={entry.command} onSelect={action}>
                    <EntryIcon aria-hidden />
                    {entry.label}
                  </DropdownMenuItem>
                )
              }),
            ])}
          </DropdownMenuContent>
        </DropdownMenu>
      )
    }
    const shown = command === "zoom" && zoomed ? viewer.zoomed : { command, label }
    const ShownIcon = viewerIcons[shown.command]
    const action = shown.command === "details" || shown.command === "more" ? undefined : run[shown.command]
    return (
      <IconAction key={command} label={shown.label} onClick={action} data-command={shown.command}>
        <ShownIcon aria-hidden />
      </IconAction>
    )
  }

  const CloseIcon = viewerIcons.close
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogPortal container={document.body}>
        <DialogOverlay style={scrim} />
        <DialogFrame
          ref={frameRef}
          className="image-viewer"
          style={frameStyle}
          aria-label={viewer.label}
          aria-describedby={undefined}
          data-zoomed={zoomed ? "" : undefined}
          data-dragging={dragging ? "" : undefined}
          tabIndex={-1}
          onOpenAutoFocus={(event) => {
            event.preventDefault()
            frameRef.current?.focus()
          }}
          onCloseAutoFocus={(event) => {
            event.preventDefault()
            returnFocus()
          }}
          onEscapeKeyDown={(event) => {
            if (!zoomed) return
            event.preventDefault()
            setView(fitView)
          }}
          onKeyDown={keys}
          onPointerDown={pointerDown}
          onPointerMove={pointerMove}
          onPointerUp={pointerUp}
          onPointerCancel={pointerCancel}
          onDoubleClick={(event) => {
            const at = local(event)
            if (inTools(event.target) || !onBody(at)) return
            setView(toggle(view, centred(at, frame), frame))
          }}
        >
          <DialogTitle className="visually-hidden">{viewer.label}</DialogTitle>
          {viewer.animated ? (
            <FirstFrame source={source} originalRef={pictureRef} width={viewer.width} height={viewer.height}
              className="image-viewer-picture" style={pictureStyle} />
          ) : (
            <img ref={pictureRef} src={source} alt="" draggable={false} className="image-viewer-picture" style={pictureStyle} />
          )}
          <div className="image-viewer-tools" role="toolbar" aria-label={viewer.label}>
            <div className="image-viewer-group">{viewer.tools.map(tool)}</div>
            <div className="image-viewer-group">
              <IconAction label={viewer.close.label} onClick={onClose} data-command="close">
                <CloseIcon aria-hidden />
              </IconAction>
            </div>
          </div>
        </DialogFrame>
      </DialogPortal>
    </Dialog>
  )
}
