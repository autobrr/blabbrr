import type { SojuNetwork } from "@/protocol"

function countNetworks(count: number) {
  return `${count} ${count === 1 ? "network" : "networks"}`
}

export function importedNetworks(count: number) {
  return `Imported ${countNetworks(count)}`
}

export function sojuPicker(networks: readonly SojuNetwork[], username: string, skipped: ReadonlySet<string>) {
  const rows = networks.map(({ name, host, state, added }) => ({
    name, host, added,
    checked: added || !skipped.has(name),
    detail: added ? "Already in blabbrr" : state !== "connected" ? "soju is not connected to it right now" : "",
  }))
  const names = rows.filter((row) => row.checked && !row.added).map((row) => row.name)
  const hint = rows.length === 0
    ? "soju has no networks for this user yet."
    : rows.every((row) => row.added)
      ? "blabbrr already has every network that soju has."
      : `soju has ${countNetworks(rows.length)}. blabbrr signs in to each one you pick as ${username.trim()}/network@blabbrr.`
  return { rows, names, hint, action: `Import ${countNetworks(names.length)}` }
}
