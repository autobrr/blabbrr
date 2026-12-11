import type { StreamPlatform } from "./stream"

export function siteRoot(documentUrl: string): string {
  return new URL(".", documentUrl).pathname.replace(/\/$/, "")
}

export function browserStreamPlatform(root = ""): StreamPlatform {
  return {
    open: (path) => new EventSource(`${root}${path}`, { withCredentials: true }),
    visible: () => document.visibilityState === "visible",
    onShow(listener) {
      document.addEventListener("visibilitychange", listener)
      return () => document.removeEventListener("visibilitychange", listener)
    },
    onNetworkChange(listener) {
      window.addEventListener("online", listener)
      window.addEventListener("offline", listener)
      return () => {
        window.removeEventListener("online", listener)
        window.removeEventListener("offline", listener)
      }
    },
  }
}
