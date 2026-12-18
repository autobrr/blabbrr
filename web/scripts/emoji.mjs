import assert from "node:assert/strict"
import { createHash } from "node:crypto"
import { writeFileSync } from "node:fs"
import data from "emojibase-data/en/data.json" with { type: "json" }
import github from "emojibase-data/en/shortcodes/github.json" with { type: "json" }
import emojibase from "emojibase-data/en/shortcodes/emojibase.json" with { type: "json" }

const digest = values => createHash("sha256").update(values.sort().join("\n")).digest("hex")
const bases = data.filter(row => row.order && row.group !== 2)
const sequences = bases.flatMap(row => [row.emoji, ...(row.skins ?? []).map(skin => skin.emoji)])
assert.equal(digest(sequences), "6fe48005f2c88ca3ba6f7fc84775c77156f43fd8f0968342b2d4336adab89a5c", "Check fully-qualified sequences against Unicode 18 emoji-test.txt")

const owners = new Map()
const conflicts = []
for (const source of [github, emojibase]) {
  for (const { hexcode, emoji } of bases) {
    for (const alias of [source[hexcode] ?? []].flat()) {
      assert.match(alias, /^[a-z0-9_+-]+$/)
      const previous = owners.get(alias)
      if (previous && previous !== emoji) conflicts.push([alias, previous, emoji].join(" "))
      else owners.set(alias, emoji)
    }
  }
}
assert.equal(digest(conflicts), "fa463ae05707c617c8fea623e81df868fb0313f07aa2e9d8e059bd70164cb2d3", "Review conflicting aliases (GitHub takes precedence): " + conflicts.join(", "))

const lines = bases.map(({ emoji, hexcode, group, label, tags, skins }) => {
  const aliases = [...new Set([github[hexcode] ?? [], emojibase[hexcode]].flat())].filter(alias => owners.get(alias) === emoji)
  assert.ok(aliases.length, label)
  const variants = (skins ?? []).filter(({ tone }) => !Array.isArray(tone))
  if (skins) assert.deepEqual(variants.map(({ tone }) => tone), [1, 2, 3, 4, 5], label)
  const words = new Set([label, ...aliases].join(" ").toLowerCase().split(/[ _-]/))
  const keywords = (tags ?? []).flatMap(tag => tag.toLowerCase().split(" ")).filter(tag => !words.has(tag))
  return [group, emoji, label, aliases.join(" "), [...new Set(keywords)].join(" "), variants.map(skin => skin.emoji).join(" ")].join("\t").trimEnd()
})
writeFileSync(new URL("../src/core/presentation/emoji.txt", import.meta.url), lines.join("\n") + "\n")
