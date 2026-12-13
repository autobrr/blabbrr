import { expect, it } from "vitest"

import { stageBanner, stageContent } from "./stage"

it("offers setup only once the first snapshot confirms there are no networks", () => {
  const empty = { synced: true, active: null, buffers: [], networks: [], timelines: new Map<number, unknown>() }
  expect(stageContent({ ...empty, synced: false }).kind).toBe("waiting")
  expect(stageContent(empty)).toMatchObject({ kind: "welcome", action: "Add a network" })
  const joined = { ...empty, networks: [{ id: 2 }], active: 3 }
  expect(stageContent(joined).kind).toBe("blank")
  const buffers = [{ id: 3 }]
  const timelines = new Map([[3, {}]])
  expect(stageContent({ ...joined, buffers }).kind).toBe("blank")
  expect(stageContent({ ...joined, timelines }).kind).toBe("blank")
  expect(stageContent({ ...joined, buffers, timelines }).kind).toBe("conversation")
})

it("keeps the reconnect warning independent of which conversation is open", () => {
  expect(stageBanner({ offline: true })).toContain("Reconnecting")
  expect(stageBanner({ offline: false })).toBeNull()
})
