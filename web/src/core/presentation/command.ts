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

export function operatorPanel(prompt: { networkName: string; name: string; busy: boolean; error: string | null }) {
  return {
    title: `${prompt.networkName} · Operator sign-in`,
    name: prompt.name,
    nameLabel: "Operator name",
    passwordLabel: "Password",
    action: prompt.busy ? "Signing in…" : "Sign in",
    cancel: "Cancel",
    busy: prompt.busy,
    error: prompt.error,
  }
}

type Command = readonly [name: string, usage: string, hint: string, scope?: "channel" | "query" | "conversation"]

function operator(name: string, usage: string, hint: string): Command {
  return [name, usage, hint + " IRC operator only. Syntax varies by server."]
}

const commands: readonly Command[] = [
  ["/join", "#channel [key]", "Join a channel."],
  ["/query", "nick [message]", "Open a private chat."],
  ["/msg", "target message", "Send a message to a nick or channel."],
  ["/me", "action", "Describe what you’re doing.", "conversation"],
  ["/close", closePrivateChat, "Remove this chat from the sidebar.", "query"],
  ["/nick", "new nickname", "Change your nickname on this network."],
  ["/who", "[mask]", "List matching users. Filters vary by server."],
  ["/whois", "nick", "Look up a user on this network."],
  ["/whowas", "nick [count]", "Look up a nickname that’s no longer in use."],
  ["/away", "[message]", "Set your away message."],
  ["/back", "Return from away", "Clear your away message."],
  ["/ignore", "[nick or mask]", "Ignore someone or list your ignores."],
  ["/unignore", "nick or mask", "Remove an ignore."],
  ["/list", "[pattern]", "Find channels on this network."],
  ["/notice", "nick or channel · text", "Send a notice."],
  ["/part", "[#channel] [reason]", "Leave a channel."],
  ["/invite", "nick [#channel]", "Invite someone to a channel."],
  ["/topic", "new topic", "Change this channel’s topic.", "channel"],
  ["/topic+", "new topic, encrypted", "Set an encrypted topic. Needs a saved Blowfish key.", "channel"],
  ["/mode", "[#channel] modes", "Change modes. Flags vary by server."],
  ["/kick", "nick [reason]", "Remove someone from this channel.", "channel"],
  ["/ban", "nick or mask", "Set a channel ban.", "channel"],
  ["/unban", "nick or mask", "Remove a channel ban.", "channel"],
  ["/kickban", "nick [reason]", "Ban someone and remove them from this channel.", "channel"],
  ["/quiet", "nick or mask", "Silence someone in this channel.", "channel"],
  ["/unquiet", "nick or mask", "Remove a channel quiet.", "channel"],
  ["/voice", "nick", "Give someone a voice in a moderated channel.", "channel"],
  ["/devoice", "nick", "Remove someone’s voice in this channel.", "channel"],
  ["/op", "nick", "Grant channel operator status.", "channel"],
  ["/deop", "nick", "Remove channel operator status.", "channel"],
  ["/setkey", "[nick or #channel] [cbc:]key", "Save a Blowfish key for a conversation."],
  ["/delkey", "[nick or #channel]", "Remove a Blowfish key."],
  ["/keyx", "[nick]", "Exchange a Blowfish key in a private chat."],
  ["/quote", "raw IRC line", "Send one IRC line to the server."],
  ["/raw", "raw IRC line", "Send one IRC line to the server."],
  ["/leave", "[#channel] [reason]", "Leave a channel."],
  ["/motd", "[server]", "Read the server’s message of the day."],
  ["/version", "[server]", "Show the server software version."],
  ["/time", "[server]", "Show the server’s local time."],
  ["/links", "[[server] mask]", "List linked servers."],
  ["/admin", "[server]", "Show the server administrator’s contact details."],
  ["/ison", "nick [nick …]", "Check which nicknames are online."],
  ["/oper", "[name]", "Sign in as an IRC operator. Enter the password in the sign-in form."],
  operator("/sajoin", "nick #channel", "Make someone join a channel."),
  operator("/sapart", "nick #channel [:reason]", "Make someone leave a channel."),
  operator("/samode", "target modes [args]", "Override user or channel modes."),
  ["/kill", "nick :reason", "Disconnect a user. IRC operator only."],
  ["/wallops", ":message", "Notify users listening for wallops. Some servers require an IRC operator."],
  operator("/globops", ":message", "Notify IRC operators across the network."),
  operator("/rehash", "[server]", "Reload the server configuration."),
  ["/stats", "[query] [server]", "Show statistics. Queries and IRC operator requirements vary by server."],
  ["/trace", "[target]", "Trace a connection. Some servers require an IRC operator."],
  operator("/kline", "[duration] mask :reason", "Ban a host on this server."),
  operator("/unkline", "mask", "Remove a local host ban."),
  operator("/gline", "[duration] mask :reason", "Ban a host across the network."),
  operator("/ungline", "mask", "Remove a network host ban."),
  operator("/zline", "[duration] IP :reason", "Ban an IP address."),
  operator("/unzline", "IP", "Remove an IP ban."),
]

const keyCommands = ["/topic+", "/setkey", "/delkey", "/keyx"]

export function commandSuggestions(prefix: string, room: string, blowfish = true) {
  const match = prefix.toLowerCase()
  const choices = commands.filter(([name, , , scope]) =>
    name.startsWith(match) && (!scope || scope === room || (scope === "conversation" && room !== "server")) && (blowfish || !keyCommands.includes(name)))
  return room === "query" ? choices.map((entry) => entry[0] === "/whois" ? ["/whois", "[nick]", entry[2]] as const : entry) : choices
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
  const line = text.replace(/^[\p{White_Space}\uFEFF]+/u, "")
  return line.startsWith("/") && !line.startsWith("//") && !/^\/me(\s|$)/i.test(line)
}
