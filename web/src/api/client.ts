import { FALLBACK_PRESETS, FALLBACK_TEMPLATES } from './fallbackData'
import type {
  ActivityEvent,
  AgentProfile,
  AgentTracesResponse,
  ApprovalDecision,
  ApprovalRecord,
  AssetGraphResponse,
  BatchDeleteTaskResult,
  BatchTaskDeletePreview,
  BroadcastItem,
  BrowserLiveStateSnapshot,
  CentralFinding,
  ChatMessage,
  ConstraintItem,
  ConstraintType,
  CreateTaskInput,
  DeleteTaskOptions,
  DeleteTaskResult,
  DetachedConversationRecord,
  FetchLLMModelsInput,
  Finding,
  GoalItem,
  HealthStatus,
  ImportAssetInput,
  ImportAssetResult,
  InterceptConfig,
  InterceptMode,
  LLMConfig,
  LLMModelOption,
  LLMProfile,
  LLMProfilesResponse,
  LLMRouting,
  LLMTestResult,
  LLMUsageResponse,
  MailConfig,
  MailTestResult,
  MCPServer,
  MCPServerInput,
  MCPTestResult,
  PatchFindingPayload,
  PatchFindingResponse,
  ProxyTestResult,
  SearchTestResult,
  SkillItem,
  SystemSettings,
  Task,
  TaskApprovalsResponse,
  TaskAskResponse,
  TaskDeletePreview,
  TaskDetail,
  TaskGoalsResponse,
  TaskGraphResponse,
  TaskHistoryContextResponse,
  TargetSummary,
  TargetWorkspaceResponse,
  TaskQAItem,
  TemplatesResponse,
  ToolSpec,
  TrafficRecord,
} from './types'

const API_TOKEN_STORAGE_KEY = 'gatepilot_api_token'

export function getApiToken(): string {
  try {
    const stored = typeof window !== 'undefined' ? window.localStorage.getItem(API_TOKEN_STORAGE_KEY) : null
    if (stored && stored.trim()) return stored.trim()
  } catch {
    // ignore storage access errors
  }
  const envToken = (import.meta.env.VITE_GATEPILOT_API_TOKEN as string | undefined) || ''
  return envToken.trim()
}

export function setApiToken(token: string): void {
  try {
    if (typeof window === 'undefined') return
    const trimmed = token.trim()
    if (trimmed) {
      window.localStorage.setItem(API_TOKEN_STORAGE_KEY, trimmed)
    } else {
      window.localStorage.removeItem(API_TOKEN_STORAGE_KEY)
    }
  } catch {
    // ignore storage access errors
  }
}

function buildAuthHeaders(extra?: HeadersInit): Record<string, string> {
  const out: Record<string, string> = {}
  if (extra) {
    if (extra instanceof Headers) {
      extra.forEach((v, k) => {
        out[k] = v
      })
    } else if (Array.isArray(extra)) {
      for (const [k, v] of extra) {
        out[k] = v
      }
    } else {
      Object.assign(out, extra)
    }
  }
  const token = getApiToken()
  if (token && !out.Authorization && !out.authorization) {
    out.Authorization = `Bearer ${token}`
  }
  return out
}

async function requestJson<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    ...init,
    headers: buildAuthHeaders({
      'Content-Type': 'application/json',
      ...(init?.headers && !(init.headers instanceof Headers) && !Array.isArray(init.headers)
        ? (init.headers as Record<string, string>)
        : {}),
    }),
  })

  if (!res.ok) {
    let message = `请求失败（HTTP ${res.status}）`
    try {
      const payload = (await res.json()) as { error?: string; message?: string }
      if (payload.error || payload.message) {
        message = payload.error || payload.message || message
      }
    } catch {
      const text = await res.text().catch(() => '')
      if (text) message = text
    }
    throw new Error(message)
  }

  if (res.status === 204) {
    return undefined as T
  }
  return (await res.json()) as T
}

export async function getHealth(): Promise<HealthStatus> {
  return requestJson<HealthStatus>('/healthz')
}

export async function getTemplates(): Promise<TemplatesResponse> {
  try {
    const data = await requestJson<TemplatesResponse>('/api/v1/templates')
    if (data?.templates?.length) {
      return {
        templates: data.templates,
        presets: data.presets?.length ? data.presets : FALLBACK_PRESETS,
      }
    }
  } catch {
    // 后端未就绪时使用内置中文模板兜底
  }
  return {
    templates: FALLBACK_TEMPLATES,
    presets: FALLBACK_PRESETS,
  }
}

export async function listTasks(): Promise<Task[]> {
  const data = await requestJson<{ tasks?: Task[] } | Task[]>('/api/v1/tasks')
  if (Array.isArray(data)) return data
  return data.tasks ?? []
}

export async function createTask(input: CreateTaskInput): Promise<Task> {
  return requestJson<Task>('/api/v1/tasks', {
    method: 'POST',
    body: JSON.stringify(input),
  })
}

export async function getTask(id: string): Promise<TaskDetail> {
  const data = await requestJson<TaskDetail>(`/api/v1/tasks/${encodeURIComponent(id)}`)
  return {
    task: data.task,
    todos: data.todos ?? [],
    intents: data.intents ?? [],
    activities: data.activities ?? [],
    broadcasts: data.broadcasts ?? [],
    findings: data.findings ?? [],
  }
}

export async function startTask(id: string): Promise<Task> {
  return requestJson<Task>(`/api/v1/tasks/${encodeURIComponent(id)}/start`, {
    method: 'POST',
  })
}

export async function pauseTask(id: string): Promise<Task> {
  return requestJson<Task>(`/api/v1/tasks/${encodeURIComponent(id)}/pause`, {
    method: 'POST',
  })
}

export async function resumeTask(id: string): Promise<Task> {
  return requestJson<Task>(`/api/v1/tasks/${encodeURIComponent(id)}/resume`, {
    method: 'POST',
  })
}

export async function stopTask(id: string): Promise<Task> {
  return requestJson<Task>(`/api/v1/tasks/${encodeURIComponent(id)}/stop`, {
    method: 'POST',
  })
}

export async function previewTaskDelete(id: string): Promise<TaskDeletePreview> {
  return requestJson<TaskDeletePreview>(`/api/v1/tasks/${encodeURIComponent(id)}/delete-preview`)
}

export async function previewBatchTaskDelete(taskIds: string[]): Promise<BatchTaskDeletePreview> {
  return requestJson<BatchTaskDeletePreview>('/api/v1/tasks/delete-preview/batch', {
    method: 'POST',
    body: JSON.stringify({ task_ids: taskIds }),
  })
}

export async function deleteTask(id: string, options: DeleteTaskOptions): Promise<DeleteTaskResult> {
  return requestJson<DeleteTaskResult>(`/api/v1/tasks/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    body: JSON.stringify(options),
  })
}

export async function deleteTasksBatch(
  taskIds: string[],
  options: DeleteTaskOptions,
): Promise<BatchDeleteTaskResult> {
  return requestJson<BatchDeleteTaskResult>('/api/v1/tasks/delete/batch', {
    method: 'POST',
    body: JSON.stringify({ task_ids: taskIds, options }),
  })
}

export async function listConversations(params?: {
  taskId?: string
  sourceTaskId?: string
  detachedOnly?: boolean
  limit?: number
}): Promise<{ items: DetachedConversationRecord[]; total: number }> {
  const qs = new URLSearchParams()
  if (params?.taskId) qs.set('task_id', params.taskId)
  if (params?.sourceTaskId) qs.set('source_task_id', params.sourceTaskId)
  if (params?.detachedOnly) qs.set('detached_only', 'true')
  if (params?.limit) qs.set('limit', String(params.limit))
  const suffix = qs.toString() ? `?${qs.toString()}` : ''
  return requestJson<{ items: DetachedConversationRecord[]; total: number }>(`/api/v1/conversations${suffix}`)
}

export async function sendTaskHint(id: string, content: string): Promise<{ ok?: boolean; hint_id?: string }> {
  return requestJson<{ ok?: boolean; hint_id?: string }>(`/api/v1/tasks/${encodeURIComponent(id)}/hint`, {
    method: 'POST',
    body: JSON.stringify({ content }),
  })
}

export interface TaskEventStreamHandlers {
  onEvent: (event: ActivityEvent) => void
  onOpen?: () => void
  onError?: () => void
}

const KNOWN_SSE_EVENT_NAMES = [
  'planner_think',
  'todo_updated',
  'intent_dispatched',
  'worker_tool_call',
  'worker_tool_result',
  'graph_updated',
  'finding_created',
  'human_hint',
  'task_status',
  'broadcast',
  'activity',
  'approval_required',
  'approval_decided',
  'goal_updated',
  'constraint_updated',
  'mainagent_chat',
]

export function subscribeTaskEvents(taskId: string, handlers: TaskEventStreamHandlers): () => void {
  const token = getApiToken()
  const qs = token ? `?token=${encodeURIComponent(token)}` : ''
  const source = new EventSource(`/api/v1/tasks/${encodeURIComponent(taskId)}/events${qs}`)

  const handlePayload = (raw: string, fallbackType?: string) => {
    if (!raw) return
    try {
      const parsed = JSON.parse(raw) as Partial<ActivityEvent>
      const event: ActivityEvent = {
        id: parsed.id || `evt_${Date.now()}_${Math.random().toString(36).slice(2, 7)}`,
        task_id: parsed.task_id || taskId,
        type: parsed.type || fallbackType || 'planner_think',
        actor: parsed.actor || parsed.worker || 'system',
        worker: parsed.worker,
        tool_name: parsed.tool_name,
        title: parsed.title || '收到新的探索事件',
        detail: parsed.detail,
        summary: parsed.summary,
        metadata: parsed.metadata,
        created_at: parsed.created_at || new Date().toISOString(),
      }
      handlers.onEvent(event)
    } catch {
      // 忽略心跳或非 JSON 注释帧
    }
  }

  source.onopen = () => {
    handlers.onOpen?.()
  }

  source.onmessage = (ev) => {
    handlePayload(ev.data)
  }

  for (const eventName of KNOWN_SSE_EVENT_NAMES) {
    source.addEventListener(eventName, (ev) => {
      const messageEv = ev as MessageEvent<string>
      handlePayload(messageEv.data, eventName)
    })
  }

  source.onerror = () => {
    handlers.onError?.()
  }

  return () => {
    source.close()
  }
}

export async function getTaskGraph(id: string): Promise<TaskGraphResponse> {
  const data = await requestJson<TaskGraphResponse>(`/api/v1/tasks/${encodeURIComponent(id)}/graph`)
  return {
    nodes: data.nodes ?? [],
    edges: data.edges ?? [],
    anchors: data.anchors ?? [],
  }
}

export async function getTaskFindings(id: string): Promise<Finding[]> {
  const data = await requestJson<{ findings?: Finding[] } | Finding[]>(
    `/api/v1/tasks/${encodeURIComponent(id)}/findings`,
  )
  if (Array.isArray(data)) return data
  return data.findings ?? []
}

export async function retestFinding(
  findingId: string,
  note?: string,
): Promise<{ ok?: boolean; finding?: Finding; message?: string }> {
  return requestJson<{ ok?: boolean; finding?: Finding; message?: string }>(
    `/api/v1/findings/${encodeURIComponent(findingId)}/retest`,
    {
      method: 'POST',
      body: JSON.stringify(note ? { note } : {}),
    },
  )
}

export type ReportFormat = 'md' | 'html' | 'pdf'

export interface DownloadedReport {
  filename: string
  format: ReportFormat
}

function parseContentDispositionFilename(header: string | null): string | null {
  if (!header) return null
  // 优先解析 RFC 5987: filename*=UTF-8''...
  const starMatch = header.match(/filename\*\s*=\s*(?:UTF-8''|utf-8'')([^;]+)/i)
  if (starMatch?.[1]) {
    try {
      return decodeURIComponent(starMatch[1].trim().replace(/^"|"$/g, ''))
    } catch {
      return starMatch[1].trim().replace(/^"|"$/g, '')
    }
  }
  const plainMatch = header.match(/filename\s*=\s*"([^"]+)"|filename\s*=\s*([^;]+)/i)
  const raw = (plainMatch?.[1] || plainMatch?.[2] || '').trim()
  return raw || null
}

function buildFallbackReportFilename(taskId: string, format: ReportFormat): string {
  const now = new Date()
  const yyyy = now.getUTCFullYear()
  const mm = String(now.getUTCMonth() + 1).padStart(2, '0')
  const dd = String(now.getUTCDate()).padStart(2, '0')
  const safeId = taskId.replace(/[^a-zA-Z0-9_-]/g, '') || 'task'
  return `gatepilot-report-${safeId}-${yyyy}${mm}${dd}.${format}`
}

export async function getTaskReport(id: string, format: 'markdown' | 'md' | 'json' = 'md'): Promise<string> {
  const res = await fetch(`/api/v1/tasks/${encodeURIComponent(id)}/report?format=${encodeURIComponent(format)}`, {
    headers: buildAuthHeaders(),
  })
  if (!res.ok) {
    let message = `导出报告失败（HTTP ${res.status}）`
    try {
      const payload = (await res.json()) as { error?: string; message?: string }
      if (payload.error || payload.message) {
        message = payload.error || payload.message || message
      }
    } catch {
      // ignore parse failure
    }
    throw new Error(message)
  }
  return await res.text()
}

export async function downloadTaskReport(
  id: string,
  format: ReportFormat = 'md',
): Promise<DownloadedReport> {
  const res = await fetch(`/api/v1/tasks/${encodeURIComponent(id)}/report?format=${encodeURIComponent(format)}`, {
    method: 'GET',
    headers: buildAuthHeaders({
      Accept: format === 'md' ? 'text/markdown, text/plain;q=0.9, */*;q=0.8' : '*/*',
    }),
  })

  if (!res.ok) {
    let message = `下载报告失败（HTTP ${res.status}）`
    try {
      const payload = (await res.json()) as { error?: string; message?: string }
      if (payload.error || payload.message) {
        message = payload.error || payload.message || message
      }
    } catch {
      const text = await res.text().catch(() => '')
      if (text) message = text
    }
    throw new Error(message)
  }

  const blob = await res.blob()
  const filename =
    parseContentDispositionFilename(res.headers.get('Content-Disposition')) ||
    buildFallbackReportFilename(id, format)

  const objectUrl = URL.createObjectURL(blob)
  try {
    const anchor = document.createElement('a')
    anchor.href = objectUrl
    anchor.download = filename
    document.body.appendChild(anchor)
    anchor.click()
    document.body.removeChild(anchor)
  } finally {
    URL.revokeObjectURL(objectUrl)
  }

  return { filename, format }
}

export async function listBroadcasts(limit = 30): Promise<BroadcastItem[]> {
  const data = await requestJson<{ broadcasts?: BroadcastItem[] } | BroadcastItem[]>(
    `/api/v1/broadcasts?limit=${encodeURIComponent(String(limit))}`,
  )
  if (Array.isArray(data)) return data
  return data.broadcasts ?? []
}

export async function getAssetGraph(params?: { company?: string; domain?: string }): Promise<AssetGraphResponse> {
  const search = new URLSearchParams()
  if (params?.company) search.set('company', params.company)
  if (params?.domain) search.set('domain', params.domain)
  const qs = search.toString() ? `?${search.toString()}` : ''
  const data = await requestJson<AssetGraphResponse>(`/api/v1/assets/graph${qs}`)
  return {
    nodes: data.nodes ?? [],
    edges: data.edges ?? [],
  }
}

export async function importAssets(input: ImportAssetInput): Promise<ImportAssetResult> {
  return requestJson<ImportAssetResult>('/api/v1/assets/import', {
    method: 'POST',
    body: JSON.stringify(input),
  })
}

export interface TrafficPageResponse {
  records: TrafficRecord[]
  total: number
  limit: number
  offset: number
}

export async function listTrafficPage(params?: {
  taskId?: string
  page?: number
  pageSize?: number
  search?: string
  method?: string
}): Promise<TrafficPageResponse> {
  const qs = new URLSearchParams()
  if (params?.taskId) qs.set('task_id', params.taskId)
  if (params?.page && params.page > 0) qs.set('page', String(params.page))
  if (params?.pageSize && params.pageSize > 0) qs.set('limit', String(params.pageSize))
  if (params?.search?.trim()) qs.set('search', params.search.trim())
  if (params?.method && params.method !== 'all') qs.set('method', params.method)
  const suffix = qs.toString() ? `?${qs.toString()}` : ''
  const data = await requestJson<Partial<TrafficPageResponse> | TrafficRecord[]>(`/api/v1/traffic${suffix}`)
  if (Array.isArray(data)) {
    return { records: data, total: data.length, limit: data.length || 100, offset: 0 }
  }
  const records = data.records ?? []
  return {
    records,
    total: typeof data.total === 'number' ? data.total : records.length,
    limit: typeof data.limit === 'number' ? data.limit : params?.pageSize || 100,
    offset: typeof data.offset === 'number' ? data.offset : 0,
  }
}

export async function listTraffic(taskId?: string): Promise<TrafficRecord[]> {
  const page = await listTrafficPage({ taskId, page: 1, pageSize: 200 })
  return page.records
}

// Multi-Profile LLM Pool & Routing APIs
export async function listLLMProfiles(): Promise<LLMProfilesResponse> {
  const data = await requestJson<Partial<LLMProfilesResponse>>('/api/v1/llm/profiles')
  return {
    profiles: data.profiles ?? [],
    active_profile_id: data.active_profile_id ?? '',
    routing: {
      default_chain: data.routing?.default_chain ?? [],
      planner_profile_id: data.routing?.planner_profile_id ?? '',
      worker_profile_id: data.routing?.worker_profile_id ?? '',
      retester_profile_id: data.routing?.retester_profile_id ?? '',
    },
  }
}

export async function activateLLMProfile(
  id: string,
): Promise<{ ok?: boolean; active_profile_id?: string; profile?: LLMProfile }> {
  return requestJson<{ ok?: boolean; active_profile_id?: string; profile?: LLMProfile }>(
    `/api/v1/llm/profiles/${encodeURIComponent(id)}/activate`,
    {
      method: 'POST',
      body: JSON.stringify({}),
    },
  )
}

export async function fetchLLMModels(input: FetchLLMModelsInput): Promise<LLMModelOption[]> {
  const data = await requestJson<{ models?: LLMModelOption[] } | LLMModelOption[]>('/api/v1/llm/models', {
    method: 'POST',
    body: JSON.stringify(input),
  })
  if (Array.isArray(data)) return data
  return data.models ?? []
}

export async function createLLMProfile(profile: Partial<LLMProfile>): Promise<LLMProfile> {
  return requestJson<LLMProfile>('/api/v1/llm/profiles', {
    method: 'POST',
    body: JSON.stringify(profile),
  })
}

export async function updateLLMProfile(id: string, profile: Partial<LLMProfile>): Promise<LLMProfile> {
  return requestJson<LLMProfile>(`/api/v1/llm/profiles/${encodeURIComponent(id)}`, {
    method: 'PUT',
    body: JSON.stringify(profile),
  })
}

export async function deleteLLMProfile(id: string): Promise<void> {
  await requestJson<unknown>(`/api/v1/llm/profiles/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  })
}

export async function testLLMProfile(id: string): Promise<LLMTestResult> {
  return requestJson<LLMTestResult>(`/api/v1/llm/profiles/${encodeURIComponent(id)}/test`, {
    method: 'POST',
    body: JSON.stringify({}),
  })
}

export async function updateLLMRouting(routing: LLMRouting): Promise<LLMRouting> {
  const data = await requestJson<LLMRouting | { routing?: LLMRouting }>('/api/v1/llm/routing', {
    method: 'PUT',
    body: JSON.stringify(routing),
  })
  if ('routing' in data && data.routing) {
    return data.routing
  }
  return data as LLMRouting
}

// Legacy single-profile aliases
export async function getLLMConfig(): Promise<LLMConfig> {
  return requestJson<LLMConfig>('/api/v1/llm/config')
}

export async function updateLLMConfig(config: Partial<LLMConfig>): Promise<LLMConfig> {
  return requestJson<LLMConfig>('/api/v1/llm/config', {
    method: 'PUT',
    body: JSON.stringify(config),
  })
}

export async function testLLMConfig(config?: Partial<LLMConfig>): Promise<LLMTestResult> {
  return requestJson<LLMTestResult>('/api/v1/llm/test', {
    method: 'POST',
    body: JSON.stringify(config ?? {}),
  })
}

// Engine Runtime & Proxy / WebSearch System Settings
export async function getSystemSettings(): Promise<SystemSettings> {
  const data = await requestJson<Partial<SystemSettings>>('/api/v1/settings')
  return {
    default_worker_concurrency: data.default_worker_concurrency ?? 5,
    default_timeout_minutes: data.default_timeout_minutes ?? 30,
    wrapup_grace_seconds: data.wrapup_grace_seconds ?? 15,
    request_proxy_url: data.request_proxy_url ?? '',
    no_proxy: data.no_proxy ?? '127.0.0.1,localhost',
    probe_insecure_skip_verify: data.probe_insecure_skip_verify ?? true,
    probe_allow_legacy_tls: data.probe_allow_legacy_tls ?? true,
    probe_custom_ca_pem: data.probe_custom_ca_pem ?? '',
    web_search: {
      enabled: data.web_search?.enabled ?? false,
      provider: data.web_search?.provider ?? 'duckduckgo',
      masked_key: data.web_search?.masked_key ?? '',
      base_url: data.web_search?.base_url ?? '',
      max_results: data.web_search?.max_results ?? 5,
      search_proxy_url: data.web_search?.search_proxy_url ?? '',
    },
  }
}

export async function updateSystemSettings(settings: Partial<SystemSettings>): Promise<SystemSettings> {
  return requestJson<SystemSettings>('/api/v1/settings', {
    method: 'PUT',
    body: JSON.stringify(settings),
  })
}

export async function testProxy(proxyUrl: string): Promise<ProxyTestResult> {
  return requestJson<ProxyTestResult>('/api/v1/settings/test-proxy', {
    method: 'POST',
    body: JSON.stringify({ proxy_url: proxyUrl }),
  })
}

export async function testWebSearch(query: string): Promise<SearchTestResult> {
  return requestJson<SearchTestResult>('/api/v1/settings/test-search', {
    method: 'POST',
    body: JSON.stringify({ query }),
  })
}

// Task Side-Question Mode (Read-Only Q&A)
export async function getTaskQA(taskId: string): Promise<TaskQAItem[]> {
  const data = await requestJson<
    { qa?: TaskQAItem[]; items?: TaskQAItem[]; history?: TaskQAItem[] } | TaskQAItem[]
  >(`/api/v1/tasks/${encodeURIComponent(taskId)}/qa`)
  if (Array.isArray(data)) return data
  return data.qa ?? data.items ?? data.history ?? []
}

export async function askTaskQuestion(
  taskId: string,
  question: string,
  signal?: AbortSignal,
): Promise<TaskAskResponse> {
  return requestJson<TaskAskResponse>(`/api/v1/tasks/${encodeURIComponent(taskId)}/ask`, {
    method: 'POST',
    body: JSON.stringify({ question }),
    signal,
  })
}

export async function getMailConfig(): Promise<MailConfig> {
  return requestJson<MailConfig>('/api/v1/mail/config')
}

export async function updateMailConfig(config: MailConfig): Promise<MailConfig> {
  return requestJson<MailConfig>('/api/v1/mail/config', {
    method: 'PUT',
    body: JSON.stringify(config),
  })
}

export async function testMailConfig(config?: Partial<MailConfig>): Promise<MailTestResult> {
  return requestJson<MailTestResult>('/api/v1/mail/test', {
    method: 'POST',
    body: JSON.stringify(config ?? {}),
  })
}

// LLM Usage Statistics
export async function getLLMUsage(): Promise<LLMUsageResponse> {
  const data = await requestJson<Partial<LLMUsageResponse>>('/api/v1/llm/usage')
  return {
    total: {
      requests: data.total?.requests ?? 0,
      failed_requests: data.total?.failed_requests ?? 0,
      prompt_tokens: data.total?.prompt_tokens ?? 0,
      completion_tokens: data.total?.completion_tokens ?? 0,
      total_tokens: data.total?.total_tokens ?? 0,
    },
    by_model: data.by_model ?? [],
    by_role: data.by_role ?? [],
    by_day: data.by_day ?? [],
  }
}

// Agent Management
export async function listAgents(): Promise<AgentProfile[]> {
  const data = await requestJson<{ agents?: AgentProfile[] } | AgentProfile[]>('/api/v1/agents')
  if (Array.isArray(data)) return data
  return data.agents ?? []
}

export async function updateAgent(id: string, agent: Partial<AgentProfile>): Promise<AgentProfile> {
  return requestJson<AgentProfile>(`/api/v1/agents/${encodeURIComponent(id)}`, {
    method: 'PUT',
    body: JSON.stringify(agent),
  })
}

// Tool Catalog
export async function listTools(): Promise<ToolSpec[]> {
  const data = await requestJson<{ tools?: ToolSpec[] } | ToolSpec[]>('/api/v1/tools')
  if (Array.isArray(data)) return data
  return data.tools ?? []
}

export async function updateTool(name: string, payload: { enabled: boolean }): Promise<ToolSpec> {
  return requestJson<ToolSpec>(`/api/v1/tools/${encodeURIComponent(name)}`, {
    method: 'PUT',
    body: JSON.stringify(payload),
  })
}

// Skill Management
export async function listSkills(): Promise<SkillItem[]> {
  const data = await requestJson<{ skills?: SkillItem[] } | SkillItem[]>('/api/v1/skills')
  if (Array.isArray(data)) return data
  return data.skills ?? []
}

export async function createSkill(skill: Partial<SkillItem>): Promise<SkillItem> {
  return requestJson<SkillItem>('/api/v1/skills', {
    method: 'POST',
    body: JSON.stringify(skill),
  })
}

export async function updateSkill(id: string, skill: Partial<SkillItem>): Promise<SkillItem> {
  return requestJson<SkillItem>(`/api/v1/skills/${encodeURIComponent(id)}`, {
    method: 'PUT',
    body: JSON.stringify(skill),
  })
}

export async function deleteSkill(id: string): Promise<void> {
  await requestJson<unknown>(`/api/v1/skills/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  })
}

// MCP Server Management
export async function listMCPServers(): Promise<MCPServer[]> {
  const data = await requestJson<{ servers?: MCPServer[] } | MCPServer[]>('/api/v1/mcp/servers')
  if (Array.isArray(data)) return data
  return data.servers ?? []
}

export async function createMCPServer(server: MCPServerInput): Promise<MCPServer> {
  return requestJson<MCPServer>('/api/v1/mcp/servers', {
    method: 'POST',
    body: JSON.stringify(server),
  })
}

export async function updateMCPServer(id: string, server: Partial<MCPServerInput>): Promise<MCPServer> {
  return requestJson<MCPServer>(`/api/v1/mcp/servers/${encodeURIComponent(id)}`, {
    method: 'PUT',
    body: JSON.stringify(server),
  })
}

export async function deleteMCPServer(id: string): Promise<void> {
  await requestJson<unknown>(`/api/v1/mcp/servers/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  })
}

export async function syncMCPServer(id: string): Promise<MCPServer> {
  const data = await requestJson<{ server?: MCPServer } | MCPServer>(
    `/api/v1/mcp/servers/${encodeURIComponent(id)}/sync`,
    {
      method: 'POST',
      body: JSON.stringify({}),
    },
  )
  if ('server' in data && data.server) {
    return data.server
  }
  return data as MCPServer
}

export async function testMCPServer(id: string): Promise<MCPTestResult> {
  return requestJson<MCPTestResult>(`/api/v1/mcp/servers/${encodeURIComponent(id)}/test`, {
    method: 'POST',
    body: JSON.stringify({}),
  })
}

// Two-Tier Goals & Constraints CRUD
export async function getTaskGoals(taskId: string): Promise<TaskGoalsResponse> {
  const data = await requestJson<Partial<TaskGoalsResponse>>(
    `/api/v1/tasks/${encodeURIComponent(taskId)}/goals`,
  )
  return {
    goals: data.goals ?? [],
    constraints: data.constraints ?? [],
  }
}

export async function createTaskGoal(
  taskId: string,
  payload: { text: string; is_primary?: boolean; category?: string },
): Promise<GoalItem> {
  const data = await requestJson<GoalItem | { goal?: GoalItem }>(
    `/api/v1/tasks/${encodeURIComponent(taskId)}/goals`,
    {
      method: 'POST',
      body: JSON.stringify(payload),
    },
  )
  if ('goal' in data && data.goal) return data.goal
  return data as GoalItem
}

export async function updateTaskGoal(
  taskId: string,
  goalId: string,
  payload: { text?: string; status?: string },
): Promise<GoalItem> {
  const data = await requestJson<GoalItem | { goal?: GoalItem }>(
    `/api/v1/tasks/${encodeURIComponent(taskId)}/goals/${encodeURIComponent(goalId)}`,
    {
      method: 'PUT',
      body: JSON.stringify(payload),
    },
  )
  if ('goal' in data && data.goal) return data.goal
  return data as GoalItem
}

export async function deleteTaskGoal(taskId: string, goalId: string): Promise<void> {
  await requestJson<unknown>(
    `/api/v1/tasks/${encodeURIComponent(taskId)}/goals/${encodeURIComponent(goalId)}`,
    {
      method: 'DELETE',
    },
  )
}

export async function createTaskConstraint(
  taskId: string,
  payload: { type: ConstraintType; description: string },
): Promise<ConstraintItem> {
  const data = await requestJson<ConstraintItem | { constraint?: ConstraintItem }>(
    `/api/v1/tasks/${encodeURIComponent(taskId)}/constraints`,
    {
      method: 'POST',
      body: JSON.stringify(payload),
    },
  )
  if ('constraint' in data && data.constraint) return data.constraint
  return data as ConstraintItem
}

export async function deleteTaskConstraint(taskId: string, constraintId: string): Promise<void> {
  await requestJson<unknown>(
    `/api/v1/tasks/${encodeURIComponent(taskId)}/constraints/${encodeURIComponent(constraintId)}`,
    {
      method: 'DELETE',
    },
  )
}

// MainAgent Command Chat (Human-in-the-Loop Commander)
export async function listTaskChat(taskId: string): Promise<ChatMessage[]> {
  const data = await requestJson<{ messages?: ChatMessage[] } | ChatMessage[]>(
    `/api/v1/tasks/${encodeURIComponent(taskId)}/chat`,
  )
  if (Array.isArray(data)) return data
  return data.messages ?? []
}

export async function sendMainAgentChat(
  taskId: string,
  message: string,
  signal?: AbortSignal,
): Promise<ChatMessage> {
  const data = await requestJson<ChatMessage | { message?: ChatMessage }>(
    `/api/v1/tasks/${encodeURIComponent(taskId)}/chat`,
    {
      method: 'POST',
      body: JSON.stringify({ message }),
      signal,
    },
  )
  if ('message' in data && data.message && typeof data.message === 'object') {
    return data.message
  }
  return data as ChatMessage
}

// High-Risk Intercept Approval Gate & Agent Custody
export async function listTaskApprovals(taskId: string): Promise<TaskApprovalsResponse> {
  const data = await requestJson<Partial<TaskApprovalsResponse>>(
    `/api/v1/tasks/${encodeURIComponent(taskId)}/approvals`,
  )
  return {
    approvals: data.approvals ?? [],
    intercept_mode: (data.intercept_mode as InterceptMode) || 'off',
  }
}

export async function updateTaskInterceptMode(
  taskId: string,
  interceptMode: InterceptMode,
): Promise<{ intercept_mode: InterceptMode }> {
  return requestJson<{ intercept_mode: InterceptMode }>(
    `/api/v1/tasks/${encodeURIComponent(taskId)}/intercept`,
    {
      method: 'PUT',
      body: JSON.stringify({ intercept_mode: interceptMode }),
    },
  )
}

export async function decideApproval(
  approvalId: string,
  decision: ApprovalDecision,
  note?: string,
): Promise<ApprovalRecord> {
  const data = await requestJson<ApprovalRecord | { approval?: ApprovalRecord }>(
    `/api/v1/approvals/${encodeURIComponent(approvalId)}/decide`,
    {
      method: 'POST',
      body: JSON.stringify(note ? { decision, note } : { decision }),
    },
  )
  if ('approval' in data && data.approval) return data.approval
  return data as ApprovalRecord
}

export async function listGlobalApprovals(): Promise<ApprovalRecord[]> {
  const data = await requestJson<{ approvals?: ApprovalRecord[] } | ApprovalRecord[]>(
    '/api/v1/approvals',
  )
  if (Array.isArray(data)) return data
  return data.approvals ?? []
}

export async function getInterceptConfig(): Promise<InterceptConfig> {
  const data = await requestJson<Partial<InterceptConfig>>('/api/v1/intercept/config')
  return {
    default_mode: (data.default_mode as InterceptMode) || 'off',
    burst_repeat_enabled: data.burst_repeat_enabled ?? true,
    burst_repeat_threshold: data.burst_repeat_threshold ?? 5,
    sensitive_url_enabled: data.sensitive_url_enabled ?? true,
    sensitive_keywords: data.sensitive_keywords ?? ['pay', 'order', 'delete', 'admin', 'sms', 'send-sms', 'send_sms'],
    mcp_intercept_enabled: data.mcp_intercept_enabled ?? false,
    builtin_rules: data.builtin_rules ?? [],
    custom_rules: data.custom_rules ?? [],
    custody_profile_id: data.custody_profile_id ?? '',
    custody_fallback: data.custody_fallback === 'auto_reject' ? 'auto_reject' : 'escalate_manual',
    custody_timeout_seconds: data.custody_timeout_seconds ?? 30,
    manual_timeout_seconds: data.manual_timeout_seconds ?? 300,
    custody_system_prompt: data.custody_system_prompt ?? '',
  }
}

export async function updateInterceptConfig(config: InterceptConfig): Promise<InterceptConfig> {
  return requestJson<InterceptConfig>('/api/v1/intercept/config', {
    method: 'PUT',
    body: JSON.stringify(config),
  })
}

// Target Workspace & Centralized Findings APIs (Plan B)
export async function listTargets(): Promise<{ targets: TargetSummary[]; total: number }> {
  const data = await requestJson<{ targets?: TargetSummary[]; total?: number }>('/api/v1/targets')
  const targets = data.targets ?? []
  return { targets, total: data.total ?? targets.length }
}

export async function getTargetWorkspace(key: string): Promise<TargetWorkspaceResponse> {
  return requestJson<TargetWorkspaceResponse>(`/api/v1/targets/${encodeURIComponent(key)}`)
}

export async function listCentralFindings(params?: {
  target?: string
  status?: string
  severity?: string
  limit?: number
}): Promise<{ findings: CentralFinding[]; total: number }> {
  const sp = new URLSearchParams()
  if (params?.target) sp.set('target', params.target)
  if (params?.status && params.status !== 'all') sp.set('status', params.status)
  if (params?.severity && params.severity !== 'all') sp.set('severity', params.severity)
  if (params?.limit) sp.set('limit', String(params.limit))
  const qs = sp.toString() ? `?${sp.toString()}` : ''
  const data = await requestJson<{ findings?: CentralFinding[]; total?: number }>(`/api/v1/findings${qs}`)
  const findings = data.findings ?? []
  return { findings, total: data.total ?? findings.length }
}

export async function getTaskHistoryContext(taskId: string): Promise<TaskHistoryContextResponse> {
  return requestJson<TaskHistoryContextResponse>(
    `/api/v1/tasks/${encodeURIComponent(taskId)}/history-context`,
  )
}

export async function patchFinding(
  findingId: string,
  payload: PatchFindingPayload,
): Promise<PatchFindingResponse> {
  return requestJson<PatchFindingResponse>(`/api/v1/findings/${encodeURIComponent(findingId)}`, {
    method: 'PATCH',
    body: JSON.stringify(payload),
  })
}

export async function listTaskAgentTraces(
  taskId: string,
  params?: { role?: string; runRef?: string; q?: string; limit?: number; includeDetail?: boolean },
): Promise<AgentTracesResponse> {
  const sp = new URLSearchParams()
  if (params?.role) sp.set('role', params.role)
  if (params?.runRef) sp.set('run_ref', params.runRef)
  if (params?.q) sp.set('q', params.q)
  if (params?.limit) sp.set('limit', String(params.limit))
  if (params?.includeDetail) sp.set('include_detail', 'true')
  const qs = sp.toString() ? `?${sp.toString()}` : ''
  const data = await requestJson<Partial<AgentTracesResponse>>(
    `/api/v1/tasks/${encodeURIComponent(taskId)}/agent-traces${qs}`,
  )
  return {
    task_id: data.task_id ?? taskId,
    count: data.count ?? (data.traces?.length ?? 0),
    include_detail: Boolean(data.include_detail),
    traces: data.traces ?? [],
  }
}

export async function getTaskBrowserState(taskId: string): Promise<BrowserLiveStateSnapshot> {
  const data = await requestJson<Partial<BrowserLiveStateSnapshot>>(
    `/api/v1/tasks/${encodeURIComponent(taskId)}/browser/state`,
  )
  return {
    type: data.type ?? 'state',
    task_id: data.task_id ?? taskId,
    selected_session_id: data.selected_session_id,
    paused: data.paused,
    config: data.config ?? {
      fps: 6,
      throttle_ms: 166,
      max_width: 1024,
      max_height: 640,
      jpeg_quality: 55,
      max_observers_per_task: 4,
      max_observers_global: 12,
    },
    sessions: data.sessions ?? [],
    keyframes: data.keyframes ?? [],
    observers: data.observers ?? 0,
    dropped_frames: data.dropped_frames,
  }
}

export async function getTaskBrowserKeyframeBytes(
  taskId: string,
  keyframeId: string,
): Promise<ArrayBuffer> {
  const res = await fetch(
    `/api/v1/tasks/${encodeURIComponent(taskId)}/browser/keyframes/${encodeURIComponent(keyframeId)}`,
    { headers: buildAuthHeaders() },
  )
  if (!res.ok) {
    throw new Error(`加载关键帧失败（HTTP ${res.status}）`)
  }
  return res.arrayBuffer()
}

export function buildTaskBrowserWSUrl(taskId: string, sessionId?: string): string {
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
  const sp = new URLSearchParams()
  if (sessionId) sp.set('session_id', sessionId)
  const token = getApiToken()
  if (token) sp.set('token', token)
  const qs = sp.toString() ? `?${sp.toString()}` : ''
  return `${proto}//${window.location.host}/api/v1/tasks/${encodeURIComponent(taskId)}/browser/ws${qs}`
}
