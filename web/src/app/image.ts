import type { PrepareImage } from "@/core/media"

export const prepareImage: PrepareImage = (source, job, onCancel) => new Promise((resolve, reject) => {
  const worker = new Worker(new URL("./image.worker.ts", import.meta.url), { type: "module" })
  const stop = () => {
    worker.terminate()
    clearTimeout(deadline)
  }
  const fail = () => {
    stop()
    reject(new Error("Cannot prepare image"))
  }
  const deadline = setTimeout(fail, 60_000)
  onCancel(fail)
  worker.onerror = worker.onmessageerror = fail
  worker.onmessage = ({ data }: MessageEvent<Blob | boolean | "transparent" | "unavailable" | null>) => {
    stop()
    if (data === true && job.format === "probe") resolve(source)
    else if (data === "transparent" || data === "unavailable") resolve(data)
    else if (data instanceof Blob) resolve({ file: data, size: data.size })
    else fail()
  }
  worker.postMessage({ job, file: source.file })
})
