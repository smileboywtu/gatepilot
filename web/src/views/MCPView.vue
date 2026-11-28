<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  Activity,
  AlertCircle,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Code2,
  Edit3,
  Globe,
  KeyRound,
  Plug,
  Plus,
  RefreshCw,
  Save,
  Trash2,
  Wrench,
  X,
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import Select from '@/components/ui/Select.vue'
import Dialog from '@/components/ui/Dialog.vue'
import {
  createMCPServer,
  deleteMCPServer,
  listMCPServers,
  syncMCPServer,
  testMCPServer,
  updateMCPServer,
} from '@/api/client'
import type { MCPServer, MCPServerInput, MCPTransport } from '@/api/types'

interface HeaderRow {
  key: string
  value: string
}

const loading = ref(false)
const errorMsg = ref('')
const feedbackMsg = ref('')
const servers = ref<MCPServer[]>([])

const togglingId = ref<string | null>(null)
const syncingId = ref<string | null>(null)
const testingId = ref<string | null>(null)
const deletingId = ref<string | null>(null)

const expandedToolsServer = ref<Record<string, boolean>>({})
const expandedSchemas = ref<Record<string, boolean>>({})

// 添加/编辑弹窗状态
const modalOpen = ref(false)
const editingServer = ref<MCPServer | null>(null)
const saving = ref(false)
const modalError = ref('')

const formName = ref('')
const formTransport = ref<MCPTransport>('http')
const formUrl = ref('')
const formHeaders = ref<HeaderRow[]>([])
const formEnabled = ref(true)

const transportOptions = [
  { value: 'http', label: 'Streamable HTTP（推荐 · JSON-RPC POST）' },
  { value: 'sse', label: 'Legacy SSE（旧版 SSE 长连接）' },
]

const enabledServerCount = computed(() => servers.value.filter((s) => s.enabled).length)
const totalToolCount = computed(() =>
  servers.value.reduce((acc, s) => acc + (s.tools?.length ?? 0), 0),
)

async function loadServers() {
  loading.value = true
  errorMsg.value = ''
  try {
    servers.value = await listMCPServers()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '加载 MCP 服务列表失败'
  } finally {
    loading.value = false
  }
}

function openCreate() {
  editingServer.value = null
  modalError.value = ''
  formName.value = ''
  formTransport.value = 'http'
  formUrl.value = ''
  formHeaders.value = [{ key: 'Authorization', value: '' }]
  formEnabled.value = true
  modalOpen.value = true
}

function openEdit(server: MCPServer) {
  editingServer.value = server
  modalError.value = ''
  formName.value = server.name
  formTransport.value = server.transport || 'http'
  formUrl.value = server.url
  const entries = Object.entries(server.headers ?? {})
  formHeaders.value = entries.map(([key, value]) => ({ key, value }))
  formEnabled.value = server.enabled
  modalOpen.value = true
}

function addHeaderRow() {
  formHeaders.value = [...formHeaders.value, { key: '', value: '' }]
}

function removeHeaderRow(index: number) {
  formHeaders.value = formHeaders.value.filter((_, idx) => idx !== index)
}

function buildHeadersMap(): Record<string, string> {
  const result: Record<string, string> = {}
  for (const row of formHeaders.value) {
    const k = row.key.trim()
    const v = row.value.trim()
    if (k && v) {
      result[k] = v
    }
  }
  return result
}

async function handleSave() {
  modalError.value = ''
  const name = formName.value.trim()
  const url = formUrl.value.trim()
  if (!name) {
    modalError.value = '请填写 MCP 服务名称'
    return
  }
  if (!url || (!url.startsWith('http://') && !url.startsWith('https://'))) {
    modalError.value = '请填写有效的 HTTP 或 HTTPS 服务地址'
    return
  }

  saving.value = true
  try {
    const headers = buildHeadersMap()
    const payload: MCPServerInput = {
      name,
      transport: formTransport.value,
      url,
      headers: Object.keys(headers).length > 0 ? headers : undefined,
      enabled: formEnabled.value,
    }
    if (editingServer.value) {
      await updateMCPServer(editingServer.value.id, payload)
      feedbackMsg.value = `已更新 MCP 服务「${name}」`
    } else {
      await createMCPServer(payload)
      feedbackMsg.value = `已添加 MCP 服务「${name}」，可点击「同步工具」拉取远端工具清单`
    }
    modalOpen.value = false
    await loadServers()
  } catch (err) {
    modalError.value = err instanceof Error ? err.message : '保存 MCP 服务失败'
  } finally {
    saving.value = false
  }
}

async function handleToggle(server: MCPServer) {
  togglingId.value = server.id
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    await updateMCPServer(server.id, {
      name: server.name,
      transport: server.transport,
      url: server.url,
      headers: server.headers,
      enabled: !server.enabled,
    })
    feedbackMsg.value = `MCP 服务「${server.name}」已${!server.enabled ? '启用' : '停用'}`
    await loadServers()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '切换服务启用状态失败'
  } finally {
    togglingId.value = null
  }
}

async function handleSync(server: MCPServer) {
  syncingId.value = server.id
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    const synced = await syncMCPServer(server.id)
    const count = synced.tools?.length ?? 0
    feedbackMsg.value = `已同步「${server.name}」，共发现 ${count} 个 MCP 远端工具`
    expandedToolsServer.value = { ...expandedToolsServer.value, [server.id]: true }
    await loadServers()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '同步 MCP 工具失败'
    await loadServers()
  } finally {
    syncingId.value = null
  }
}

async function handleTest(server: MCPServer) {
  testingId.value = server.id
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    const res = await testMCPServer(server.id)
    if (res.ok) {
      const latencyText = typeof res.latency_ms === 'number' ? `，延迟 ${res.latency_ms} ms` : ''
      const countText = typeof res.tool_count === 'number' ? `，发现 ${res.tool_count} 个工具` : ''
      feedbackMsg.value = `连通性测试通过：「${server.name}」${countText}${latencyText}`
    } else {
      errorMsg.value = `连通性测试失败：「${server.name}」${res.message ? ` - ${res.message}` : ''}`
    }
    await loadServers()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '测试连通性失败'
    await loadServers()
  } finally {
    testingId.value = null
  }
}

async function handleDelete(server: MCPServer) {
  if (!window.confirm(`确定删除 MCP 服务「${server.name}」及其已同步的工具吗？`)) return
  deletingId.value = server.id
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    await deleteMCPServer(server.id)
    feedbackMsg.value = `已删除 MCP 服务「${server.name}」`
    await loadServers()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '删除 MCP 服务失败'
  } finally {
    deletingId.value = null
  }
}

function toggleToolsPanel(serverId: string) {
  expandedToolsServer.value = {
    ...expandedToolsServer.value,
    [serverId]: !expandedToolsServer.value[serverId],
  }
}

function toggleToolSchema(toolKey: string) {
  expandedSchemas.value = {
    ...expandedSchemas.value,
    [toolKey]: !expandedSchemas.value[toolKey],
  }
}

function formatSchema(schema?: Record<string, unknown>): string {
  if (!schema || Object.keys(schema).length === 0) return '{}'
  return JSON.stringify(schema, null, 2)
}

function formatSyncTime(ts?: string | null): string {
  if (!ts) return '尚未同步'
  const date = new Date(ts)
  if (Number.isNaN(date.getTime())) return ts
  return date.toLocaleString('zh-CN', { hour12: false })
}

function transportLabel(transport: MCPTransport): string {
  return transport === 'sse' ? 'Legacy SSE' : 'Streamable HTTP'
}

onMounted(() => {
  loadServers()
})
</script>

<template>
  <div class="space-y-6">
    <!-- 顶部标题栏 -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold text-slate-100">MCP 服务接入</h1>
        <p class="mt-0.5 text-xs text-slate-400">
          接入外部 Model Context Protocol 工具服务（支持 Streamable HTTP 与 Legacy SSE），同步后自动供红队 Worker 编排调用
        </p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <Badge variant="emerald">已启用 {{ enabledServerCount }} / {{ servers.length }}</Badge>
        <Badge variant="cyan">已同步工具 {{ totalToolCount }} 个</Badge>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadServers">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>刷新</span>
        </Button>
        <Button variant="primary" size="sm" @click="openCreate">
          <Plus class="h-4 w-4" />
          <span>添加 MCP 服务</span>
        </Button>
      </div>
    </div>

    <!-- 全局反馈提示 -->
    <div
      v-if="errorMsg"
      class="flex items-start gap-2 rounded-xl border border-red-500/40 bg-red-500/10 px-4 py-3 text-xs text-red-300"
    >
      <AlertCircle class="mt-0.5 h-4 w-4 shrink-0 text-red-400" />
      <span>{{ errorMsg }}</span>
    </div>
    <div
      v-if="feedbackMsg"
      class="flex items-start gap-2 rounded-xl border border-emerald-500/40 bg-emerald-500/10 px-4 py-3 text-xs text-emerald-300"
    >
      <CheckCircle2 class="mt-0.5 h-4 w-4 shrink-0 text-emerald-400" />
      <span>{{ feedbackMsg }}</span>
    </div>

    <!-- 空状态 -->
    <Card
      v-if="!loading && servers.length === 0"
      class="flex flex-col items-center justify-center space-y-3 py-14 text-center"
    >
      <div class="flex h-12 w-12 items-center justify-center rounded-2xl border border-cyan-500/30 bg-cyan-500/10 text-cyan-400">
        <Plug class="h-6 w-6" />
      </div>
      <div class="space-y-1">
        <h2 class="text-sm font-semibold text-slate-100">尚未接入任何 MCP 服务</h2>
        <p class="max-w-md text-xs text-slate-400">
          通过 Streamable HTTP 或 Legacy SSE 协议连接外部情报查询、指纹识别、浏览器自动化等 MCP 工具服务。
        </p>
      </div>
      <Button variant="primary" size="sm" @click="openCreate">
        <Plus class="h-4 w-4" />
        <span>立即添加 MCP 服务</span>
      </Button>
    </Card>

    <!-- 服务卡片网格 -->
    <div v-else class="grid grid-cols-1 gap-4 xl:grid-cols-2">
      <Card
        v-for="server in servers"
        :key="server.id"
        class="flex flex-col justify-between space-y-4 transition-colors"
        :class="!server.enabled ? 'opacity-70' : 'hover:border-cyan-500/35'"
      >
        <div class="space-y-3">
          <!-- 头部：名称、协议徽章、健康状态与启用开关 -->
          <div class="flex items-start justify-between gap-3">
            <div class="min-w-0 space-y-1.5">
              <div class="flex flex-wrap items-center gap-2">
                <Plug class="h-4 w-4 shrink-0 text-cyan-400" />
                <span class="truncate text-sm font-semibold text-slate-100">{{ server.name }}</span>
                <Badge :variant="server.transport === 'sse' ? 'purple' : 'cyan'" class="text-[10px]">
                  {{ transportLabel(server.transport) }}
                </Badge>
                <Badge
                  v-if="server.healthy"
                  variant="emerald"
                  class="text-[10px]"
                >
                  健康
                </Badge>
                <Badge
                  v-else-if="server.last_error"
                  variant="coral"
                  class="text-[10px]"
                >
                  异常
                </Badge>
                <Badge v-else variant="slate" class="text-[10px]">未同步</Badge>
              </div>

              <div class="flex items-center gap-1.5 font-mono-code text-xs text-slate-400">
                <Globe class="h-3.5 w-3.5 shrink-0 text-slate-500" />
                <span class="truncate" :title="server.url">{{ server.url }}</span>
              </div>
            </div>

            <!-- 启用开关 -->
            <div class="flex shrink-0 items-center gap-2">
              <Badge variant="outline" class="font-mono-code text-[10px]">
                {{ server.tools?.length ?? 0 }} 个工具
              </Badge>
              <button
                type="button"
                role="switch"
                :aria-checked="server.enabled"
                :disabled="togglingId === server.id"
                :title="server.enabled ? '点击停用' : '点击启用'"
                class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors cursor-pointer"
                :class="
                  server.enabled
                    ? 'border-emerald-500/60 bg-emerald-500/30'
                    : 'border-[#334155] bg-[#020617]'
                "
                @click="handleToggle(server)"
              >
                <span
                  class="inline-block h-3.5 w-3.5 rounded-full transition-transform"
                  :class="server.enabled ? 'translate-x-4 bg-emerald-300' : 'translate-x-0.5 bg-slate-500'"
                />
              </button>
            </div>
          </div>

          <!-- 请求头与同步元信息 -->
          <div class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-[#1E293B] bg-[#020617]/70 px-3 py-2 text-[11px] text-slate-400">
            <div class="flex flex-wrap items-center gap-1.5">
              <KeyRound class="h-3.5 w-3.5 text-slate-500" />
              <template v-if="server.headers && Object.keys(server.headers).length > 0">
                <span
                  v-for="(val, key) in server.headers"
                  :key="key"
                  class="rounded border border-[#1E293B] bg-[#0F172A] px-1.5 py-0.5 font-mono-code text-[10px] text-slate-300"
                >
                  {{ key }}: {{ val }}
                </span>
              </template>
              <span v-else class="text-slate-500">无自定义请求头</span>
            </div>
            <span class="shrink-0 text-[10px] text-slate-500">
              最近同步：{{ formatSyncTime(server.last_sync_at) }}
            </span>
          </div>

          <!-- 最近错误信息 -->
          <div
            v-if="server.last_error"
            class="rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-2 font-mono-code text-[11px] text-red-300"
          >
            最近错误：{{ server.last_error }}
          </div>

          <!-- 可折叠已同步工具列表 -->
          <div class="border-t border-[#1E293B] pt-2.5">
            <button
              type="button"
              class="inline-flex items-center gap-1.5 text-xs font-medium text-slate-300 hover:text-cyan-300 cursor-pointer"
              @click="toggleToolsPanel(server.id)"
            >
              <Wrench class="h-3.5 w-3.5 text-cyan-400" />
              <span>
                {{
                  expandedToolsServer[server.id]
                    ? `收起已同步工具（${server.tools?.length ?? 0}）`
                    : `展开已同步工具（${server.tools?.length ?? 0}）`
                }}
              </span>
              <ChevronUp v-if="expandedToolsServer[server.id]" class="h-3.5 w-3.5" />
              <ChevronDown v-else class="h-3.5 w-3.5" />
            </button>

            <div v-if="expandedToolsServer[server.id]" class="mt-2.5 space-y-2">
              <div
                v-if="!server.tools || server.tools.length === 0"
                class="rounded-lg border border-dashed border-[#1E293B] px-3 py-3 text-center text-xs text-slate-500"
              >
                暂未同步到远端工具，请点击下方「同步工具」获取工具清单。
              </div>

              <div
                v-for="tool in server.tools"
                :key="tool.qualified_name"
                class="space-y-1.5 rounded-lg border border-[#1E293B] bg-[#020617]/80 p-2.5"
              >
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <div class="min-w-0">
                    <div class="truncate font-mono-code text-xs font-medium text-cyan-300">
                      {{ tool.qualified_name }}
                    </div>
                    <div class="font-mono-code text-[10px] text-slate-500">
                      原始工具名：{{ tool.name }}
                    </div>
                  </div>
                  <button
                    type="button"
                    class="inline-flex items-center gap-1 rounded-md border border-[#1E293B] px-2 py-0.5 text-[10px] text-slate-400 hover:border-cyan-500/40 hover:text-cyan-300 cursor-pointer"
                    @click="toggleToolSchema(`${server.id}:${tool.qualified_name}`)"
                  >
                    <Code2 class="h-3 w-3" />
                    <span>
                      {{ expandedSchemas[`${server.id}:${tool.qualified_name}`] ? '收起 Schema' : 'Schema' }}
                    </span>
                  </button>
                </div>

                <p v-if="tool.description" class="text-[11px] leading-relaxed text-slate-400">
                  {{ tool.description }}
                </p>

                <pre
                  v-if="expandedSchemas[`${server.id}:${tool.qualified_name}`]"
                  class="max-h-48 overflow-auto rounded-md border border-[#1E293B] bg-[#0F172A]/80 p-2 font-mono-code text-[10px] text-slate-300"
                >{{ formatSchema(tool.input_schema) }}</pre>
              </div>
            </div>
          </div>
        </div>

        <!-- 底部操作栏 -->
        <div class="flex flex-wrap items-center justify-end gap-1.5 border-t border-[#1E293B] pt-3">
          <Button
            variant="cyan"
            size="sm"
            :disabled="syncingId === server.id"
            @click="handleSync(server)"
          >
            <RefreshCw class="h-3.5 w-3.5" :class="syncingId === server.id && 'animate-spin'" />
            <span>{{ syncingId === server.id ? '同步中...' : '同步工具' }}</span>
          </Button>
          <Button
            variant="outline"
            size="sm"
            :disabled="testingId === server.id"
            @click="handleTest(server)"
          >
            <Activity class="h-3.5 w-3.5" />
            <span>{{ testingId === server.id ? '测试中...' : '测试连通' }}</span>
          </Button>
          <Button variant="ghost" size="sm" @click="openEdit(server)">
            <Edit3 class="h-3.5 w-3.5" />
            <span>编辑</span>
          </Button>
          <Button
            variant="ghost"
            size="sm"
            class="text-red-400 hover:bg-red-500/10 hover:text-red-300"
            :disabled="deletingId === server.id"
            @click="handleDelete(server)"
          >
            <Trash2 class="h-3.5 w-3.5" />
            <span>删除</span>
          </Button>
        </div>
      </Card>
    </div>

    <!-- 添加 / 编辑 MCP 服务弹窗 -->
    <Dialog
      :open="modalOpen"
      :title="editingServer ? `编辑 MCP 服务 · ${editingServer.name}` : '添加 MCP 服务'"
      description="配置远端 MCP 服务协议、接入地址与认证请求头，保存后可一键同步工具列表"
      max-width-class="max-w-2xl"
      @close="modalOpen = false"
    >
      <div class="space-y-4">
        <div
          v-if="modalError"
          class="rounded-lg border border-red-500/40 bg-red-500/10 px-3.5 py-2.5 text-xs text-red-300"
        >
          {{ modalError }}
        </div>

        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">
              服务名称 <span class="text-red-400">*</span>
            </label>
            <Input v-model="formName" placeholder="例如：威胁情报 MCP / 指纹识别服务" />
          </div>
          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">传输协议</label>
            <Select v-model="formTransport" :options="transportOptions" />
          </div>
        </div>

        <div>
          <label class="mb-1.5 block text-xs font-medium text-slate-200">
            服务地址 URL <span class="text-red-400">*</span>
          </label>
          <Input
            v-model="formUrl"
            placeholder="例如：https://mcp.example.com/mcp 或 http://127.0.0.1:8088/sse"
            class="font-mono-code"
          />
        </div>

        <!-- 自定义请求头动态增删行 -->
        <div class="space-y-2">
          <div class="flex items-center justify-between">
            <label class="text-xs font-medium text-slate-200">自定义请求头（可选）</label>
            <Button variant="outline" size="sm" @click="addHeaderRow">
              <Plus class="h-3.5 w-3.5" />
              <span>添加请求头</span>
            </Button>
          </div>

          <div v-if="formHeaders.length === 0" class="rounded-lg border border-dashed border-[#1E293B] px-3 py-2.5 text-xs text-slate-500">
            暂无自定义请求头，如需鉴权可点击右上角添加（如 <code class="font-mono-code text-slate-300">Authorization</code>）。
          </div>

          <div v-else class="space-y-2">
            <div
              v-for="(row, idx) in formHeaders"
              :key="idx"
              class="flex items-center gap-2"
            >
              <Input
                v-model="row.key"
                placeholder="Header 名称，如 Authorization"
                class="w-2/5 font-mono-code text-xs"
              />
              <Input
                v-model="row.value"
                placeholder="Header 值，如 Bearer sk-..."
                class="flex-1 font-mono-code text-xs"
              />
              <Button
                variant="ghost"
                size="icon"
                class="shrink-0 text-slate-400 hover:bg-red-500/10 hover:text-red-300"
                title="移除此请求头"
                @click="removeHeaderRow(idx)"
              >
                <X class="h-4 w-4" />
              </Button>
            </div>
          </div>
          <p class="text-[11px] text-slate-500">
            敏感请求头（如 Authorization、X-API-Key）在列表中自动脱敏显示；编辑时若未修改脱敏值，将保留原有密钥。
          </p>
        </div>

        <!-- 启用开关 -->
        <div class="flex items-center justify-between rounded-xl border border-[#1E293B] bg-[#020617]/70 px-3.5 py-2.5">
          <div>
            <div class="text-xs font-medium text-slate-200">启用该 MCP 服务</div>
            <div class="text-[11px] text-slate-400">启用后，已同步的远端工具将自动注册到 Worker 工具集合中</div>
          </div>
          <button
            type="button"
            role="switch"
            :aria-checked="formEnabled"
            class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors cursor-pointer"
            :class="
              formEnabled
                ? 'border-emerald-500/60 bg-emerald-500/30'
                : 'border-[#334155] bg-[#020617]'
            "
            @click="formEnabled = !formEnabled"
          >
            <span
              class="inline-block h-3.5 w-3.5 rounded-full transition-transform"
              :class="formEnabled ? 'translate-x-4 bg-emerald-300' : 'translate-x-0.5 bg-slate-500'"
            />
          </button>
        </div>
      </div>

      <template #footer>
        <Button variant="outline" @click="modalOpen = false">取消</Button>
        <Button variant="primary" :disabled="saving" @click="handleSave">
          <Save class="h-4 w-4" />
          <span>{{ saving ? '保存中...' : '保存配置' }}</span>
        </Button>
      </template>
    </Dialog>
  </div>
</template>
