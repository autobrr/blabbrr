import { connect } from "node:net"

const simAddress = process.env.BLABBRR__SIM ?? "127.0.0.1:16698"

export function ircVisitor(nick, address = simAddress) {
  const [host, port] = address.split(":")
  const socket = connect(Number(port), host)
  socket.setEncoding("utf8")
  const invite = Promise.withResolvers()
  const deadline = setTimeout(() => {
    invite.reject(new Error("No invitation to #lounge for " + nick))
    socket.destroy()
  }, 15_000)
  const ready = invite.promise.finally(() => clearTimeout(deadline))
  let buffered = ""
  const lines = []
  socket.on("data", (chunk) => {
    buffered += chunk
    let end
    while ((end = buffered.indexOf("\r\n")) >= 0) {
      const line = buffered.slice(0, end)
      buffered = buffered.slice(end + 2)
      lines.push(line)
      if (line.startsWith("PING")) {
        socket.write(`PONG${line.slice(4)}\r\n`)
      }
      if (/^:\S+ 001 /.test(line)) {
        socket.write(`PRIVMSG Gatekeeper :enter #lounge ${nick} demo-irc-key\r\n`)
      }
      if (/^:\S+ INVITE /.test(line)) {
        invite.resolve()
      }
    }
  })
  socket.write(`NICK ${nick}\r\nUSER ${nick} 0 * :${nick}\r\n`)
  return {
    ready,
    lines,
    send: (line) => socket.write(`${line}\r\n`),
    close: () => {
      socket.write("QUIT :bye\r\n")
      socket.end()
    },
  }
}

export async function visitLounge(page, nick) {
  await page.waitForFunction(async () => {
    if (document.querySelector(".stage-title h1")?.textContent !== "#lounge") return false
    const id = localStorage.getItem("snug.lastRoom")
    const roster = await fetch(`api/buffers/${id}/members`)
    return roster.ok && (await roster.json()).may?.includes("kick")
  }, null, { polling: 100 })
  const guest = ircVisitor(nick)
  await guest.ready
  guest.send("JOIN #lounge")
  await page.waitForFunction(async (nick) => {
    const id = localStorage.getItem("snug.lastRoom")
    const roster = await fetch(`api/buffers/${id}/members`)
    return roster.ok && (await roster.json()).members.some((member) => member.nick === nick)
  }, nick, { polling: 100 })
  return guest
}
