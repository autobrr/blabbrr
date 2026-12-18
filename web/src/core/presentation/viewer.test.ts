import { afterEach, describe, expect, it, vi } from "vitest"

import type { LinkPreview } from "@/protocol"

import { byteSize, imageViewer, pictureName } from "./viewer"

const photo = (link: string, picture: Partial<NonNullable<LinkPreview["picture"]>> = {}): LinkPreview => ({
  link,
  site: new URL(link).hostname,
  kind: "image",
  picture: { token: "t", width: 800, height: 500, animated: false, type: "image/png", bytes: 11_520, ...picture },
})

describe("pictureName", () => {
  it("takes the last part of the path and decodes it", () => {
    expect(pictureName("https://example.org/albums/harbor%20view.png?size=large#top", "image/png")).toBe("harbor view.png")
    expect(pictureName("https://example.org/albums/photo.JPEG/", "image/jpeg")).toBe("photo.JPEG")
  })

  it("adds the extension of the type the server read when the name has none", () => {
    expect(pictureName("https://example.org/circle.apng", "image/png")).toBe("circle.apng")
    expect(pictureName("https://example.org/i/12345", "image/webp")).toBe("12345.webp")
    expect(pictureName("https://example.org/render.php", "image/gif")).toBe("render.php.gif")
    expect(pictureName("https://example.org/", "image/jpeg")).toBe("image.jpg")
    expect(pictureName("https://example.org/plain", undefined)).toBe("plain")
  })

  it("keeps characters that cannot be in a file name out", () => {
    expect(pictureName("https://example.org/a%2Fb%3Ac%00.png", "image/png")).toBe("abc.png")
    expect(pictureName("https://example.org/%2E%2E", "image/png")).toBe("image.png")
    expect(pictureName("https://example.org/%E0%A4%A", "image/png")).toBe("image.png")
  })

  describe("in the desktop runtime, which has only URL.canParse", () => {
    afterEach(() => vi.unstubAllGlobals())

    it("still reads the name from the path", () => {
      vi.stubGlobal("URL", { canParse: () => true })
      expect(pictureName("https://example.org/albums/harbor%20view.png?size=large#top", "image/png")).toBe("harbor view.png")
      expect(pictureName("https://example.org:8443?harbor.png", "image/png")).toBe("image.png")
    })
  })
})

describe("byteSize", () => {
  it("counts in steps of 1024 and keeps one decimal below ten", () => {
    expect([1, 512, 1024, 1536, 11_520, 10 * 1024 * 1024 - 1, 3 * 1024 ** 3].map(byteSize)).toEqual([
      "1 byte",
      "512 bytes",
      "1 KB",
      "1.5 KB",
      "11 KB",
      "10 MB",
      "3 GB",
    ])
  })
})

describe("imageViewer", () => {
  it("offers the toolbar, the menu and the details in the order both clients show them", () => {
    const viewer = imageViewer(photo("https://example.org/harbor.png"))
    expect(viewer?.label).toBe("harbor.png from example.org")
    expect(viewer?.tools.map(({ command, label }) => [command, label])).toEqual([
      ["zoom", "Zoom in"],
      ["download", "Download"],
      ["browser", "Open in browser"],
      ["more", "More"],
    ])
    expect(viewer?.zoomed.label).toBe("Zoom out")
    expect(viewer?.close.label).toBe("Close")
    expect(viewer?.menu.map((group) => group.map(({ label }) => label))).toEqual([["Copy image", "Copy link"], ["View details"]])
    expect(viewer?.details).toEqual(["harbor.png", "11 KB", "800 × 500"])
    expect(viewer?.notices.saveFailed).toBe("Could not save harbor.png.")
  })

  it("leaves the size out when an older server does not send it", () => {
    expect(imageViewer(photo("https://example.org/a.png", { bytes: undefined }))?.details).toEqual(["a.png", "800 × 500"])
  })

  it("opens only for a link to a picture", () => {
    expect(imageViewer({ ...photo("https://example.org/page"), kind: "page" })).toBeUndefined()
    expect(imageViewer({ ...photo("https://example.org/a.png"), picture: undefined })).toBeUndefined()
  })
})
