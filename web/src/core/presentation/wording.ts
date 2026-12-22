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
  invites: "Invite examples from the matching tracker. Replace the placeholders before sending.",
  channels: "Your tracker's IRC page lists its chat channels.",
}

type Catalog = "invites" | "channels"
export type Wording = Omit<typeof trackerWording, Catalog> & Partial<Pick<typeof trackerWording, Catalog>>
