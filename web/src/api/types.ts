export interface HealthStatus {
  status: string
  version?: string
  llm_configured?: boolean
  timestamp?: string
}

export interface TestTemplate {
  id: string
  name: string
  category: string
  description: string
  default_checked: boolean
  goal_prompt?: string
  methodology_prompt?: string
}

export interface TemplatePreset {
  id: string
  name: string
  description: string
  template_ids: string[]
}

export interface TemplatesResponse {
  templates: TestTemplate[]
  presets: TemplatePreset[]
}

export type TaskStatus =
  | 'pending'
  | 'running'
  | 'wrapping_up'
  | 'paused'
  | 'completed'
  | 'stopped'
  | 'failed'

export type TerminalReason =
  | 'goal_proven'
  | 'timeout_wrapup'
  | 'budget_exhausted'
  | 'manual_stop'
  | 'error'
  | string

export type PrimaryObjective = string
export type InterceptMode = 'off' | 'manual' | 'custody'

export interface Task {
  id: string
  name: string
  target_id?: string
  main_domain?: string
  company?: string
  target_url: string
  primary_objective?: PrimaryObjective
  intercept_mode?: InterceptMode
  template_ids: string[]
  note?: string
  allowed_hosts?: string[]
  max_qps?: number
  max_requests: number
  requests_used: number
  llm_total_tokens?: number
  llm_prompt_tokens?: number
  llm_completion_tokens?: number
  llm_requests?: number
  llm_failed_requests?: number
  dye_header?: string
  dye_value?: string
  worker_concurrency?: number
  timeout_minutes?: number
  worker_timeout_seconds?: number
  wrapup_grace_seconds?: number
  planner_interval_seconds?: number
  llm_chain?: string[]
  planner_profile_id?: string
  worker_profile_id?: string
  retester_profile_id?: string
  terminal_reason?: TerminalReason
  wrapup_summary?: string
  status: TaskStatus
  error_message?: string
  findings_count: number
  critical_count?: number
  high_count?: number
  medium_count?: number
  low_count?: number
  assets_count?: number
  created_at: string
  updated_at?: string
  started_at?: string
  deadline_at?: string
  finished_at?: string
}

export interface CreateTaskInput {
  name: string
  company?: string
  target_url: string
  primary_objective?: PrimaryObjective
  intercept_mode?: InterceptMode
  template_ids: string[]
  note?: string
  har_or_curl?: string
  allowed_hosts?: string[]
  max_qps?: number
  max_requests?: number
  dye_header?: string
  dye_value?: string
  worker_concurrency?: number
  timeout_minutes?: number
  worker_timeout_seconds?: number
  wrapup_grace_seconds?: number
  planner_interval_seconds?: number
  llm_chain?: string[]
  planner_profile_id?: string
  worker_profile_id?: string
  retester_profile_id?: string
  auto_start: boolean
}

export interface CreateTaskDraft {
  name?: string
  company?: string
  target_url?: string
  primary_objective?: PrimaryObjective
  intercept_mode?: InterceptMode
  template_ids?: string[]
  note?: string
  har_or_curl?: string
  allowed_hosts?: string[]
  max_qps?: number
  max_requests?: number
  dye_header?: string
  dye_value?: string
  worker_concurrency?: number
  timeout_minutes?: number
  worker_timeout_seconds?: number
  wrapup_grace_seconds?: number
  planner_interval_seconds?: number
  llm_chain?: string[]
  planner_profile_id?: string
  worker_profile_id?: string
  retester_profile_id?: string
}

export type TodoStatus = 'pending' | 'in_progress' | 'done' | 'blocked' | 'skipped'

export interface TodoItem {
  id: string
  title: string
  status: TodoStatus
  priority?: number
  worker?: string
  depends_on?: string[]
  intent_id?: string
  note?: string
  updated_at?: string
}

export type IntentStatus = 'queued' | 'running' | 'completed' | 'done' | 'timed_out' | 'failed' | 'cancelled'

export interface Intent {
  id: string
  title: string
  goal_id?: string
  worker?: string
  status: IntentStatus
  priority?: number
  summary?: string
  created_at?: string
  updated_at?: string
}

export type ActivityEventType =
  | 'planner_think'
  | 'todo_updated'
  | 'intent_dispatched'
  | 'worker_tool_call'
  | 'worker_tool_result'
  | 'graph_updated'
  | 'finding_created'
  | 'human_hint'
  | 'task_status'
  | 'broadcast'
  | 'approval_required'
  | 'approval_decided'
  | 'goal_updated'
  | 'constraint_updated'
  | 'mainagent_chat'

export interface ActivityEvent {
  id: string
  task_id?: string
  type: ActivityEventType | string
  actor?: string
  worker?: string
  tool_name?: string
  title: string
  detail?: string
  summary?: string
  metadata?: Record<string, unknown>
  created_at: string
}

export type BroadcastLevel = 'info' | 'success' | 'warn' | 'critical'

export type BroadcastCategory =
  | 'lifecycle'
  | 'planner'
  | 'asset'
  | 'finding'
  | 'llm_failover'
  | 'wrapup'
  | 'human'
  | string

export interface BroadcastItem {
  id: string
  task_id: string
  task_name?: string
  level: BroadcastLevel
  category: BroadcastCategory
  title: string
  detail?: string
  worker?: string
  created_at: string
}

export type Severity = 'critical' | 'high' | 'medium' | 'low' | 'info'
export type RetestStatus =
  | 'none'
  | 'pending'
  | 'running'
  | 'fixed'
  | 'open'
  | 'regressed'
  | 'duplicate'
  | 'false_positive'
  | 'ignored'

export interface Finding {
  id: string
  task_id: string
  title: string
  severity: Severity
  status?: RetestStatus | string
  fingerprint?: string
  entry_point: string
  auth_method: string
  template_id?: string
  summary: string
  remediation: string
  evidence_ids: string[]
  retest_status?: RetestStatus
  retest_note?: string
  retested_at?: string
  created_at: string
}

export interface TaskDetail {
  task: Task
  todos: TodoItem[]
  intents: Intent[]
  activities: ActivityEvent[]
  broadcasts: BroadcastItem[]
  findings?: Finding[]
}

export type ExplorationNodeKind = 'goal' | 'intent' | 'fact' | 'finding' | 'hint'

export interface ExplorationNode {
  id: string
  kind: ExplorationNodeKind | string
  label: string
  summary?: string
  status?: string
  severity?: Severity | string
  asset_id?: string
  traffic_id?: string
  metadata?: Record<string, unknown>
  position?: { x: number; y: number }
  data?: Record<string, unknown>
}

export interface ExplorationEdge {
  id: string
  source: string
  target: string
  relation?: string
  label?: string
  animated?: boolean
}

export interface GraphAnchor {
  node_id: string
  asset_id: string
  label?: string
}

export interface TaskGraphResponse {
  nodes: ExplorationNode[]
  edges: ExplorationEdge[]
  anchors: GraphAnchor[]
}

export interface TrafficRecord {
  id: string
  task_id?: string
  project_id?: string
  method: string
  url: string
  request_headers: Record<string, string>
  request_body: string
  status_code: number
  response_headers: Record<string, string>
  response_body: string
  latency_ms: number
  dye_header?: string
  dye_value?: string
  dyed?: boolean
  redacted?: boolean
  probe_meta?: Record<string, string>
  created_at: string
}

export type AssetNodeKind =
  | 'company'
  | 'domain'
  | 'url'
  | 'entry_point'
  | 'endpoint'
  | 'auth_method'
  | 'defense_control'

export interface AssetNode {
  id: string
  kind: AssetNodeKind | string
  label: string
  company?: string
  domain?: string
  url?: string
  method?: string
  entry_type?: string
  auth_method?: string
  defense_type?: string
  tested?: boolean
  risk_level?: Severity | string
  task_id?: string
  metadata?: Record<string, unknown>
  position?: { x: number; y: number }
  data?: Record<string, unknown>
}

export interface AssetEdge {
  id: string
  source: string
  target: string
  label?: string
  relation?: string
}

export interface AssetGraphResponse {
  nodes: AssetNode[]
  edges: AssetEdge[]
}

export interface ImportAssetInput {
  task_id?: string
  company?: string
  format?: 'har' | 'curl' | 'auto'
  content: string
}

export interface ImportAssetResult {
  imported_count?: number
  entry_points_added?: number
  endpoints_added?: number
  message?: string
}

export interface MailConfig {
  domain: string
  mode: 'pull' | 'push'
  worker_url: string
  webhook_url: string
  secret_token: string
  masked_token?: string
  has_secret?: boolean
  enabled: boolean
  configured?: boolean
}

export interface MailTestResult {
  ok: boolean
  status?: string
  message: string
  latency_ms?: number
}

export type LLMProvider = 'openai' | 'anthropic'
export type ReasoningEffort = 'default' | 'off' | 'low' | 'medium' | 'high' | 'max'

export interface LLMConfig {
  provider: LLMProvider
  base_url: string
  api_key?: string
  masked_key?: string
  proxy_url?: string
  model: string
  max_tokens: number
  configured: boolean
}

export interface LLMProfile {
  id: string
  name: string
  provider: LLMProvider
  base_url: string
  api_key?: string
  masked_key?: string
  proxy_url?: string
  model: string
  max_tokens: number
  context_window?: number
  thinking_enabled: boolean
  reasoning_effort: ReasoningEffort
  enabled: boolean
  priority?: number
  healthy?: boolean
  cooldown_until?: string | null
  last_error?: string
}

export interface LLMRouting {
  default_chain: string[]
  planner_profile_id: string
  worker_profile_id: string
  retester_profile_id: string
}

export interface LLMProfilesResponse {
  profiles: LLMProfile[]
  active_profile_id?: string
  routing: LLMRouting
}

export interface LLMModelOption {
  id: string
  name?: string
  owned_by?: string
}

export interface FetchLLMModelsInput {
  provider: LLMProvider
  base_url: string
  api_key?: string
  profile_id?: string
  proxy_url?: string
}

export interface FetchLLMModelsResponse {
  models: LLMModelOption[]
}

export interface LLMTestResult {
  ok: boolean
  message: string
  model?: string
  latency_ms?: number
}

export type WebSearchProvider = 'duckduckgo' | 'serpapi' | 'deepseek'

export interface WebSearchConfig {
  enabled: boolean
  provider: WebSearchProvider
  api_key?: string
  masked_key?: string
  base_url?: string
  max_results: number
  search_proxy_url?: string
}

export interface WebSearchResult {
  title: string
  url: string
  snippet: string
  source?: string
}

export interface ProxyTestResult {
  ok: boolean
  message?: string
  error?: string
  latency_ms?: number
}

export interface SearchTestResult {
  ok: boolean
  results?: WebSearchResult[]
  error?: string
  message?: string
  latency_ms?: number
}

export interface SystemSettings {
  default_worker_concurrency: number
  default_timeout_minutes: number
  wrapup_grace_seconds: number
  request_proxy_url?: string
  no_proxy?: string
  probe_insecure_skip_verify?: boolean
  probe_allow_legacy_tls?: boolean
  probe_custom_ca_pem?: string
  web_search?: WebSearchConfig
}

export interface TaskQAItem {
  id?: string
  task_id?: string
  question: string
  answer: string
  model?: string
  created_at: string
}

export interface TaskAskResponse {
  id?: string
  question?: string
  answer: string
  model?: string
  created_at: string
}

export interface LLMUsageTotal {
  requests: number
  failed_requests: number
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
}

export interface LLMUsageByModel {
  profile_id: string
  profile_name: string
  provider: string
  model: string
  requests: number
  failed_requests: number
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
  avg_latency_ms: number
}

export interface LLMUsageByRole {
  role: string
  requests: number
  failed_requests: number
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
  avg_latency_ms?: number
}

export interface LLMUsageByDay {
  date: string
  requests: number
  failed_requests: number
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
}

export interface LLMUsageResponse {
  total: LLMUsageTotal
  by_model: LLMUsageByModel[]
  by_role?: LLMUsageByRole[]
  by_day?: LLMUsageByDay[]
}

export interface AgentProfile {
  id: string
  name: string
  role: string
  description: string
  system_prompt: string
  llm_profile_id: string
  max_turns: number
  enabled_tools: string[]
  enabled_mcp_servers?: string[]
  enabled_skills?: string[]
  enabled: boolean
}

export interface ToolSpec {
  name: string
  display_name: string
  category: string
  description: string
  parameters_schema?: Record<string, unknown> | string
  enabled: boolean
  read_only?: boolean
  call_count: number
}

export interface SkillItem {
  id: string
  name: string
  category: string
  description: string
  content: string
  enabled: boolean
  builtin: boolean
}

export type MCPTransport = 'http' | 'sse'

export interface MCPRemoteTool {
  name: string
  qualified_name: string
  description?: string
  input_schema?: Record<string, unknown>
  server_id?: string
}

export interface MCPServer {
  id: string
  name: string
  transport: MCPTransport
  url: string
  headers?: Record<string, string>
  enabled: boolean
  tools?: MCPRemoteTool[]
  healthy: boolean
  last_sync_at?: string | null
  last_error?: string
}

export interface MCPServerInput {
  name: string
  transport: MCPTransport
  url: string
  headers?: Record<string, string>
  enabled: boolean
}

export interface MCPTestResult {
  ok: boolean
  message: string
  server_name?: string
  server_version?: string
  protocol_version?: string
  tool_count?: number
  latency_ms?: number
}

// Two-Tier Red-Team Objectives, Constraints, MainAgent Chat & High-Risk Intercept Approvals
export type GoalStatus = 'active' | 'in_progress' | 'proven' | 'completed' | 'cancelled' | string

export interface GoalItem {
  id: string
  task_id?: string
  text?: string
  title?: string
  description?: string
  methodology?: string
  label?: string
  is_primary?: boolean
  parent_goal_id?: string
  category?: string
  status?: GoalStatus
  source?: string
  created_at?: string
  updated_at?: string
  metadata?: Record<string, unknown>
}

export type ConstraintType = 'allow' | 'deny'

export interface ConstraintItem {
  id: string
  task_id?: string
  type?: ConstraintType | string
  rule?: string
  description?: string
  severity?: string
  source?: string
  created_at?: string
}

export interface TaskGoalsResponse {
  goals: GoalItem[]
  constraints: ConstraintItem[]
}

export interface ChatMessage {
  id: string
  task_id?: string
  role: 'user' | 'assistant'
  content: string
  actions_taken?: string[]
  created_at: string
}

export type ApprovalStatus =
  | 'pending'
  | 'approved'
  | 'rejected'
  | 'auto_approved'
  | 'auto_rejected'
  | 'timeout_rejected'

export type ApprovalDecision = 'approve' | 'reject' | 'approve_similar'

export interface ApprovalRecord {
  id: string
  task_id: string
  intent_id?: string
  worker?: string
  tool_name: string
  arguments?: Record<string, unknown> | string
  risk_reason: string
  rule_key?: string
  mode?: InterceptMode | string
  status: ApprovalStatus
  decision_by?: string
  decision_note?: string
  created_at: string
  expires_at?: string
  decided_at?: string
}

export interface TaskApprovalsResponse {
  approvals: ApprovalRecord[]
  intercept_mode: InterceptMode
}

export type CustodyFallback = 'escalate_manual' | 'auto_reject'

export interface BuiltinInterceptRule {
  id: string
  name: string
  category: string
  severity: 'critical' | 'high' | 'medium' | string
  description: string
  enabled: boolean
  builtin: boolean
}

export interface CustomInterceptRule {
  id: string
  name: string
  tool_pattern: string
  arg_pattern: string
  risk_reason: string
  enabled: boolean
}

export interface InterceptConfig {
  default_mode: InterceptMode
  burst_repeat_enabled: boolean
  burst_repeat_threshold: number
  sensitive_url_enabled: boolean
  sensitive_keywords: string[]
  mcp_intercept_enabled?: boolean
  builtin_rules: BuiltinInterceptRule[]
  custom_rules: CustomInterceptRule[]
  custody_profile_id: string
  custody_fallback: CustodyFallback
  custody_timeout_seconds: number
  manual_timeout_seconds: number
  custody_system_prompt: string
}

// Target Workspace & Centralized Findings (Plan B)
export interface TargetSummary {
  id: string
  main_domain: string
  company: string
  hosts: string[]
  assets_count: number
  open_findings_count: number
  fixed_findings_count: number
  regressed_findings_count: number
  duplicate_findings_count?: number
  false_positive_findings_count?: number
  ignored_findings_count?: number
  total_findings_count: number
  tasks_count: number
  last_task_id?: string
  last_score: number
  last_summary?: string
  first_seen_at: string
  last_seen_at: string
}

export interface FindingEvidenceItem {
  task_id: string
  traffic_ids?: string[]
  summary?: string
  recorded_at: string
}

export interface FindingStatusHistoryRecord {
  id: string
  finding_id: string
  task_id?: string
  from_status?: string
  to_status: string
  reason?: string
  changed_by: string
  operator?: string
  created_at: string
}

export interface CentralFinding {
  id: string
  project_id: string
  run_id: string
  target_id: string
  main_domain: string
  host: string
  path: string
  param_name?: string
  vuln_type: string
  fingerprint: string
  status: 'open' | 'fixed' | 'regressed' | 'duplicate' | 'false_positive' | 'ignored' | string
  retest_status: string
  severity: Severity
  title: string
  entry_point: string
  auth_method: string
  summary: string
  remediation: string
  asset_id?: string
  source_task_id: string
  last_task_id: string
  verify_count: number
  evidence_ids: string[]
  evidence?: FindingEvidenceItem[]
  retest_note?: string
  first_seen_at: string
  last_seen_at: string
  retested_at?: string | null
  created_at: string
  status_history?: FindingStatusHistoryRecord[]
}

export interface TargetTaskBrief {
  id: string
  target_url: string
  host: string
  status: TaskStatus
  score: number
  findings_count: number
  requests_used: number
  wrapup_summary?: string
  created_at: string
  finished_at?: string | null
}

export interface TargetWorkspaceResponse {
  target: TargetSummary
  assets: AssetNode[]
  findings: CentralFinding[]
  tasks: TargetTaskBrief[]
}

export interface TargetHistoryAssetSample {
  id: string
  node_type: string
  name: string
  company?: string
  domain?: string
  url?: string
  tested?: boolean
}

export interface TargetHistoryContext {
  target_id: string
  main_domain: string
  company: string
  hosts: string[]
  known_asset_count: number
  sample_assets: TargetHistoryAssetSample[]
  open_finding_count: number
  fixed_finding_count: number
  regressed_finding_count: number
  duplicate_finding_count?: number
  false_positive_finding_count?: number
  ignored_finding_count?: number
  folded_open_finding_count?: number
  total_finding_count: number
  top_open_findings: CentralFinding[]
  historical_task_count: number
  historical_tasks?: TargetTaskBrief[]
  last_task_id?: string
  last_score: number
  last_tested_at?: string | null
  last_summary?: string
  first_seen_at?: string | null
  last_seen_at?: string | null
  has_history: boolean
}

export interface TaskHistoryContextResponse {
  task_id: string
  disclaimer: string
  context: TargetHistoryContext
  planner_preview?: string
}

export interface PatchFindingPayload {
  status?: 'open' | 'fixed' | 'regressed' | 'duplicate' | 'false_positive' | 'ignored'
  severity?: Severity
  reason?: string
  operator?: string
  task_id?: string
}

export interface PatchFindingResponse {
  ok: boolean
  finding: CentralFinding
  history_entry: FindingStatusHistoryRecord
}

export interface AgentTraceRecord {
  id?: number
  task_id: string
  actor_role: 'planner' | 'main_agent' | 'goals' | 'retester' | string
  run_ref?: string
  step_id: string
  kind: 'thinking' | 'tool_result' | 'result' | 'error' | string
  tool_name?: string
  is_error?: boolean
  arguments?: string
  summary: string
  detail?: string
  created_at: string
}

export interface AgentTracesResponse {
  task_id: string
  count: number
  include_detail: boolean
  traces: AgentTraceRecord[]
}

export interface BrowserLiveConfigSummary {
  fps: number
  throttle_ms: number
  max_width: number
  max_height: number
  jpeg_quality: number
  max_observers_per_task: number
  max_observers_global: number
}

export interface BrowserLiveSessionInfo {
  id: string
  task_id: string
  url: string
  title?: string
  profile?: string
  action?: string
  active: boolean
  streaming: boolean
  viewport_width?: number
  viewport_height?: number
  started_at: string
  updated_at: string
}

export interface BrowserLiveFrameMeta {
  type: string
  task_id: string
  session_id: string
  seq: number
  timestamp: string
  url?: string
  title?: string
  profile?: string
  action?: string
  width?: number
  height?: number
  format: string
  bytes: number
  live: boolean
  keyframe_id?: string
}

export interface BrowserLiveKeyframeSummary {
  id: string
  task_id: string
  session_id: string
  url?: string
  title?: string
  profile?: string
  action?: string
  reason?: string
  width?: number
  height?: number
  bytes: number
  captured_at: string
}

export interface BrowserLiveStateSnapshot {
  type?: string
  task_id: string
  selected_session_id?: string
  paused?: boolean
  config: BrowserLiveConfigSummary
  sessions: BrowserLiveSessionInfo[]
  keyframes: BrowserLiveKeyframeSummary[]
  observers: number
  dropped_frames?: number
  last_error?: string
}

export interface DeleteTaskOptions {
  delete_conversations: boolean
  delete_traces: boolean
  delete_traffic: boolean
  delete_findings: boolean
  delete_assets: boolean
  prune_orphan_target: boolean
  force: boolean
}

export interface DeleteTaskCounts {
  conversations_deleted: number
  conversations_detached: number
  traces_deleted: number
  traffic_deleted: number
  findings_deleted: number
  findings_detached: number
  assets_deleted: number
  assets_detached: number
  targets_pruned: number
  sessions_closed: number
  ws_observers_closed: number
  sse_subscribers_closed: number
  keyframes_cleared: number
  broadcasts_removed: number
  approvals_removed: number
  intents_removed: number
}

export interface TaskDeletePreview {
  task_id: string
  name: string
  target_url: string
  main_domain?: string
  status: TaskStatus
  is_active: boolean
  requires_force: boolean
  active_sessions: number
  active_ws_observers: number
  active_sse_subscribers: number
  cached_keyframes: number
  conversations_count: number
  traces_count: number
  traffic_count: number
  findings_count: number
  exclusive_assets_count: number
  shared_assets_count: number
  orphan_targets_count: number
}

export interface BatchTaskDeletePreviewSummary {
  total_tasks: number
  active_tasks: number
  requires_force: boolean
  active_sessions: number
  active_ws_observers: number
  active_sse_subscribers: number
  cached_keyframes: number
  conversations_count: number
  traces_count: number
  traffic_count: number
  findings_count: number
  exclusive_assets_count: number
  shared_assets_count: number
  orphan_targets_count: number
}

export interface BatchTaskDeletePreview {
  items: TaskDeletePreview[]
  missing_ids: string[]
  summary: BatchTaskDeletePreviewSummary
}

export interface DeleteTaskResult {
  deleted: string
  already_deleted: boolean
  counts: DeleteTaskCounts
  warnings?: string[]
}

export interface BatchDeleteTaskItem {
  task_id: string
  ok: boolean
  code?: string
  error?: string
  result?: DeleteTaskResult
}

export interface BatchDeleteTaskResult {
  total: number
  succeeded: number
  failed: number
  items: BatchDeleteTaskItem[]
}

export interface DetachedConversationRecord {
  id: string
  task_id?: string
  source_task_id: string
  target_url?: string
  role: 'user' | 'assistant'
  content: string
  actions_taken?: string[]
  detached_at?: string | null
  created_at: string
}
