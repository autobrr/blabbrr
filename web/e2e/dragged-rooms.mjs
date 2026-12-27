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
  { id: 7, list: "muted", index: 0, notice: "lark belongs to East and cannot move to another network." },
  { id: 5, list: "pinned", index: 3, sent: { ...pins, after: 7 }, notice: "The list changed. Try moving the conversation again." },
  { id: 5, list: "network:1", index: 1, sent: { from: "pinned", to: "channels", view: "network", network: 1, after: 12 }, order: { pinned: [11, 3, 7], channels: [12, 5, 13] } },
  { id: 13, list: "pinned", index: 1, cancel: true },
  { id: 10, list: "pinned", index: 0, muted: true, cancel: true },
  { id: 13, list: "pinned", index: 0, scroll: true, cancel: true },
  { id: 9, list: "pinned", index: 1, stage: { pinned: [11, 3, 7, 8, 6], channels: [12, 5, 13], direct: [10, 9] }, sent: { ...pins, from: "direct", before: 3 }, order: { pinned: [11, 9, 3, 7, 8, 6], direct: [10] } },
  { id: 11, list: "network:1", index: 1, last: true, stage: { pinned: [11], channels: [3, 12, 5, 13], direct: [8, 10, 6, 9, 7] }, cancel: true },
  { id: 11, list: "network:2", index: 0, notice: "#trails belongs to North and cannot move to another network." },
  { id: 11, list: "network:1", index: 1, last: true, sent: { from: "pinned", to: "channels", view: "network", network: 1, before: 12 }, order: { pinned: [], channels: [3, 11, 12, 5, 13] } },
  { id: 8, list: "pinned", index: 0, first: true, stage: { pinned: [], channels: [11, 3, 12, 5, 13], direct: [8, 10, 6, 9, 7] }, sent: { ...pins, from: "direct", edge: "start" }, order: { pinned: [8], direct: [10, 6, 9, 7] } },
  { id: 8, list: "direct", index: 1, last: true, sent: { from: "pinned", to: "direct", view: "direct", visible: [6, 9], before: 9 }, order: { pinned: [], direct: [10, 6, 8, 9, 7] } },
  { id: 12, list: "pinned", index: 0, first: true, cancel: true },
  { id: 12, list: "pinned", index: 0, first: true, sent: { ...pins, from: "channels", edge: "start" }, order: { pinned: [12], channels: [11, 3, 5, 13] } },
  { id: 11, list: "pinned", index: 0, first: true, folded: true, stage: { pinned: [], channels: [11, 3, 12, 5, 13], direct: [8, 10, 6, 9, 7] }, sent: { ...pins, from: "channels", edge: "start" }, order: { pinned: [11], channels: [3, 12, 5, 13] } },
  { id: 12, list: "pinned", index: 0, folded: true, sent: { ...pins, from: "channels", before: 11 }, order: { pinned: [12, 11], channels: [3, 5, 13] } },
  { id: 8, list: "pinned", index: 0, first: true, swaps: true, stage: { pinned: [], channels: [11, 3, 12, 5, 13], direct: [8], closed: [6, 9] }, sent: { ...pins, from: "direct", edge: "start" }, order: { pinned: [8], direct: [] } },
  { id: 13, list: "network:2", index: 0, muted: true, stage: { pinned: [11, 13], channels: [3, 12, 5], direct: [8, 10, 6, 9, 7], quiet: ["South", "East"] }, sent: { from: "pinned", to: "channels", view: "network", network: 2, edge: "start" }, order: { pinned: [11], channels: [3, 12, 5, 13] } },
]

export function draggedStream(snapshot, controlledStream) {
  let quiet = ["East"]
  const networks = () => ["North", "South", "East"].map((name, i) => ({ ...snapshot.networks[0], id: i + 1, name, muted: quiet.includes(name) }))
  const all = ["mention-controls", "conversation-order", "conversation-pins"]
  let features = all
  let order = { pinned: [5, 6, 11, 7], channels: [3, 12, 13], direct: [8, 10, 9] }
  let closed = []
  const network = { 6: 2, 7: 3, 9: 2, 10: 3, 13: 2 }
  const buffers = () => Object.entries(names).map(([key, name]) => {
    const id = Number(key)
    return {
      ...snapshot.buffers[0], id, name, network: network[id] ?? 1, kind: name.startsWith("#") ? "channel" : "query",
      ...(id > 3 && { newest: 0, readUpTo: 0 }), ...(closed.includes(id) && { closed: true }), ...(order.pinned.includes(id) && { pinned: true, position: 1 }),
    }
  })
  const current = () => ({ ...snapshot, networks: networks(), features, preferences: { revision: 1, gatherMuted: true }, buffers: buffers(), order })
  const steps = [
    emit => emit("snapshot", current()),
    ...drags.flatMap(({ stage }) => stage ? [null, emit => {
      ;({ closed = [], quiet = ["East"], ...order } = stage)
      emit("snapshot", current())
    }] : []),
    null,
    emit => {
      closed = []
      quiet = ["East"]
      order = { ...order, pinned: [8], direct: [9, 7, 10, 6] }
      emit("snapshot", current())
    },
  ]
  const stream = controlledStream(steps)
  const waiting = drags.filter(drag => drag.sent)
  let ended = 0
  const respond = (path, res) => {
    if (path === "/advance" && ++ended === 2 * drags.filter(({ stage }) => stage).length + 1) features = all.slice(0, 2)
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

const leaves = ({ id }) => {
  const row = document.querySelector(`.sidebar [data-row="${id}"]`)
  const group = row.closest(".sidebar-group")
  return group.nextElementSibling.getBoundingClientRect().top - group.getBoundingClientRect().top - row.getBoundingClientRect().height
}

const spot = ({ id, list, index }) => {
  const zone = document.querySelector(list === "muted" ? ".sidebar .muted-head" : `.sidebar [data-drop-list="${list}"]`)
  const box = zone.getBoundingClientRect()
  const others = [...zone.querySelectorAll("[data-row]")].filter(row => row.dataset.row !== String(id)).map(row => row.getBoundingClientRect()).filter(rect => rect.height > 1)
  return others[index] ? others[index].top + 1 : others.length ? others.at(-1).bottom - 2 : box.top + box.height / 2
}

const places = () => {
  const area = document.querySelector(".sidebar .network-groups")
  const heads = { pinned: "pinnedClosed", direct: "directClosed", following: "networksClosed" }
  return Object.fromEntries([...area.querySelectorAll(".list-label, .network-row, .muted-head, [data-row]:not([data-lifted])")]
    .filter(node => !node.closest("[inert]") && node.getBoundingClientRect().height > 1 && getComputedStyle(node).opacity !== "0" && getComputedStyle(node).visibility === "visible").map(node => {
      const network = node.matches(".network-row") && node.closest("[data-drop-list]").dataset.dropList.replace(":", "-row-")
      const key = node.dataset.row ? "room-row-" + node.dataset.row
        : network || (node.matches(".muted-head") ? "muted-networks" : heads[node.closest("[data-group]").dataset.group])
      return [key, node.getBoundingClientRect().top - area.getBoundingClientRect().top]
    }))
}

const guides = () => Object.fromEntries([...document.querySelectorAll(".sidebar .network-rooms")].map(rooms => {
  const area = document.querySelector(".sidebar .network-groups").getBoundingClientRect().top
  const { top, bottom } = getComputedStyle(rooms, "::after")
  const box = rooms.getBoundingClientRect()
  return [rooms.closest("[data-drop-list]").dataset.dropList, [box.top - area + parseFloat(top), box.bottom - area - parseFloat(bottom)]]
}))

const resting = () => document.querySelector(".sidebar .network-groups").getAnimations({ subtree: true }).every(({ playState }) => playState !== "running")

const curve = (selector) => {
  const node = document.querySelector(selector)
  const [slide, ...more] = node.getAnimations()
  if (!slide || more.length) return null
  slide.pause()
  const { duration, easing } = slide.effect.getTiming()
  const at = (time) => {
    slide.currentTime = time
    return node.getBoundingClientRect().top
  }
  const start = at(0)
  const whole = at(duration - 0.001) - start
  const moved = [0.1, 0.25, 0.5, 0.75].map(part => Math.round((at(duration * part) - start) / whole * 100) / 100)
  slide.finish()
  return { duration, easing, moved }
}

async function comparedSlides(page) {
  const slides = {}
  for (const [name, handle, target, neighbor] of [
    ["network", '[data-drop-list="network:1"] .network-fold', '[data-drop-list="network:2"] .network-fold', '.network-slot:has([data-drop-list="network:2"])'],
    ["room", '[data-row="12"]', '[data-row="3"]', '[data-row="3"]'],
    ["section", '[data-row="13"]', '[data-row="11"]', '[data-drop-list="network:1"]'],
  ]) {
    const measured = []
    for (const reducedMotion of ["no-preference", "reduce"]) {
      await page.emulateMedia({ reducedMotion })
      const from = await page.locator(".sidebar " + handle).boundingBox()
      const to = await page.locator(".sidebar " + target).boundingBox()
      const node = page.locator(".sidebar " + neighbor)
      const before = await node.boundingBox()
      const x = from.x + 12
      const down = to.y > from.y
      await page.mouse.move(x, from.y + from.height / 2)
      await page.mouse.down()
      await page.mouse.move(x, from.y + from.height / 2 + (down ? 6 : -6))
      await page.locator(".sidebar [data-lifted]").first().waitFor()
      await page.mouse.move(x, down ? to.y + to.height + 20 : to.y + 2)
      if (reducedMotion === "reduce") {
        await page.waitForFunction(({ selector, y }) => document.querySelector(selector).getBoundingClientRect().top !== y, { selector: ".sidebar " + neighbor, y: before.y })
        measured.push(await node.evaluate(row => row.getAnimations().length))
      } else {
        await page.waitForFunction(selector => document.querySelector(selector).getAnimations().length > 0, ".sidebar " + neighbor)
        measured.push(await page.evaluate(curve, ".sidebar " + neighbor))
      }
      await page.keyboard.press("Escape")
      await page.mouse.up()
      await page.waitForFunction(resting)
      assert.equal((await node.boundingBox()).y, before.y, name + " neighbours return after Escape")
    }
    slides[name] = measured
  }
  assert.equal(slides.network[0].duration, 180)
  assert.deepEqual(slides.room, slides.network, "a conversation slides like a network")
  assert.deepEqual(slides.section, slides.network, "a whole network slides aside for a conversation")
  assert.equal(slides.room[1], 0, "reduced motion moves the neighbours at once")
  await page.emulateMedia({ reducedMotion: "no-preference" })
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
    await comparedSlides(page)
    const steps = []
    for (const drag of drags) {
      const { id, order, notice, cancel, scroll, first, muted, last, swaps, folded, stage } = drag
      const foldPinned = () => page.locator('.sidebar [data-group="pinned"] button.list-label').click()
      if (folded) await foldPinned()
      if (stage) {
        await advance()
        await advance()
        const listed = (ids) => ids.map(id => names[id]).join()
        await reaches({ pinned: listed(stage.pinned), "network:1": listed(stage.channels.filter(id => id !== 13)) })
      }
      if (scroll) {
        await page.setViewportSize({ width: 1280, height: 360 })
        await row(id).scrollIntoViewIfNeeded()
        assert(await page.evaluate(() => document.querySelector(".sidebar-scroll").scrollTop) > 0)
      }
      if (muted) await page.locator(".muted-head").click()
      await page.waitForFunction(resting)
      const before = await shown()
      const rest = await page.evaluate(places)
      const left = last ? await page.evaluate(leaves, drag) : 0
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
        await page.mouse.move(x, await page.evaluate(spot, drag) - left, { steps: 4 })
      }
      const refused = !!notice && !drag.sent
      if (refused) await page.locator(".network-groups[data-refused]").waitFor()
      assert.deepEqual(await shown().then(({ pinned, ...rest }) => ({ ...rest, pinned: first ? [] : pinned })), before, "a preview leaves the lists alone")
      if (!refused) await page.waitForFunction(() => [...document.querySelectorAll(".sidebar [data-slide]")].some(node => node.style.translate))
      await page.waitForFunction(resting)
      const preview = await page.evaluate(places)
      const slot = order && !folded ? await page.evaluate(({ list, index, first }) => {
        const area = document.querySelector(".sidebar .network-groups").getBoundingClientRect().top
        if (first) return document.querySelector(".sidebar .added-label").getBoundingClientRect().bottom - area
        const zone = document.querySelector(`.sidebar [data-drop-list="${list}"]`)
        const rows = zone.querySelectorAll("[data-row]:not([data-lifted])")
        const neighbor = rows[Math.max(0, index - 1)].getBoundingClientRect()
        return (index ? neighbor.bottom : neighbor.top - neighbor.height) - area
      }, drag) : null
      const guided = await page.evaluate(guides)
      const slid = Object.fromEntries(Object.entries(preview).map(([key, top]) => [key, Math.round(top - rest[key])]).filter(([, by]) => by))
      assert.equal(Object.keys(slid).length === 0, refused || !!swaps, "rows open a gap only where the conversation can go")
      if (!scroll) {
        const at = await page.evaluate(({ id }) => {
          const { x, y, height } = document.querySelector(`.sidebar [data-lifted][data-row="${id}"]`).getBoundingClientRect()
          return { x: x + 40, y: y + height / 2 }
        }, drag)
        if (first) {
          const heading = await page.locator(".sidebar .added-label").boundingBox()
          await page.mouse.move(at.x, folded ? at.y + 15 : heading.y + heading.height + box.height / 2)
          await page.waitForFunction(resting)
          assert.deepEqual(await page.evaluate(places), preview, "the edge of Pinned keeps the target")
        }
        await page.mouse.move(at.x, at.y + 1)
        await page.mouse.move(at.x, at.y)
        await page.waitForFunction(resting)
        assert.deepEqual(await page.evaluate(places), preview, "sliding rows leave the target alone")
        if (last && cancel) {
          await page.mouse.move(at.x, y)
          await page.waitForFunction(resting)
          const others = Object.fromEntries(Object.entries(rest).filter(([key]) => key !== `room-row-${id}`))
          assert.deepEqual(await page.evaluate(places), others, "the last pin can go back to Pinned")
          await page.mouse.move(at.x, at.y)
          await page.waitForFunction(resting)
          assert.deepEqual(await page.evaluate(places), preview, "the last pin can leave again")
        }
      }
      if (process.env.BLABBRR__SHOTS) await page.screenshot({ path: `${process.env.BLABBRR__SHOTS}/drag-${steps.length}.png`, clip: { x: 0, y: 0, width: 320, height: 800 } })
      if (cancel) await page.keyboard.press("Escape")
      await page.mouse.up()
      await page.locator(".sidebar [data-lifted]").waitFor({ state: "detached" })
      if (order?.pinned) await reaches({ pinned: order.pinned.map(id => names[id]).join() })
      if (notice) await page.getByText(notice).first().waitFor()
      if (order) assert.equal(await page.evaluate(({ list, index }) => document.querySelectorAll(`.sidebar [data-drop-list="${list}"] .room-name`)[index].textContent, drag), names[id], "the conversation lands in the gap")
      if (order) {
        const landed = await page.evaluate(places)
        if (slot !== null) assert(Math.abs(landed["room-row-" + id] - slot) < 1, `${id} landed at ${landed["room-row-" + id]} outside its slot at ${slot}`)
        for (const [key, top] of Object.entries(preview)) assert(Math.abs(landed[key] - top) < 1, `${key} jumped from ${top} to ${landed[key]} on the drop of ${id}`)
        const lines = await page.evaluate(guides)
        for (const [key, [top, bottom]] of Object.entries(guided)) assert(Math.abs(lines[key][0] - top) < 1 && Math.abs(lines[key][1] - bottom) < 1, `the line beside ${key} jumped`)
      }
      if (!order) {
        await reaches({ pinned: before.pinned.join(), "network:1": before.north.join() })
        await page.waitForFunction(resting)
        if (!scroll) assert.deepEqual(await page.evaluate(places), rest, "every row goes back")
      }
      if (muted) await page.locator(".muted-head").click()
      if (folded) await foldPinned()
      if (scroll) await page.setViewportSize({ width: 1280, height: 800 })
      assert.equal(await title(), opened, "a drag opens nothing")
      steps.push({ ...drag, sent: undefined, order: undefined, stage: !!stage, before, left, slid, refused, ...await shown() })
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
