import { writeFile } from "node:fs/promises"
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
