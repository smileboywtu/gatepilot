import { FALLBACK_PRESETS, FALLBACK_TEMPLATES } from './fallbackData'
import type {
  ActivityEvent,
  AssetGraphResponse,
  CreateTaskInput,
  Finding,
  HealthStatus,
  ImportAssetInput,
  ImportAssetResult,
  LLMConfig,
  LLMTestResult,
  MailConfig,
  MailTestResult,
  Task,
  TaskDetail,
  TaskGraphResponse,
  TemplatesResponse,
  TrafficRecord,
} from './types'

async function requestJson<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    ...init,
    headers: {
      'Content-Type': 'application/json',
      ...(init?.headers ?? {}),
    },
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
  'activity',
]

export function subscribeTaskEvents(taskId: string, handlers: TaskEventStreamHandlers): () => void {
  const source = new EventSource(`/api/v1/tasks/${encodeURIComponent(taskId)}/events`)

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

export async function retestFinding(findingId: string, note?: string): Promise<{ ok?: boolean; finding?: Finding; message?: string }> {
  return requestJson<{ ok?: boolean; finding?: Finding; message?: string }>(
    `/api/v1/findings/${encodeURIComponent(findingId)}/retest`,
    {
      method: 'POST',
      body: JSON.stringify(note ? { note } : {}),
    },
  )
}

export async function getTaskReport(id: string, format: 'markdown' | 'json'): Promise<string> {
  const res = await fetch(`/api/v1/tasks/${encodeURIComponent(id)}/report?format=${format}`)
  if (!res.ok) {
    throw new Error(`导出报告失败（HTTP ${res.status}）`)
  }
  return await res.text()
}

export async function getAssetGraph(): Promise<AssetGraphResponse> {
  const data = await requestJson<AssetGraphResponse>('/api/v1/assets/graph')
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

export async function listTraffic(taskId?: string): Promise<TrafficRecord[]> {
  const query = taskId ? `?task_id=${encodeURIComponent(taskId)}` : ''
  const data = await requestJson<{ records?: TrafficRecord[] } | TrafficRecord[]>(`/api/v1/traffic${query}`)
  if (Array.isArray(data)) return data
  return data.records ?? []
}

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
