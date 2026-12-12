import { calendar, type DateFormat } from "@/core/presentation"

declare function formatDate(style: DateFormat, ts: number): string

export const { clockTime, dayLabel, checkedDay, filterDate } = calendar((style, ts) => formatDate(style, ts))
