import { readFileSync, writeFileSync } from "node:fs"
import path from "node:path"
import { pathToFileURL } from "node:url"
import ts from "typescript"

const web = path.resolve(import.meta.dirname, "../..")
const saved = path.join(web, "src/core/transport/baseline.json")
const sentOfDestination = "upload.3.destination.version"
const staysHere = (use) => /^upload\.3(\.|$)/.test(use) && !use.startsWith(sentOfDestination) && !sentOfDestination.startsWith(use)

export function inventory(entry = path.join(web, "src/core/transport/http.ts"), files) {
  const config = ts.parseJsonConfigFileContent(ts.readConfigFile(path.join(web, "tsconfig.json"), ts.sys.readFile).config, ts.sys, web)
  const options = { ...config.options, types: [] }
  const host = ts.createCompilerHost(options)
  if (files) {
    const { getSourceFile } = host
    host.getSourceFile = (name, language) => files[name] === undefined ? getSourceFile(name, language) : ts.createSourceFile(name, files[name], language)
  }
  const program = ts.createProgram([entry], options, host)
  const checker = program.getTypeChecker()
  const source = program.getSourceFile(entry)
  const api = checker.getExportsOfModule(checker.getSymbolAtLocation(source)).find((symbol) => symbol.name === "Api")
  const uses = new Set()

  const walk = (type, use, within) => {
    if (type.flags & (ts.TypeFlags.Undefined | ts.TypeFlags.Null | ts.TypeFlags.Void)) return
    if (type.isUnion()) {
      for (const member of type.types) walk(member, use, within)
      return
    }
    if (staysHere(use) || type.getCallSignatures().length || type.symbol?.name === "AbortSignal") return
    uses.add(use)
    if (type.flags & ts.TypeFlags.BooleanLiteral) {
      uses.add(`${use}=${checker.typeToString(type)}`)
      return
    }
    if (type.isLiteral()) {
      uses.add(`${use}=${type.value}`)
      return
    }
    if (within.includes(type)) return
    const deeper = [...within, type]
    const entries = type.getNumberIndexType() ?? type.getStringIndexType()
    if (entries && !(type.flags & ts.TypeFlags.StringLike)) {
      walk(entries, `${use}.*`, deeper)
      return
    }
    if (!(type.flags & (ts.TypeFlags.Object | ts.TypeFlags.Intersection)) || checker.getBaseConstraintOfType(type)?.flags & ts.TypeFlags.Primitive) return
    for (const property of checker.getPropertiesOfType(type)) {
      if (property.declarations?.every((declaration) => program.isSourceFileDefaultLibrary(declaration.getSourceFile()))) continue
      walk(checker.getTypeOfSymbol(property), `${use}.${property.name}`, deeper)
    }
  }

  for (const method of checker.getPropertiesOfType(checker.getDeclaredTypeOfSymbol(api))) {
    const [signature] = checker.getTypeOfSymbol(method).getCallSignatures()
    if (checker.getReturnTypeOfSignature(signature).symbol?.name !== "Promise") continue
    uses.add(method.name)
    signature.getParameters().forEach((parameter, index) => walk(checker.getTypeOfSymbol(parameter), `${method.name}.${index}`, []))
  }
  return [...uses].sort()
}

const covers = (need, use) => use === need || [".", "="].some((next) => use.startsWith(need + next))

export function compareBaseline(uses, baseline, needs) {
  const named = Object.entries(needs).flatMap(([feature, calls]) => calls.map((use) => ({ feature, use })))
  const free = uses.filter((use) => !named.some((need) => covers(need.use, use)))
  return {
    unnamed: free.filter((use) => !baseline.includes(use)),
    unused: baseline.filter((use) => !free.includes(use)),
    unknown: named.filter((need) => !uses.some((use) => covers(need.use, use))).map(({ feature, use }) => `${feature}: ${use}`),
  }
}

export const readBaseline = () => JSON.parse(readFileSync(saved, "utf8"))

if (import.meta.url === pathToFileURL(process.argv[1] ?? "").href) {
  if (process.argv[2] !== "--write") throw new Error("Usage: node scripts/lint/baseline.mjs --write")
  const { featureNeeds } = await import("../../src/core/transport/features.ts")
  const named = Object.values(featureNeeds).flat()
  writeFileSync(saved, JSON.stringify(inventory().filter((use) => !named.some((need) => covers(need, use))), null, 2) + "\n")
}
