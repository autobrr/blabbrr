import path from "node:path"

import js from "@eslint/js"
import reactHooks from "eslint-plugin-react-hooks"
import { defineConfig, globalIgnores } from "eslint/config"
import globals from "globals"
import tseslint from "typescript-eslint"

import { fixedValues } from "./scripts/lint/fixed-values.mjs"
import { modules, testPackages } from "./scripts/lint/graph.mjs"
import { moduleGraph } from "./scripts/lint/module-graph.mjs"
import { noComments } from "./scripts/lint/no-comments.mjs"
import { serverVersions } from "./scripts/lint/server-versions.mjs"

const blabbrr = { rules: { "module-graph": moduleGraph, "no-comments": noComments, "server-versions": serverVersions } }

function banned(names, message) {
  return names.map(name => ({ name, message }))
}

const serverCalls = banned(
  ["fetch", "EventSource", "XMLHttpRequest", "WebSocket"],
  "Only core/transport talks to the server: it sets the timeouts, resumes the event stream and names each failure. Read through the lookups of useLookups, and change things through the Session.",
)

const browserState = banned(
  ["window", "document", "navigator", "localStorage", "sessionStorage", "location", "history"],
  "The session runs without a browser, so that a test drives it with fakes and a native client can reuse it. Take the value through SessionOptions.",
)

const browserOnly = banned(
  ["window", "document", "navigator", "localStorage", "sessionStorage", "location", "history", "EventSource"],
  "Only core/transport/browser.ts touches the browser, so that a native client can run the rest of the transport. Take the value through StreamPlatform or ApiOptions.",
)

const impureGlobals = banned(
  ["window", "document", "navigator", "localStorage", "sessionStorage", "setTimeout", "setInterval", "requestAnimationFrame", "queueMicrotask", "crypto", "performance", "console"],
  "The timeline model is pure: reduce(timeline, event) gives the next timeline and nothing else happens. Pass the fact in as a field of the event, and let the session do the waiting.",
)

const keyboardInset = ["Literal[value=/safe-area-inset-bottom/]", "TemplateElement[value.raw=/safe-area-inset-bottom/]"].map((selector) => ({
  selector,
  message: "Pad the bottom with var(--bottom-inset). It drops the room for the home bar while the keyboard covers it, so no gap opens above the keyboard.",
}))
const memberReads = [{
  selector: "CallExpression[callee.property.name='members']",
  message: "Read who is in a channel with useMembers from ui/members. It refetches as people come and go, at most once a second, and the header, the member list and nick completion share one cache.",
}]

const pingCalls = [{
  selector: "CallExpression[callee.property.name=/^(mentionWords|previewMentions|saveMentionWords)$/]",
  message: "Read and change the words that ping you with usePingEditor from ui/mentions. It saves one list at a time and only the newest, so a quick add and remove cannot land out of order.",
}]

const previewPictures = ["error", ...["Literal[value=/api\\u002Fpreviews/]", "TemplateElement[value.cooked=/api\\u002Fpreviews/]"].map(selector => ({
  selector,
  message: "Use ui/previews/PreviewPicture. It asks the shared GIF decision whether the picture may move.",
}))]

const screenSyntax = [{
  selector: "JSXAttribute[name.name='type'][value.value='password']",
  message: "Only the blabbrr account screens in ui/account are password fields. Use SecretInput from kit for a network's secrets, so password managers leave them alone.",
}, ...keyboardInset]

const impureMessage = "The timeline model is pure, so the same events always give the same timeline. Pass the time or the random value in as a field of the event."

export default defineConfig([
  globalIgnores(["dist", "dev-dist", "node_modules"]),
  {
    files: ["**/*.{js,mjs,ts,tsx}"],
    plugins: { blabbrr },
    rules: { "blabbrr/no-comments": "error" },
  },
  {
    files: ["*.js", "scripts/**/*.mjs", "e2e/**/*.mjs"],
    extends: [js.configs.recommended],
    languageOptions: { ecmaVersion: "latest", sourceType: "module", globals: { ...globals.node } },
  },
  {
    files: ["e2e/**/*.mjs"],
    languageOptions: { globals: { ...globals.node, ...globals.browser, ...globals.serviceworker } },
  },
  {
    files: ["src/**/*.{ts,tsx}", "vite.config.ts"],
    extends: [js.configs.recommended, tseslint.configs.strictTypeChecked, reactHooks.configs.flat["recommended-latest"]],
    languageOptions: {
      ecmaVersion: "latest",
      globals: globals.browser,
      parserOptions: { projectService: true, tsconfigRootDir: import.meta.dirname },
    },
    rules: {
      "@typescript-eslint/switch-exhaustiveness-check": ["error", { considerDefaultExhaustiveForUnions: false, requireDefaultForNonUnion: true }],
      "@typescript-eslint/consistent-type-imports": ["error", { fixStyle: "inline-type-imports" }],
      "@typescript-eslint/restrict-template-expressions": ["error", { allowNumber: true }],
      "@typescript-eslint/no-confusing-void-expression": ["error", { ignoreArrowShorthand: true }],
      "@typescript-eslint/no-unused-vars": ["error", { argsIgnorePattern: "^_", varsIgnorePattern: "^_" }],
      "no-restricted-globals": ["error", ...serverCalls],
      eqeqeq: "error",
    },
  },
  {
    files: ["src/**/*.{ts,tsx}"],
    rules: {
      "no-restricted-syntax": previewPictures,
      "blabbrr/module-graph": ["error", { root: path.join(import.meta.dirname, "src"), alias: "@", modules, testPackages }],
    },
  },
  {
    files: ["src/ui/**", "src/app/**", "src/native/**", "src/core/presentation/**"],
    ignores: ["**/*.test.{ts,tsx}"],
    rules: { "blabbrr/server-versions": "error" },
  },
  {
    files: ["src/**/*.test.{ts,tsx}"],
    rules: { "@typescript-eslint/no-non-null-assertion": "off" },
  },
  {
    files: ["src/protocol/**/*.ts"],
    ignores: ["src/protocol/values.ts", "src/protocol/providers.ts", "**/*.test.ts"],
    rules: { "no-restricted-syntax": [...previewPictures, fixedValues] },
  },
  {
    files: ["src/ui/**/*.tsx"],
    ignores: ["src/ui/kit/**", "src/ui/primitives/**", "src/ui/account/**"],
    rules: {
      "no-restricted-imports": ["error", {
        patterns: [{
          group: ["**/primitives", "@/ui/primitives"],
          importNames: ["Input"],
          message: "Use TextInput or SecretInput from kit. They keep password managers from saving a network's secrets as a blabbrr password, and the iOS key bar away.",
        }],
      }],
      "no-restricted-syntax": [...previewPictures, ...screenSyntax, ...memberReads, ...pingCalls],
    },
  },
  {
    files: ["src/ui/**/*.ts"],
    ignores: ["src/ui/members/**", "src/ui/mentions/**", "**/*.test.ts"],
    rules: { "no-restricted-syntax": [...previewPictures, ...memberReads, ...pingCalls] },
  },
  {
    files: ["src/ui/members/**/*.ts"],
    ignores: ["**/*.test.ts"],
    rules: { "no-restricted-syntax": [...previewPictures, ...pingCalls] },
  },
  {
    files: ["src/ui/mentions/**/*.ts"],
    ignores: ["**/*.test.ts"],
    rules: { "no-restricted-syntax": [...previewPictures, ...memberReads] },
  },
  ...[["src/ui/members/**/*.tsx", pingCalls], ["src/ui/mentions/**/*.tsx", memberReads]].map(([files, owned]) => ({
    files: [files],
    rules: {
      "no-restricted-syntax": [...previewPictures, ...screenSyntax, ...owned],
    },
  })),
  {
    files: ["src/**/*.tsx"],
    ignores: ["src/ui/**/*.tsx"],
    rules: { "no-restricted-syntax": [...previewPictures, ...keyboardInset] },
  },
  {
    files: ["src/ui/kit/**/*.tsx", "src/ui/primitives/**/*.tsx", "src/ui/account/**"],
    rules: { "no-restricted-syntax": [...previewPictures, ...keyboardInset, ...memberReads, ...pingCalls] },
  },
  {
    files: ["src/core/transport/**"],
    ignores: ["src/core/transport/browser.ts", "**/*.test.ts"],
    rules: { "no-restricted-globals": ["error", ...browserOnly] },
  },
  {
    files: ["src/core/transport/browser.ts"],
    rules: { "no-restricted-globals": "off" },
  },
  {
    files: ["src/native/**"],
    rules: {
      "no-restricted-globals": ["error", ...serverCalls, ...browserOnly.filter(entry => !serverCalls.some(call => call.name === entry.name))],
    },
  },
  {
    files: ["src/core/session/**", "src/core/alerts/**", "src/core/media/**"],
    ignores: ["**/*.test.ts"],
    rules: { "no-restricted-globals": ["error", ...serverCalls, ...browserState] },
  },
  {
    files: ["src/core/timeline/**"],
    ignores: ["**/*.test.ts"],
    rules: {
      "no-restricted-globals": ["error", ...serverCalls, ...impureGlobals],
      "no-restricted-properties": ["error",
        { object: "Date", property: "now", message: impureMessage },
        { object: "Math", property: "random", message: impureMessage },
      ],
      "no-restricted-syntax": [...previewPictures, { selector: "NewExpression[callee.name='Date']", message: impureMessage }],
    },
  },
  {
    files: ["src/ui/previews/PreviewPicture.tsx"],
    rules: { "no-restricted-syntax": ["error", ...screenSyntax, ...memberReads, ...pingCalls] },
  },
  {
    files: ["src/ui/members/MembersPanel.tsx"],
    rules: { "react-hooks/incompatible-library": "off" },
  },
])
