import { Fragment } from "react"

import { Kbd } from "./kbd"

type Props = {
  readonly hints: readonly { readonly keys: readonly string[]; readonly meaning: string }[]
  readonly className: string
}

export function KeyHints({ hints, className }: Props) {
  return (
    <p className={className}>
      {hints.map(({ keys, meaning }) => (
        <Fragment key={meaning}>
          {keys.map((key) => <Kbd key={key}>{key}</Kbd>)}
          <span className="not-last:mr-2">{meaning}</span>
        </Fragment>
      ))}
    </p>
  )
}
