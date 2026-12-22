import assert from "node:assert/strict"
import { test } from "node:test"

import { answerChanges, contractChanges, requireTags, supportedReleases } from "./rules.mjs"

const now = new Date("2028-03-01T00:00:00Z")
const tag = (name, date) => ({ name, date: new Date(date) })
const none = { minimumClientVersion: "0.0.0", minimumServerVersion: "0.0.0" }
const names = ({ clients, servers }) => [clients, servers].map((tags) => tags.map(({ name }) => name))
const history = [
  tag("v1.10.0", "2028-02-01"), tag("v1.0.0", "2026-12-28"), tag("v1.9.1", "2027-10-01"),
  tag("v1.2.0", "2027-04-01"), tag("v2.0.0-rc.1", "2028-02-20"), tag("nightly", "2028-02-28"),
]

test("there is nothing to compare before the first stable tag", () => {
  assert.deepEqual(names(supportedReleases([], none, now)), [[], []])
  assert.deepEqual(names(supportedReleases([tag("v1.0.0-rc.1", "2026-12-01")], { ...none, minimumServerVersion: "1.0.0" }, now)), [[], []])
})

test("the oldest and the newest stable tag of the last 12 months are compared", () => {
  assert.deepEqual(names(supportedReleases(history, none, now)), [["v1.2.0", "v1.10.0"], ["v1.2.0", "v1.10.0"]])
  assert.deepEqual(names(supportedReleases([tag("v1.0.0", "2028-01-01")], none, now)), [["v1.0.0"], ["v1.0.0"]])
})

test("the newest release stays supported when every release is older than 12 months", () => {
  assert.deepEqual(names(supportedReleases([tag("v1.0.0", "2025-01-01"), tag("v1.1.0", "2025-02-01")], none, now)), [["v1.1.0"], ["v1.1.0"]])
})

test("each minimum version limits its own side", () => {
  const minimums = { minimumClientVersion: "1.9.1", minimumServerVersion: "1.10.0" }
  assert.deepEqual(names(supportedReleases(history, minimums, now)), [["v1.9.1", "v1.10.0"], ["v1.10.0"]])
})

test("a missing tag fails once a stable tag exists", () => {
  assert.throws(() => supportedReleases(history, { ...none, minimumServerVersion: "1.3.0" }, now), /v1\.3\.0 .*missing/)
  const tags = (commits) => Object.entries(commits).map(([name, commit]) => ({ name, commit }))
  assert.throws(() => requireTags(tags({ "v1.0.0": "a" }), tags({ "v1.0.0": "a", "v1.1.0": "b" })), /missing from this checkout: v1\.1\.0/)
  assert.throws(() => requireTags([], tags({ "v1.0.0": "a" })), /missing from this checkout: v1\.0\.0/)
  assert.throws(() => requireTags(tags({ "v1.0.0": "b" }), tags({ "v1.0.0": "a" })), /differ from origin: v1\.0\.0/)
  assert.throws(() => requireTags(tags({ "v1.0.0": "a", "v2.0.0": "b" }), tags({ "v1.0.0": "a" })), /differ from origin: v2\.0\.0/)
  requireTags(tags({ "v1.0.0": "a", "v2.0.0-rc.2": "c" }), tags({ "v1.0.0": "tag", "v1.0.0^{}": "a", "v2.0.0-rc.1": "b" }))
  requireTags([], tags({ "v1.0.0-rc.1": "a", nightly: "b" }))
})

const contract = {
  routes: ["GET /api/me", "PUT /api/rooms/{room}/read"],
  push: { phone: { title: "string", mentions: "number" } },
}

test("a route or a push field that is gone or changed fails, and an added one passes", () => {
  assert.deepEqual(contractChanges(contract, contract), [])
  assert.deepEqual(contractChanges(contract, {
    routes: ["GET /api/me", "GET /api/new", "PUT /api/rooms/{id}/read"],
    push: { phone: { title: "string", mentions: "number", icon: "string" }, watch: {} },
  }), [])
  assert.deepEqual(contractChanges(contract, { routes: ["GET /api/me", "POST /api/rooms/{room}/read"], push: { phone: { title: "object" } } }), [
    "The route PUT /api/rooms/{room}/read is gone",
    "The push alert for a phone changed title from string to object",
    "The push alert for a phone no longer has mentions",
  ])
  assert.deepEqual(contractChanges(contract, { ...contract, routes: ["GET /api/me", "PUT /api/rooms/{room:[0-9]}/read"] }), ["The route PUT /api/rooms/{room}/read is gone"])
  const constrained = (name, letters) => ({ ...contract, routes: ["GET /api/files/{" + name + ":\\p{" + letters + "}{2}}/{page}"] })
  assert.deepEqual(contractChanges(constrained("token", "L"), constrained("key", "L")), [])
  assert.deepEqual(contractChanges(constrained("token", "L"), constrained("token", "N")), ["The route GET /api/files/{token:\\p{L}{2}}/{page} is gone"])
  assert.deepEqual(contractChanges(contract, { ...contract, push: {} }), ["The push alert for a phone is gone"])
})

test("an answer that lost, renamed or changed a field fails, and an added one passes", () => {
  const answers = { "GET /api/me 200": { "": ["object"], ".name": ["string"], ".rooms": ["array", "null"], ".rooms[]": ["object"], ".rooms[].id": ["number"] } }
  assert.deepEqual(answerChanges(answers, {
    "GET /api/me 200": { "": ["object"], ".name": ["string"], ".rooms": ["null", "array"], ".rooms[]": ["object"], ".rooms[].id": ["number"], ".age": ["number"] },
    "GET /api/new 200": {},
  }), [])
  assert.deepEqual(answerChanges(answers, { "GET /api/me 200": { "": ["object"], ".nick": ["string"], ".rooms": ["array"], ".rooms[]": ["object"], ".rooms[].id": ["string"] } }), [
    "The answer of GET /api/me 200 no longer has .name",
    "The answer of GET /api/me 200 changed .rooms from array or null to array",
    "The answer of GET /api/me 200 changed .rooms[].id from number to string",
  ])
  assert.deepEqual(answerChanges(answers, { "GET /api/me 200": { "": ["object"], ".name": ["string"] } }), ["The answer of GET /api/me 200 no longer has .rooms"])
  const list = (fields) => ({ "event rooms": { "": ["array"], "[]": ["object"], ...fields } })
  const plain = list({ "[].id": ["number"] })
  const kinds = list({ "[].id": ["number"], "[].kind": ["string"], "[].topic": ["string", "missing"], "[]<channel>": ["object"], "[]<channel>.id": ["number"], "[]<channel>.topic": ["string"] })
  assert.deepEqual(answerChanges(plain, kinds), [])
  assert.deepEqual(answerChanges(kinds, kinds), [])
  assert.deepEqual(answerChanges(kinds, list({ ...kinds["event rooms"], "[].id": ["number", "missing"], "[]<bot>": ["object"] })), [])
  assert.deepEqual(answerChanges(kinds, list({ ...kinds["event rooms"], "[]<channel>.topic": ["string", "missing"] })), ["The answer of event rooms changed []<channel>.topic from string to missing or string"])
  assert.deepEqual(answerChanges(kinds, list({ ...kinds["event rooms"], "[].kind": ["string", "missing"] })), ["The answer of event rooms changed [].kind from string to missing or string"])
  assert.deepEqual(answerChanges(kinds, plain), ["The answer of event rooms no longer has [].kind", "The answer of event rooms no longer has []<channel>"])
  const sometimes = { "GET /api/me 200": { ...answers["GET /api/me 200"], ".name": ["string", "missing"] } }
  assert.deepEqual(answerChanges(answers, sometimes), ["The answer of GET /api/me 200 changed .name from string to missing or string"])
  assert.deepEqual(answerChanges(sometimes, sometimes), [])
  assert.deepEqual(answerChanges(sometimes, answers), [])
  assert.deepEqual(answerChanges(answers, {}), ["The answer of GET /api/me 200 is gone"])
})
