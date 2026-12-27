import type { Session } from "@/core/session"

function signInChannel(tab: string) {
  return new BroadcastChannel(`blabbrr:${new URL(".", document.baseURI).pathname}:oidc:${tab}`)
}

async function returnedToTab(tab: string, result: string) {
  const channel = signInChannel(tab)
  const received = await new Promise<boolean>((resolve) => {
    const timer = setTimeout(() => resolve(false), 1500)
    channel.onmessage = (event) => {
      if (event.data !== "received") return
      clearTimeout(timer)
      resolve(true)
    }
    channel.postMessage(result)
  })
  channel.close()
  return received
}

function resumeInTab(start: URL, session: Session, fail: () => void) {
  const tab = window.open()
  if (!tab) return "blocked" as const
  tab.opener = null
  const id = crypto.randomUUID()
  const channel = signInChannel(id)
  const stop = () => {
    clearTimeout(timeout)
    channel.close()
    tab.close()
  }
  const timeout = setTimeout(() => {
    stop()
    fail()
  }, 5 * 60_000)
  channel.onmessage = (event) => {
    channel.postMessage("received")
    stop()
    if (event.data === "complete") session.start(true)
    else {
      fail()
      void session.retryProvider()
    }
  }
  start.searchParams.set("tab", id)
  tab.location.replace(start)
  return { cancel: stop }
}

export function returnedFromProvider(search: string) {
  return new URLSearchParams(search).get("signin") === "complete"
}

export async function browserSignIn(session: Session) {
  const url = new URL(location.href)
  const result = url.searchParams.get("signin")
  const returned = result === "complete" || result === "failed"
  const tab = url.searchParams.get("tab")
  if (returned && tab && await returnedToTab(tab, result)) return null
  const state: unknown = history.state
  const saved = state && typeof state === "object" && "rememberForRetry" in state && typeof state.rememberForRetry === "boolean"
    ? state.rememberForRetry : undefined
  let automatic = !returned && saved === undefined
  const signIn = {
    failed: returned,
    remember: returned ? url.searchParams.get("remember") !== "false" : saved ?? true,
    start(remember: boolean, fail: () => void) {
      signIn.remember = remember
      const start = new URL("api/auth/oidc/start", document.baseURI)
      start.searchParams.set("remember", String(remember))
      const { notification, username } = session.getState()
      if (notification) {
        start.searchParams.set("buffer", String(notification.buffer))
        start.searchParams.set("message", String(notification.message))
      }
      history.replaceState({ rememberForRetry: remember }, "")
      if (username !== null) return resumeInTab(start, session, fail)
      location.assign(start)
      return null
    },
  }
  if (returned) {
    url.searchParams.delete("signin")
    url.searchParams.delete("tab")
    url.searchParams.delete("remember")
    history.replaceState({ rememberForRetry: signIn.remember }, "", url)
  }
  let previous = session.getState().auth
  session.subscribe(() => {
    const { auth, access } = session.getState()
    if (auth === previous) return
    previous = auth
    if (auth === "checking") return
    const redirect = automatic && auth === "locked" && access.autoRedirect && access.oidcAvailable &&
      (access.mode === "both" || access.mode === "oidc")
    automatic = false
    if (auth === "open") {
      signIn.failed = false
      if (history.state) history.replaceState(null, "")
    } else if (redirect) {
      signIn.start(false, () => undefined)
    } else if (auth === "locked") {
      history.replaceState({ rememberForRetry: signIn.remember }, "")
    }
  })
  return signIn
}
