import { readFile, writeFile } from "node:fs/promises"
import { resolve } from "node:path"
import postcss from "postcss"
import { embedFonts } from "./rune-fonts.mjs"
import { bundleRune } from "./rune-bundle.mjs"
import { fontNames, renderedPalettes } from "./themes/compile.mjs"
import { createElement } from "react"
import { renderToStaticMarkup } from "react-dom/server"
import { Monitor, Moon, Sun, Check, CircleCheck, Clock, OctagonX, RefreshCw, TriangleAlert, Eye, EyeOff, Hash, Globe, Bell, MessagesSquare, PanelsTopLeft, Server, UserRound, AtSign, BellOff, ArrowLeft, ArrowUp, ArrowDown, ChevronDown, ChevronUp, ChevronLeft, ChevronRight, Copy, CornerDownRight, Menu, Palette, PanelLeftClose, PanelLeftOpen, Paperclip, Smile, Plus, Reply, Search, SendHorizontal, Settings, Ellipsis, Play, Pause, GripVertical, Users, X } from "lucide-react"

const bundle = await bundleRune()
await writeFile(process.argv[2], bundle.output[0].code)
const phone = await bundleRune("src/native/phoneClient.ts")
await writeFile(resolve(process.argv[2], "../phone.js"), phone.output[0].code)
const media = await bundleRune("src/core/media/container.ts")
await writeFile(resolve(process.argv[2], "../media.js"), media.output[0].code)

const { dateFormats } = await import("../src/core/presentation/day.ts")
const styles = Object.keys(dateFormats).map((name) => name[0].toUpperCase() + name.slice(1))
await writeFile(resolve(process.argv[2], "../dates.rs"),
  '#[derive(serde::Deserialize,Clone,Copy,Debug,PartialEq,Eq,Hash)] #[serde(rename_all="lowercase")] pub enum DateFormat {' + styles.join(",") + "}\n" +
  "#[cfg(test)] const DATE_FORMATS: &[DateFormat] = &[" + styles.map((name) => "DateFormat::" + name).join(",") + "];")

const { minimumServerVersion } = JSON.parse(await readFile("../internal/compat/compat.json", "utf8"))
if (!/^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/.test(minimumServerVersion)) throw new Error("Set minimumServerVersion in internal/compat/compat.json to a release such as 1.2.0")
await writeFile(resolve(process.argv[2], "../compat.rs"), "pub const MINIMUM_SERVER_VERSION:&str=" + JSON.stringify(minimumServerVersion) + ";")

const { calls } = await import("../src/native/calls.ts")
const { quoteModes } = await import("../src/protocol/wire.ts")
const variants = []
const arms = []
const bindings = []
for (const [method, [name, ...types]] of Object.entries(calls)) {
  const args = types.map((_, i) => "arg" + i)
  const tuple = (parts) => parts.length ? "(" + parts.join(",") + ")" : ""
  variants.push(name + tuple(types))
  const variant = name + tuple(args)
  bindings.push("Call::" + variant + " => blabbrr_core::Call::" + variant)
  arms.push("Self::" + name + tuple(args) + ' => ("' + method + '", json!([' + args.join(",") + "]))")
}
await writeFile(resolve(process.argv[2], "../calls.rs"), [
  '#[derive(serde::Deserialize,serde::Serialize,Clone,Copy,Debug,PartialEq,Default)] #[serde(rename_all="lowercase")] pub enum QuoteMode {' +
    quoteModes.map((mode) => (mode === "auto" ? "#[default] " : "") + mode[0].toUpperCase() + mode.slice(1)).join(",") + "}",
  "pub enum Call {" + variants.join(",\n") + "}",
  "impl Call { fn input(self, id:u64) -> Value {",
  "let (method, args) = match self {" + arms.join(",\n") + "};",
  'json!({"op":"call","id":id,"method":method,"args":args})',
  "} }",
].join("\n"))
await writeFile(resolve(process.argv[2], "../desktop.rs"), [
  '#[deny(dead_code, reason="Connect every operation in web/src/native/calls.ts to a native/desktop control")]',
  "enum Call {" + variants.join(",\n") + "}",
  "impl From<Call> for blabbrr_core::Call { fn from(call:Call) -> Self { match call {",
  bindings.join(",\n"),
  "} } }",
].join("\n"))

const { questions, bridgeQuestions } = await import("../src/native/questions.ts")
const bridgeNames = Object.keys(bridgeQuestions)
const variant = (name) => name[0].toUpperCase() + name.slice(1)
await writeFile(resolve(process.argv[2], "../questions.rs"), [
  "pub const QUESTIONS:&[&str]=&" + JSON.stringify(Object.keys(questions)) + ";",
  "#[derive(Clone,Copy,Debug,PartialEq)] pub enum BridgeQuestion {" + bridgeNames.map(variant).join(",") + "}",
  "impl BridgeQuestion {",
  "pub const NAMES:&[&str]=&" + JSON.stringify(bridgeNames) + ";",
  "pub fn named(kind:&str) -> Option<Self> { match kind {",
  ...bridgeNames.map((name) => JSON.stringify(name) + " => Some(Self::" + variant(name) + "),"),
  "_ => None } }",
  "}",
].join("\n"))

const { paletteIcons } = await import("../src/ui/palette/icons.ts")
const paletteNames = Object.keys(paletteIcons).map((key) => key[0].toUpperCase() + key.slice(1))
const { nickIcons, networkIcons, previewIcons, roomIcons, relayIcon, viewerIcons } = await import("../src/ui/kit/commandIcons.ts")
const commandSets = { Nick: nickIcons, Network: networkIcons, Room: roomIcons, Preview: previewIcons, Viewer: viewerIcons }
const commandNames = (icons) => Object.keys(icons).map((key) => key[0].toUpperCase() + key.slice(1))
const { quietTitle, temporaryMuteTitle } = await import("../src/core/presentation/quiet.ts")
const { closePrivateChat } = await import("../src/core/presentation/command.ts")
const { destinations, jumpTitle, jumpPlaceholder, panelKeys, shortcuts, shortcutsTitle } = await import("../src/core/presentation/commands.ts")
await writeFile(resolve(process.argv[2], "../destinations.rs"),
  Object.entries(commandSets).map(([name, icons]) =>
    '#[derive(serde::Deserialize,Clone,Copy,Debug,PartialEq)] #[serde(rename_all="lowercase")] pub enum ' + name + "Command {" + commandNames(icons).join(",") + "}\n",
  ).join("") +
  "#[derive(serde::Deserialize,Clone,Copy,Debug,PartialEq)] pub enum Destination {" + destinations.join(",") + "}\n" +
  '#[derive(serde::Deserialize,Clone,Copy)] #[serde(rename_all="lowercase")] pub enum PaletteGlyph {' + paletteNames.join(",") + "}")

const { catalog } = await import("../src/core/presentation/catalog.gen.ts")
const { backToChat } = await import("../src/core/presentation/panes.ts")
const { marginKeys, panels, layout, sidePanels, groupLabels, messageLabels, toolLabels, peopleLabels, channelLabels, networkLabels, actionLabels, sections, textSizes, textLabels } = await import("../src/core/presentation/layout.ts")
const css = await readFile("src/app/styles.css", "utf8")
const timeline = css.match(/@container timeline \(min-width: ([\d.]+)rem\)/)?.[1]
if (!timeline) throw new Error("Set the timeline container breakpoint in web/src/app/styles.css in rem")
const sizes = textSizes.map((size) => {
  if (size === "default") return 16
  const scale = css.split('html[data-text="' + size + '"] {')[1]?.trim().match(/^font-size: ([\d.]+)%/)?.[1]
  if (!scale) throw new Error("Set the " + size + " text scale in web/src/app/styles.css")
  return 16 * Number(scale) / 100
})
const { appearance, appearanceHeadings, appearanceKeys } = await import("../src/core/presentation/appearance.ts")
const { chatFonts, chatFontLabels } = await import("../src/core/presentation/chatFont.ts")
const { searchTips, searchKeys } = await import("../src/core/presentation/search.ts")
const panelGap = css.match(/--panel-gap: clamp\(([\d.]+)rem, ([\d.]+)dvh, ([\d.]+)rem\)/)
if (!panelGap) throw new Error("Keep --panel-gap in web/src/app/styles.css in clamp(rem, dvh, rem) form")
const frames = Object.entries(panels).map(([key, { width, height, drawer }]) =>
  "pub const " + key.replaceAll("-", "_").toUpperCase() + ":Panel=Panel{width:" + width + ".,height:" + (height ? "Some(" + height + ".)" : "None") + ",drawer:" + drawer + "};")
const sectionNames = sections.map((s) => s.title)
const gutter = css.match(/--gutter: ([\d.]+)rem;/)?.[1]
if (!gutter) throw new Error("Set --gutter in web/src/app/styles.css in rem")
const replyWide = css.match(/@container composer \(min-width: ([\d.]+)rem\)/)?.[1]
if (!replyWide) throw new Error("Set the composer container breakpoint in web/src/app/styles.css in rem")
const gateWidth = css.match(/\.gate-card\s*\{[^}]*inline-size: min\(([\d.]+)rem, 100%\)/)?.[1]
if (!gateWidth) throw new Error("Set the gate card width in web/src/app/styles.css in rem")
const messageStyles = Object.fromEntries(Array.from(css.matchAll(/--msg-([a-z-]+): ([\d.]+)(%|em|rem|px)?;/g), ([, name, value, unit]) =>
  ["msg" + name.replaceAll("-", ""), Number(value) / (unit === "%" ? 100 : 1)]))
const utilities = postcss.parse(await readFile(new URL(import.meta.resolve("tailwindcss/theme.css")), "utf8"))
const variables = new Map()
const stylesheet = postcss.parse(css)
stylesheet.walkDecls(/^--/, ({ parent, prop, value }) => {
  if (parent.selector === ":root" || parent.name === "theme") variables.set(prop, value)
})
const tokens = new Map()
utilities.walkDecls(/^--/, ({ prop, value }) => { tokens.set(prop, value) })
function token(name, unit = "rem") {
  const value = tokens.get("--" + name)
  if (!value || !value.endsWith(unit) || !Number.isFinite(Number(value.replace(unit, "")))) {
    throw new Error("Keep Tailwind's --" + name + " in " + (unit || "unitless values") + " or update the Rune control sizes")
  }
  return Number.parseFloat(value)
}
function radiusInset(size) {
  const value = variables.get("--radius-" + size)
  const match = value?.match(/^calc\(var\(--radius\) ([-+]) ([\d.]+)px\)$/)
  if (!match) throw new Error("Keep --radius-" + size + " relative to --radius or update the Rune corner calculation")
  return Number(match[2]) * (match[1] === "-" ? 1 : -1)
}
function wash(name) {
  const color = variables.get("--" + name)
  const match = color?.match(/ ([\d.]+)%, transparent\)/)
  if (!match) throw new Error("Keep --" + name + " as a color mix with transparent or update the Rune fill")
  return Number(match[1]) / 100
}
const contrastThreshold = Number(variables.get("--contrast-threshold"))
if (!(contrastThreshold > 0 && contrastThreshold < 1)) throw new Error("Set --contrast-threshold between zero and one")
const landed = stylesheet.nodes.find(node => node.type === "atrule" && node.name === "keyframes" && node.params === "landed")
const hold = landed?.first?.selectors
if (hold?.length !== 2 || hold[0] !== "0%" || !/^\d+(?:\.\d+)?%$/.test(hold[1])) throw new Error("Keep the initial hold in the landed animation")
const controls = {
  flashHold: Number.parseFloat(hold[1]) / 100,
  contrastThreshold,
  spacing: token("spacing"), textXs: token("text-xs"), textSm: token("text-sm"), medium: token("font-weight-medium", ""),
  radiusSmInset: radiusInset("sm"), radiusMdInset: radiusInset("md"), radiusXlOutset: -radiusInset("xl"),
  radius2xlOutset: -radiusInset("2xl"),
  replyWash: wash("reply-wash"), pressAlpha: wash("press"), hoverAlpha: wash("hover"), washAlpha: wash("primary-wash"),
  settingsCurrent: wash("settings-current"), settingsCurrentHover: wash("settings-current-hover"),
}
const constants = Object.entries({ ...layout, ...controls, ...messageStyles, gateWidth: Number(gateWidth), replyWide: Number(replyWide), gutter: Number(gutter), transcript: Number(timeline) })
  .map(([name, rem]) => "pub const " + name.toUpperCase() + ":f32=" + rem + "f32;")
const placements = new Set()
const panelInputs = { wide: "width_rem >= WIDE", roomy: "width_rem >= ROOMY", channels: "channels", people: "people", hasMembers: "has_members" }
const inputs = Object.keys(panelInputs)
const sideCases = Array.from({ length: 2 ** inputs.length }, (_, mask) => {
  const flags = Object.fromEntries(inputs.map((name, i) => [name, Boolean(mask & (1 << i))]))
  const { channels, people, docking } = sidePanels(flags)
  placements.add(channels)
  placements.add(people)
  const toggles = docking === null ? "None" : `Some((${docking.channels},${docking.people === null ? "None" : "Some(" + docking.people + ")"}))`
  return `(${Object.values(flags).join(",")}) => SidePanels {channels: Placement::${channels}, people: Placement::${people}, docking: ${toggles}},`
})
const nativeFonts = await embedFonts(process.argv[2])
await writeFile(resolve(process.argv[2], "../layout.rs"), [
  ...constants,
  "#[derive(Clone, Copy, Debug, PartialEq, Eq)] pub enum Placement {" + [...placements].join(",") + "}",
  "#[derive(Clone, Copy)] pub struct SidePanels {pub channels: Placement, pub people: Placement, pub docking: Option<(bool, Option<bool>)>}",
  "pub fn side_panels(width_rem:f32, channels:bool, people:bool, has_members:bool) -> SidePanels {",
  "match (" + Object.values(panelInputs).join(",") + ") {",
  ...sideCases,
  "}}",
  ...Object.entries(panelKeys).map(([panel, key]) => "pub const " + panel.toUpperCase() + "_KEY:char='" + key + "';"),
  "pub const BACK_TO_CHAT:&str=" + JSON.stringify(backToChat) + ";",
  ...Object.entries(groupLabels).map(([key, text]) => "pub const GROUP_" + key.toUpperCase() + ":&str=" + JSON.stringify(text) + ";"),
  ...Object.entries(messageLabels).map(([key, text]) => "pub const MESSAGE_" + key.toUpperCase() + ":&str=" + JSON.stringify(text) + ";"),
  ...Object.entries({ TOOL: toolLabels, PEOPLE: peopleLabels, CHANNEL: channelLabels, NETWORK: networkLabels, ACTION: actionLabels }).flatMap(([group, labels]) =>
    Object.entries(labels).map(([key, text]) => "pub const " + group + "_" + key.toUpperCase() + ":&str=" + JSON.stringify(text) + ";")),
  "pub const QUIET_TITLE:&str=" + JSON.stringify(quietTitle) + ";",
  "pub const TEMPORARY_MUTE:&str=" + JSON.stringify(temporaryMuteTitle) + ";",
  "pub const CLOSE_CHAT:&str=" + JSON.stringify(closePrivateChat) + ";",
  "pub const SHORTCUTS_TITLE:&str=" + JSON.stringify(shortcutsTitle) + ";",
  "pub const SHORTCUT_ROWS:&[(&str,&str,bool)]=if cfg!(target_os=\"macos\"){" + [true, false].map((apple) => "&[" + shortcuts(apple).map(([label, key, modifier]) => "(" + JSON.stringify(label) + "," + JSON.stringify(key) + "," + String(modifier) + ")").join(",") + "]").join("}else{") + "};",
  "pub const JUMP_TITLE:&str=" + JSON.stringify(jumpTitle) + ";",
  "pub const JUMP_PLACEHOLDER:&str=" + JSON.stringify(jumpPlaceholder) + ";",
  "pub const PANEL_GAP:[f32;3]=[" + panelGap.slice(1).map((n) => n + "f32").join(",") + "];",
  "pub struct Panel {pub width:f32, pub height:Option<f32>, pub drawer:bool}",
  ...frames,
  ...Object.entries(appearance).map(([key, text]) => "pub const THEME_" + key.toUpperCase() + ":&str=" + JSON.stringify(text) + ";"),
  ...Object.entries(appearanceHeadings).map(([key, text]) => "pub const HEADING_" + key.toUpperCase() + ":&str=" + JSON.stringify(text) + ";"),
  ...Object.entries(chatFontLabels).map(([key, text]) => "pub const FONT_" + key.toUpperCase() + ":&str=" + JSON.stringify(text) + ";"),
  "pub const CHAT_FONTS:&[(&str,Option<&str>)]=&[" + chatFonts.map(({ id, family }) => "(" + JSON.stringify(id) + "," + (family === null ? "None" : "Some(" + JSON.stringify(nativeFonts(fontNames(family))) + ")") + ")").join(",") + "];",
  ...[["SEARCH", searchKeys], ["APPEARANCE", appearanceKeys], ["MARGIN", marginKeys]].map(([name, hints]) =>
    "pub const " + name + "_KEYS:&[(&[&str],&str)]=&[" + hints.map(({ keys, meaning }) => "(&" + JSON.stringify(keys) + "," + JSON.stringify(meaning) + ")").join(",") + "];"),
  "pub const TIPS:&[(&str,&str)]=&[" + searchTips.map((tip) => "(" + JSON.stringify(tip.example) + "," + JSON.stringify(tip.meaning) + ")").join(",") + "];",
  "pub const DEFAULT_SIZE:u64=" + textSizes.indexOf("default") + ";",
  "pub const SIZES:&[f32]=&[" + sizes.map((n) => n + "f32").join(",") + "];",
  "pub const SIZE_IDS:&[&str]=&" + JSON.stringify(textSizes) + ";",
  "pub const TEXT_LABELS:&[&str]=&" + JSON.stringify(textSizes.map((key) => textLabels[key])) + ";",
  "#[derive(serde::Serialize,serde::Deserialize,Debug,Clone,Copy,PartialEq)] #[serde(rename_all=\"lowercase\")] pub enum Section {" + sectionNames.join(",") + "}",
].join("\n"))
const themes = await Promise.all(catalog.themes.map(async (theme) => {
  const file = theme.href ? "public/" + theme.href : "src/app/default-theme.css"
  const colors = renderedPalettes(theme, file, await readFile(file, "utf8"), variables, nativeFonts)
  return { ...theme, colors }
}))
await writeFile(resolve(process.argv[2], "../themes.json"), JSON.stringify(themes))

const { memberIcons } = await import("../src/ui/members/icons.ts")
const icons = {
  RELAY_ON: relayIcon(true), RELAY_OFF: relayIcon(false),
  SUCCESS: CircleCheck, ERROR: OctagonX, WAITING: Clock, ACTIVE: RefreshCw, WARNING: TriangleAlert,
  SYSTEM: Monitor, LIGHT: Sun, DARK: Moon, CHECK: Check, EYE: Eye, EYE_OFF: EyeOff,
  ...Object.fromEntries(Object.entries(commandSets).flatMap(([group, set]) =>
    Object.entries(set).map(([name, icon]) => [group.toUpperCase() + "_" + name.toUpperCase(), icon]),
  )),
  ...Object.fromEntries(Object.entries(memberIcons).map(([name, icon]) => ["MEMBER_" + name.toUpperCase(), icon])),
  ...Object.fromEntries(Object.entries(paletteIcons).map(([name, icon]) => ["JUMP_" + name.toUpperCase(), icon])),
  MESSAGES: MessagesSquare, PANELS: PanelsTopLeft, BELL: Bell, SERVER: Server, USER: UserRound,
  HASH: Hash, GLOBE: Globe, FIND: Search, AT: AtSign, ARROW: CornerDownRight, PANEL: PanelLeftClose, OPEN: PanelLeftOpen, MENU: Menu,
  CLOSE: X, PLUS: Plus, BACK: ArrowLeft, ARROW_UP: ArrowUp, ARROW_DOWN: ArrowDown, DOWN: ChevronDown, UP: ChevronUp, LEFT: ChevronLeft, RIGHT: ChevronRight, PEOPLE: Users, MUTE: BellOff,
  OPTIONS: Ellipsis, PLAY: Play, PAUSE: Pause, GRIP: GripVertical, SEND: SendHorizontal, ATTACH: Paperclip, EMOJI: Smile, GEAR: Settings, PALETTE: Palette, REPLY: Reply, COPY: Copy,
}
const glyphs = Object.entries(icons).map(([name, Icon]) => {
  const svg = renderToStaticMarkup(createElement(Icon))
  const body = svg.replace(/^<svg [^>]*?fill=/, "<g fill=").replace(/<\/svg>$/, "</g>")
  if (!body.startsWith("<g ")) throw new Error("Update the Lucide icon conversion in web/scripts/rune.mjs for " + name)
  return 'pub static ' + name + ':Icon=Icon{name:"' + name + '",view:24.,body:r#"' + body + '"#};'
})
glyphs.push("pub fn palette_icon(glyph: blabbrr_core::PaletteGlyph) -> &'static Icon { match glyph {",
  ...paletteNames.map((name) => "blabbrr_core::PaletteGlyph::" + name + " => &JUMP_" + name.toUpperCase() + ","),
  "} }")
for (const [group, set] of Object.entries(commandSets)) {
  const type = "blabbrr_core::" + group + "Command"
  glyphs.push("pub fn " + group.toLowerCase() + "_icon(command: " + type + ") -> &'static Icon { match command {",
    ...commandNames(set).map((name) => type + "::" + name + " => &" + group.toUpperCase() + "_" + name.toUpperCase() + ","),
    "} }")
}
glyphs.push("pub fn member_icon(kind: &str) -> &'static Icon { match kind {",
  ...Object.keys(memberIcons).map((name) => '"' + name + '" => &MEMBER_' + name.toUpperCase() + ","),
  '_ => &OPTIONS, } }')
await writeFile(resolve(process.argv[2], "../icons.rs"), glyphs.join("\n"))
