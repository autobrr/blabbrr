const directive = /^\s*(eslint-(disable|enable)\b|@ts-expect-error\b|@vitest-environment\b|\/\s*<reference\b|[@#]__PURE__)/

export const noComments = {
  meta: {
    type: "suggestion",
    schema: [],
    messages: {
      prose: "Code carries no prose comments. Say it with a name, a type or a test, and put the reason for a change in the commit message. A directive that a tool reads, such as eslint-disable-next-line with a reason, may stay.",
    },
  },
  create(context) {
    return {
      Program() {
        for (const comment of context.sourceCode.getAllComments()) {
          if (comment.type === "Shebang" || directive.test(comment.value)) continue
          context.report({ loc: comment.loc, messageId: "prose" })
        }
      },
    }
  },
}
