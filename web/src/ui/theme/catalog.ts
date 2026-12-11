export type Scheme = "light" | "dark"

export type Swatch = {
  readonly background: string
  readonly foreground: string
  readonly primary: string
  readonly sidebar: string
}

export type Variation = { readonly id: string; readonly light: string; readonly dark: string }

export type Theme = {
  readonly id: string
  readonly name: string
  readonly description: string
  readonly scheme: Scheme | "both"
  readonly variations: readonly Variation[]
  readonly swatch: { readonly light?: Swatch; readonly dark?: Swatch }
  readonly href: string | null
}

export type Catalog = { readonly source: string; readonly themes: readonly [Theme, ...Theme[]] }
