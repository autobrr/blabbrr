import type { Wording } from "@/core/presentation"
import type { Api } from "@/core/transport"
import type { StorageReport } from "@/protocol"

export const phoneWording: Wording = {
  welcome: "Add a network and blabbrr connects, signs in and joins its channels. It stays connected while you are away, so you come back to what you missed.",
  back: "Back to Add a network",
  add: "add a network",
  website: () => ({
    placeholder: "example.org",
    hint: "Its icon shows beside the network’s name. If you leave it empty, blabbrr looks for the site using the server address.",
  }),
  announces: () => "Auto treats this channel as announcements.",
}

export const phoneLabels = {
  loading: "Loading the connection form",
  error: "The connection form did not load.",
  browser: "You can also add networks in the browser.",
}

const unnamed = (report: StorageReport): StorageReport => ({
  ...report, rooms: report.rooms.map((room) => ({ ...room, detectedBy: room.detectedBy && "announcements" })),
})

export function withoutCatalog(api: Api): Api {
  return {
    ...api,
    support: (listed) => ({ ...api.support(listed), "mention-controls": false }),
    networkSettings: async (...args) => ({ ...await api.networkSettings(...args), guessedWebsite: "" }),
    reviewSoju: async (...args) => ({ ...await api.reviewSoju(...args), templates: [] }),
    planMove: async (...args) => ({ ...await api.planMove(...args), templates: [] }),
    previewSoju: async (...args) => (await api.previewSoju(...args)).map((offer) => ({ ...offer, templates: [] })),
    storage: async () => unnamed(await api.storage()),
    confirmRetention: async (...args) => unnamed(await api.confirmRetention(...args)),
    saveLogging: async (...args) => unnamed(await api.saveLogging(...args)),
    setChannelType: async (...args) => unnamed(await api.setChannelType(...args)),
  }
}
