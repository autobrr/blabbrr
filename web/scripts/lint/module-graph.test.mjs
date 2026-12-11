import path from "node:path"

import { Linter } from "eslint"
import { describe, expect, it } from "vitest"

import { moduleGraph } from "./module-graph.mjs"
import { noComments } from "./no-comments.mjs"

const project = path.resolve("/project")
const root = path.join(project, "src")

const modules = {
  "protocol": { imports: [], packages: ["zod"] },
  "core/timeline": { imports: ["protocol"], packages: [] },
  "ui/kit": { imports: ["protocol"], packages: ["react"] },
  "ui/search": { imports: ["protocol", "ui/kit"], packages: ["react"] },
  "ui/setup": { imports: ["protocol", "ui/kit"], packages: ["react"] },
}

function lint(file, code, rules) {
  const linter = new Linter({ cwd: project })
  const config = [{
    files: ["**/*.{ts,tsx}"],
    plugins: { blabbrr: { rules: { "module-graph": moduleGraph, "no-comments": noComments } } },
    languageOptions: { ecmaVersion: "latest", sourceType: "module" },
    linterOptions: { reportUnusedDisableDirectives: "off" },
    rules,
  }]
  return linter.verify(code, config, { filename: path.join(project, file) }).map(message => message.messageId ?? message.message)
}

function graph(file, code) {
  return lint(file, code, { "blabbrr/module-graph": ["error", { root, alias: "@", modules, testPackages: ["vitest"] }] })
}

function comments(code) {
  return lint("src/protocol/wire.ts", code, { "blabbrr/no-comments": "error" })
}

describe("module graph", () => {
  it("lets a module import the entry of a module that the graph allows", () => {
    expect(graph("src/ui/search/SearchDialog.tsx", `import { Modal } from "@/ui/kit"\nimport { message } from "../../protocol"\nimport { hook } from "../kit/index"`)).toEqual([])
  })

  it("lets a module import its own files and its allowed packages", () => {
    expect(graph("src/ui/search/SearchDialog.tsx", `import { marks } from "./highlight"\nimport { useState } from "react"\nimport { z } from "@/protocol"`)).toEqual([])
    expect(graph("src/protocol/wire.ts", `import { z } from "zod/mini"`)).toEqual([])
  })

  it("refuses an import that the graph does not list", () => {
    expect(graph("src/ui/search/SearchDialog.tsx", `import { SetupDialog } from "@/ui/setup"`)).toEqual(["edge"])
    expect(graph("src/core/timeline/model.ts", `import { Modal } from "../../ui/kit"`)).toEqual(["edge"])
  })

  it("refuses a file inside another module, by alias and by relative path", () => {
    expect(graph("src/ui/search/SearchDialog.tsx", `import { useDebounced } from "@/ui/kit/hooks"`)).toEqual(["deep"])
    expect(graph("src/ui/search/SearchDialog.tsx", `import { useDebounced } from "../kit/hooks"`)).toEqual(["deep"])
  })

  it("checks a re-export and a dynamic import like an import", () => {
    expect(graph("src/ui/search/index.ts", `export * from "@/ui/setup"`)).toEqual(["edge"])
    expect(graph("src/ui/search/index.ts", `export { SetupDialog } from "@/ui/setup"`)).toEqual(["edge"])
    expect(graph("src/ui/search/index.ts", `const later = import("@/ui/kit/hooks")`)).toEqual(["deep"])
    expect(graph("src/ui/search/index.ts", `export const local = 1`)).toEqual([])
  })

  it("refuses a package that the module does not list", () => {
    expect(graph("src/core/timeline/model.ts", `import { useState } from "react"`)).toEqual(["package"])
    expect(graph("src/ui/kit/context.tsx", `import { useQuery } from "@tanstack/react-query"`)).toEqual(["package"])
    expect(graph("src/ui/kit/context.tsx", `import "virtual:pwa-register"`)).toEqual(["package"])
  })

  it("lets only a test import a test package", () => {
    expect(graph("src/core/timeline/model.test.ts", `import { it } from "vitest"`)).toEqual([])
    expect(graph("src/core/timeline/model.ts", `import { it } from "vitest"`)).toEqual(["package"])
  })

  it("refuses a file that is in no module, so that a new folder cannot skip the graph", () => {
    expect(graph("src/stray/thing.ts", `export const value = 1`)).toEqual(["unlisted"])
    expect(graph("src/ui/kitchen/sink.ts", `export const value = 1`)).toEqual(["unlisted"])
    expect(graph("src/ui/search/SearchDialog.tsx", `import { value } from "@/stray/thing"`)).toEqual(["outside"])
    expect(graph("src/ui/search/SearchDialog.tsx", `import { value } from "../../../elsewhere"`)).toEqual(["outside"])
  })

  it("leaves a file outside the source root alone", () => {
    expect(graph("vite.config.ts", `import { defineConfig } from "vite"`)).toEqual([])
  })
})

describe("no comments", () => {
  it("refuses a prose comment", () => {
    expect(comments(`// explains the next line\nexport const value = 1`)).toEqual(["prose"])
    expect(comments(`/* a block */\nexport const value = 1`)).toEqual(["prose"])
    expect(comments(`/** a doc block */\nexport const value = 1`)).toEqual(["prose"])
  })

  it("keeps a directive that a tool reads", () => {
    expect(comments(`// eslint-disable-next-line no-console -- the reason\nexport const value = 1`)).toEqual([])
    expect(comments(`// @ts-expect-error the reason\nexport const value = 1`)).toEqual([])
    expect(comments(`/// <reference types="vite/client" />\nexport const value = 1`)).toEqual([])
  })

  it("does not take a URL in a string for a comment", () => {
    expect(comments(`export const home = "http://127.0.0.1:7478/"`)).toEqual([])
  })
})
