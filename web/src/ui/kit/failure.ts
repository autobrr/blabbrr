import { toast } from "../primitives"

export function showFailure(error: unknown, fallback: string): void {
  toast.error(error instanceof Error ? error.message : fallback)
}
