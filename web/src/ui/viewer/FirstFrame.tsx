import { useEffect, useRef, type CSSProperties, type RefObject } from "react"

type Props = {
  readonly source: string
  readonly width: number
  readonly height: number
  readonly className?: string
  readonly style?: CSSProperties
  readonly hidden?: boolean
  readonly onError?: () => void
  readonly originalRef?: RefObject<HTMLImageElement | null>
}

export function FirstFrame({ source, width, height, className, style, hidden, onError, originalRef }: Props) {
  const ref = useRef<HTMLCanvasElement>(null)
  useEffect(() => {
    const canvas = ref.current
    const context = canvas?.getContext("2d")
    if (!canvas || !context) return
    const image = new Image()
    if (originalRef) originalRef.current = image
    image.onload = () => {
      context.clearRect(0, 0, width, height)
      context.drawImage(image, 0, 0, width, height)
    }
    image.onerror = onError ?? null
    image.src = source
    return () => {
      if (originalRef) originalRef.current = null
      image.onload = null
      image.onerror = null
    }
  }, [source, width, height, onError, originalRef])
  return <canvas ref={ref} width={width} height={height} className={className} style={style} hidden={hidden} aria-hidden />
}
