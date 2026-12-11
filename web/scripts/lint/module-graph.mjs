import path from "node:path"

const entryNames = new Set(["", "index", "index.ts", "index.tsx"])

function moduleOf(root, names, file) {
  const relative = path.relative(root, file).split(path.sep).join("/")
  if (relative.startsWith("..")) return undefined
  let found
  for (const name of names) {
    const inside = relative === name || relative.startsWith(`${name}/`)
    if (inside && (found === undefined || name.length > found.length)) found = name
  }
  return found
}

function packageOf(specifier) {
  if (specifier.includes(":")) return specifier
  const parts = specifier.split("/")
  return specifier.startsWith("@") ? parts.slice(0, 2).join("/") : parts[0]
}

function localTarget(root, alias, file, specifier) {
  if (specifier === alias || specifier.startsWith(`${alias}/`)) return path.join(root, specifier.slice(alias.length))
  if (specifier.startsWith(".")) return path.resolve(path.dirname(file), specifier)
  return undefined
}

function listed(items) {
  return items.length === 0 ? "nothing" : items.join(", ")
}

export const moduleGraph = {
  meta: {
    type: "problem",
    schema: [{
      type: "object",
      properties: {
        root: { type: "string" },
        alias: { type: "string" },
        testPackages: { type: "array", items: { type: "string" } },
        modules: {
          type: "object",
          additionalProperties: {
            type: "object",
            properties: {
              imports: { type: "array", items: { type: "string" } },
              packages: { type: "array", items: { type: "string" } },
            },
            required: ["imports", "packages"],
            additionalProperties: false,
          },
        },
      },
      required: ["root", "alias", "testPackages", "modules"],
      additionalProperties: false,
    }],
    messages: {
      unlisted: "This file is in no module of the graph in web/eslint.config.js. Add its folder to the graph with the modules and the packages that it may import.",
      outside: "\"{{specifier}}\" is outside every module of the graph in web/eslint.config.js. Move the file into a module, or add its folder to the graph.",
      edge: "{{from}} may not import {{to}}. It may import: {{allowed}}. The graph in web/eslint.config.js keeps core free of React, so that a native client can reuse it, and keeps one screen from depending on another. Move the shared code into a module that both may import, or take the value as a parameter from the caller.",
      deep: "Import {{to}} through its entry \"{{entry}}\", not a file inside it. The entry is the whole interface of the module: what it leaves out stays free to change. If a caller needs more, export it from the entry.",
      package: "{{from}} may not import the package {{name}}. It may import: {{allowed}}. Add the package to this module in the graph in web/eslint.config.js only if the module's job needs it.",
    },
  },
  create(context) {
    const [{ root, alias, modules, testPackages }] = context.options
    const names = Object.keys(modules)
    const file = context.filename
    if (path.relative(root, file).startsWith("..")) return {}
    const from = moduleOf(root, names, file)
    if (from === undefined) {
      return { Program: node => context.report({ node, messageId: "unlisted" }) }
    }
    const own = modules[from]
    const isTest = /\.test\.[cm]?[jt]sx?$/.test(file)

    function check(node) {
      if (!node || typeof node.value !== "string") return
      const specifier = node.value
      const target = localTarget(root, alias, file, specifier)
      if (target === undefined) {
        const name = packageOf(specifier)
        if (own.packages.includes(name) || (isTest && testPackages.includes(name))) return
        context.report({ node, messageId: "package", data: { from, name, allowed: listed(own.packages) } })
        return
      }
      const to = moduleOf(root, names, target)
      if (to === undefined) {
        context.report({ node, messageId: "outside", data: { specifier } })
        return
      }
      if (to === from) return
      if (!own.imports.includes(to)) {
        context.report({ node, messageId: "edge", data: { from, to, allowed: listed(own.imports) } })
        return
      }
      const inside = path.relative(path.join(root, to), target).split(path.sep).join("/")
      if (!entryNames.has(inside)) {
        context.report({ node, messageId: "deep", data: { to, entry: `${alias}/${to}` } })
      }
    }

    return {
      ImportDeclaration: node => check(node.source),
      ExportNamedDeclaration: node => check(node.source),
      ExportAllDeclaration: node => check(node.source),
      ImportExpression: node => check(node.source),
    }
  },
}
