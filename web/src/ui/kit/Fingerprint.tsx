export function Fingerprint({ value }: { value: string }) {
  return (
    <code className="certificate-fingerprint block min-w-0 max-w-[32ch] select-all font-normal leading-[1.45] wrap-anywhere">
      {value}
    </code>
  )
}

export function CertificateNotice({ text }: { text: string }) {
  const [message, label, pin] = text.split("\n")
  if (!pin) return text
  return (
    <span className="certificate-notice block">
      {message}
      <span className="mt-3 block font-medium text-foreground">{label}</span>
      <Fingerprint value={pin} />
    </span>
  )
}
