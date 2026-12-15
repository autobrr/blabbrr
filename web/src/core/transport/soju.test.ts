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
