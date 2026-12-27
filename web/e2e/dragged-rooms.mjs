import assert from "node:assert/strict"

const names = { 3: "#test", 5: "#help", 6: "wren", 7: "lark", 8: "pine", 9: "oak", 10: "fir", 11: "#trails", 12: "#den", 13: "#fern" }
const pins = { from: "pinned", to: "pinned", view: "mixed" }
const direct = { from: "direct", to: "direct", view: "direct", visible: [8, 9] }
const drags = [
  { id: 11, list: "pinned", index: 0, cancel: true },
  { id: 11, list: "pinned", index: 0, sent: { ...pins, before: 5 }, order: { pinned: [11, 5, 6, 7] } },
  { id: 5, list: "pinned", index: 0, quick: true, sent: { ...pins, before: 11 }, order: { pinned: [5, 11, 6, 7] } },
  { id: 11, list: "pinned", index: 0, quick: true, sent: { ...pins, before: 5 }, order: { pinned: [11, 5, 6, 7] } },
  { id: 9, list: "direct", index: 0, quick: true, sent: { ...direct, before: 8 }, order: { direct: [9, 10, 8] } },
  { id: 8, list: "direct", index: 0, quick: true, sent: { ...direct, visible: [9, 8], before: 9 }, order: { direct: [8, 10, 9] } },
  { id: 3, list: "pinned", index: 2, sent: { ...pins, from: "channels", before: 6 }, order: { pinned: [11, 5, 3, 6, 7], channels: [12, 13] } },
  { id: 6, list: "direct", index: 1, sent: { from: "pinned", to: "direct", view: "direct", visible: [8, 9], before: 9 }, order: { pinned: [11, 5, 3, 7], direct: [8, 10, 6, 9] } },
  { id: 12, list: "network:2", index: 0, notice: "#den belongs to North and cannot move to another network." },
  { id: 5, list: "pinned", index: 3, sent: { ...pins, after: 7 }, notice: "The list changed. Try moving the conversation again." },
  { id: 5, list: "network:1", index: 1, sent: { from: "pinned", to: "channels", view: "network", network: 1, after: 12 }, order: { pinned: [11, 3, 7], channels: [12, 5, 13] } },
  { id: 13, list: "pinned", index: 0, scroll: true, cancel: true },
  { id: 8, list: "pinned", index: 0, first: true, sent: { ...pins, from: "direct", edge: "start" }, order: { pinned: [8], direct: [10, 6, 9, 7] } },
]

export function draggedStream(snapshot, controlledStream) {
  const networks = ["North", "South", "East"].map((name, i) => ({ ...snapshot.networks[0], id: i + 1, name, muted: name === "East" }))
  const all = ["mention-controls", "conversation-order", "conversation-pins"]
  let features = all
  let order = { pinned: [5, 6, 11, 7], channels: [3, 12, 13], direct: [8, 10, 9] }
  const network = { 6: 2, 7: 3, 9: 2, 10: 3, 13: 2 }
  const buffers = () => Object.entries(names).map(([key, name]) => {
    const id = Number(key)
    return {
      ...snapshot.buffers[0], id, name, network: network[id] ?? 1, kind: name.startsWith("#") ? "channel" : "query",
      ...(id > 3 && { newest: 0, readUpTo: 0 }), ...(order.pinned.includes(id) && { pinned: true, position: 1 }),
    }
  })
  const current = () => ({ ...snapshot, networks, features, preferences: { revision: 1, gatherMuted: true }, buffers: buffers(), order })
  const steps = [
    emit => emit("snapshot", current()),
    null,
    emit => {
      order = { pinned: [], channels: [11, 3, 12, 5, 13], direct: [8, 10, 6, 9, 7] }
      emit("snapshot", current())
    },
    null,
    emit => {
      order = { ...order, direct: [9, 7, 10, 6] }
      emit("snapshot", current())
    },
  ]
  const stream = controlledStream(steps)
  const waiting = drags.filter(drag => drag.sent)
  let ended = 0
  const respond = (path, res) => {
    if (path === "/advance" && ++ended === 3) features = all.slice(0, 2)
    if (path === "/api/version") {
      res.end(JSON.stringify({ version: "dev", minimumClientVersion: "0.0.0", features }))
      return true
    }
    if (res.req.method !== "PUT") return stream(path, res)
    let body = ""
    res.req.on("data", chunk => { body += chunk })
    res.req.on("end", () => {
      const next = waiting.shift()
      assert(next, "Unexpected request " + path + " " + body)
      assert.equal(path, "/api/buffers/" + next.id + "/place")
      assert.deepEqual(JSON.parse(body), next.sent)
      if (!next.order) {
        res.writeHead(409)
        return res.end('{"error":"the conversation list changed. Try moving it again"}')
      }
      res.writeHead(204)
      res.end()
      order = { ...order, ...next.order }
      stream.emit("conversations-ordered", order)
    })
    return true
  }
  return Object.assign(respond, { verify: () => assert.deepEqual(waiting, [], "Missing drops") })
}

const lists = () => {
  const text = (root) => root ? [...root.querySelectorAll(".room-name")].map(node => node.textContent) : []
  const list = (name) => text(document.querySelector(`.sidebar [data-drop-list="${name}"]`))
  return { pinned: list("pinned"), direct: list("direct"), north: list("network:1"), south: list("network:2") }
}

const spot = ({ id, list, index }) => {
  const zone = document.querySelector(`.sidebar [data-drop-list="${list}"]`)
  const box = zone.getBoundingClientRect()
  const others = [...zone.querySelectorAll("[data-row]")].filter(row => row.dataset.row !== String(id)).map(row => row.getBoundingClientRect())
  return others[index] ? others[index].top + 1 : others.length ? others.at(-1).bottom - 2 : box.top + box.height / 2
}

export async function draggedRooms({ browser, page }, advance) {
  try {
    const row = (id) => page.locator(`.sidebar [data-row="${id}"]`)
    const shown = () => page.evaluate(lists)
    const reaches = (expected) => page.waitForFunction(expected => {
      const names = (list) => [...document.querySelectorAll(`.sidebar [data-drop-list="${list}"] .room-name`)].map(node => node.textContent).join()
      return Object.entries(expected).every(([list, rooms]) => names(list) === rooms)
    }, expected)
    const title = () => page.locator(".stage-title h1").textContent()
    await row(11).waitFor()
    const opened = await title()
    const initial = await shown()
    assert.deepEqual(initial, { pinned: ["#help", "wren", "#trails", "lark"], direct: ["pine", "oak"], north: ["#test", "#den"], south: ["#fern"] })
    const steps = []
    for (const drag of drags) {
      const { id, order, notice, cancel, scroll, first } = drag
      if (first) {
        await advance()
        await advance()
        await reaches({ pinned: "" })
      }
      if (scroll) {
        await page.setViewportSize({ width: 1280, height: 360 })
        await row(id).scrollIntoViewIfNeeded()
        assert(await page.evaluate(() => document.querySelector(".sidebar-scroll").scrollTop) > 0)
      }
      const before = await shown()
      const box = await row(id).boundingBox()
      const x = box.x + 40
      const y = box.y + box.height / 2
      await page.mouse.move(x, y)
      await page.mouse.down()
      await page.mouse.move(x, y + 3)
      assert.equal(await page.locator(".sidebar [data-lifted]").count(), 0, "a small move is still a click")
      await page.mouse.move(x, y + 6)
      await page.locator(`.sidebar [data-lifted][data-row="${id}"]`).waitFor()
      if (scroll) {
        const top = await page.evaluate(() => document.querySelector(".sidebar-scroll").getBoundingClientRect().top)
        await page.mouse.move(x, top + 4, { steps: 4 })
        await page.waitForFunction(() => document.querySelector(".sidebar-scroll").scrollTop === 0)
      } else {
        await page.mouse.move(x, await page.evaluate(spot, drag), { steps: 4 })
      }
      const refused = !!notice && !drag.sent
      if (refused) await page.locator(".network-groups[data-refused]").waitFor()
      else await page.locator(".drop-line").waitFor()
      assert.deepEqual(await shown().then(({ pinned, ...rest }) => ({ ...rest, pinned: first ? [] : pinned })), before, "a preview leaves the lists alone")
      const line = refused ? null : await page.evaluate(({ id, list, index }) => {
        const zone = document.querySelector(`.sidebar [data-drop-list="${list}"]`)
        const others = [...zone.querySelectorAll("[data-row]")].filter(row => row.dataset.row !== String(id)).map(row => row.getBoundingClientRect())
        const line = document.querySelector(".drop-line").getBoundingClientRect()
        const lifted = document.querySelector(".sidebar [data-lifted][data-row]").getBoundingClientRect()
        if (line.top < lifted.bottom && line.bottom > lifted.top && (line.left >= lifted.left || line.right <= lifted.right)) {
          throw new Error("The lifted conversation covers the drop line")
        }
        return Math.round(line.top + 1 - (others[index]?.top ?? others.at(-1)?.bottom ?? zone.getBoundingClientRect().bottom))
      }, drag)
      if (cancel) await page.keyboard.press("Escape")
      await page.mouse.up()
      await page.locator(".sidebar [data-lifted]").waitFor({ state: "detached" })
      if (order?.pinned) await reaches({ pinned: order.pinned.map(id => names[id]).join() })
      if (notice) await page.getByText(notice).first().waitFor()
      if (!order) await reaches({ pinned: before.pinned.join(), "network:1": before.north.join() })
      if (scroll) await page.setViewportSize({ width: 1280, height: 800 })
      assert.equal(await title(), opened, "a drag opens nothing")
      steps.push({ ...drag, sent: undefined, order: undefined, line, refused, ...await shown() })
    }
    await advance()
    await advance()
    await reaches({ direct: "oak,wren" })
    await row(9).click({ button: "right" })
    await page.getByRole("menuitem", { name: "Move down" }).waitFor()
    await page.keyboard.press("Escape")
    const older = await shown()
    const box = await row(9).boundingBox()
    await page.mouse.move(box.x + 40, box.y + 10)
    await page.mouse.down()
    await page.mouse.move(box.x + 40, box.y - 40, { steps: 5 })
    assert.equal(await page.locator(".sidebar [data-lifted]").count(), 0, "an older server offers no drag")
    await page.mouse.move(box.x + 40, box.y + 10)
    await page.mouse.up()
    assert.deepEqual(await shown(), older)
    return { initial, steps, older }
  } finally {
    await browser.close()
  }
}
