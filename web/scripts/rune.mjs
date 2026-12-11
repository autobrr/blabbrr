import { readFile, writeFile } from "node:fs/promises"
import { resolve } from "node:path"
import { build } from "vite"

const [bundle] = await build({
  configFile: false,
  logLevel: "error",
  resolve: { alias: { "@": resolve("src") } },
  build: {
    lib: { entry: resolve("src/native/rune.ts"), name: "Blabbrr", formats: ["iife"] },
    target: "esnext",
    write: false,
  },
})
await writeFile(process.argv[2], bundle.output[0].code)

const { calls } = await import("../src/native/calls.ts")
const variants = []
const arms = []
for (const [method, [name, ...types]] of Object.entries(calls)) {
  const args = types.map((_, i) => "arg" + i)
  const tuple = (parts) => parts.length ? "(" + parts.join(",") + ")" : ""
  variants.push(name + tuple(types))
  arms.push("Self::" + name + tuple(args) + ' => ("' + method + '", json!([' + args.join(",") + "]))")
}
await writeFile(resolve(process.argv[2], "../calls.rs"), [
  "pub enum Call {" + variants.join(",\n") + "}",
  "impl Call { fn input(self, id:u64) -> Value {",
  "let (method, args) = match self {" + arms.join(",\n") + "};",
  'json!({"op":"call","id":id,"method":method,"args":args})',
  "} }",
].join("\n"))

const { destinations } = await import("../src/core/presentation/commands.ts")
await writeFile(resolve(process.argv[2], "../destinations.rs"),
  "#[derive(serde::Deserialize,Clone,Copy,Debug,PartialEq)] pub enum Destination {" + destinations.join(",") + "}")

const { catalog } = await import("../src/ui/theme/catalog.gen.ts")
const { layout, sections, textSizes, textLabels } = await import("../src/core/presentation/layout.ts")
const css = await readFile("src/app/styles.css", "utf8")
const timeline = css.match(/@container timeline \(min-width: ([\d.]+)rem\)/)?.[1]
if (!timeline) throw new Error("Set the timeline container breakpoint in web/src/app/styles.css in rem")
const sizes = textSizes.map((size) => {
  if (size === "default") return 16
  const scale = css.split('html[data-text="' + size + '"] {')[1]?.trim().match(/^font-size: ([\d.]+)%/)?.[1]
  if (!scale) throw new Error("Set the " + size + " text scale in web/src/app/styles.css")
  return 16 * Number(scale) / 100
})
const sectionNames = sections.map((s) => s.title)
const gutter = css.match(/--gutter: ([\d.]+)rem;/)?.[1]
if (!gutter) throw new Error("Set --gutter in web/src/app/styles.css in rem")
const constants = Object.entries({ ...layout, gutter: Number(gutter), transcript: Number(timeline) })
  .map(([name, rem]) => "pub const " + name.toUpperCase() + ":f32=" + rem + "f32;")
await writeFile(resolve(process.argv[2], "../layout.rs"), [
  ...constants,
  "pub const SIZES:&[f32]=&[" + sizes.map((n) => n + "f32").join(",") + "];",
  "pub const TEXT_LABELS:&[&str]=&" + JSON.stringify(textSizes.map((key) => textLabels[key])) + ";",
  "#[derive(Debug,Clone,Copy,PartialEq)] pub enum Section {" + sectionNames.join(",") + "}",
  "pub const SECTIONS:&[(Section,&str)]=&[" + sectionNames.map((s) => '(Section::' + s + ',"' + s + '")').join(",") + "];",
].join("\n"))
await writeFile(resolve(process.argv[2], "../themes.json"), JSON.stringify(catalog.themes))
