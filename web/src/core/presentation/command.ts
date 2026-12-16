export const closePrivateChat = "Close private chat"

export type NickCommand = "mention" | "message" | "search" | "whois" | "ignore"

function validNick(nick: string) {
  return nick !== "" && !/^[#&!+]/.test(nick) && !/[\s,*?!@:]/.test(nick)
}

export function conversationForm(network: string, privateChat: boolean, name: string, key: string, saving: boolean) {
  const target = name.trim()
  const channel = /^[#&!+]/.test(target) ? target : "#" + target
  const invalid = privateChat
    ? !validNick(target) ? "Enter one nickname." : null
    : /[\s,:]/.test(channel) || channel.length < 2 ? "Enter one channel name."
      : /[\s,]/.test(key) ? "A channel key cannot contain spaces or commas." : null
  return {
    title: privateChat ? `Start a private chat on ${network}` : `Join a channel on ${network}`,
    label: privateChat ? "Nickname" : "Channel name",
    placeholder: privateChat ? "Nickname" : "#channel",
    keyLabel: privateChat ? null : "Channel key (optional)",
    action: privateChat ? saving ? "Opening…" : "Open chat" : saving ? "Joining…" : "Join channel",
    error: target ? invalid : null,
    command: saving || !target || invalid ? null : privateChat ? `/query ${target}` : `/join ${channel}${key ? " " + key : ""}`,
  }
}

export function nickActions(nick: string): { command: NickCommand; label: string; value: string }[] {
  if (!validNick(nick)) return []
  return [
    { command: "mention", label: "Mention", value: nick },
    { command: "message", label: "Message", value: `/query ${nick}` },
    { command: "search", label: "Search messages", value: `from:${nick}` },
    { command: "whois", label: "Whois", value: `/whois ${nick}` },
    { command: "ignore", label: "Ignore", value: `/ignore ${nick}` },
  ]
}

const commands: readonly [name: string, usage: string, scope?: "channel" | "query" | "conversation"][] = [
  ["/join", "#channel [key]"],
  ["/query", "nick [message]"],
  ["/msg", "target message"],
  ["/me", "action", "conversation"],
  ["/close", closePrivateChat, "query"],
  ["/nick", "new nickname"],
  ["/whois", "nick"],
  ["/away", "[message]"],
  ["/back", "Return from away"],
  ["/ignore", "[nick or mask]"],
  ["/unignore", "nick or mask"],
  ["/list", "[pattern]"],
  ["/notice", "nick or channel · text"],
  ["/part", "[#channel] [reason]"],
  ["/invite", "nick [#channel]"],
  ["/topic", "new topic", "channel"],
  ["/topic+", "new topic, encrypted", "channel"],
  ["/mode", "[#channel] modes"],
  ["/kick", "nick [reason]", "channel"],
  ["/ban", "nick or mask", "channel"],
  ["/unban", "nick or mask", "channel"],
  ["/kickban", "nick [reason]", "channel"],
  ["/quiet", "nick or mask", "channel"],
  ["/unquiet", "nick or mask", "channel"],
  ["/voice", "nick", "channel"],
  ["/devoice", "nick", "channel"],
  ["/op", "nick", "channel"],
  ["/deop", "nick", "channel"],
  ["/setkey", "[nick or #channel] [cbc:]key"],
  ["/delkey", "[nick or #channel]"],
  ["/keyx", "[nick]"],
  ["/quote", "raw IRC line"],
  ["/raw", "raw IRC line"],
  ["/leave", "[#channel] [reason]"],
]

export function commandSuggestions(prefix: string, room: string) {
  const match = prefix.toLowerCase()
  const choices = commands.filter(([name, , scope]) =>
    name.startsWith(match) && (!scope || scope === room || (scope === "conversation" && room !== "server")))
  return room === "query" ? choices.map((entry) => entry[0] === "/whois" ? ["/whois", "[nick]"] as const : entry) : choices
}

export function recallable(text: string, room: string) {
  const line = text.trim()
  if (!line || /[\r\n]/.test(text)) return false
  if (room === "query" && /^(?:identify|register|ghost|recover|release|regain|login|auth|set\s+password)\s/i.test(line)) return false
  if (!line.startsWith("/") || line.startsWith("//")) return true
  return /^\/(?:me|part|leave|invite|topic\+?|kick|k|ban|unban|kickban|kb|quiet|unquiet|voice|devoice|op|deop|close|nick|whois|away|back|ignore|unignore|list)(?:\s|$)/i.test(line)
    || /^\/(?:join|j|query)\s+\S+$/i.test(line)
}

export function isCommand(text: string): boolean {
  const line = text.trimStart()
  return line.startsWith("/") && !line.startsWith("//") && !/^\/me(\s|$)/i.test(line)
}
