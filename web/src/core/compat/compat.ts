import type { ServerVersion } from "@/protocol"

export type Build = { readonly version: string; readonly minimumServerVersion: string }

export type Outdated = {
  readonly side: "client" | "server"
  readonly client: string
  readonly server: string | null
  readonly needs: string
}

const unstamped = "dev"
const noMinimum = "0.0.0"
const semantic = /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-((?:0|[1-9]\d*|\d*[A-Za-z-][0-9A-Za-z-]*)(?:\.(?:0|[1-9]\d*|\d*[A-Za-z-][0-9A-Za-z-]*))*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$/

function read(version: string) {
  const parts = semantic.exec(version)
  return parts && { release: parts.slice(1, 4).map(Number), prerelease: parts[4]?.split(".") ?? [] }
}

function comparePart(left: string, right: string): number {
  const [leftNumeric, rightNumeric] = [/^\d+$/.test(left), /^\d+$/.test(right)]
  if (leftNumeric && rightNumeric) return Number(left) - Number(right)
  if (leftNumeric !== rightNumeric) return leftNumeric ? -1 : 1
  return left === right ? 0 : left < right ? -1 : 1
}

function compare(left: NonNullable<ReturnType<typeof read>>, right: NonNullable<ReturnType<typeof read>>): number {
  for (const [index, part] of left.release.entries()) {
    const difference = part - (right.release[index] ?? 0)
    if (difference) return difference
  }
  if (!left.prerelease.length || !right.prerelease.length) return right.prerelease.length - left.prerelease.length
  for (const [index, part] of left.prerelease.entries()) {
    const other = right.prerelease[index]
    const difference = other === undefined ? 1 : comparePart(part, other)
    if (difference) return difference
  }
  return left.prerelease.length - right.prerelease.length
}

export function isOlder(version: string, minimum: string): boolean {
  const [current, oldest] = [read(version), read(minimum)]
  return minimum !== noMinimum && current !== null && oldest !== null && compare(current, oldest) < 0
}

export function outdatedClient({ version }: Build, minimumClientVersion: string | undefined, server: string | null = null): Outdated | null {
  if (minimumClientVersion === undefined || !isOlder(version, minimumClientVersion)) return null
  return { side: "client", client: version, server, needs: minimumClientVersion }
}

export function outdated(build: Build, server: ServerVersion | null): Outdated | null {
  if (build.version === unstamped || server?.version === unstamped) return null
  const newer = server && outdatedClient(build, server.minimumClientVersion, server.version)
  if (newer) return newer
  const needs = build.minimumServerVersion
  const older = server ? isOlder(server.version, needs) : needs !== noMinimum
  return older ? { side: "server", client: build.version, server: server?.version ?? null, needs } : null
}
