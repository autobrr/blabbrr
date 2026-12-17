import { X } from "lucide-react"

import { shortcuts, shortcutsTitle } from "@/core/presentation"

import { applePlatform, keys, Panel } from "../kit"
import { Button, Kbd } from "../primitives"

export function Shortcuts({ open, onClose }: { open: boolean; onClose: () => void }) {
  return (
    <Panel name="shortcuts" open={open} onClose={onClose} title={shortcutsTitle}>
      <header className="sheet-head">
        <p className="sheet-title" aria-hidden>{shortcutsTitle}</p>
        <Button type="button" variant="ghost" size="icon" aria-label="Close" onClick={onClose}><X aria-hidden /></Button>
      </header>
      <dl className="sheet-body p-4">
        {shortcuts(applePlatform).map(([label, key, modifier]) => (
          <div className="flex min-h-8 items-center justify-between gap-3 text-sm" key={label}>
            <dt>{label}</dt>
            <dd><Kbd>{modifier ? keys(key) : key}</Kbd></dd>
          </div>
        ))}
      </dl>
    </Panel>
  )
}
