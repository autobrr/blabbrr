import type { ComponentProps, ReactNode } from "react"

import { Button, cn, Kbd, Tooltip, TooltipContent, TooltipTrigger } from "../primitives"

type Props = Omit<ComponentProps<typeof Button>, "aria-label" | "title"> & {
  readonly label: string
  readonly keys?: string
  readonly children: ReactNode
}

export function IconAction({ label, keys, className, children, ...button }: Props) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button type="button" variant="ghost" size="icon" aria-label={label} className={cn("relative shrink-0", className)} {...button}>
          {children}
        </Button>
      </TooltipTrigger>
      <TooltipContent className="flex items-center gap-2">
        {label}
        {keys !== undefined && <Kbd>{keys}</Kbd>}
      </TooltipContent>
    </Tooltip>
  )
}
