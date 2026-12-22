import type { Wording } from "@/core/presentation"

export const phoneWording: Wording = {
  welcome: "Add a network and blabbrr connects, signs in and joins its channels. It stays connected while you are away, so you come back to what you missed.",
  back: "Back to Add a network",
  website: "example.org",
  invites: "Copy one of these examples into the invite command field. Replace the words in capitals before sending.",
  announces: () => "Auto treats this channel as announcements.",
}

export const phoneLabels = {
  loading: "Loading the connection form",
  error: "The connection form did not load.",
  browser: "You can also add networks in the browser.",
}
