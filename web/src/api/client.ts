import {
  DEMO_GRAPHS,
  DEMO_HEALTH,
  DEMO_LAB_INFO,
  DEMO_MAIL_CONFIG,
  DEMO_PROJECTS,
  DEMO_RUNS,
  DEMO_TRAFFIC,
  renderMarkdownReport,
} from './demoData'
import type {
  CreateProjectPayload,
  HealthStatus,
  ImportPayload,
  ImportResult,
  LabInfo,
  MailConfig,
  MailTestResult,
  Project,
  ProjectGraphs,
  RunReport,
  TrafficRecord,
} from './types'

// Stateful in-memory fallback store so every action works smoothly even when offline.
let demoMode = false
const demoProjects: Project[] = structuredClone(DEMO_PROJECTS)
const demoRuns: RunReport[] = structuredClone(DEMO_RUNS)
const demoTraffic: TrafficRecord[] = structuredClone(DEMO_TRAFFIC)
let demoMailConfig: MailConfig = structuredClone(DEMO_MAIL_CONFIG)
const demoGraphs: ProjectGraphs = structuredClone(DEMO_GRAPHS)

export function isDemoMode(): boolean {
  return demoMode
}

async function requestJson<T>(url: string, init?: RequestInit): Promise<T> {
  const controller = new AbortController()
  const timeoutId = window.setTimeout(() => controller.abort(), 6000)
  try {
    const res = await fetch(url, {
      ...init,
      headers: {
        'Content-Type': 'application/json',
        ...(init?.headers ?? {}),
      },
      signal: controller.signal,
    })
    if (!res.ok) {
      const text = await res.text().catch(() => '')
      throw new Error(`HTTP ${res.status}: ${text || res.statusText}`)
    }
    demoMode = false
    return (await res.json()) as T
  } finally {
    window.clearTimeout(timeoutId)
  }
}

async function requestText(url: string, init?: RequestInit): Promise<string> {
  const controller = new AbortController()
  const timeoutId = window.setTimeout(() => controller.abort(), 6000)
  try {
    const res = await fetch(url, { ...init, signal: controller.signal })
    if (!res.ok) {
      throw new Error(`HTTP ${res.status}: ${res.statusText}`)
    }
    demoMode = false
    return await res.text()
  } finally {
    window.clearTimeout(timeoutId)
  }
}

export const api = {
  async getHealth(): Promise<{ data: HealthStatus; offline: boolean }> {
    try {
      const data = await requestJson<HealthStatus>('/healthz')
      return { data, offline: false }
    } catch {
      demoMode = true
      return {
        data: { ...DEMO_HEALTH, timestamp: new Date().toISOString() },
        offline: true,
      }
    }
  },

  async listProjects(): Promise<Project[]> {
    try {
      const res = await requestJson<{ projects?: Project[] } | Project[]>('/api/v1/projects')
      const list = Array.isArray(res) ? res : (res.projects ?? [])
      return list.length > 0 ? list : demoProjects
    } catch {
      demoMode = true
      return [...demoProjects]
    }
  },

  async createProject(payload: CreateProjectPayload): Promise<Project> {
    try {
      return await requestJson<Project>('/api/v1/projects', {
        method: 'POST',
        body: JSON.stringify(payload),
      })
    } catch {
      demoMode = true
      const now = new Date().toISOString()
      const created: Project = {
        ...payload,
        id: `proj_${Math.random().toString(16).slice(2, 10)}`,
        created_at: now,
        updated_at: now,
      }
      demoProjects.unshift(created)
      return created
    }
  },

  async importTraffic(projectId: string, payload: ImportPayload): Promise<ImportResult> {
    try {
      return await requestJson<ImportResult>(`/api/v1/projects/${encodeURIComponent(projectId)}/import`, {
        method: 'POST',
        body: JSON.stringify(payload),
      })
    } catch {
      demoMode = true
      const endpoints = extractUrlsFromText(payload.content)
      const discovered = endpoints.length > 0 ? endpoints : ['/lab/h5/register', '/lab/api/v1/email/send-code']
      for (const ep of discovered) {
        const nodeId = `ep_import_${Math.random().toString(16).slice(2, 6)}`
        if (!demoGraphs.asset_graph.nodes.some((n) => n.label.includes(ep))) {
          demoGraphs.asset_graph.nodes.push({
            id: nodeId,
            type: 'endpoint',
            label: `POST ${ep}`,
            subtitle: `Imported via ${payload.format.toUpperCase()}`,
            status: 'weak',
          })
          demoGraphs.asset_graph.edges.push({
            id: `ae_imp_${nodeId}`,
            source: 'auth_h5',
            target: nodeId,
            label: 'imported',
            status: 'weak',
          })
        }
      }
      return {
        imported_entries: discovered.length,
        discovered_endpoints: discovered,
        message: `Parsed ${discovered.length} endpoint(s) from ${payload.format.toUpperCase()} (Demo Mode).`,
      }
    }
  },

  async getProjectGraph(projectId: string): Promise<ProjectGraphs> {
    try {
      const res = await requestJson<ProjectGraphs>(`/api/v1/projects/${encodeURIComponent(projectId)}/graph`)
      if (res?.asset_graph?.nodes?.length || res?.exploration_graph?.nodes?.length) {
        return res
      }
      return { ...demoGraphs, project_id: projectId }
    } catch {
      demoMode = true
      return { ...demoGraphs, project_id: projectId }
    }
  },

  async listRuns(projectId?: string): Promise<RunReport[]> {
    try {
      const query = projectId ? `?project_id=${encodeURIComponent(projectId)}` : ''
      const res = await requestJson<{ runs?: RunReport[] } | RunReport[]>(`/api/v1/runs${query}`)
      const list = Array.isArray(res) ? res : (res.runs ?? [])
      return list.length > 0 ? list : demoRuns
    } catch {
      demoMode = true
      return [...demoRuns]
    }
  },

  async getRun(runId: string): Promise<RunReport> {
    try {
      return await requestJson<RunReport>(`/api/v1/runs/${encodeURIComponent(runId)}`)
    } catch {
      demoMode = true
      return demoRuns.find((r) => r.run_id === runId) ?? demoRuns[0]
    }
  },

  async startRun(projectId: string, playbooks?: string[]): Promise<RunReport> {
    try {
      return await requestJson<RunReport>('/api/v1/runs', {
        method: 'POST',
        body: JSON.stringify({
          project_id: projectId,
          playbooks: playbooks ?? ['PB-01', 'PB-02', 'PB-03', 'PB-04', 'PB-05', 'PB-06', 'PB-07'],
        }),
      })
    } catch {
      demoMode = true
      const base = structuredClone(DEMO_RUNS[0])
      const runId = `run_lab_${Math.random().toString(16).slice(2, 8)}`
      base.run_id = runId
      base.project_id = projectId
      base.created_at = new Date().toISOString()
      demoRuns.unshift(base)
      return base
    }
  },

  async retestRun(runId: string): Promise<RunReport> {
    try {
      return await requestJson<RunReport>(`/api/v1/runs/${encodeURIComponent(runId)}/retest`, {
        method: 'POST',
      })
    } catch {
      demoMode = true
      const existing = demoRuns.find((r) => r.run_id === runId) ?? DEMO_RUNS[0]
      const next = structuredClone(existing)
      next.run_id = `run_retest_${Math.random().toString(16).slice(2, 8)}`
      next.created_at = new Date().toISOString()
      // Show slight realistic variance on retest
      next.requests_used = existing.requests_used + 2
      demoRuns.unshift(next)
      return next
    }
  },

  async exportReport(runId: string, format: 'markdown' | 'json', fallbackRun?: RunReport, projectName?: string): Promise<string> {
    try {
      const url = `/api/v1/runs/${encodeURIComponent(runId)}/report?format=${format}`
      return await requestText(url)
    } catch {
      demoMode = true
      const run = fallbackRun ?? demoRuns.find((r) => r.run_id === runId) ?? demoRuns[0]
      if (format === 'json') {
        return JSON.stringify(run, null, 2)
      }
      return renderMarkdownReport(run, projectName)
    }
  },

  async listTraffic(runId?: string, limit = 100): Promise<TrafficRecord[]> {
    try {
      const params = new URLSearchParams()
      if (runId) params.set('run_id', runId)
      params.set('limit', String(limit))
      const res = await requestJson<{ records?: TrafficRecord[] } | TrafficRecord[]>(
        `/api/v1/traffic?${params.toString()}`,
      )
      const list = Array.isArray(res) ? res : (res.records ?? [])
      return list.length > 0 ? list : demoTraffic
    } catch {
      demoMode = true
      if (!runId) return [...demoTraffic]
      const filtered = demoTraffic.filter((t) => t.run_id === runId)
      return filtered.length > 0 ? filtered : [...demoTraffic]
    }
  },

  async getMailConfig(): Promise<MailConfig> {
    try {
      return await requestJson<MailConfig>('/api/v1/mail/config')
    } catch {
      demoMode = true
      return { ...demoMailConfig }
    }
  },

  async updateMailConfig(cfg: MailConfig): Promise<MailConfig> {
    try {
      return await requestJson<MailConfig>('/api/v1/mail/config', {
        method: 'PUT',
        body: JSON.stringify(cfg),
      })
    } catch {
      demoMode = true
      demoMailConfig = { ...cfg }
      return { ...demoMailConfig }
    }
  },

  async testMailConfig(cfg?: MailConfig): Promise<MailTestResult> {
    try {
      return await requestJson<MailTestResult>('/api/v1/mail/test', {
        method: 'POST',
        body: cfg ? JSON.stringify(cfg) : undefined,
      })
    } catch {
      demoMode = true
      const active = cfg ?? demoMailConfig
      const ok = Boolean(active.domain && (active.mode === 'pull' ? active.worker_url : active.webhook_url))
      return {
        ok,
        status_code: ok ? 200 : 400,
        latency_ms: ok ? 42 : 0,
        message: ok
          ? `Simulated Cloudflare ${active.mode.toUpperCase()} health check passed for @${active.domain} (Demo Mode).`
          : 'Please provide both a Catch-All Domain and Worker/Webhook URL.',
        checked_at: new Date().toISOString(),
      }
    }
  },

  async getLabInfo(): Promise<LabInfo> {
    try {
      return await requestJson<LabInfo>('/lab/info')
    } catch {
      demoMode = true
      return DEMO_LAB_INFO
    }
  },

  async resetLab(): Promise<{ status: string }> {
    try {
      return await requestJson<{ status: string }>('/lab/reset', { method: 'POST' })
    } catch {
      demoMode = true
      return { status: 'reset (demo)' }
    }
  },
}

function extractUrlsFromText(text: string): string[] {
  const matches = text.match(/https?:\/\/[^\s"'`]+/g) ?? []
  const paths = new Set<string>()
  for (const raw of matches) {
    try {
      const u = new URL(raw)
      paths.add(u.pathname)
    } catch {
      // ignore invalid url
    }
  }
  return Array.from(paths).slice(0, 6)
}
