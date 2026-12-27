import { phoneWording, withoutCatalog } from "./phone"
import { configure } from "./rune"

configure({
  wording: phoneWording,
  api: withoutCatalog,
  presets: ({ custom }) => ({ custom }),
})

export { appearanceRecord, drain, frames, input, query, response } from "./rune"
