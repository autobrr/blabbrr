export const trackerWording = {
  welcome: "Pick your tracker and blabbrr connects, signs in and joins its channels. It stays connected while you are away, so you come back to what you missed.",
  back: "Back to the tracker list",
  website: "tracker.example",
  invites: "Invite examples from the matching tracker. Replace the placeholders before sending.",
  announces: (source: string) => `Auto detects announcements using ${source}.`,
}

export type Wording = typeof trackerWording
