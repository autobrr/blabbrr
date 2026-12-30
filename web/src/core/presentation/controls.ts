import type { Preferences, PreferencesChange } from "@/protocol"

export const imageFormats = { webp: "WebP", jpeg: "JPEG", png: "PNG" }

type Setting = Exclude<keyof PreferencesChange, "neverPreview" | "doNotDisturbUntil">
type Control<K extends Setting> = {
  section: "chat" | "interface" | "notifications" | "uploads"
  title: string
  hint: string
  choices: Record<`${Preferences[K]}`, string>
}

const definitions = {
  statusMessages: {
    section: "chat", title: "Joins and leaves",
    hint: "People joining, leaving and quitting, nick changes and mode changes. Kicks and topic changes always show. This applies on all your devices.",
    choices: { grouped: "Group them", each: "Show each", hidden: "Hide", margin: "Margin" },
  },
  linkPreviews: {
    section: "chat", title: "Link previews",
    hint: "With previews on, the blabbrr server opens each link to show its title and picture. It never opens your networks’ own sites or links with a passkey, and announce channels stay plain.",
    choices: { false: "Plain links", true: "Show previews" },
  },
  gifPlayback: {
    section: "chat", title: "GIFs",
    hint: "This applies to all your devices. On devices with Reduce Motion, GIFs stay still until you hover or press play.",
    choices: { automatic: "Play automatically", "hover-or-tap": "Play on hover or tap" },
  },
  emoticons: {
    section: "chat", title: "Emoticons",
    hint: "Turn text faces like :D into emoji as you type. Shortcodes like :smile: work either way.",
    choices: { true: "Use emoji", false: "Keep text" },
  },
  emojiTone: {
    section: "chat", title: "Skin tone",
    hint: "Use this tone for emoji that support it on all your devices.",
    choices: { 0: "👍", 1: "👍🏻", 2: "👍🏼", 3: "👍🏽", 4: "👍🏾", 5: "👍🏿" },
  },
  gatherMuted: {
    section: "interface", title: "Muted networks",
    hint: "Gathered, they wait folded away in a Muted group at the end of the list, so the networks you follow get the room. This applies on all your devices.",
    choices: { true: "Gathered at the end", false: "Left in their place" },
  },
  networkClick: {
    section: "interface", title: "Clicking a network’s name",
    hint: "The other choice stays in the network’s menu, one right-click away. This applies on all your devices.",
    choices: { messages: "Opens server messages", fold: "Collapses its channels" },
  },
  networkIcons: {
    section: "interface", title: "Network icons",
    hint: "blabbrr gets each network’s icon from its website about once a month. With names only, blabbrr never visits those websites. This applies on all your devices.",
    choices: { true: "Website icons", false: "Names only" },
  },
  unreadBadges: {
    section: "interface", title: "Unread badges",
    hint: "Unread conversations stay highlighted either way. This applies on all your devices.",
    choices: { all: "All unread", mentions: "Mentions only" },
  },
  alertTiming: {
    section: "notifications", title: "Send alerts to other devices",
    hint: "While you’re using one device, the others wait up to 5 minutes. Reading the message cancels their alert. This applies on all your devices.",
    choices: { away: "When I’m away", always: "Right away" },
  },
  imageMode: {
    section: "uploads", title: "Default image mode",
    hint: "This mode applies to pastes and drops on all devices. Original resolution saves a full-size lossless PNG.",
    choices: { optimized: "Optimized", resolution: "Original resolution" },
  },
  imageFormat: {
    section: "uploads", title: "Optimized format",
    hint: "WebP and JPEG produce smaller files. PNG is lossless and keeps transparency.",
    choices: imageFormats,
  },
  imageQuality: {
    section: "uploads", title: "Quality",
    hint: "Higher numbers keep more detail in larger WebP and JPEG files.",
    choices: { 70: "70", 85: "85", 95: "95" },
  },
  imageEdge: {
    section: "uploads", title: "Longest edge",
    hint: "Maximum width or height for optimized images. Smaller images keep their original size.",
    choices: { 1024: "1024 px", 2048: "2048 px", 4096: "4096 px" },
  },
} satisfies { [K in Setting]: Control<K> }

function isSetting(key: string): key is Setting {
  return Object.hasOwn(definitions, key)
}

const controls = Object.keys(definitions).filter(isSetting).map((key) => {
  const { section, title, hint, choices } = definitions[key]
  const options = Object.entries(choices).map(([id, label]) => {
    const value = /^\d+$/.test(id) ? Number(id) : id === "true" ? true : id === "false" ? false : id
    const change: PreferencesChange = { [key]: value }
    return { id, label, change }
  })
  return { key, section, title, hint, choices: options }
})

export function controlsFor(prefs: Preferences, support: { readonly margin: boolean; readonly activity: boolean }) {
  return controls.filter(({ key }) => (key !== "imageQuality" || prefs.imageFormat !== "png") && (key !== "alertTiming" || support.activity)).map((control) => ({
    ...control,
    choices: control.choices.filter(({ change }) => support.margin || change.statusMessages !== "margin"),
    selected: String(prefs[control.key]),
  }))
}
