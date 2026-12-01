<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  Camera,
  Clock,
  Download,
  Eye,
  Globe,
  Lock,
  Monitor,
  Pause,
  Play,
  Radio,
  RefreshCw,
  RotateCcw,
} from 'lucide-vue-next'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Card from '@/components/ui/Card.vue'
import EmptyState from '@/components/ui/EmptyState.vue'
import { buildTaskBrowserWSUrl, getTaskBrowserKeyframeBytes, getTaskBrowserState } from '@/api/client'
import type {
  BrowserLiveFrameMeta,
  BrowserLiveKeyframeSummary,
  BrowserLiveSessionInfo,
  BrowserLiveStateSnapshot,
} from '@/api/types'
import { formatTime } from '@/lib/utils'

const props = defineProps<{
  taskId: string
}>()

const canvasRef = ref<HTMLCanvasElement | null>(null)
const stateSnapshot = ref<BrowserLiveStateSnapshot | null>(null)
const selectedSessionId = ref('')
const paused = ref(false)
const viewingKeyframeId = ref<string | null>(null)
const wsStatus = ref<'connecting' | 'connected' | 'disconnected' | 'limit_reached'>('connecting')
const statusError = ref('')

const hasRenderedFrame = ref(false)
const currentFrameMeta = ref<BrowserLiveFrameMeta | null>(null)
const receivedFrames = ref(0)
const measuredFps = ref(0)
const usingWorker = ref(false)

let ws: WebSocket | null = null
let reconnectTimer: ReturnType<typeof setTimeout> | null = null
let reconnectAttempt = 0
let unmounted = false

let worker: Worker | null = null
let mainThreadRendering = false
let mainThreadPending: ArrayBuffer | null = null
let lastRawJpeg: Uint8Array | null = null
let fpsWindowCount = 0
let fpsTimer: ReturnType<typeof setInterval> | null = null

const textDecoder = new TextDecoder('utf-8')

const sessions = computed<BrowserLiveSessionInfo[]>(() => stateSnapshot.value?.sessions ?? [])
const keyframes = computed<BrowserLiveKeyframeSummary[]>(() => {
  const list = stateSnapshot.value?.keyframes ?? []
  return [...list].reverse()
})

const activeSession = computed<BrowserLiveSessionInfo | null>(() => {
  if (!sessions.value.length) return null
  if (selectedSessionId.value) {
    const matched = sessions.value.find((s) => s.id === selectedSessionId.value)
    if (matched) return matched
  }
  return sessions.value[0] ?? null
})

const isLiveStreaming = computed(
  () =>
    !viewingKeyframeId.value &&
    !paused.value &&
    wsStatus.value === 'connected' &&
    sessions.value.some((s) => s.active),
)

const displayURL = computed(() => {
  if (viewingKeyframeId.value) {
    const kf = keyframes.value.find((k) => k.id === viewingKeyframeId.value)
    if (kf?.url) return kf.url
  }
  return currentFrameMeta.value?.url || activeSession.value?.url || '等待 browser_probe 打开页面...'
})

const displayTitle = computed(() => {
  if (viewingKeyframeId.value) {
    const kf = keyframes.value.find((k) => k.id === viewingKeyframeId.value)
    if (kf?.title) return kf.title
  }
  return currentFrameMeta.value?.title || activeSession.value?.title || ''
})

const displayProfile = computed(() => {
  if (viewingKeyframeId.value) {
    const kf = keyframes.value.find((k) => k.id === viewingKeyframeId.value)
    if (kf?.profile) return kf.profile
  }
  return currentFrameMeta.value?.profile || activeSession.value?.profile || ''
})

const displayAction = computed(() => {
  if (viewingKeyframeId.value) {
    const kf = keyframes.value.find((k) => k.id === viewingKeyframeId.value)
    return kf ? `历史关键帧 · ${kf.action || kf.reason || 'snapshot'}` : '历史关键帧回看'
  }
  return currentFrameMeta.value?.action || activeSession.value?.action || ''
})

function shortHost(raw?: string): string {
  if (!raw) return 'about:blank'
  try {
    const u = new URL(raw)
    return `${u.host}${u.pathname === '/' ? '' : u.pathname}`.slice(0, 42)
  } catch {
    return raw.slice(0, 42)
  }
}

function formatBytes(n?: number): string {
  if (!n || n <= 0) return '0 B'
  if (n < 1024) return `${n} B`
  return `${(n / 1024).toFixed(1)} KB`
}

function initRenderer() {
  const canvas = canvasRef.value
  if (!canvas || worker) return
  if (typeof canvas.transferControlToOffscreen === 'function' && typeof Worker !== 'undefined') {
    try {
      const offscreen = canvas.transferControlToOffscreen()
      const w = new Worker(new URL('../workers/browserFrameWorker.ts', import.meta.url), {
        type: 'module',
      })
      w.postMessage({ type: 'init', canvas: offscreen }, [offscreen])
      worker = w
      usingWorker.value = true
      return
    } catch {
      // Fallback cleanly to main-thread createImageBitmap rendering.
    }
  }
  usingWorker.value = false
}

async function renderMainThreadLoop() {
  if (mainThreadRendering) return
  const canvas = canvasRef.value
  if (!canvas) return
  const ctx = canvas.getContext('2d', { alpha: false })
  if (!ctx) return

  mainThreadRendering = true
  try {
    while (mainThreadPending) {
      const buf = mainThreadPending
      mainThreadPending = null
      const blob = new Blob([buf], { type: 'image/jpeg' })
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
    }
  } catch {
    // Ignore transient decode failure on partial/invalid frame.
  } finally {
    mainThreadRendering = false
  }
}

function pushJpegToRenderer(jpegBytes: Uint8Array) {
  // Keep a lightweight copy of raw JPEG bytes so "Download screenshot" exports raw JPEG Blob
  // directly without ever calling canvas.toDataURL().
  lastRawJpeg = jpegBytes.slice()
  hasRenderedFrame.value = true

  // Transferable ArrayBuffer for zero-copy handoff to Worker.
  const transferCopy = jpegBytes.slice()
  if (worker) {
    worker.postMessage(
      { type: 'frame', buffer: transferCopy.buffer, mimeType: 'image/jpeg' },
      [transferCopy.buffer],
    )
    return
  }
  mainThreadPending = transferCopy.buffer
  void renderMainThreadLoop()
}

function parseBinaryFrame(buf: ArrayBuffer): { meta: BrowserLiveFrameMeta; jpeg: Uint8Array } | null {
  const bytes = new Uint8Array(buf)
  let sepIdx = -1
  for (let i = 0; i < bytes.length - 1; i++) {
    if (bytes[i] === 0x0a && bytes[i + 1] === 0x0a) {
      sepIdx = i
      break
    }
  }
  if (sepIdx <= 0 || sepIdx + 2 >= bytes.length) {
    return null
  }
  try {
    const headerText = textDecoder.decode(bytes.subarray(0, sepIdx))
    const meta = JSON.parse(headerText) as BrowserLiveFrameMeta
    const jpeg = bytes.subarray(sepIdx + 2)
    return { meta, jpeg }
  } catch {
    return null
  }
}

function sendControl(payload: Record<string, unknown>) {
  if (!ws || ws.readyState !== WebSocket.OPEN) return
  try {
    ws.send(JSON.stringify(payload))
  } catch {
    // Ignore write failure while closing.
  }
}

function selectSession(sessionId: string) {
  viewingKeyframeId.value = null
  selectedSessionId.value = sessionId
  sendControl({ type: 'select_session', session_id: sessionId })
}

function togglePause() {
  viewingKeyframeId.value = null
  paused.value = !paused.value
  sendControl({ type: 'pause', paused: paused.value })
}

async function inspectKeyframe(kf: BrowserLiveKeyframeSummary) {
  viewingKeyframeId.value = kf.id
  try {
    const raw = await getTaskBrowserKeyframeBytes(props.taskId, kf.id)
    const jpeg = new Uint8Array(raw)
    currentFrameMeta.value = {
      type: 'frame',
      task_id: kf.task_id,
      session_id: kf.session_id,
      seq: 0,
      timestamp: kf.captured_at,
      url: kf.url,
      title: kf.title,
      profile: kf.profile,
      action: kf.action || kf.reason,
      width: kf.width,
      height: kf.height,
      format: 'jpeg',
      bytes: jpeg.byteLength,
      live: false,
      keyframe_id: kf.id,
    }
    pushJpegToRenderer(jpeg)
  } catch (err) {
    statusError.value = err instanceof Error ? err.message : '加载关键帧失败'
  }
}

function returnToLive() {
  viewingKeyframeId.value = null
  if (paused.value) {
    paused.value = false
    sendControl({ type: 'pause', paused: false })
  } else {
    sendControl({ type: 'select_session', session_id: selectedSessionId.value })
  }
}

function downloadCurrentFrame() {
  if (!lastRawJpeg || lastRawJpeg.byteLength === 0) return
  const blob = new Blob([lastRawJpeg.buffer as ArrayBuffer], { type: 'image/jpeg' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  const ts = new Date().toISOString().replace(/[:.]/g, '-')
  a.href = url
  a.download = `gatepilot-${props.taskId}-${ts}.jpg`
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  URL.revokeObjectURL(url)
}

function clearReconnectTimer() {
  if (reconnectTimer) {
    clearTimeout(reconnectTimer)
    reconnectTimer = null
  }
}

function closeWS() {
  clearReconnectTimer()
  if (ws) {
    const cur = ws
    ws = null
    try {
      cur.onopen = null
      cur.onmessage = null
      cur.onerror = null
      cur.onclose = null
      cur.close()
    } catch {
      // ignore
    }
  }
}

function scheduleReconnect() {
  if (unmounted || wsStatus.value === 'limit_reached') return
  clearReconnectTimer()
  const delay = Math.min(8000, 1000 * Math.pow(2, Math.min(reconnectAttempt, 3)))
  reconnectAttempt++
  reconnectTimer = setTimeout(() => {
    if (!unmounted) connectWS()
  }, delay)
}

async function refreshState() {
  try {
    const snap = await getTaskBrowserState(props.taskId)
    stateSnapshot.value = snap
    if (!hasRenderedFrame.value && snap.keyframes.length > 0 && snap.sessions.length === 0) {
      const latest = snap.keyframes[snap.keyframes.length - 1]
      if (latest) {
        await inspectKeyframe(latest)
      }
    }
  } catch {
    // Non-fatal; WS state push will reconcile once connected.
  }
}

function connectWS() {
  closeWS()
  wsStatus.value = 'connecting'
  statusError.value = ''

  const url = buildTaskBrowserWSUrl(props.taskId, selectedSessionId.value || undefined)
  const sock = new WebSocket(url)
  sock.binaryType = 'arraybuffer'
  ws = sock

  sock.onopen = () => {
    if (ws !== sock) return
    reconnectAttempt = 0
    wsStatus.value = 'connected'
    statusError.value = ''
    if (paused.value) {
      sendControl({ type: 'pause', paused: true })
    }
  }

  sock.onmessage = (ev: MessageEvent) => {
    if (ws !== sock) return
    if (typeof ev.data === 'string') {
      try {
        const msg = JSON.parse(ev.data) as Partial<BrowserLiveStateSnapshot> & {
          code?: string
          error?: string
        }
        if (msg && msg.type === 'error' && msg.code === 'observer_limit_reached') {
          wsStatus.value = 'limit_reached'
          statusError.value = msg.error || '当前浏览器实时观察连接数已达上限，请关闭多余标签页后重试'
          clearReconnectTimer()
          return
        }
        if (msg && msg.type === 'state') {
          const snap = msg as BrowserLiveStateSnapshot
          stateSnapshot.value = snap
          if (snap.last_error) {
            statusError.value = snap.last_error
          } else if (wsStatus.value === 'connected') {
            statusError.value = ''
          }
        }
      } catch {
        // ignore malformed control JSON
      }
      return
    }
    if (ev.data instanceof ArrayBuffer) {
      if (viewingKeyframeId.value) {
        return
      }
      const parsed = parseBinaryFrame(ev.data)
      if (!parsed) return
      currentFrameMeta.value = parsed.meta
      receivedFrames.value++
      fpsWindowCount++
      pushJpegToRenderer(parsed.jpeg)
    }
  }

  sock.onerror = () => {
    if (ws !== sock || wsStatus.value === 'limit_reached') return
    statusError.value = '浏览器实时观测连接中断，正在自动重连...'
  }

  sock.onclose = (ev: CloseEvent) => {
    if (ws !== sock) return
    ws = null
    if (ev.code === 4429 || wsStatus.value === 'limit_reached') {
      wsStatus.value = 'limit_reached'
      if (!statusError.value) {
        statusError.value = '当前浏览器实时观察连接数已达上限，请关闭多余标签页后点击右上角重试'
      }
      clearReconnectTimer()
      return
    }
    if (ev.code === 1008) {
      wsStatus.value = 'disconnected'
      statusError.value = '网络背压超时已断开，点击重连恢复'
      scheduleReconnect()
      return
    }
    wsStatus.value = 'disconnected'
    scheduleReconnect()
  }
}

function manualReconnect() {
  reconnectAttempt = 0
  wsStatus.value = 'connecting'
  statusError.value = ''
  connectWS()
  void refreshState()
}

watch(
  () => props.taskId,
  () => {
    selectedSessionId.value = ''
    viewingKeyframeId.value = null
    paused.value = false
    hasRenderedFrame.value = false
    currentFrameMeta.value = null
    lastRawJpeg = null
    if (worker) {
      worker.postMessage({ type: 'clear' })
    }
    connectWS()
    void refreshState()
  },
)

onMounted(() => {
  unmounted = false
  initRenderer()
  fpsTimer = setInterval(() => {
    measuredFps.value = fpsWindowCount
    fpsWindowCount = 0
  }, 1000)
  connectWS()
  void refreshState()
})

onBeforeUnmount(() => {
  unmounted = true
  closeWS()
  if (fpsTimer) {
    clearInterval(fpsTimer)
    fpsTimer = null
  }
  if (worker) {
    worker.terminate()
    worker = null
  }
  lastRawJpeg = null
})
</script>

<template>
  <Card :padded="false" class="overflow-hidden">
    <!-- 顶部标题栏 + Session 标签切换 + 操作控制 -->
    <div class="flex flex-wrap items-center justify-between gap-2.5 border-b border-neutral-200 bg-white px-4 py-3">
      <div class="flex flex-wrap items-center gap-2">
        <Monitor class="h-4 w-4 text-neutral-800" />
        <h2 class="text-sm font-semibold text-neutral-950">远程浏览器只读观察</h2>
        <Badge variant="slate" class="gap-1 text-[11px]">
          <Eye class="h-3 w-3" />
          <span>仅观察 · 不可交互</span>
        </Badge>
        <Badge v-if="isLiveStreaming" variant="emerald" class="gap-1 text-[11px]">
          <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-emerald-500" />
          <span>LIVE</span>
        </Badge>
        <Badge v-else-if="viewingKeyframeId" variant="amber" class="gap-1 text-[11px]">
          <Camera class="h-3 w-3" />
          <span>关键帧回看</span>
        </Badge>
        <Badge v-else-if="wsStatus === 'connected'" variant="outline" class="text-[11px]">
          已连接 · 空闲
        </Badge>
        <Badge v-else-if="wsStatus === 'limit_reached'" variant="amber" class="text-[11px]">
          连接数已达上限
        </Badge>
        <Badge v-else variant="amber" class="text-[11px]">
          {{ wsStatus === 'connecting' ? '连接中...' : '重连中' }}
        </Badge>
      </div>

      <div class="flex flex-wrap items-center gap-1.5 text-xs">
        <span
          v-if="stateSnapshot?.config"
          class="hidden rounded-md border border-neutral-200 bg-neutral-50 px-2 py-1 font-mono-code text-[11px] text-neutral-600 sm:inline-flex"
        >
          上限 {{ stateSnapshot.config.fps }} FPS · ≤{{ stateSnapshot.config.max_width }}×{{ stateSnapshot.config.max_height }} · Q{{ stateSnapshot.config.jpeg_quality }}
        </span>
        <Button v-if="viewingKeyframeId" size="sm" variant="primary" @click="returnToLive">
          <RotateCcw class="h-3.5 w-3.5" />
          <span>回到实时</span>
        </Button>
        <Button size="sm" variant="outline" @click="togglePause">
          <Play v-if="paused" class="h-3.5 w-3.5" />
          <Pause v-else class="h-3.5 w-3.5" />
          <span>{{ paused ? '恢复画面' : '暂停画面' }}</span>
        </Button>
        <Button size="sm" variant="outline" :disabled="!hasRenderedFrame" @click="downloadCurrentFrame">
          <Download class="h-3.5 w-3.5" />
          <span>保存原图</span>
        </Button>
        <Button size="sm" variant="ghost" title="重连并刷新状态" @click="manualReconnect">
          <RefreshCw class="h-3.5 w-3.5" />
        </Button>
      </div>
    </div>

    <!-- 活跃 Session 标签栏（仅当存在会话时展示） -->
    <div
      v-if="sessions.length > 0"
      class="flex items-center gap-1.5 overflow-x-auto border-b border-neutral-200 bg-neutral-50 px-3 py-1.5 text-xs"
    >
      <button
        type="button"
        class="inline-flex shrink-0 items-center gap-1.5 rounded-md px-2.5 py-1 transition"
        :class="
          !selectedSessionId && !viewingKeyframeId
            ? 'bg-neutral-900 text-white'
            : 'border border-neutral-200 bg-white text-neutral-700 hover:bg-neutral-100'
        "
        @click="selectSession('')"
      >
        <Radio class="h-3 w-3" />
        <span>自动跟随最新</span>
      </button>
      <button
        v-for="sess in sessions"
        :key="sess.id"
        type="button"
        class="inline-flex max-w-[260px] shrink-0 items-center gap-1.5 rounded-md px-2.5 py-1 transition"
        :class="
          selectedSessionId === sess.id && !viewingKeyframeId
            ? 'bg-neutral-900 text-white'
            : 'border border-neutral-200 bg-white text-neutral-700 hover:bg-neutral-100'
        "
        @click="selectSession(sess.id)"
      >
        <span
          class="h-1.5 w-1.5 shrink-0 rounded-full"
          :class="sess.streaming ? 'bg-emerald-500' : 'bg-neutral-400'"
        />
        <span class="truncate font-mono-code text-[11px]">{{ sess.id }}</span>
        <span class="truncate opacity-75">· {{ shortHost(sess.url) }}</span>
      </button>
    </div>

    <!-- 仿真只读地址栏（无输入框、无导航按钮、禁止远程视口修改） -->
    <div class="flex flex-wrap items-center gap-2 border-b border-neutral-200 bg-neutral-50/70 px-4 py-2 text-xs">
      <div
        class="flex min-w-0 flex-1 items-center gap-2 rounded-lg border border-neutral-200 bg-white px-2.5 py-1.5 text-neutral-700"
      >
        <Lock class="h-3.5 w-3.5 shrink-0 text-neutral-400" />
        <Globe class="h-3.5 w-3.5 shrink-0 text-neutral-400" />
        <span class="truncate font-mono-code text-[11px] text-neutral-800" :title="displayURL">
          {{ displayURL }}
        </span>
        <span v-if="displayTitle" class="hidden shrink-0 truncate text-[11px] text-neutral-400 md:inline">
          — {{ displayTitle }}
        </span>
      </div>

      <div class="flex flex-wrap items-center gap-1.5 font-mono-code text-[11px] text-neutral-500">
        <Badge v-if="displayProfile" variant="outline" class="font-mono-code text-[10px]">
          {{ displayProfile }}
        </Badge>
        <span v-if="currentFrameMeta?.width && currentFrameMeta?.height">
          {{ currentFrameMeta.width }}×{{ currentFrameMeta.height }}
        </span>
        <span v-if="currentFrameMeta?.bytes">· {{ formatBytes(currentFrameMeta.bytes) }}</span>
        <span v-if="isLiveStreaming">· {{ measuredFps }} fps</span>
        <span v-if="usingWorker" class="hidden sm:inline">· Worker</span>
      </div>
    </div>

    <div
      v-if="statusError"
      class="border-b border-amber-200 bg-amber-50 px-4 py-1.5 text-xs text-amber-800"
    >
      {{ statusError }}
    </div>

    <!-- 中间画面区（纯只读画布，CSS 等比缩放，不向后端发 resize/键鼠事件） -->
    <div class="relative flex min-h-[360px] items-center justify-center bg-neutral-950 p-3 sm:min-h-[460px]">
      <canvas
        ref="canvasRef"
        v-show="hasRenderedFrame"
        class="pointer-events-none max-h-[640px] max-w-full select-none rounded border border-neutral-800 bg-white shadow-sm object-contain"
      />

      <div v-if="!hasRenderedFrame" class="w-full max-w-md py-8">
        <EmptyState
          title="尚无浏览器画面"
          description="当该任务的 Worker 执行 browser_probe（L1/L2 浏览器探测）时，此处将自动通过 WebSocket 二进制流展示只读画面，并保留关键帧供事后回看。"
        />
      </div>

      <!-- 底部当前执行动作浮层 -->
      <div
        v-if="hasRenderedFrame && displayAction"
        class="pointer-events-none absolute bottom-4 left-4 right-4 flex items-center justify-between gap-2"
      >
        <div
          class="inline-flex max-w-full items-center gap-2 rounded-md bg-neutral-900/85 px-2.5 py-1 text-[11px] text-neutral-100 backdrop-blur-xs"
        >
          <span
            class="h-1.5 w-1.5 shrink-0 rounded-full"
            :class="viewingKeyframeId ? 'bg-amber-400' : 'bg-emerald-400'"
          />
          <span class="truncate font-mono-code">{{ displayAction }}</span>
        </div>
        <div
          v-if="currentFrameMeta?.timestamp"
          class="hidden items-center gap-1 rounded-md bg-neutral-900/75 px-2 py-1 font-mono-code text-[10px] text-neutral-300 sm:inline-flex"
        >
          <Clock class="h-3 w-3" />
          <span>{{ formatTime(currentFrameMeta.timestamp) }}</span>
        </div>
      </div>
    </div>

    <!-- 底部内存关键帧时间轴 -->
    <div class="border-t border-neutral-200 bg-white px-4 py-3">
      <div class="mb-2 flex items-center justify-between text-xs">
        <div class="flex items-center gap-2 font-medium text-neutral-800">
          <Camera class="h-3.5 w-3.5 text-neutral-500" />
          <span>本次任务关键帧回放（内存环）</span>
          <Badge variant="slate" class="font-mono-code text-[10px]">
            {{ keyframes.length }} / 20
          </Badge>
        </div>
        <span class="font-mono-code text-[11px] text-neutral-400">
          累计接收 {{ receivedFrames }} 帧 · 观察者 {{ stateSnapshot?.observers ?? 0 }}
        </span>
      </div>

      <div v-if="keyframes.length === 0" class="text-xs text-neutral-400">
        暂无关键帧记录（每次 browser_probe 结束会自动留存一帧原图）。
      </div>
      <div v-else class="flex items-stretch gap-2 overflow-x-auto pb-1">
        <button
          v-for="kf in keyframes"
          :key="kf.id"
          type="button"
          class="flex w-44 shrink-0 flex-col gap-1 rounded-lg border p-2 text-left transition"
          :class="
            viewingKeyframeId === kf.id
              ? 'border-neutral-900 bg-neutral-900 text-white'
              : 'border-neutral-200 bg-neutral-50 text-neutral-800 hover:border-neutral-400 hover:bg-white'
          "
          @click="inspectKeyframe(kf)"
        >
          <div class="flex items-center justify-between gap-1 font-mono-code text-[10px] opacity-80">
            <span>{{ formatTime(kf.captured_at) }}</span>
            <span>{{ formatBytes(kf.bytes) }}</span>
          </div>
          <div class="truncate text-[11px] font-medium" :title="kf.url">
            {{ shortHost(kf.url) }}
          </div>
          <div class="truncate font-mono-code text-[10px] opacity-75">
            {{ kf.action || kf.reason || 'snapshot' }}
          </div>
        </button>
      </div>
    </div>
  </Card>
</template>
