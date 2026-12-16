import { Eye, EyeOff } from "lucide-react"
import { useState, type ComponentProps } from "react"

import { Button, cn, Input } from "../primitives"

export const noAutofill = {
  autoComplete: "off",
  autoCorrect: "off",
  autoCapitalize: "none",
  spellCheck: false,
  "data-1p-ignore": "",
  "data-lpignore": "true",
  "data-bwignore": "",
  "data-form-type": "other",
} as const

type FieldProps = Omit<ComponentProps<typeof Input>, "type" | "autoComplete" | "name">

export function TextInput(props: FieldProps) {
  return <Input {...noAutofill} {...props} type="text" />
}

export function SecretInput({ revealable = true, ...props }: FieldProps & { revealable?: boolean }) {
  const [shown, setShown] = useState(false)
  if (shown && !revealable) setShown(false)
  return (
    <div className="secret-input">
      <TextInput
        {...props}
        className={cn(revealable && "pe-11", props.className)}
        data-masked={shown && revealable ? undefined : ""}
        onChange={(event) => {
          if (!event.target.value) setShown(false)
          props.onChange?.(event)
        }}
      />
      {revealable && <Button type="button" variant="ghost" size="icon" aria-label="Show" aria-pressed={shown} aria-controls={props.id} onClick={() => setShown(!shown)}>
        {shown ? <EyeOff aria-hidden /> : <Eye aria-hidden />}
      </Button>}
    </div>
  )
}
