import { useQuery } from "@tanstack/react-query"

export function useEmojiCatalog(enabled: boolean) {
  return useQuery({
    queryKey: ["emoji"],
    queryFn: async () => (await import("@/core/emoji")).emojiCatalog,
    enabled,
    networkMode: "always",
    staleTime: Infinity,
    gcTime: Infinity,
  })
}
