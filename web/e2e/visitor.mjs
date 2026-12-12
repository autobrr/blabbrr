import { connect } from "node:net"

const simAddress = process.env.BLABBRR_SIM ?? "127.0.0.1:16698"

export function ircVisitor(nick, address = simAddress) {
  const [host, port] = address.split(":")
  const socket = connect(Number(port), host)
  socket.setEncoding("utf8")
  let invited
  const ready = new Promise((resolve) => (invited = resolve))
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
        invited()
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
