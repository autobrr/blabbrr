export const fixedValues = {
  selector: "CallExpression[callee.property.name=/^(enum|literal|union|discriminatedUnion)$/]:not(CallExpression[callee.name='strict'] CallExpression)",
  message: "A newer server can send a value this list does not have. Use known(values, fallback) so only that item changes, or strict(schema) when a guess could delete, upload or expose something.",
}
