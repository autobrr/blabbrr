import { createElement, useImperativeHandle, useLayoutEffect, useRef, useState, type ComponentProps } from "react"
import { createPortal } from "react-dom"

import { cn, Input, inputClassName } from "../primitives"

const tag = "blabbrr-secret"

class SecretField extends HTMLElement {
  static formAssociated = true
  readonly internals = this.attachInternals()

  get input() {
    return this.querySelector("iframe")?.contentDocument?.querySelector("input")
  }

  override focus(options?: FocusOptions) {
    this.input?.focus(options)
  }
}

type Entry = { field: SecretField; frame: HTMLIFrameElement; body: HTMLElement; label: string }

function markFocus({ field, frame }: Entry, focused: boolean) {
  if (field.hasAttribute("data-focused") === focused) return
  field.toggleAttribute("data-focused", focused)
  frame.dispatchEvent(new FocusEvent(focused ? "focusin" : "focusout", { bubbles: true }))
}

function styleEntry({ field, body }: Entry) {
  const style = getComputedStyle(field)
  const input = body.querySelector("input")
  if (!input) return
  body.ownerDocument.documentElement.style.colorScheme = style.colorScheme
  input.style.fontFamily = style.fontFamily
  input.style.fontSize = `max(16px, ${style.fontSize})`
  input.style.fontWeight = style.fontWeight
  input.style.lineHeight = style.lineHeight
  input.style.letterSpacing = style.letterSpacing
  input.style.color = style.color
  input.style.padding = style.padding
  input.style.setProperty("--size", style.fontSize)
  input.style.setProperty("--placeholder", style.getPropertyValue("--quiet-ink"))
}

type Props = ComponentProps<typeof Input> & { "data-first-field"?: string; onUnavailable: () => void }

export function IOSSecretInput({ id, className, ref, value, onUnavailable, ...props }: Props) {
  const [entry, setEntry] = useState<Entry | null | undefined>(undefined)
  const input = useRef<HTMLInputElement>(null)
  useImperativeHandle<HTMLInputElement | null, HTMLInputElement | null>(ref, () => input.current)
  const frameRef = useRef<HTMLIFrameElement>(null)
  function syncFrame() {
    const frame = frameRef.current
    if (!frame) return
    if (!customElements.get(tag)) customElements.define(tag, SecretField)
    const field = frame.parentElement
    const doc = frame.contentDocument
    const body = doc?.querySelector("body")
    if (!(field instanceof SecretField) || doc?.URL !== "about:blank" || !body) {
      onUnavailable()
      setEntry(null)
      return
    }
    const label = props["aria-label"] ?? field.internals.labels[0]?.textContent ?? ""
    if (entry?.body === body && entry.label === label) return
    if (!doc.head.querySelector("meta[http-equiv]")) {
      const policy = doc.createElement("meta")
      policy.httpEquiv = "Content-Security-Policy"
      policy.content = "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'"
      doc.head.append(policy)
    }
    setEntry({ field, frame, body, label })
  }
  useLayoutEffect(syncFrame)

  const previous = useRef<HTMLInputElement>(null)
  useLayoutEffect(() => () => {
    if (previous.current) previous.current.value = ""
  }, [])

  useLayoutEffect(() => {
    const node = input.current
    const old = previous.current
    if (old && old !== node) {
      if (node && value === undefined) node.value = old.value
      old.value = ""
    }
    previous.current = node
    if (!node) return
    if (entry && (node.disabled || node.ownerDocument.activeElement !== node)) markFocus(entry, false)
    if (value !== undefined && node.value !== value) node.value = String(value)
    if (entry && "setValidity" in entry.field.internals) entry.field.internals.setValidity(node.validity, node.validationMessage)
  })

  useLayoutEffect(() => {
    if (!entry) return
    const { field } = entry
    const paint = () => styleEntry(entry)
    paint()
    const resize = new ResizeObserver(paint)
    resize.observe(field)
    const theme = new MutationObserver(paint)
    theme.observe(document.documentElement, { attributes: true })
    const invalid = (event: Event) => {
      event.preventDefault()
      const first = field.internals.form?.querySelector(":invalid:not(fieldset)")
      if (!first || first === field) field.input?.reportValidity()
    }
    field.addEventListener("invalid", invalid)
    return () => {
      resize.disconnect()
      theme.disconnect()
      field.removeEventListener("invalid", invalid)
    }
  }, [entry, className])

  if (entry === null || !("attachInternals" in HTMLElement.prototype)) {
    return <Input id={id} className={className} ref={input} {...props} />
  }

  return createElement(tag, {
    id,
    className: cn(inputClassName(className), "relative block data-focused:border-ring data-focused:ring-[3px] data-focused:ring-ring/50"),
    disabled: props.disabled,
    "data-first-field": props["data-first-field"],
    onClick: () => entry?.field.focus(),
  },
  <iframe title={entry?.label ?? ""} className="absolute inset-0 size-full" ref={frameRef} onLoad={syncFrame} />,
  entry && createPortal(<>
    <style>{`
      body { margin: 0; overflow: hidden }
      input { position: absolute; inset: 0; width: 100%; height: 100%; box-sizing: border-box; background: transparent; border: none; outline: none; appearance: none; }
      input::placeholder { color: var(--placeholder); font-size: var(--size); opacity: 1 }
    `}</style>
    <input
      {...props}
      ref={input}
      aria-label={entry.label}
      onFocus={event => {
        markFocus(entry, true)
        props.onFocus?.(event)
      }}
      onBlur={event => {
        markFocus(entry, false)
        props.onBlur?.(event)
      }}
      onKeyDown={event => {
        props.onKeyDown?.(event)
        if (event.defaultPrevented || event.nativeEvent.isComposing) return
        if (event.key === "Enter") {
          event.preventDefault()
          entry.field.closest("form")?.querySelector<HTMLButtonElement>("button[type=submit]")?.click()
        }
        if (event.key === "Escape") entry.frame.dispatchEvent(new KeyboardEvent("keydown", { key: event.key, bubbles: true }))
      }}
    />
  </>, entry.body))
}
