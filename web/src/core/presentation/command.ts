export type NickCommand = "mention" | "message" | "search"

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
  ]
}

export function isCommand(text: string): boolean {
  const line = text.trimStart()
  return line.startsWith("/") && !line.startsWith("//") && !/^\/me(\s|$)/i.test(line)
}
