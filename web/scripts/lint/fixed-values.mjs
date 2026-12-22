export const fixedValues = {
  selector: ["name", "value"].map(key => `CallExpression[callee.property.${key}=/^(enum|literal|union|discriminatedUnion)$/]:not(CallExpression[callee.name='strict'] CallExpression)`).join(", "),
  message: "A newer server can send a value this list does not have. Use known(values, fallback) so only that item changes, or strict(schema) when a guess could delete, upload or expose something.",
}
