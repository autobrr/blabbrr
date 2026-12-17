import { createSession, type Session } from "@/core/session"
import { createApi, openStream, type Api, type StreamPlatform } from "@/core/transport"

import { fetchEventSource } from "./sse"

export type ClientPlatform = {
  readonly root: string
  readonly fetch: typeof fetch
  readonly visible: StreamPlatform["visible"]
  readonly onShow: StreamPlatform["onShow"]
  readonly onNetworkChange: StreamPlatform["onNetworkChange"]
}

export type Client = { readonly api: Api; readonly session: Session }

export function createClient(platform: ClientPlatform): Client {
  const api = createApi({ root: platform.root, fetch: platform.fetch })
  const stream: StreamPlatform = {
    open: fetchEventSource(platform.root, platform.fetch),
    visible: platform.visible,
    onShow: platform.onShow,
    onNetworkChange: platform.onNetworkChange,
  }
  return { api, session: createSession({ api, uploadDevice: { site: platform.root + "/", approval: () => false }, openStream: (handlers) => openStream(handlers, stream) }) }
}
