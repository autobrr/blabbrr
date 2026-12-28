import { openPage } from "./browser.mjs"

const shots = process.argv[2] ?? null
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}
const api = (page, method, path, body) =>
  page.evaluate(
    async ({ method, path, body }) => {
      const response = await fetch(path, {
        method,
        headers: body === undefined ? { "X-Requested-With": "blabbrr-e2e" } : { "Content-Type": "application/json", "X-Requested-With": "blabbrr-e2e" },
        body: body === undefined ? undefined : JSON.stringify(body),
      })
      return { status: response.status, body: response.status === 204 ? null : await response.json() }
    },
    { method, path, body },
  )
const settled = (page, selector) =>
  page.waitForFunction((wanted) => {
    const element = document.querySelector(wanted)
    return element !== null && element.getAnimations({ subtree: true }).length === 0
  }, selector)

const desktop = await openPage()
const { page } = desktop
const composer = page.locator(".composer textarea")
const simnet = page.locator(".network", { has: page.locator(".network-name", { hasText: /^Simnet$/ }) })
const status = await api(page, "GET", "/api/auth/me")
check(status.status === 200, "the demo is signed in")
const networks = await page.evaluate(() => [...document.querySelectorAll(".network-name")].map((name) => name.textContent))
check(networks.includes("Simnet"), "the demo network is in the sidebar", networks.join(", "))

await simnet.locator(".network-head").click()
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "Simnet")
check((await composer.getAttribute("placeholder"))?.startsWith("Type a command") === true, "the server buffer offers a command box instead of saying nobody is there")

await composer.fill("hello")
await composer.press("Enter")
const refusal = page.locator(".composer-refusal")
await refusal.waitFor({ timeout: 5000 })
check(
  (await refusal.textContent()) === "the server buffer takes commands, such as /msg NickServ help or /join #channel",
  "plain text in the server buffer says what it takes",
  await refusal.textContent(),
)
check((await composer.inputValue()) === "hello", "the refused text stays in the box")
check((await composer.getAttribute("aria-invalid")) === "true", "the box is marked as refused")
await composer.fill("hello again")
check((await refusal.count()) === 0, "typing clears the refusal")

const room = `#e2e-${Date.now().toString(36)}`
await composer.fill(`/join ${room}`)
await composer.press("Enter")
await page.waitForFunction((wanted) => document.querySelector(".stage-title h1")?.textContent === wanted, room, { timeout: 5000 })
check(true, "joining from the server buffer opens the new channel")
check((await simnet.locator(".room", { hasText: room }).count()) === 1, "the new channel is in the sidebar")
check((await composer.inputValue()) === "", "the command is cleared after it ran")
await page
  .locator(".row[data-row]")
  .filter({ hasText: "joined" })
  .first()
  .waitFor({ timeout: 5000 })
  .catch(() => undefined)
if (shots !== null) {
  await page.screenshot({ path: `${shots}/joined.png` })
}

await composer.fill("/part bye")
await composer.press("Enter")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "Simnet", null, { timeout: 5000 })
check(true, "leaving the open channel goes back to the server buffer")
check((await simnet.locator(".room", { hasText: room }).count()) === 0, "the left channel is gone from the sidebar")
const saved = await api(page, "GET", "/api/networks/1")
check(saved.status === 200 && saved.body.name === "Simnet", "the demo network is network 1", JSON.stringify(saved.body?.name))

const menuOf = (network) => network.locator(".network-menu")
await simnet.locator(".network-head").hover()
await menuOf(simnet).click()
const menu = page.getByRole("menu")
await menu.waitFor()
const items = await menu.getByRole("menuitem").allTextContents()
check(items.slice(-3).join("|") === "Edit network|Disconnect|Remove network", "the network menu ends with edit, disconnect and remove", items.join("|"))
if (shots !== null) {
  await page.screenshot({ path: `${shots}/menu.png` })
}
await menu.getByRole("menuitem", { name: "Disconnect" }).click()
await simnet.locator(".network-head[data-phase='stopped']").waitFor({ timeout: 5000 })
check(true, "disconnecting stops the network")
const off = page.locator(".composer-off")
check((await off.locator(".composer-note").textContent()) === "Simnet is disconnected.", "the server buffer says the network is disconnected")
await off.getByRole("button", { name: "Connect" }).click()
await simnet.locator(".network-head[data-phase='ready']").waitFor({ timeout: 15_000 })
check(true, "connecting again from the composer brings the network back")

const address = saved.body.address
const added = await api(page, "POST", "/api/networks", { preset: "custom", name: "Spare", values: { nick: "spare" }, channels: ["#spare"], joinAnnounce: false, address, tls: false })
check(added.status === 201, "a spare network is added to edit and remove, so the demo network keeps its settings", String(added.status))
let spareName = added.body.name
check(spareName === "Spare", "a network that is not in the list takes the name it was given", spareName)
const spare = page.locator(".network", { has: page.locator(".network-name", { hasText: spareName }) }).last()
await spare.waitFor()

const editor = page.locator("[data-panel='edit-network']")
const settings = Promise.withResolvers()
await page.route(`**/api/networks/${added.body.id}`, async route => {
  await settings.promise
  await route.continue()
}, { times: 1 })
await spare.locator(".network-head").hover()
await menuOf(spare).click()
await page.getByRole("menuitem", { name: "Edit network" }).click()
await editor.locator(".search-message").waitFor()
settings.resolve()
await editor.locator("form").waitFor()
await page.keyboard.press("Escape")
await editor.waitFor({ state: "detached" })
await page.waitForFunction(() => document.activeElement?.matches(".network-menu"), null, { timeout: 3000 })
check(await menuOf(spare).evaluate(button => document.activeElement === button), "closing the loaded network editor returns focus to its menu")

await spare.locator(".network-head").hover()
await menuOf(spare).click()
await page.getByRole("menuitem", { name: "Edit network" }).click()
await editor.locator("form").waitFor()
check((await editor.getByLabel("Server", { exact: true }).inputValue()) === address, "the editor shows the server address", address)
check((await editor.getByLabel("Nick", { exact: true }).inputValue()) === "spare", "the editor shows the nick")
check((await editor.getByLabel("Name", { exact: true }).inputValue()) === spareName, "the editor shows the network's name")
const passwords = await Promise.all(["Account password", "Server password"].map((label) => editor.getByLabel(label, { exact: true }).inputValue()))
check(
  passwords.every((value) => value === ""),
  "no saved password is sent to the page",
)
const autofill = await editor.evaluate((panel) => ({
  passwords: panel.querySelectorAll("input[type='password']").length,
  open: [...panel.querySelectorAll("input:not([type='checkbox'])")].filter((field) => field.autocomplete !== "off" || !field.hasAttribute("data-1p-ignore")).length,
  form: panel.querySelector("form")?.getAttribute("autocomplete"),
}))
check(autofill.passwords === 0 && autofill.open === 0 && autofill.form === "off", "the editor has no password field for a password manager to offer or save", JSON.stringify(autofill))
const secret = editor.getByLabel("Account password", { exact: true })
await secret.fill("hunter2")
const masking = () => secret.evaluate((field) => getComputedStyle(field).getPropertyValue("-webkit-text-security"))
const hiddenSecret = await masking()
await secret.locator("..").getByRole("button", { name: "Show" }).click()
const shownSecret = await masking()
check(hiddenSecret === "disc" && shownSecret === "none", "a typed password is masked until Show is pressed", `${hiddenSecret} then ${shownSecret}`)
await secret.fill("")
await editor.getByRole("button", { name: "Add an invite command" }).click()
await editor.getByLabel("Invite command 1", { exact: true }).fill("nobody")
await editor.getByRole("button", { name: "Save and reconnect" }).click()
const editError = editor.locator(".form-error[data-shown]")
await editError.waitFor({ timeout: 5000 })
check((await editError.textContent()) === "an invite command is the bot's nick, a space and the message", "a bad invite command is refused with the reason", await editError.textContent())
await editor.getByRole("button", { name: "Remove invite command 1" }).click()
await editor.getByLabel("Nick", { exact: true }).fill("spare2")
if (shots !== null) {
  await editor.screenshot({ path: `${shots}/edit.png` })
}
await editor.getByRole("button", { name: "Save and reconnect" }).click()
await editor.waitFor({ state: "detached", timeout: 10_000 })
check(true, "saving closes the editor")
const edited = await api(page, "GET", `/api/networks/${added.body.id}`)
check(edited.body?.nick === "spare2" && edited.body?.invites.length === 0, "the edit is saved", JSON.stringify({ nick: edited.body?.nick, invites: edited.body?.invites.length }))
await spare.locator(".network-head[data-phase='ready']").waitFor({ timeout: 15_000 })
check(true, "the network reconnects after the edit")

await spare.locator(".network-head").hover()
await menuOf(spare).click()
await page.getByRole("menuitem", { name: "Edit network" }).click()
await editor.locator("form").waitFor()
const site = editor.getByLabel("Website", { exact: true })
check((await site.getAttribute("placeholder")) === "tracker.example", "a network on a local server has no website to guess", await site.getAttribute("placeholder"))
await site.fill("https://example.org/forum")
spareName = "Spare room"
await editor.getByLabel("Name", { exact: true }).fill(spareName)
const saveLabel = await editor.locator("button[type='submit']").textContent()
check(saveLabel === "Save", "a new name and website save without a reconnect", saveLabel)
await editor.getByRole("button", { name: "Save", exact: true }).click()
await editor.waitFor({ state: "detached", timeout: 10_000 })
const withSite = await api(page, "GET", `/api/networks/${added.body.id}`)
const stillReady = await spare.locator(".network-head[data-phase='ready']").count()
check(
  withSite.body?.website === "example.org" && stillReady === 1,
  "the website is kept as example.org and the network stays connected",
  JSON.stringify({ website: withSite.body?.website, stillReady }),
)
const shownName = await spare.locator(".network-name").textContent()
check(withSite.body?.name === spareName && shownName === spareName, "the sidebar shows the new name", JSON.stringify({ saved: withSite.body?.name, shownName }))

const reopen = async () => {
  await spare.locator(".network-head").hover()
  await menuOf(spare).click()
  await page.getByRole("menuitem", { name: "Edit network" }).click()
  await editor.locator("form").waitFor()
}
const saveInvites = async () => {
  await editor.locator("button[type='submit']").click()
  await editor.waitFor({ state: "detached", timeout: 10_000 })
  await spare.locator(".network-head[data-phase='ready']").waitFor({ timeout: 15_000 })
  return api(page, "GET", `/api/networks/${added.body.id}`)
}
const template = "Gatekeeper enter #spare spare2 ${secret:irc_key}"
await reopen()
await editor.getByRole("button", { name: "Add an invite command" }).click()
await editor.getByLabel("Invite command 1", { exact: true }).fill(template)
const ircKey = editor.getByLabel("IRC key", { exact: true })
await ircKey.waitFor({ timeout: 3000 })
await editor.locator("button[type='submit']").click()
await editError.waitFor({ timeout: 5000 })
check(/IRC key/.test(await editError.textContent()), "a command that names a key waits for the key", await editError.textContent())
await ircKey.fill("disposable-irc-key")
check((await ircKey.evaluate((field) => getComputedStyle(field).getPropertyValue("-webkit-text-security"))) === "disc", "the key is masked as it is typed")
if (shots !== null) {
  await editor.screenshot({ path: `${shots}/invite-key.png` })
}
const templated = await saveInvites()
check(
  templated.body?.invites[0]?.template === template && templated.body?.inviteSecrets[0]?.state === "saved" && !JSON.stringify(templated.body).includes("disposable-irc-key"),
  "the settings return the template and that a key is saved, never the key",
  JSON.stringify(templated.body?.invites),
)
await reopen()
const firstCommand = editor.getByLabel("Invite command 1", { exact: true })
check((await firstCommand.inputValue()) === template && !(await firstCommand.evaluate((field) => field.hasAttribute("data-masked"))), "the saved template is shown as it was written")
check((await ircKey.inputValue()) === "" && (await ircKey.getAttribute("placeholder")) === "Saved. Type to replace.", "the saved key shows as saved, without its value", await ircKey.getAttribute("placeholder"))
await editor.getByRole("button", { name: "Add an invite command" }).click()
await editor.getByLabel("Invite command 2", { exact: true }).fill("Gatekeeper hello disposable-whole-command")
const whole = await saveInvites()
check(
  whole.body?.invites.length === 2 && whole.body.invites[1].template === undefined && whole.body.invites[1].state === "saved" &&
    whole.body.inviteSecrets[0]?.state === "saved" && !JSON.stringify(whole.body).includes("disposable"),
  "a command without a named key is saved whole and hidden, and the key stays saved",
  JSON.stringify(whole.body?.invites),
)
await reopen()
const hidden = editor.getByLabel("Invite command 2", { exact: true })
check((await hidden.inputValue()) === "" && (await hidden.getAttribute("placeholder")) === "Saved. Type to replace.", "the hidden command comes back as a saved row with no text", await hidden.getAttribute("placeholder"))
const desktopSize = page.viewportSize()
await page.setViewportSize({ width: 320, height: 844 })
await settled(page, "[data-panel='edit-network']")
for (const field of [hidden, ircKey]) {
  const fits = await field.evaluate((input) => {
    const style = getComputedStyle(input)
    const right = parseFloat(style.paddingInlineEnd)
    const available = input.getBoundingClientRect().width - parseFloat(style.paddingInlineStart) - right - 2 * input.clientLeft
    const hint = getComputedStyle(input, "::placeholder")
    const context = document.createElement("canvas").getContext("2d")
    context.font = [hint.fontWeight, hint.fontSize, hint.fontFamily].join(" ")
    const show = input.closest(".secret-input").querySelector("button")
    return !show && context.measureText(input.placeholder).width <= available
  })
  check(fits, "the saved hint fits on a narrow phone without offering to reveal the saved value", await field.getAttribute("placeholder"))
  const reveal = field.locator("..").getByRole("button", { name: "Show" })
  await field.fill("replacement")
  check(await field.evaluate((input) => input.hasAttribute("data-masked") &&
    parseFloat(getComputedStyle(input).paddingInlineEnd) >= input.nextElementSibling.offsetWidth), "the typed replacement starts masked and fits beside Show")
  await reveal.click()
  check(!(await field.evaluate(input => input.hasAttribute("data-masked"))), "Show works on the replacement")
  await field.fill("")
  check(await reveal.count() === 0, "clearing the replacement hides Show")
  await field.fill("another")
  check(await field.evaluate(input => input.hasAttribute("data-masked")), "a second replacement starts masked")
  await field.fill("")
}
const removeKey = editor.getByRole("button", { name: "Remove saved IRC key" })
const keyBox = await ircKey.boundingBox()
const removeBox = await removeKey.boundingBox()
check(Math.abs(keyBox.y - removeBox.y) < 1 && keyBox.x + keyBox.width <= removeBox.x, "Remove sits beside its saved key")
await page.setViewportSize(desktopSize)
await settled(page, "[data-panel='edit-network']")
check((await editor.locator("button[type='submit']").textContent()) === "Save", "nothing changed, so saving would not reconnect")
if (shots !== null) {
  await ircKey.scrollIntoViewIfNeeded()
  await editor.screenshot({ path: `${shots}/invite-saved.png` })
}
await ircKey.fill("disposable-replacement")
await ircKey.locator("..").getByRole("button", { name: "Show" }).click()
await removeKey.click()
check(await ircKey.isDisabled(), "removing the saved key is an explicit choice")
await editor.getByRole("button", { name: "Keep saved IRC key" }).click()
check(!await ircKey.isDisabled() && !await ircKey.inputValue(), "Undo keeps the saved key hidden")
await ircKey.fill("another-replacement")
check(await ircKey.evaluate(input => input.hasAttribute("data-masked")), "a replacement is masked after Remove and Undo")
await ircKey.fill("")
await removeKey.click()
const removed = await saveInvites()
check(
  removed.body?.inviteSecrets[0]?.state === "none" && removed.body.invites.length === 2 && removed.body.invites[1].state === "saved",
  "the key is removed and both commands stay",
  JSON.stringify(removed.body?.inviteSecrets),
)

await reopen()
await editor.getByRole("button", { name: "Remove invite command 1" }).click()
const enable = editor.getByRole("checkbox", { name: "Run commands on connect" })
check(!(await enable.isChecked()), "On connect starts off on a new network")
await enable.click()
const commands = ["/msg Gate login ${secret:key}", "/oper alex ${secret:oper_password}", "/mode +R"]
for (const [i, command] of commands.entries()) {
  await editor.getByRole("button", { name: "Add a command", exact: true }).click()
  await editor.getByLabel(`On-connect command ${i + 1}`, { exact: true }).fill(command)
}
await editor.getByRole("button", { name: "Move command 1 down" }).click()
const consent = editor.getByRole("checkbox", { name: "Save and reuse IRC operator password" })
await consent.click()
for (const label of ["IRC operator password", "Key"]) {
  const field = editor.getByLabel(label, { exact: true })
  await field.fill("disposable-value")
  check(await field.evaluate((input) => input.hasAttribute("data-masked")), "On connect masks " + label)
}
const automated = (await saveInvites()).body.onConnect
check(automated.enabled && automated.operator === "saved" && automated.secrets.key === "saved" && automated.rows[0].template === commands[1] && !JSON.stringify(automated).includes("disposable"), "the server keeps the new order and hides both secrets")
await reopen()
check(await enable.isChecked() && await consent.isChecked() && (await editor.getByLabel("IRC operator password", { exact: true }).inputValue()) === "", "the saved operator password stays hidden")
const binding = editor.getByLabel("Account", { exact: true })
const approval = editor.getByRole("checkbox", { name: "Keep commands and secrets on the new connection" })
await binding.fill("alice/one")
await editor.locator("button[type='submit']").click()
await editError.filter({ hasText: "Confirm the server" }).waitFor()
await approval.click()
await binding.fill("alice/two")
check(!(await approval.isChecked()), "changing the bouncer account requires fresh confirmation")
await approval.click()
await editor.getByLabel("Server password", { exact: true }).fill("alice/three:disposable")
check(!(await approval.isChecked()), "changing the server password withdraws destination confirmation")
await editor.getByRole("button", { name: "Close", exact: true }).click()
await editor.waitFor({ state: "detached" })
await reopen()
await editor.getByRole("button", { name: "Remove saved IRC operator password" }).click()
check(!(await consent.isChecked()) && await editor.getByLabel("IRC operator password", { exact: true }).isDisabled(), "removing the operator password also withdraws consent")
await editor.getByRole("button", { name: "Keep saved IRC operator password" }).click()
check(await consent.isChecked(), "undoing removal restores the saved choice")
await enable.click()
await consent.click()
await editor.getByRole("button", { name: "Remove command 2", exact: true }).click()
const disabled = (await saveInvites()).body.onConnect
check(!disabled.enabled && disabled.operator === "none" && !disabled.secrets.key && disabled.rows.length === 2, "turning off automation and removing saved keys keeps the other rows")

await spare.locator(".network-head").hover()
await menuOf(spare).click()
await page.getByRole("menuitem", { name: "Remove network" }).click()
const confirm = page.locator("[data-panel='remove-network']")
await confirm.waitFor()
await settled(page, "[data-panel='remove-network']")
check((await page.evaluate(() => document.activeElement?.textContent)) === "Cancel", "the removal asks first, with Cancel focused")
check((await confirm.getByRole("button", { name: "Disconnect instead" }).count()) === 1, "the removal offers to disconnect instead")
check((await confirm.textContent()).includes("deletes its channels and all their history"), "the removal says the history goes too")
if (shots !== null) {
  await page.screenshot({ path: `${shots}/remove.png` })
}
await page.keyboard.press("Escape")
await confirm.waitFor({ state: "detached" })
check((await spare.count()) === 1, "Escape keeps the network")
const refocused = await page
  .waitForFunction(() => document.activeElement?.classList.contains("network-menu") === true, null, { timeout: 2000 })
  .then(
    () => true,
    () => false,
  )
check(refocused, "closing the question puts focus back on the network menu button", await page.evaluate(() => document.activeElement?.className ?? "nothing"))
await spare.locator(".network-head").hover()
await menuOf(spare).click()
await page.getByRole("menuitem", { name: "Remove network" }).click()
await confirm.getByRole("button", { name: "Remove" }).click()
await confirm.waitFor({ state: "detached", timeout: 10_000 })
await page.waitForFunction((name) => ![...document.querySelectorAll(".network-name")].some((entry) => entry.textContent === name), spareName, { timeout: 5000 })
check(true, "removing deletes the network from the sidebar")
const gone = await api(page, "GET", `/api/networks/${added.body.id}`)
check(gone.status === 400, "the removed network is gone on the server", String(gone.status))
const removeNamed = async (name) => {
  const network = page.locator(".network", { has: page.locator(".network-name", { hasText: new RegExp(`^${name}$`) }) })
  while ((await network.count()) > 0) {
    await network.first().locator(".network-head").hover()
    await menuOf(network.first()).click()
    await page.getByRole("menuitem", { name: "Remove network" }).click()
    await confirm.getByRole("button", { name: "Remove" }).click()
    await confirm.waitFor({ state: "detached", timeout: 10_000 })
  }
}
await removeNamed("Lantern")
await removeNamed("Harbor")
const setup = page.locator("[data-panel='setup']")
const openSoju = async () => {
  await page.click(".add-network")
  await setup.waitFor()
  await setup.getByRole("button", { name: /^Import from soju/ }).click()
  await setup.getByLabel("Server", { exact: true }).waitFor()
}
await openSoju()
await setup.getByLabel("Server", { exact: true }).fill(address)
await setup.getByText("Use an encrypted connection (TLS)").click()
await setup.getByLabel("Username", { exact: true }).fill("silt")
await setup.getByLabel("Password", { exact: true }).fill("wrong horse")
await setup.getByRole("button", { name: "Find networks" }).click()
const sojuError = setup.locator(".form-error[data-shown]")
await sojuError.waitFor({ timeout: 15_000 })
check((await sojuError.textContent()) === "soju did not accept that username and password", "a wrong soju password is refused with the reason", await sojuError.textContent())
check((await setup.locator("input[type='password']").count()) === 0, "the soju password is not a password field for a password manager to save")
await setup.getByLabel("Password", { exact: true }).fill("correct horse")
await setup.getByRole("button", { name: "Find networks" }).click()
const sojuList = setup.getByRole("list", { name: "Networks in soju" })
await sojuList.waitFor({ timeout: 15_000 })
const listed = await sojuList.locator(".soju-name").allTextContents()
check(listed.join(",") === "Harbor,Lantern", "soju's networks are listed by name", listed.join(","))
const harbor = sojuList.locator(".soju-network", { hasText: "Harbor" })
check((await harbor.textContent()).includes("soju is not connected to it right now"), "a network soju is not connected to says so")
check((await setup.getByRole("button", { name: "Import 2 networks" }).count()) === 1, "every new network starts picked")
await harbor.click()
const oldMessages = setup.getByRole("checkbox", { name: "Bring old messages" })
check(await oldMessages.isChecked(), "old messages come along unless the person turns them off")
await oldMessages.click()
await setup.getByRole("button", { name: "Import 1 network" }).click()
await setup.waitFor({ state: "detached", timeout: 15_000 })
const lantern = page.locator(".network", { has: page.locator(".network-name", { hasText: /^Lantern$/ }) })
await lantern.waitFor({ timeout: 5000 })
check(true, "importing adds the picked network to the sidebar")
check((await page.locator(".network-name", { hasText: /^Harbor$/ }).count()) === 0, "a network left unpicked is not imported")
await lantern.locator(".network-head[data-phase='ready']").waitFor({ timeout: 15_000 })
check(true, "the imported network signs in through soju")
await openSoju()
await setup.getByLabel("Server", { exact: true }).fill(address)
await setup.getByText("Use an encrypted connection (TLS)").click()
await setup.getByLabel("Username", { exact: true }).fill("silt")
await setup.getByLabel("Password", { exact: true }).fill("correct horse")
await setup.getByRole("button", { name: "Find networks" }).click()
await sojuList.waitFor({ timeout: 15_000 })
const again = sojuList.locator(".soju-network", { hasText: "Lantern" })
check((await again.textContent()).includes("Already using soju in blabbrr") && (await again.getByRole("checkbox").isDisabled()) && !(await again.getByRole("checkbox").isChecked()), "a network blabbrr already has is shown as added and cannot be picked again")
if (shots !== null) {
  await setup.screenshot({ path: `${shots}/soju.png` })
}
await page.keyboard.press("Escape")
await setup.waitFor({ state: "detached" })
const write = page.locator(".composer textarea")
await lantern.locator(".network-name").click()
await write.fill("/join #workshop")
await write.press("Enter")
await lantern.locator(".room", { hasText: "#workshop" }).click()
await write.fill("said before the old messages")
await write.press("Enter")
const said = page.locator("[data-row]", { hasText: "said before the old messages" })
await said.waitFor()
const bottom = () => said.evaluate((row) => row.getBoundingClientRect().bottom)
const place = await bottom()
await openSoju()
await setup.getByLabel("Server", { exact: true }).fill(address)
await setup.getByText("Use an encrypted connection (TLS)").click()
await setup.getByLabel("Username", { exact: true }).fill("silt")
await setup.getByLabel("Password", { exact: true }).fill("correct horse")
await setup.getByRole("button", { name: "Find networks" }).click()
await setup.getByRole("button", { name: "Get old messages · Lantern" }).click()
await setup.getByText("Added 472 old messages").waitFor({ timeout: 15_000 })
check(true, "a network that is already here gets its old messages")
if (shots !== null) await setup.screenshot({ path: `${shots}/soju-progress.png` })
await setup.getByRole("button", { name: "Close", exact: true }).last().click()
await setup.waitFor({ state: "detached" })
const after = await bottom()
check(after === place, "the open chat stays where it was", JSON.stringify({ place, after }))
const first = page.locator("[data-row]", { hasText: "The very first line in here" })
const transcript = page.locator(".scroller")
for (let pages = 0; pages < 60 && !await first.count(); pages++) {
  await transcript.hover()
  await page.mouse.wheel(0, -4000)
  await page.waitForTimeout(100)
}
check(await first.count() === 1, "scrolling up in the open chat reaches the first old message without a reload")
const wren = page.locator(".room", { hasText: "wren" })
check(await wren.count() === 1 && await wren.locator(".badge").count() === 0, "a recent private chat from soju is in the sidebar and already read")
await openSoju()
await page.keyboard.press("Escape")
await setup.waitFor({ state: "detached" })
await removeNamed("Lantern")
await lantern.waitFor({ state: "detached", timeout: 5000 })
check(true, "the imported network is removed again, so the demo keeps its networks")

const real = (problems) => problems.filter((problem) => !problem.includes("Service Worker registration blocked") && !problem.includes("net::ERR") && !problem.includes("status of 400"))
check(real(desktop.problems).length === 0, "no console errors on the desktop beyond the refusals this check asked for", real(desktop.problems).join(" | "))
await desktop.browser.close()

const phone = await openPage({ width: 390, height: 844 }, {
  hasTouch: true, isMobile: true, userAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 27_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 Safari/604.1",
})
const tiny = phone.page
await tiny.getByRole("button", { name: "Show networks and channels" }).click()
const phoneSimnet = tiny.locator(".network", { has: tiny.locator(".network-name", { hasText: /^Simnet$/ }) })
check(await phoneSimnet.locator(".network-menu").isVisible(), "the network menu button shows on a phone without hovering")
await phoneSimnet.locator(".network-menu").tap()
await tiny.getByRole("menuitem", { name: "Edit network" }).tap()
const phoneEditor = tiny.locator("[data-panel='edit-network']")
await phoneEditor.waitFor()
await settled(tiny, "[data-panel='edit-network']")
const box = await phoneEditor.boundingBox()
check(box !== null && Math.abs(box.y + box.height - 844) < 2, "the editor slides up from the bottom on a phone", JSON.stringify(box))
const server = phoneEditor.frameLocator('iframe[title="Server password"]').getByLabel("Server password")
await phoneEditor.locator("label", { hasText: /^Server password$/ }).tap()
check(await server.evaluate(input => input === document.activeElement && input.type === "password" && !input.form &&
  input.autocomplete === "off" && parseFloat(getComputedStyle(input).fontSize) >= 16), "the label focuses a secure field outside the network form on iOS")
const scheme = await phoneEditor.evaluate(panel => getComputedStyle(panel).colorScheme)
check(await server.evaluate(input => getComputedStyle(input).colorScheme) === scheme, "the password field uses the editor's color scheme")
await server.fill("harbor")
await server.press("ArrowLeft")
await server.press("Shift+ArrowLeft")
await server.press("a")
check((await server.inputValue()) === "harbar" && await phoneEditor.getByRole("button", { name: "Save and reconnect" }).isEnabled(),
  "editing a selection updates the network draft")
const showServer = phoneEditor.getByRole("button", { name: "Show", exact: true })
await showServer.tap()
check((await server.getAttribute("type")) === "text" && (await server.inputValue()) === "harbar", "Show reveals only the edited value")
await server.fill("")
check((await server.getAttribute("type")) === "password" && !(await showServer.count()), "clearing the visible draft hides the next password")
for (let added = 0; added < 4; added++) {
  await phoneEditor.getByRole("button", { name: "Add an invite command" }).tap()
}
const pinned = await phoneEditor.evaluate((panel) => {
  const body = panel.querySelector(".sheet-body")
  return {
    panel: Math.round(panel.getBoundingClientRect().bottom),
    foot: Math.round(panel.querySelector(".sheet-foot").getBoundingClientRect().bottom),
    scrolls: body.scrollHeight > body.clientHeight,
  }
})
check(pinned.scrolls && pinned.foot === pinned.panel, "the save button stays pinned to the bottom of the drawer while the fields scroll", JSON.stringify(pinned))
const small = await tiny.evaluate(
  () => [...document.querySelectorAll("[data-panel='edit-network'] input:not([type='checkbox'])")].filter((field) => parseFloat(getComputedStyle(field).fontSize) < 16).length,
)
check(small === 0, "every field in the editor is at least 16px, so iOS does not zoom in")
if (shots !== null) {
  await tiny.screenshot({ path: `${shots}/edit-phone.png` })
}
await phoneEditor.getByRole("button", { name: "Close" }).tap()
await phoneEditor.waitFor({ state: "detached" })
if (!(await tiny.locator(".panes[data-shown='start']").count())) {
  await tiny.getByRole("button", { name: "Show networks and channels" }).tap()
}
await tiny.locator(".add-network").tap()
const phoneSetup = tiny.locator("[data-panel='setup']")
await phoneSetup.getByRole("button", { name: /^Import from soju/ }).tap()
const sojuPassword = phoneSetup.frameLocator('iframe[title="Password"]').getByLabel("Password")
await sojuPassword.evaluate(input => input.addEventListener("invalid", () => { input.dataset.warned = "" }))
const findNetworks = phoneSetup.getByRole("button", { name: "Find networks" })
await findNetworks.tap()
const sojuServer = phoneSetup.getByLabel("Server", { exact: true })
check(await sojuServer.evaluate(input => input === document.activeElement) && await sojuPassword.getAttribute("data-warned") === null,
  "missing server details take priority over a missing password")
await sojuServer.fill(address)
await phoneSetup.getByLabel("Username", { exact: true }).fill("silt")
await findNetworks.tap()
check(await sojuPassword.getAttribute("data-warned") !== null, "the empty password reports its error once the other fields are valid")
check(real(phone.problems).length === 0, "no console errors on the phone", real(phone.problems).join(" | "))
await phone.browser.close()

if (failures.length > 0) {
  console.error(`${failures.length} network check(s) failed`)
  process.exit(1)
}
console.log("network check passed")
