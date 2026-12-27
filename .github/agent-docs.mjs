import { execFileSync } from "node:child_process"
import { lstatSync, readFileSync } from "node:fs"
import { pathToFileURL } from "node:url"

const record = ".github/agent-docs.json"

export function problems({ sizes, links = [], limits, released }) {
  const covers = (entry, file) => entry === file || (entry.endsWith("/") && file.startsWith(entry))
  const used = (entry) => Object.entries(sizes).filter(([file]) => covers(entry, file)).reduce((total, [, size]) => total + size, 0)
  return [
    ...links.map((file) => file + " is a symlink, so its limit would not count the text behind it. Use a regular file."),
    ...Object.keys(released ?? {}).filter((entry) => !(entry in limits))
      .map((entry) => record + " drops the limit of " + entry + ". Only a maintainer removes a limit, by merging past this check. Restore it."),
    ...Object.keys(sizes).filter((file) => !Object.keys(limits).some((entry) => covers(entry, file)))
      .map((file) => file + " has no limit in " + record + ". Put the rule in a test, a type or a lint instead of a new instruction file."),
    ...Object.entries(limits).filter(([entry, limit]) => !(used(entry) <= limit))
      .map(([entry, limit]) => entry + " has " + used(entry) + " bytes, over the limit of " + limit + ". Put a new rule in a test, a type or a lint whose message says what to do, and a manual check in docs/development.md. Then shorten the text."),
    ...Object.entries(limits).filter(([entry, limit]) => released && !(limit <= released[entry]))
      .map(([entry, limit]) => record + " raises " + entry + " from " + (released[entry] ?? "no entry") + " to " + limit + ". Only a maintainer raises a limit, by merging past this check. Restore it and shorten the text."),
  ]
}

const git = (...args) => execFileSync("git", args, { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] })

function main() {
  const base = process.argv[2] ?? git("merge-base", "HEAD", "origin/main").trim()
  const listed = git("ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", ":(glob)**/AGENTS.md", ":(glob)**/CLAUDE.md", "docs/agents")
  const files = [...new Set(listed.split("\0"))].filter(Boolean)
    .map((name) => ({ name, stat: lstatSync(name, { throwIfNoEntry: false }) })).filter(({ stat }) => stat)
  const known = git("ls-tree", "--name-only", base, "--", record).trim()
  const found = problems({
    sizes: Object.fromEntries(files.map(({ name, stat }) => [name, stat.size])),
    links: files.filter(({ stat }) => stat.isSymbolicLink()).map(({ name }) => name),
    limits: JSON.parse(readFileSync(record, "utf8")),
    released: known ? JSON.parse(git("show", base + ":" + record)) : null,
  })
  for (const problem of found) console.error(problem)
  if (found.length) process.exitCode = 1
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) main()
