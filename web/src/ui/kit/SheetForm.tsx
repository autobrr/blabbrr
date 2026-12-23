import type { ReactNode } from "react"

type Props = {
  readonly onSubmit: (form: HTMLFormElement) => void
  readonly error: string | null
  readonly actions: ReactNode
  readonly children: ReactNode
}

export function SheetForm({ onSubmit, error, actions, children }: Props) {
  return (
    <form
      className="sheet-form"
      autoComplete="off"
      onSubmit={(event) => {
        event.preventDefault()
        onSubmit(event.currentTarget)
      }}
    >
      <div className="sheet-body">
        <div className="sheet-fields">{children}</div>
      </div>
      <footer className="sheet-foot">
        <p className="form-error" role="alert" data-shown={error === null ? undefined : ""}>
          {error}
        </p>
        <div className="sheet-actions">{actions}</div>
      </footer>
    </form>
  )
}
