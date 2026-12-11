import { defaultPreferences, type Preferences, type PreferencesChange } from "@/protocol"

export type Book = {
  readonly saved: Preferences
  readonly sending: PreferencesChange | null
  readonly queued: PreferencesChange | null
  readonly problem: string | null
}

export type Step = { readonly book: Book; readonly send: PreferencesChange | null }

export type Outcome = { readonly saved: Preferences } | { readonly problem: string }

export const emptyBook: Book = { saved: defaultPreferences, sending: null, queued: null, problem: null }

export function shown(book: Book): Preferences {
  return { ...book.saved, ...book.sending, ...book.queued, revision: book.saved.revision }
}

export function replaced(book: Book, preferences: Preferences): Book {
  return { ...book, saved: preferences }
}

export function heard(book: Book, preferences: Preferences): Book {
  return preferences.revision > book.saved.revision ? { ...book, saved: preferences } : book
}

export function asked(book: Book, change: PreferencesChange): Step {
  if (book.sending === null) {
    return { book: { ...book, sending: change, problem: null }, send: change }
  }
  return { book: { ...book, queued: { ...book.queued, ...change }, problem: null }, send: null }
}

export function answered(book: Book, outcome: Outcome): Step {
  const settled = "saved" in outcome ? heard(book, outcome.saved) : { ...book, problem: outcome.problem }
  return { book: { ...settled, sending: book.queued, queued: null }, send: book.queued }
}
