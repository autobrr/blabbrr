import { useMemo } from "react"

import type { Collapsed } from "@/core/presentation"
import type { NetworkId } from "@/protocol"

import { stored } from "../kit"

const folds = stored<readonly NetworkId[]>("snug.foldedNetworks", (value) => (Array.isArray(value) ? value.filter((entry): entry is NetworkId => typeof entry === "number") : []), [])

function setFolded(network: NetworkId, folded: boolean): void {
  const rest = folds.read().filter((entry) => entry !== network)
  folds.write(folded ? [...rest, network] : rest)
}

export function useFolds(): { readonly folded: ReadonlySet<NetworkId>; readonly setFolded: (network: NetworkId, folded: boolean) => void } {
  const list = folds.useValue()
  return { folded: useMemo(() => new Set(list), [list]), setFolded }
}

const mutedOpen = stored<boolean>("snug.mutedOpen", (value) => value === true, false)

export function useMutedOpen(): { readonly open: boolean; readonly setOpen: (open: boolean) => void } {
  return { open: mutedOpen.useValue(), setOpen: mutedOpen.write }
}

export const sectionFolds = {
  pinned: stored("snug.pinnedClosed", (value) => value === true, false),
  direct: stored("snug.directClosed", (value) => value === true, false),
  following: stored("snug.networksClosed", (value) => value === true, false),
}

export const readCollapsed = (overview: boolean): Collapsed => ({
  overview,
  pinned: sectionFolds.pinned.read(),
  direct: sectionFolds.direct.read(),
  following: sectionFolds.following.read(),
  muted: !mutedOpen.read(),
  networks: folds.read(),
})
