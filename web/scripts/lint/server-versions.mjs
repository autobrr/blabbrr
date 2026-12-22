const versions = new Set(["serverVersion", "minimumClientVersion", "minimumServerVersion"])

export const serverVersions = {
  meta: {
    type: "problem",
    schema: [],
    messages: {
      compared: "Only the shared session compares versions and reads the server's features. Take the plain yes or no from the session's support, and show its outdated state.",
    },
  },
  create(context) {
    const compared = (node) => context.report({ node, messageId: "compared" })
    return {
      Identifier(node) {
        if (versions.has(node.name)) compared(node)
      },
      Literal(node) {
        if (node.parent.type !== "TSLiteralType" && versions.has(node.value)) compared(node)
      },
    }
  },
}
