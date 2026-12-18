import { Eye, EyeOff } from "lucide-react"
import { useCallback, useState, type ComponentProps } from "react"

import { Button, cn, Input } from "../primitives"
import { IOSSecretInput } from "./IOSSecretInput"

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
  const hide = useCallback(() => setShown(false), [setShown])
  if (shown && !revealable) setShown(false)
  const ios = /iPad|iPhone|iPod/.test(navigator.userAgent) || (navigator.userAgent.includes("Macintosh") && navigator.maxTouchPoints > 1)
  const masked = !shown || !revealable
  const field = {
    ...noAutofill,
    ...props,
    type: ios && masked ? "password" : "text",
    className: cn(revealable && "pe-11", props.className),
    "data-masked": masked ? "" : undefined,
    onChange(event: React.ChangeEvent<HTMLInputElement>) {
      if (!event.target.value) hide()
      props.onChange?.(event)
    },
  }
  return (
    <div className="secret-input">
      {ios ? <IOSSecretInput {...field} onUnavailable={hide} /> : <Input {...field} />}
      {revealable && <Button type="button" variant="ghost" size="icon" aria-label="Show" aria-pressed={shown} aria-controls={props.id} onClick={() => setShown(!shown)}>
        {shown ? <EyeOff aria-hidden /> : <Eye aria-hidden />}
      </Button>}
    </div>
  )
}
