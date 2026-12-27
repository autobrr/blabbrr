const mono = "ui-monospace, monospace"

export const chatFonts = [
  { id: "theme", name: "Theme default", family: null },
  { id: "inter", name: "Inter", family: "\"Inter Variable\", Inter, system-ui, sans-serif" },
  { id: "jetbrains-mono", name: "JetBrains Mono", family: `"JetBrains Mono Variable", "JetBrains Mono", ${mono}` },
  { id: "fira-code", name: "Fira Code", family: `"Fira Code Variable", "Fira Code", ${mono}` },
  { id: "roboto-mono", name: "Roboto Mono", family: `"Roboto Mono Variable", "Roboto Mono", ${mono}` },
  { id: "source-code-pro", name: "Source Code Pro", family: `"Source Code Pro Variable", "Source Code Pro", ${mono}` },
] as const

export type ChatFont = (typeof chatFonts)[number]
export type FontTrial = { readonly id: ChatFont["id"]; readonly status: "loading" | "ready" | "failed" }

export const chatFontLabels = {
  title: "Chat font",
  hint: "For messages and drafts on this device.",
  cancel: "Cancel",
} as const

export function chatFontFor(id: unknown): ChatFont {
  return chatFonts.find((font) => font.id === id) ?? chatFonts[0]
}

export function chatFontPanel(saved: ChatFont["id"], trial: FontTrial | null) {
  const trying = trial?.id === saved || trial?.status === "failed" ? null : trial
  const ready = trying?.status === "ready"
  const name = chatFontFor(trial?.id).name
  return {
    choices: chatFonts.map(({ id, name }) => ({ id, label: name })),
    selected: trying?.id ?? saved,
    shown: ready ? trying.id : saved,
    trying: trying !== null,
    ready,
    keep: trying?.status === "loading" ? "Loading…" : "Use this font",
    problem: trial?.status === "failed" ? `Couldn’t load ${name}. Your font hasn’t changed.` : null,
  }
}
