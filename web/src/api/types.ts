export interface HealthStatus {
  status: string
  service: string
  target_lab: boolean
  timestamp: string
}

export interface Project {
  id: string
  name: string
  description: string
  authorized: boolean
  allowed_hosts: string[]
  allowed_paths: string[]
  max_qps: number
  max_requests: number
  dye_header: string
  dye_value: string
  credential_prefix: string
  created_at: string
  updated_at: string
}

export interface CreateProjectPayload {
  name: string
  description: string
  authorized: boolean
  allowed_hosts: string[]
  allowed_paths: string[]
  max_qps: number
  max_requests: number
  dye_header: string
  dye_value: string
  credential_prefix: string
}

export interface TrafficRecord {
  id: string
  project_id: string
  run_id: string
  step_id: string
  asset_node_id: string
  method: string
  url: string
  req_headers: Record<string, string[]>
  req_body: string
  status_code: number
  resp_headers: Record<string, string[]>
  resp_body: string
  duration_ms: number
  dyed: boolean
  error_message?: string
  created_at: string
}

export type PlaybookStatus = 'blocked' | 'weak' | 'bypassed' | 'skipped' | 'error'
export type FindingSeverity = 'critical' | 'high' | 'medium' | 'low' | 'info'

export interface PlaybookResult {
  playbook_id: string
  playbook_name: string
  entry_point_id: string
  auth_method: string
  status: PlaybookStatus
  severity: FindingSeverity
  summary: string
  remediation: string
  evidence_ids: string[]
  metrics?: Record<string, unknown>
}

export interface MatrixCell {
  entry_point_id: string
  entry_label: string
  playbook_id: string
  playbook_label: string
  auth_method: string
  status: PlaybookStatus
  severity: FindingSeverity
  score: number // 0 (breached) .. 100 (strong)
  evidence_id?: string
}

export interface RunReport {
  run_id: string
  project_id: string
  status?: string
  created_at?: string
  results: PlaybookResult[]
  matrix: MatrixCell[]
  score: number
  weakest_link: string
  requests_used: number
  summary?: string
}

export interface GraphNodeData {
  id: string
  type: 'entry' | 'auth' | 'endpoint' | 'defense' | 'run' | 'playbook' | 'outcome' | 'evidence'
  label: string
  subtitle?: string
  status?: PlaybookStatus | 'strong' | 'weak' | 'info'
  severity?: FindingSeverity
  meta?: Record<string, string | number | boolean>
  evidence_id?: string
}

export interface GraphEdgeData {
  id: string
  source: string
  target: string
  label?: string
  animated?: boolean
  status?: PlaybookStatus | 'strong' | 'info'
}

export interface ProjectGraphs {
  project_id: string
  asset_graph: {
    nodes: GraphNodeData[]
    edges: GraphEdgeData[]
  }
  exploration_graph: {
    nodes: GraphNodeData[]
    edges: GraphEdgeData[]
  }
}

export interface MailConfig {
  domain: string
  worker_url: string
  webhook_url: string
  secret_token: string
  mode: 'pull' | 'push'
  enabled: boolean
}

export interface MailTestResult {
  ok: boolean
  status_code?: number
  latency_ms?: number
  message: string
  checked_at: string
}

export interface LabEntryInfo {
  id: string
  method: string
  path: string
  profile: string
}

export interface LabInfo {
  name: string
  entries: LabEntryInfo[]
}

export interface ImportPayload {
  format: 'har' | 'curl'
  content: string
}

export interface ImportResult {
  imported_entries: number
  discovered_endpoints: string[]
  message: string
}
