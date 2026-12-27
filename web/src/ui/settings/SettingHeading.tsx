import type { ReactNode } from "react"

type Hint = { readonly id: string; readonly text: string }

export function SettingHeading({ id, title, hint, scope }: { readonly id: string; readonly title: string; readonly hint?: Hint; readonly scope: ReactNode }) {
  const heading = <h3 id={id}>{title}</h3>
  const words = hint && <p id={hint.id} className="settings-hint @min-[30rem]:col-span-2">{hint.text}</p>
  if (!scope) return <>{heading}{words}</>
  return (
    <div className="@container">
      <div className="grid gap-3 @min-[30rem]:grid-cols-[minmax(0,1fr)_auto]">
        {heading}
        {words}
        <div className="min-w-0 @min-[30rem]:col-start-2 @min-[30rem]:row-start-1">{scope}</div>
      </div>
    </div>
  )
}
