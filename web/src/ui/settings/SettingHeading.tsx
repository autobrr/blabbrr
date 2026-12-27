import type { ReactNode } from "react"

export function SettingHeading({ id, title, scope }: { readonly id: string; readonly title: string; readonly scope: ReactNode }) {
  if (!scope) return <h3 id={id}>{title}</h3>
  return (
    <div className="@container">
      <div className="flex flex-col gap-2 @min-[28rem]:flex-row @min-[28rem]:items-center">
        <h3 id={id} className="min-w-0 @min-[28rem]:flex-1">{title}</h3>
        {scope}
      </div>
    </div>
  )
}
