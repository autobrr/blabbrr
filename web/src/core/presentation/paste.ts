type CopiedFile = { name: string; path?: string }

export function composerPaste<T extends CopiedFile>({ files, text }: { files: T[]; text: string }) {
  const names = new Set(files.map(file => file.name))
  const paths = new Set(files.map(file => file.path))
  function namesFile(line: string) {
    if (names.has(line) || paths.has(line)) return true
    const uri = /^file:\/\/(?:localhost)?(\/[^?#]*)$/i.exec(line)
    if (!uri?.[1]) return false
    try {
      return paths.has(decodeURIComponent(uri[1]))
    } catch {
      return false
    }
  }
  if (files.length && (!text || text.match(/[^\r\n]+/g)?.every(namesFile))) return { kind: "upload", files } as const
  return { kind: "text", text } as const
}
