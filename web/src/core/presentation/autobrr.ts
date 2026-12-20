import type { AutobrrPrompt } from "@/protocol"

export function autobrrDialog(prompt: AutobrrPrompt | null) {
  if (!prompt) return null
  if (prompt.kind === "revoked") return {
    title: `autobrr monitoring ended for ${prompt.network}`,
    warning: "Run ./blabbrr autobrr grant NETWORK CHANNEL [CHANNEL...] on your server with every channel autobrr should read. Copy the new password into Network password in autobrr.",
    cancel: "Dismiss", action: null, busy: false,
  }
  const leave = prompt.kind === "leave"
  return {
    title: `Stop autobrr monitoring on ${prompt.network}?`,
    warning: (leave ? "Leaving this channel" : "Saving these changes") +
      " ends autobrr access to every channel on this network. To restore monitoring, issue a new grant on your server and update Network password in autobrr.",
    cancel: "Cancel",
    action: leave ? "Leave and revoke" : "Save and revoke",
    busy: prompt.busy,
  }
}
