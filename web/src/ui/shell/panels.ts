import { stored } from "../kit"

export type Side = "channels" | "people"

type Docked = Readonly<Record<Side, boolean>>

const everyPanel: Docked = { channels: true, people: true }

const docked = stored<Docked>(
  "snug.dockedPanels",
  (value) => {
    const saved = typeof value === "object" && value !== null ? (value as Partial<Record<Side, unknown>>) : {}
    return { channels: saved.channels !== false, people: saved.people !== false }
  },
  everyPanel,
)

export function useDocked(): Docked & { readonly toggle: (side: Side) => void } {
  return { ...docked.useValue(), toggle }
}

function toggle(side: Side): void {
  const now = docked.read()
  docked.write({ ...now, [side]: !now[side] })
}
