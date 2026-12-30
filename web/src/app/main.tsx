import "./fonts"
import "./styles.css"

import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { StrictMode } from "react"
import { createPortal } from "react-dom"
import { createRoot } from "react-dom/client"

import { createAlerts } from "@/core/alerts"
import { shownAppearance } from "@/core/presentation"
import { createSession } from "@/core/session"
import { browserStreamPlatform, createApi, openStream, siteRoot } from "@/core/transport"
import { followVisibleHeight, ServicesProvider, stored } from "@/ui/kit"
import { TooltipProvider } from "@/ui/primitives"
import { announceUpdate, AppNotices, AppShell } from "@/ui/shell"
import { catalog, createChatFontController, createThemeController, fontLoader, ThemeProvider } from "@/ui/theme"

import { appearanceSource, appearanceStore, followTextSize } from "./appearance"
import { prepareImage } from "./image"
import { browserSignIn, returnedFromProvider } from "./oidc"
import { followInput } from "./activity"
import { browserPushPort, followNotifications, openTarget } from "./push"
import { registerServiceWorker } from "./pwa"
import { engaged, followUpdates } from "./update"

const lastRoom = stored<number | null>("snug.lastRoom", (value) => typeof value === "number" && Number.isInteger(value) && value > 0 ? value : null, null)
const tooltipDelayMs = 350
const tooltipGraceMs = 250

followVisibleHeight(window)

const site = siteRoot(document.baseURI)
const chat = location.origin + site + "/"
const api = createApi({ root: site, site: () => chat })
const remembered = lastRoom.read()
const asked = openTarget(location.search)
const streamPlatform = browserStreamPlatform(site)
const session = createSession({
  appearance: appearanceStore(window),
  shownAppearance: (choices) => shownAppearance(catalog, choices),
  justSignedIn: returnedFromProvider(location.search),
  api, openStream: (handlers) => openStream(handlers, streamPlatform), preferred: asked?.buffer ?? remembered,
  image: prepareImage,
  async prepareUpload(attachment) {
    const file = attachment.file
    if (!(file instanceof Blob)) throw Error("Missing file")
    const header = new Uint8Array(await file.slice(0, 512).arrayBuffer())
    return { ...attachment, type: file.type, header: [...header] }
  },
  uploadDevice: {
    site: chat,
    approval(key, version, save) {
      if (save) localStorage.setItem(key, version)
      return localStorage.getItem(key) === version
    },
  },
})
const source = appearanceSource(session)
const theme = createThemeController({ document, source, systemDark: matchMedia("(prefers-color-scheme: dark)"), catalog })
theme.start()
const chatFont = createChatFontController({ document, source, load: fontLoader(document) })
chatFont.start()
followTextSize(document.documentElement, session)
const looks = { controller: theme, chatFont }
const signIn = await browserSignIn(session)
if (signIn) {
  followNotifications(session, asked)
  followInput(session)
}
const alerts = createAlerts({ api, port: browserPushPort() })
let previous = remembered
let live = false
session.subscribe(() => {
  const { active, auth, link } = session.getState()
  const connected = auth === "open" && link === "live"
  if (connected && !live) void alerts.refresh()
  live = connected
  if (active !== null && active !== previous) {
    previous = active
    lastRoom.write(active)
  }
})

const queries = new QueryClient({ defaultOptions: { queries: { refetchOnWindowFocus: false } } })
const root = document.getElementById("root")
if (root === null) {
  throw new Error("index.html has no #root element")
}

if (signIn === null) {
  window.close()
} else {
  createRoot(root).render(
    <StrictMode>
      <QueryClientProvider client={queries}>
        <ServicesProvider services={{ session, lookups: api, alerts, signIn }}>
          <ThemeProvider controllers={looks}>
            <TooltipProvider delayDuration={tooltipDelayMs} skipDelayDuration={tooltipGraceMs}>
              <AppShell />
              {createPortal(<AppNotices />, document.body)}
            </TooltipProvider>
          </ThemeProvider>
        </ServicesProvider>
      </QueryClientProvider>
    </StrictMode>,
  )
  session.guard(() => engaged(document))
  followUpdates(registerServiceWorker, {
    unsaved: session.unsaved,
    reload: () => location.reload(),
    announce: announceUpdate,
  })
}
