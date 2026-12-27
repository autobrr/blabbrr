import assert from "node:assert/strict"
import { test } from "node:test"

import { problems } from "./agent-docs.mjs"

const limits = { "AGENTS.md": 100, "docs/agents/": 50 }
const sizes = { "AGENTS.md": 100, "docs/agents/a.md": 20, "docs/agents/b.md": 30 }

test("accepts text within the limits, the first limits and a lower limit", () => {
  assert.deepEqual(problems({ sizes, limits, released: limits }), [])
  assert.deepEqual(problems({ sizes, limits, released: null }), [])
  assert.deepEqual(problems({ sizes, limits, released: { ...limits, "AGENTS.md": 200 } }), [])
})

for (const [name, change, expected] of [
  ["a file over its limit", { sizes: { ...sizes, "AGENTS.md": 101 } }, /^AGENTS\.md has 101 bytes/],
  ["a folder over its limit in total", { sizes: { ...sizes, "docs/agents/c.md": 1 } }, /^docs\/agents\/ has 51 bytes/],
  ["a raised limit even when the text fits", { limits: { ...limits, "AGENTS.md": 101 } }, /raises AGENTS\.md from 100 to 101/],
  ["a limit removed along with its file", { sizes: { "docs/agents/a.md": 20 }, limits: { "docs/agents/": 50 } }, /drops the limit of AGENTS\.md/],
  ["a symlink", { links: ["AGENTS.md"] }, /^AGENTS\.md is a symlink/],
  ["an instruction file elsewhere", { sizes: { ...sizes, "web/CLAUDE.md": 1 } }, /^web\/CLAUDE\.md has no limit/],
  ["a limit for a new file", { sizes: { ...sizes, "web/AGENTS.md": 1 }, limits: { ...limits, "web/AGENTS.md": 9 } }, /raises web\/AGENTS\.md from no entry to 9/],
]) {
  test("rejects " + name, () => {
    const found = problems({ sizes, limits, released: limits, ...change })
    assert.equal(found.length, 1)
    assert.match(found[0], expected)
  })
}
