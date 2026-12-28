import { expect, it } from "vitest"

import { createApi } from "./http"

it("uses the same server and username for discovery and import, keeping the password intact", async () => {
  const requests: unknown[] = []
  const api = createApi({
    exchange: (_method, path, { body }) => {
      requests.push({ path, body })
      return Promise.resolve({ status: 200, payload: { networks: [] } })
    },
  })
  const padding = ["", " ", "\t", "\u00a0"]
  for (const prefix of padding) {
    for (const suffix of padding) {
      for (const tls of [false, true]) {
        const password = prefix + "two words" + suffix
        const login = { address: prefix + "example.test:6697" + suffix, username: suffix + "silt" + prefix, password, tls }
        await api.sojuNetworks(login)
        await api.importSoju(login, ["Harbor"])
        const expected = { address: "example.test:6697", username: "silt", password, tls }
        expect(requests.splice(0)).toEqual([
          { path: "/api/soju/networks", body: expected },
          { path: "/api/soju/imports", body: { ...expected, names: ["Harbor"] } },
        ])
      }
    }
  }
})

it("asks for old messages only from a server that lists the feature", async () => {
  const requests: unknown[] = []
  const api = createApi({
    exchange: (_method, path, { body }) => {
      requests.push({ path, body })
      const job = { network: 4, state: "waiting", chats: 0, chatsFetched: 0, fetched: 0, added: 0, present: 0 }
      return Promise.resolve({ status: 200, payload: path.endsWith("history") ? job : { networks: [] } })
    },
  })
  const login = { address: "example.test:6697", username: "silt", password: "x", tls: true }
  api.support([])
  await expect(api.importSoju(login, ["Harbor"], true)).rejects.toThrow()
  await expect(api.bringOldMessages(4)).rejects.toThrow()
  expect(requests).toEqual([])
  api.support(["soju-history"])
  await api.importSoju(login, ["Harbor"], true)
  expect(await api.bringOldMessages(4)).toMatchObject({ network: 4, state: "waiting" })
  expect(requests).toEqual([
    { path: "/api/soju/imports", body: { ...login, names: ["Harbor"], history: true } },
    { path: "/api/soju/history", body: { network: 4 } },
  ])
})

it("plans and starts a move only on a server that lists it, and tells when a message has to wait for one", async () => {
  const requests: unknown[] = []
  const api = createApi({
    exchange: (_method, path, { body }) => {
      requests.push({ path, body })
      if (path.endsWith("/messages")) return Promise.resolve({ status: 503, payload: { code: "moving", error: "this network is moving off soju" } })
      return Promise.resolve(path.endsWith("plan") ? { status: 200, payload: {
        network: 4, name: "Harbor", address: "irc.test:6697", tls: true, nick: "silt", username: "", realname: "", login: "token", paused: false, complete: true,
        channels: [{ name: "#locked", state: "joined", detached: false, hidden: false, join: true, inviteOnly: false, key: "sealed", checked: true }],
      } } : { status: 202, payload: { network: 4, state: "resting", channels: [{ name: "#locked", needs: "token" }] } })
    },
  })
  const move = { network: 4, address: "irc.test:6697", tls: true, nick: "silt", username: "", realname: "", channels: [{ name: "#locked", without: true }], oldMessages: true }
  api.support(["soju-history"])
  await expect(api.planMove(4)).rejects.toThrow()
  await expect(api.startMove(move)).rejects.toThrow()
  expect(requests).toEqual([])
  api.support(["soju-history", "soju-move"])
  const plan = await api.planMove(4)
  expect([plan.login, plan.channels[0]?.key, plan.templates]).toEqual([undefined, "unknown", []])
  expect(await api.startMove(move)).toEqual({ network: 4, state: "unknown", channels: [{ name: "#locked", needs: undefined }] })
  expect(requests).toEqual([{ path: "/api/soju/moves/plan", body: { network: 4 } }, { path: "/api/soju/moves", body: move }])
  await expect(api.send(1, { text: "hi", clientTag: "one" })).rejects.toMatchObject({ failure: "moving", retryable: true })
})

it("previews and moves every network only on a server that lists it, and keeps an answer it cannot read safe", async () => {
  const requests: unknown[] = []
  const api = createApi({
    exchange: (_method, path, { body }) => {
      requests.push({ path, body })
      return Promise.resolve(path.endsWith("preview") ? { status: 200, payload: { networks: [{
        soju: "7", state: "resting", network: 0, name: "Harbor", address: "irc.test:6697", tls: true, nick: "silt", username: "", realname: "", login: "token", paused: false,
        history: "archived", complete: true, channels: [{ name: "#dock", state: "sunk", detached: false, hidden: false, join: true, inviteOnly: false, key: "sealed", checked: true }],
      }] } } : { status: 202, payload: { moves: [{ network: 9, state: "resting", channels: [] }] } })
    },
  })
  const login = { address: " soju.test:6697 ", username: " silt ", password: " spaced ", tls: true }
  const sent = { address: "soju.test:6697", username: "silt", password: " spaced ", tls: true }
  const choice = { soju: "7", network: 0, address: "irc.test:6697", tls: true, nick: "silt", username: "", realname: "", channels: [{ name: "#dock", key: "anchor" }], oldMessages: true }
  api.support(["soju-history", "soju-move"])
  await expect(api.previewSoju(login)).rejects.toThrow()
  await expect(api.moveFromSoju(login, [choice])).rejects.toThrow()
  expect(requests).toEqual([])
  api.support(["soju-history", "soju-move", "soju-setup"])
  const [offer] = await api.previewSoju(login)
  expect(offer).toMatchObject({ soju: "7", login: undefined, history: undefined, channels: [{ state: "unknown", key: "unknown" }] })
  expect(await api.moveFromSoju(login, [choice])).toEqual([{ network: 9, state: "unknown", channels: [] }])
  expect(requests).toEqual([{ path: "/api/soju/preview", body: sent }, { path: "/api/soju/setup", body: { ...sent, networks: [choice] } }])
})

it("uses the soju login only to discover settings and submits a separate direct connection", async () => {
  const calls: unknown[]=[]
  const api=createApi({
    exchange: (_method,path,{body}) => {
      calls.push({path,body})
      const payload=path.endsWith("review")
        ? {token:"once",name:"One",address:"direct.test:6697",tls:true,nick:"N",username:"",realname:"",complete:true,targets:[{id:0,name:"One",channels:[]}]}
        : {id:123,name:"One",phase:"ready",nick:"N",revision:9}
      return Promise.resolve({status:200,payload})
    },
  })
  const review = await api.reviewSoju({address:" soju.test:6697 ",tls:true,username:" test ",password:" original "},"1","One")
  const move={token:review.token,target:0,address:review.address,tls:true,nick:"N",username:"u",realname:"",account:"n",accountPassword:" direct ",serverPassword:"",channels:[],inviteCommands:[],backedUp:true,paused:true}
  expect(await api.moveSoju(move)).toMatchObject({id:123,phase:"ready"})
  expect(calls).toEqual([
    {path:"/api/soju/review",body:{address:"soju.test:6697",username:"test",password:" original ",tls:true,id:"1",name:"One"}},
    {path:"/api/soju/move",body:move},
  ])
})

it("never submits pinned credentials to endpoints that can ignore fingerprints", async () => {
  const paths: string[] = []
  const api = createApi({
    exchange: (_method, path) => {
      paths.push(path)
      return Promise.resolve({ status: 404, payload: null })
    },
  })
  const pins = ["ab".repeat(32)]
  await expect(api.addNetwork({ preset: "custom", values: {}, channels: [], joinAnnounce: false, tls: true, pins })).rejects.toThrow()
  const network = { name: "One", address: "irc.example.test:6697", tls: true, nick: "N", account: "", website: "" }
  await expect(api.editNetwork(1, { ...network, pins })).rejects.toThrow()
  await expect(api.editNetwork(1, { ...network, pinBase: pins, pins: [] })).rejects.toThrow()
  await expect(api.moveSoju({ ...network, token: "once", target: 0, username: "", realname: "", accountPassword: "",
    serverPassword: "", channels: [], inviteCommands: [], backedUp: true, paused: true, pins })).rejects.toThrow()
  expect(paths).toEqual(["/api/networks/pinned", "/api/networks/1/pinned", "/api/networks/1/pinned", "/api/soju/move/pinned"])
})
