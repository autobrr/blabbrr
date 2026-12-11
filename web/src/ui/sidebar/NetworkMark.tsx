import { useState, type CSSProperties } from "react"

import type { NetworkStatus } from "@/protocol"

import { nickHue } from "../kit"

export function initialOf(name: string): string {
  const letter = Array.from(name).find((char) => /[\p{L}\p{N}]/u.test(char))
  return (letter ?? "?").toLocaleUpperCase()
}

export function NetworkMark({ network }: { readonly network: NetworkStatus }) {
  const [broken, setBroken] = useState<string | null>(null)
  const icon = network.icon !== undefined && network.icon !== broken ? network.icon : null
  if (icon === null) {
    return (
      <span className="network-mark" data-letter="" style={{ "--hue": nickHue(network.name) } as CSSProperties} aria-hidden>
        {initialOf(network.name)}
      </span>
    )
  }
  return (
    <span className="network-mark" data-tone={network.iconTone} aria-hidden>
      <img src={`api/networks/${network.id}/icon?v=${icon}`} alt="" width={16} height={16} decoding="async" draggable={false} onError={() => setBroken(icon)} />
    </span>
  )
}
