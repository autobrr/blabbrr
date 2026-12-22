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
    return {
      Identifier(node) {
        if (versions.has(node.name)) context.report({ node, messageId: "compared" })
      },
    }
  },
}
