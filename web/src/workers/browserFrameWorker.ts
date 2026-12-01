// OffscreenCanvas Web Worker for zero-copy binary JPEG decoding and latest-frame-only rendering.
// Prevents main-thread UI jank in TaskWorkbenchView and explicitly closes every ImageBitmap
// to avoid GPU/memory leaks.

interface InitMessage {
  type: 'init'
  canvas: OffscreenCanvas
}

interface FrameMessage {
  type: 'frame'
  buffer: ArrayBuffer
  mimeType?: string
}

interface ClearMessage {
  type: 'clear'
}

type WorkerInboundMessage = InitMessage | FrameMessage | ClearMessage

interface PendingPayload {
  buffer: ArrayBuffer
  mimeType: string
}

let canvas: OffscreenCanvas | null = null
let ctx: OffscreenCanvasRenderingContext2D | null = null
let rendering = false
let latestPayload: PendingPayload | null = null

const workerScope = self as unknown as {
  onmessage: ((ev: MessageEvent<WorkerInboundMessage>) => void) | null
  postMessage: (msg: unknown) => void
}

async function renderLoop() {
  if (rendering || !ctx || !canvas) return
  rendering = true
  try {
    while (latestPayload) {
      const current = latestPayload
      latestPayload = null
      try {
        const blob = new Blob([current.buffer], { type: current.mimeType || 'image/jpeg' })
        const bitmap = await createImageBitmap(blob)
        try {
          if (canvas.width !== bitmap.width || canvas.height !== bitmap.height) {
            canvas.width = bitmap.width
            canvas.height = bitmap.height
          }
          ctx.drawImage(bitmap, 0, 0)
        } finally {
          bitmap.close()
        }
      } catch (err) {
        workerScope.postMessage({
          type: 'error',
          message: err instanceof Error ? err.message : 'frame decode failed',
        })
      }
    }
  } finally {
    rendering = false
  }
}

workerScope.onmessage = (ev: MessageEvent<WorkerInboundMessage>) => {
  const msg = ev.data
  if (!msg) return
  if (msg.type === 'init') {
    canvas = msg.canvas
    ctx = canvas.getContext('2d', { alpha: false })
    if (latestPayload) {
      void renderLoop()
    }
    return
  }
  if (msg.type === 'clear') {
    latestPayload = null
    if (ctx && canvas) {
      ctx.clearRect(0, 0, canvas.width, canvas.height)
    }
    return
  }
  if (msg.type === 'frame') {
    // Latest-frame-only slot: overwrite any queued older frame if decoding is still busy.
    latestPayload = {
      buffer: msg.buffer,
      mimeType: msg.mimeType || 'image/jpeg',
    }
    void renderLoop()
  }
}
