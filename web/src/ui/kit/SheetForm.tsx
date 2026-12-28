import type { ReactNode } from "react"

type Props = {
  readonly onSubmit: (form: HTMLFormElement) => void
  readonly error: string | null
  readonly note?: string
  readonly actions: ReactNode
  readonly noValidate?: boolean
  readonly children: ReactNode
}

export function SheetForm({ onSubmit, error, note, actions, noValidate, children }: Props) {
  return (
    <form
      className="sheet-form"
      autoComplete="off"
      noValidate={noValidate}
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
        {note !== undefined && <p className="setup-hint not-empty:pb-2" role="status">{note}</p>}
        <div className="sheet-actions">{actions}</div>
      </footer>
    </form>
  )
}
