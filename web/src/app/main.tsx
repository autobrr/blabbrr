import "./fonts"
import "./styles.css"

import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { StrictMode } from "react"
import { createRoot } from "react-dom/client"

import { createAlerts } from "@/core/alerts"
import { createSession } from "@/core/session"
import { browserStreamPlatform, createApi, openStream, siteRoot } from "@/core/transport"
import { followVisibleHeight, ServicesProvider } from "@/ui/kit"
import { Toaster, TooltipProvider } from "@/ui/primitives"
import { AppShell } from "@/ui/shell"
import { catalog, createThemeController, ThemeProvider } from "@/ui/theme"

import { browserPushPort, followNotifications, openTarget } from "./push"
import { registerServiceWorker } from "./pwa"

const lastRoomKey = "snug.lastRoom"
const tooltipDelayMs = 350
const tooltipGraceMs = 250

const theme = createThemeController({
  document,
  storage: { getItem: (key) => localStorage.getItem(key), setItem: (key, value) => localStorage.setItem(key, value) },
  systemDark: matchMedia("(prefers-color-scheme: dark)"),
  catalog,
})
theme.start()
followVisibleHeight(window)

const site = siteRoot(document.baseURI)
const api = createApi({ root: site })
const remembered = Number(localStorage.getItem(lastRoomKey))
const asked = openTarget(location.search)
const streamPlatform = browserStreamPlatform(site)
const session = createSession({ api, openStream: (handlers) => openStream(handlers, streamPlatform), preferred: asked?.buffer ?? (Number.isInteger(remembered) && remembered > 0 ? remembered : null) })
followNotifications(session, asked)
const alerts = createAlerts({ api, port: browserPushPort() })
let stored = remembered
session.subscribe(() => {
  const active = session.getState().active
  if (active !== null && active !== stored) {
    stored = active
    localStorage.setItem(lastRoomKey, String(active))
  }
})

const queries = new QueryClient({ defaultOptions: { queries: { refetchOnWindowFocus: false } } })
const root = document.getElementById("root")
if (root === null) {
  throw new Error("index.html has no #root element")
}

createRoot(root).render(
  <StrictMode>
    <QueryClientProvider client={queries}>
      <ServicesProvider services={{ session, lookups: api, alerts }}>
        <ThemeProvider controller={theme}>
          <TooltipProvider delayDuration={tooltipDelayMs} skipDelayDuration={tooltipGraceMs}>
            <AppShell />
            <Toaster position="top-center" />
          </TooltipProvider>
        </ThemeProvider>
      </ServicesProvider>
    </QueryClientProvider>
  </StrictMode>,
)
registerServiceWorker()
void alerts.refresh()
