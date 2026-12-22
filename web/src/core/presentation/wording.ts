export const trackerWording = {
  welcome: "Pick your tracker and blabbrr connects, signs in and joins its channels. It stays connected while you are away, so you come back to what you missed.",
  back: "Back to the tracker list",
  add: "add a network tracker",
  website: (guess: string) => ({
    placeholder: guess || "tracker.example",
    hint: guess
      ? `Its icon shows beside the network’s name. Leave it empty to use ${guess}.`
      : "Its icon shows beside the network’s name. blabbrr could not tell the site from the server, so add it here.",
  }),
  announces: (source: string) => `Auto detects announcements using ${source}.`,
}

export type Wording = typeof trackerWording
