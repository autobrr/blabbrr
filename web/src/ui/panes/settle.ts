import { drag, nearest, type Pane } from "@/core/presentation"

export { drag, nearest, position, type Pane } from "@/core/presentation"

export function release(origin: Pane, offset: number, velocity: number, hasEnd: boolean): Pane {
  return nearest(drag(origin, offset + velocity * 120, hasEnd))
}
