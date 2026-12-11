import { describe, expect, it } from "vitest"

import { addTyped, createSaver, typedWords } from "./words"

describe("adding words", () => {
  it("splits what was typed or pasted on commas, semicolons and new lines, and tidies the spaces", () => {
    expect(typedWords(" qui ,autobrr;\n release   day \n\n,")).toEqual(["qui", "autobrr", "release day"])
  })

  it("adds new words after the old ones and says which were already there", () => {
    expect(addTyped(["qui"], "QUI, autobrr, Autobrr")).toEqual({ words: ["qui", "autobrr"], added: ["autobrr"], already: ["QUI", "Autobrr"], problem: null })
  })

  it("refuses the whole paste when one word would misbehave, so nothing is half added", () => {
    const short = addTyped(["qui"], "autobrr, a")
    expect(short.words).toEqual(["qui"])
    expect(short.problem).toContain("“a” is too short")
    expect(addTyped([], "x".repeat(65)).problem).toContain("at most 64 characters")
    expect(addTyped([], "𝄞".repeat(64)).problem).toBeNull()
    const full = Array.from({ length: 50 }, (_, index) => `word${index}`)
    expect(addTyped(full, "one more").problem).toContain("at most 50 words")
    expect(addTyped(full.slice(1), "one more").problem).toBeNull()
  })
})

describe("saving words", () => {
  const deferred = () => {
    let resolve: (words: readonly string[]) => void = () => undefined
    let reject: (error: unknown) => void = () => undefined
    const promise = new Promise<readonly string[]>((yes, no) => {
      resolve = yes
      reject = no
    })
    return { promise, resolve, reject }
  }

  it("sends one list at a time and only the newest of those that piled up", async () => {
    const calls: Array<{ words: readonly string[]; answer: ReturnType<typeof deferred> }> = []
    const saved: Array<readonly string[]> = []
    const saver = createSaver(
      (words) => {
        const answer = deferred()
        calls.push({ words, answer })
        return answer.promise
      },
      { saved: (words) => saved.push(words), failed: () => undefined },
    )
    saver.want(["a1"])
    saver.want(["a1", "b2"])
    saver.want(["a1", "b2", "c3"])
    expect(calls.map((call) => call.words)).toEqual([["a1"]])
    calls[0]?.answer.resolve(["a1"])
    await Promise.resolve()
    await Promise.resolve()
    expect(calls.map((call) => call.words)).toEqual([["a1"], ["a1", "b2", "c3"]])
    expect(saved).toEqual([])
    calls[1]?.answer.resolve(["a1", "b2", "c3"])
    await Promise.resolve()
    await Promise.resolve()
    expect(saved).toEqual([["a1", "b2", "c3"]])
  })

  it("reports a failure only when no newer list is waiting to be tried", async () => {
    const failures: unknown[] = []
    const answers: Array<ReturnType<typeof deferred>> = []
    const saver = createSaver(
      () => {
        const answer = deferred()
        answers.push(answer)
        return answer.promise
      },
      { saved: () => undefined, failed: (error) => failures.push(error) },
    )
    saver.want(["a1"])
    saver.want(["b2"])
    answers[0]?.reject(new Error("first"))
    await Promise.resolve()
    await Promise.resolve()
    expect(failures).toEqual([])
    answers[1]?.reject(new Error("second"))
    await Promise.resolve()
    await Promise.resolve()
    expect(failures).toEqual([new Error("second")])
    saver.want(["c3"])
    expect(answers).toHaveLength(3)
  })
})
