import assert from "node:assert/strict"

const stable = /^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/
const noMinimum = "v0.0.0"

function byVersion(left, right) {
  const [older, newer] = [left, right].map((name) => stable.exec(name).slice(1).map(Number))
  return older.map((part, index) => part - newer[index]).find((difference) => difference !== 0) ?? 0
}

function ends(tags, minimum, now) {
  const yearAgo = new Date(now)
  yearAgo.setUTCFullYear(yearAgo.getUTCFullYear() - 1)
  const allowed = tags.filter((tag) => byVersion(tag.name, minimum) >= 0)
  const supported = allowed.filter((tag) => tag.date >= yearAgo)
  if (!supported.length) return allowed.slice(-1)
  return [...new Set([supported[0], supported.at(-1)])]
}

const isStable = (name) => stable.test(name)

export function supportedReleases(tags, { minimumClientVersion, minimumServerVersion }, now) {
  const releases = tags.filter((tag) => isStable(tag.name)).sort((left, right) => byVersion(left.name, right.name))
  if (!releases.length) return { clients: [], servers: [] }
  const [client, server] = [minimumClientVersion, minimumServerVersion].map((version) => {
    const name = "v" + version
    assert(name === noMinimum || releases.some((tag) => tag.name === name),
      "compat.json supports " + name + " and newer, but that tag is missing. Run git fetch --tags, or restore the tag.")
    return name
  })
  return { clients: ends(releases, client, now), servers: ends(releases, server, now) }
}

export function requireTags(local, remote) {
  const [here, there] = [local, remote].map((tags) => new Map(tags.map(({ name, commit }) => [name, commit])))
  const published = (name) => there.get(name + "^{}") ?? there.get(name)
  const names = (found) => [...found].filter(isStable)
  const missing = names(there.keys()).filter((name) => !here.has(name))
  assert.deepEqual(missing, [], "Release tags are missing from this checkout: " + missing.join(", ") + ". Run git fetch --tags.")
  const different = names(here.keys()).filter((name) => here.get(name) !== published(name))
  assert.deepEqual(different, [], "Release tags of this checkout differ from origin: " + different.join(", ") + ". Compare with the published releases.")
}

const anyName = (route) => route.replace(/\{[^{}:]*((?::(?:[^{}]|\{[^{}]*\})*)?\})/g, "{$1")

function fieldChanges(name, released, current) {
  if (!current) return [name + " is gone"]
  return Object.entries(released).flatMap(([field, kinds]) => {
    const now = current[field]
    if (!now) return [name + " no longer has " + field]
    const seen = [now].flat()
    const [before, after] = [[kinds].flat().filter((kind) => kind !== "missing" || seen.includes(kind)), seen].map((value) => value.sort().join(" or "))
    return before === after ? [] : [name + " changed " + field + " from " + before + " to " + after]
  })
}

export function contractChanges(released, current) {
  const routes = new Set(current.routes.map(anyName))
  return [
    ...released.routes.filter((route) => !routes.has(anyName(route))).map((route) => "The route " + route + " is gone"),
    ...Object.entries(released.push).flatMap(([device, fields]) => fieldChanges("The push alert for a " + device, fields, current.push[device])),
  ]
}

export function answerChanges(released, current) {
  return Object.entries(released).flatMap(([name, recorded]) => {
    const kinds = new Set(Object.keys(recorded).filter((field) => field.endsWith(">")).map((field) => field.slice(0, field.lastIndexOf("<"))))
    const merged = (field) => [...kinds].some((path) => field !== path + ".kind" && [".", "["].some((next) => field.startsWith(path + next)))
    const fields = Object.fromEntries(Object.entries(recorded).filter(([field]) => !merged(field)))
    const gone = Object.keys(fields).filter((field) => !current[name]?.[field])
    const topmost = Object.fromEntries(Object.entries(fields).filter(([field]) =>
      !gone.some((other) => other !== "" && field !== other && [".", "[", "<"].some((next) => field.startsWith(other + next)))))
    return fieldChanges("The answer of " + name, topmost, current[name])
  })
}
