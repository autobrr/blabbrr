const settleMs = 5000
const dialogs = "[role=dialog]:not([data-pane]), [role=alertdialog]"
const textFields = "textarea, input:not([type=checkbox], [type=radio], [type=file], [type=hidden])"

type Tab = {
  readonly unsaved: () => boolean
  readonly reload: () => void
  readonly announce: (reload: () => void) => void
}

export function engaged(page: Document) {
  return page.querySelector(dialogs) !== null ||
    [...page.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>(textFields)].some((field) => field.value !== "")
}

export function followUpdates(register: (updated: () => void) => void, { unsaved, reload, announce }: Tab) {
  let updated = false
  const settle = (idle: boolean) => {
    setTimeout(() => {
      const still = !unsaved()
      if (idle && still) reload()
      else settle(still)
    }, settleMs)
  }
  register(() => {
    if (updated) return
    updated = true
    if (!unsaved()) {
      reload()
      return
    }
    announce(reload)
    settle(false)
  })
}
