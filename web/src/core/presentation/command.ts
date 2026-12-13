export function isCommand(text: string): boolean {
  const line = text.trimStart()
  return line.startsWith("/") && !line.startsWith("//") && !/^\/me(\s|$)/i.test(line)
}
