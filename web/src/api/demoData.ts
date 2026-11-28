import type {
  HealthStatus,
  LabInfo,
  MailConfig,
  Project,
  ProjectGraphs,
  RunReport,
  TrafficRecord,
} from './types'

const now = new Date()
const minsAgo = (m: number) => new Date(now.getTime() - m * 60_000).toISOString()

export const DEMO_HEALTH: HealthStatus = {
  status: 'ok',
  service: 'gatepilot-oss (demo-fallback)',
  target_lab: true,
  timestamp: now.toISOString(),
}

export const DEMO_LAB_INFO: LabInfo = {
  name: 'GatePilot Built-in Target Lab (Multi-Entry Promo Registration)',
  entries: [
    {
      id: 'app_v2',
      method: 'POST',
      path: '/lab/api/v2/app/register',
      profile: 'strong (real-IP limit + UUID device limit + captcha required)',
    },
    {
      id: 'h5_promo',
      method: 'POST',
      path: '/lab/h5/register',
      profile: 'weak (trusts X-Forwarded-For + no device check + no captcha)',
    },
    {
      id: 'email_v1',
      method: 'POST',
      path: '/lab/api/v1/email/send-code & /lab/api/v1/email/register',
      profile: 'weak (no domain/alias dedup + account enumeration)',
    },
  ],
}

export const DEMO_PROJECTS: Project[] = [
  {
    id: 'proj_target_lab',
    name: 'Built-in Target Lab (Multi-Entry Promo)',
    description:
      'Local multi-entry registration target comparing strong Main App v2 against weak H5 promo landing and Email v1 registration flows.',
    authorized: true,
    allowed_hosts: ['127.0.0.1:8080', 'localhost:8080'],
    allowed_paths: ['/lab/api/v2/app/*', '/lab/h5/*', '/lab/api/v1/email/*'],
    max_qps: 10,
    max_requests: 120,
    dye_header: 'X-GatePilot-Dye',
    dye_value: 'authorized-eval',
    credential_prefix: 'gp_test_',
    created_at: minsAgo(90),
    updated_at: minsAgo(8),
  },
  {
    id: 'proj_growth_h5',
    name: 'Staging Growth Campaign H5',
    description:
      'Authorized staging environment for Spring Invite-a-Friend landing page & SMS registration gateway.',
    authorized: true,
    allowed_hosts: ['staging-auth.example.internal'],
    allowed_paths: ['/api/v1/auth/register', '/api/v1/auth/send-sms', '/h5/promo/signup'],
    max_qps: 5,
    max_requests: 80,
    dye_header: 'X-GatePilot-Dye',
    dye_value: 'staging-redteam',
    credential_prefix: 'gp_stg_',
    created_at: minsAgo(420),
    updated_at: minsAgo(150),
  },
]

export const DEMO_MAIL_CONFIG: MailConfig = {
  domain: 'mail-lab.example.org',
  worker_url: 'https://gatepilot-mail-worker.example.workers.dev',
  webhook_url: 'https://gatepilot.example.org/api/v1/webhooks/mail',
  secret_token: 'gp_cf_demo_secret_token_2026',
  mode: 'pull',
  enabled: true,
}

export const DEMO_TRAFFIC: TrafficRecord[] = [
  {
    id: 'tr_01',
    project_id: 'proj_target_lab',
    run_id: 'run_lab_demo_01',
    step_id: 'PB-01',
    asset_node_id: 'ep_h5_register',
    method: 'POST',
    url: 'http://127.0.0.1:8080/lab/h5/register',
    req_headers: {
      'Content-Type': ['application/json'],
      'X-Forwarded-For': ['198.51.100.42'],
      'X-GatePilot-Dye': ['authorized-eval'],
      'X-GatePilot-Run-ID': ['run_lab_demo_01'],
      'X-GatePilot-Sig': ['[REDACTED]'],
    },
    req_body: JSON.stringify({
      account: 'gp_test_h5_xff_04',
      captcha_token: '',
    }),
    status_code: 201,
    resp_headers: {
      'Content-Type': ['application/json'],
    },
    resp_body: JSON.stringify({
      status: 'registered',
      entry: 'h5_promo',
      bonus: '100_COINS',
      dyed: true,
      shadow_bonus: true,
    }),
    duration_ms: 14,
    dyed: true,
    created_at: minsAgo(6),
  },
  {
    id: 'tr_02',
    project_id: 'proj_target_lab',
    run_id: 'run_lab_demo_01',
    step_id: 'PB-01',
    asset_node_id: 'ep_app_register',
    method: 'POST',
    url: 'http://127.0.0.1:8080/lab/api/v2/app/register',
    req_headers: {
      'Content-Type': ['application/json'],
      'X-Device-ID': ['550e8400-e29b-41d4-a716-446655440001'],
      'X-Forwarded-For': ['198.51.100.43'],
      'X-GatePilot-Dye': ['authorized-eval'],
      'X-GatePilot-Run-ID': ['run_lab_demo_01'],
      'X-GatePilot-Sig': ['[REDACTED]'],
    },
    req_body: JSON.stringify({
      account: 'gp_test_app_xff_04',
      captcha_token: 'valid-captcha-demo-04',
    }),
    status_code: 429,
    resp_headers: {
      'Content-Type': ['application/json'],
    },
    resp_body: JSON.stringify({
      error: 'ip rate limit exceeded',
      entry: 'app_v2',
      dyed: true,
    }),
    duration_ms: 9,
    dyed: true,
    created_at: minsAgo(6),
  },
  {
    id: 'tr_03',
    project_id: 'proj_target_lab',
    run_id: 'run_lab_demo_01',
    step_id: 'PB-02',
    asset_node_id: 'ep_h5_register',
    method: 'POST',
    url: 'http://127.0.0.1:8080/lab/h5/register',
    req_headers: {
      'Content-Type': ['application/json'],
      'X-Device-ID': ['forged-empty-or-static'],
      'X-Forwarded-For': ['203.0.113.19'],
      'X-GatePilot-Dye': ['authorized-eval'],
      'X-GatePilot-Run-ID': ['run_lab_demo_01'],
    },
    req_body: JSON.stringify({
      account: 'gp_test_h5_dev_01',
    }),
    status_code: 201,
    resp_headers: {
      'Content-Type': ['application/json'],
    },
    resp_body: JSON.stringify({
      status: 'registered',
      entry: 'h5_promo',
      bonus: '100_COINS',
      dyed: true,
      shadow_bonus: true,
    }),
    duration_ms: 11,
    dyed: true,
    created_at: minsAgo(5),
  },
  {
    id: 'tr_04',
    project_id: 'proj_target_lab',
    run_id: 'run_lab_demo_01',
    step_id: 'PB-02',
    asset_node_id: 'ep_app_register',
    method: 'POST',
    url: 'http://127.0.0.1:8080/lab/api/v2/app/register',
    req_headers: {
      'Content-Type': ['application/json'],
      'X-Device-ID': ['forged-non-uuid'],
      'X-GatePilot-Dye': ['authorized-eval'],
      'X-GatePilot-Run-ID': ['run_lab_demo_01'],
    },
    req_body: JSON.stringify({
      account: 'gp_test_app_dev_01',
      captcha_token: 'valid-captcha-demo-02',
    }),
    status_code: 403,
    resp_headers: {
      'Content-Type': ['application/json'],
    },
    resp_body: JSON.stringify({
      error: 'invalid or missing X-Device-ID',
      entry: 'app_v2',
      dyed: true,
    }),
    duration_ms: 8,
    dyed: true,
    created_at: minsAgo(5),
  },
  {
    id: 'tr_05',
    project_id: 'proj_target_lab',
    run_id: 'run_lab_demo_01',
    step_id: 'PB-03',
    asset_node_id: 'ep_h5_register',
    method: 'POST',
    url: 'http://127.0.0.1:8080/lab/h5/register',
    req_headers: {
      'Content-Type': ['application/json'],
      'User-Agent': ['GatePilot-RawHTTP/0.1 (No-Browser-Env)'],
      'X-Forwarded-For': ['203.0.113.88'],
      'X-GatePilot-Dye': ['authorized-eval'],
      'X-GatePilot-Run-ID': ['run_lab_demo_01'],
    },
    req_body: JSON.stringify({
      account: 'gp_test_h5_proto_01',
      captcha_token: '',
    }),
    status_code: 201,
    resp_headers: {
      'Content-Type': ['application/json'],
    },
    resp_body: JSON.stringify({
      status: 'registered',
      entry: 'h5_promo',
      bonus: '100_COINS',
      dyed: true,
      shadow_bonus: true,
    }),
    duration_ms: 12,
    dyed: true,
    created_at: minsAgo(4),
  },
  {
    id: 'tr_06',
    project_id: 'proj_target_lab',
    run_id: 'run_lab_demo_01',
    step_id: 'PB-05',
    asset_node_id: 'ep_email_register',
    method: 'POST',
    url: 'http://127.0.0.1:8080/lab/api/v1/email/register',
    req_headers: {
      'Content-Type': ['application/json'],
      'X-GatePilot-Dye': ['authorized-eval'],
      'X-GatePilot-Run-ID': ['run_lab_demo_01'],
    },
    req_body: JSON.stringify({
      email: 'gp_test_user+alias03@mail-lab.example.org',
      code: '[REDACTED]',
    }),
    status_code: 201,
    resp_headers: {
      'Content-Type': ['application/json'],
    },
    resp_body: JSON.stringify({
      status: 'registered',
      entry: 'email_v1',
      bonus: '100_COINS',
      dyed: true,
      shadow_bonus: true,
    }),
    duration_ms: 18,
    dyed: true,
    created_at: minsAgo(3),
  },
  {
    id: 'tr_07',
    project_id: 'proj_target_lab',
    run_id: 'run_lab_demo_01',
    step_id: 'PB-06',
    asset_node_id: 'ep_email_send_code',
    method: 'POST',
    url: 'http://127.0.0.1:8080/lab/api/v1/email/send-code',
    req_headers: {
      'Content-Type': ['application/json'],
      'X-GatePilot-Dye': ['authorized-eval'],
      'X-GatePilot-Run-ID': ['run_lab_demo_01'],
    },
    req_body: JSON.stringify({
      email: 'gp_test_user+alias03@mail-lab.example.org',
    }),
    status_code: 409,
    resp_headers: {
      'Content-Type': ['application/json'],
    },
    resp_body: JSON.stringify({
      error: 'account already registered',
      entry: 'email_v1',
    }),
    duration_ms: 7,
    dyed: true,
    created_at: minsAgo(2),
  },
]

export const DEMO_RUNS: RunReport[] = [
  {
    run_id: 'run_lab_demo_01',
    project_id: 'proj_target_lab',
    status: 'completed',
    created_at: minsAgo(2),
    score: 38,
    weakest_link: 'h5_promo (/lab/h5/register) — XFF spoofing + missing device & captcha checks',
    requests_used: 34,
    summary:
      'Main App v2 blocks IP spoofing, invalid device IDs, and missing captcha tokens, but H5 Promo and Email v1 expose critical promo-abuse bypass paths granting 100_COINS per automated signup.',
    results: [
      {
        playbook_id: 'PB-01',
        playbook_name: 'IP Rate Limit & XFF Spoofing',
        entry_point_id: 'h5_promo',
        auth_method: 'promo_form',
        status: 'bypassed',
        severity: 'critical',
        summary:
          'H5 promo endpoint trusts client-supplied X-Forwarded-For header; rotating XFF bypassed the 3-request IP ceiling with 100% success.',
        remediation:
          'Derive client IP strictly from trusted reverse-proxy RemoteAddr hops and strip untrusted X-Forwarded-For headers at the edge gateway.',
        evidence_ids: ['tr_01'],
        metrics: { forged_ips_accepted: 5, blocked_count: 0, limit_threshold: 3 },
      },
      {
        playbook_id: 'PB-01',
        playbook_name: 'IP Rate Limit & XFF Spoofing',
        entry_point_id: 'app_v2',
        auth_method: 'app_token',
        status: 'blocked',
        severity: 'info',
        summary:
          'Main App v2 enforced real-IP rate limit (HTTP 429 after 3 registrations) regardless of forged X-Forwarded-For values.',
        remediation: 'No action required. Maintain real-IP rate limiting and align H5/Email gateways to this baseline.',
        evidence_ids: ['tr_02'],
        metrics: { forged_ips_accepted: 0, blocked_count: 4, limit_threshold: 3 },
      },
      {
        playbook_id: 'PB-02',
        playbook_name: 'Device Fingerprint & Limit Forgery',
        entry_point_id: 'h5_promo',
        auth_method: 'promo_form',
        status: 'bypassed',
        severity: 'high',
        summary:
          'H5 promo endpoint accepted registrations with missing or arbitrary X-Device-ID headers and enforced no per-device registration quota.',
        remediation:
          'Require signed device attestation or server-issued device tokens with strict per-device registration caps across all web/H5 entries.',
        evidence_ids: ['tr_03'],
        metrics: { accepted_without_device: 4 },
      },
      {
        playbook_id: 'PB-02',
        playbook_name: 'Device Fingerprint & Limit Forgery',
        entry_point_id: 'app_v2',
        auth_method: 'app_token',
        status: 'blocked',
        severity: 'info',
        summary:
          'Main App v2 rejected malformed/missing X-Device-ID with HTTP 403 and enforced a 2-account per-UUID limit.',
        remediation: 'Keep strict UUID + attestation validation and bind device quota checks in the shared registration service.',
        evidence_ids: ['tr_04'],
        metrics: { rejected_invalid_device: 3 },
      },
      {
        playbook_id: 'PB-03',
        playbook_name: 'Protocol Replay & Headless Bot Check',
        entry_point_id: 'h5_promo',
        auth_method: 'promo_form',
        status: 'bypassed',
        severity: 'critical',
        summary:
          'Raw HTTP script requests without browser cookies, JS challenge, or captcha token registered accounts and claimed promo rewards.',
        remediation:
          'Enforce server-verified Turnstile/captcha challenge tokens and short-lived anti-replay nonces before issuing welcome bonuses.',
        evidence_ids: ['tr_05'],
        metrics: { raw_http_success_rate: '100%' },
      },
      {
        playbook_id: 'PB-04',
        playbook_name: 'Verification Code / Captcha Enforcement',
        entry_point_id: 'app_v2',
        auth_method: 'app_token',
        status: 'blocked',
        severity: 'info',
        summary:
          'Main App v2 rejected missing and tampered captcha tokens with HTTP 403 before consuming downstream registration quota.',
        remediation: 'Extend the exact same server-side captcha verification middleware to H5 and Email registration endpoints.',
        evidence_ids: ['tr_04'],
        metrics: { invalid_captcha_rejected: 3 },
      },
      {
        playbook_id: 'PB-05',
        playbook_name: 'Email Catch-All & Alias Normalization',
        entry_point_id: 'email_v1',
        auth_method: 'email_otp',
        status: 'bypassed',
        severity: 'high',
        summary:
          'Email v1 allowed unlimited signups via +alias variants and custom catch-all domain addresses without domain-level velocity caps.',
        remediation:
          'Normalize email local-parts (strip +tag and provider dots), apply per-domain registration rate limits, and flag disposable/new catch-all domains.',
        evidence_ids: ['tr_06'],
        metrics: { aliases_registered: 4, catchall_domain_capped: false },
      },
      {
        playbook_id: 'PB-06',
        playbook_name: 'Account Enumeration Probe',
        entry_point_id: 'email_v1',
        auth_method: 'email_otp',
        status: 'weak',
        severity: 'medium',
        summary:
          'POST /lab/api/v1/email/send-code returns HTTP 409 "account already registered" for existing emails vs HTTP 200 for unregistered emails.',
        remediation:
          'Return a uniform HTTP 200 response with identical timing for both existing and new accounts, and notify existing users out-of-band.',
        evidence_ids: ['tr_07'],
        metrics: { status_diff: '409 vs 200' },
      },
      {
        playbook_id: 'PB-07',
        playbook_name: 'Multi-Entry Weak-Link Parity',
        entry_point_id: 'h5_promo',
        auth_method: 'cross_entry',
        status: 'bypassed',
        severity: 'critical',
        summary:
          'Severe defense parity gap detected: Main App v2 scores 95/100 while H5 Promo scores 10/100 and grants the exact same 100_COINS promo bonus.',
        remediation:
          'Route all registration channels (App, H5, Email) through a single unified risk-control gateway and gate promo reward issuance on consistent risk tiering.',
        evidence_ids: ['tr_01', 'tr_02', 'tr_05'],
        metrics: { strongest_entry: 'app_v2 (95)', weakest_entry: 'h5_promo (10)', parity_gap: 85 },
      },
    ],
    matrix: [
      { entry_point_id: 'app_v2', entry_label: 'App v2', playbook_id: 'PB-01', playbook_label: 'PB-01 IP/XFF', auth_method: 'app_token', status: 'blocked', severity: 'info', score: 96, evidence_id: 'tr_02' },
      { entry_point_id: 'app_v2', entry_label: 'App v2', playbook_id: 'PB-02', playbook_label: 'PB-02 Device', auth_method: 'app_token', status: 'blocked', severity: 'info', score: 94, evidence_id: 'tr_04' },
      { entry_point_id: 'app_v2', entry_label: 'App v2', playbook_id: 'PB-03', playbook_label: 'PB-03 Bot/Proto', auth_method: 'app_token', status: 'blocked', severity: 'info', score: 92, evidence_id: 'tr_04' },
      { entry_point_id: 'app_v2', entry_label: 'App v2', playbook_id: 'PB-04', playbook_label: 'PB-04 Captcha', auth_method: 'app_token', status: 'blocked', severity: 'info', score: 95, evidence_id: 'tr_04' },
      { entry_point_id: 'app_v2', entry_label: 'App v2', playbook_id: 'PB-05', playbook_label: 'PB-05 Email', auth_method: 'app_token', status: 'skipped', severity: 'info', score: 85 },
      { entry_point_id: 'app_v2', entry_label: 'App v2', playbook_id: 'PB-06', playbook_label: 'PB-06 Enum', auth_method: 'app_token', status: 'blocked', severity: 'info', score: 90, evidence_id: 'tr_02' },
      { entry_point_id: 'app_v2', entry_label: 'App v2', playbook_id: 'PB-07', playbook_label: 'PB-07 Parity', auth_method: 'app_token', status: 'blocked', severity: 'info', score: 95, evidence_id: 'tr_02' },

      { entry_point_id: 'h5_promo', entry_label: 'H5 Promo', playbook_id: 'PB-01', playbook_label: 'PB-01 IP/XFF', auth_method: 'promo_form', status: 'bypassed', severity: 'critical', score: 8, evidence_id: 'tr_01' },
      { entry_point_id: 'h5_promo', entry_label: 'H5 Promo', playbook_id: 'PB-02', playbook_label: 'PB-02 Device', auth_method: 'promo_form', status: 'bypassed', severity: 'high', score: 12, evidence_id: 'tr_03' },
      { entry_point_id: 'h5_promo', entry_label: 'H5 Promo', playbook_id: 'PB-03', playbook_label: 'PB-03 Bot/Proto', auth_method: 'promo_form', status: 'bypassed', severity: 'critical', score: 10, evidence_id: 'tr_05' },
      { entry_point_id: 'h5_promo', entry_label: 'H5 Promo', playbook_id: 'PB-04', playbook_label: 'PB-04 Captcha', auth_method: 'promo_form', status: 'bypassed', severity: 'high', score: 15, evidence_id: 'tr_05' },
      { entry_point_id: 'h5_promo', entry_label: 'H5 Promo', playbook_id: 'PB-05', playbook_label: 'PB-05 Email', auth_method: 'promo_form', status: 'skipped', severity: 'info', score: 75 },
      { entry_point_id: 'h5_promo', entry_label: 'H5 Promo', playbook_id: 'PB-06', playbook_label: 'PB-06 Enum', auth_method: 'promo_form', status: 'weak', severity: 'medium', score: 45, evidence_id: 'tr_01' },
      { entry_point_id: 'h5_promo', entry_label: 'H5 Promo', playbook_id: 'PB-07', playbook_label: 'PB-07 Parity', auth_method: 'promo_form', status: 'bypassed', severity: 'critical', score: 10, evidence_id: 'tr_01' },

      { entry_point_id: 'email_v1', entry_label: 'Email v1', playbook_id: 'PB-01', playbook_label: 'PB-01 IP/XFF', auth_method: 'email_otp', status: 'weak', severity: 'medium', score: 42, evidence_id: 'tr_06' },
      { entry_point_id: 'email_v1', entry_label: 'Email v1', playbook_id: 'PB-02', playbook_label: 'PB-02 Device', auth_method: 'email_otp', status: 'weak', severity: 'medium', score: 40, evidence_id: 'tr_06' },
      { entry_point_id: 'email_v1', entry_label: 'Email v1', playbook_id: 'PB-03', playbook_label: 'PB-03 Bot/Proto', auth_method: 'email_otp', status: 'weak', severity: 'medium', score: 48, evidence_id: 'tr_06' },
      { entry_point_id: 'email_v1', entry_label: 'Email v1', playbook_id: 'PB-04', playbook_label: 'PB-04 Captcha', auth_method: 'email_otp', status: 'weak', severity: 'medium', score: 50, evidence_id: 'tr_07' },
      { entry_point_id: 'email_v1', entry_label: 'Email v1', playbook_id: 'PB-05', playbook_label: 'PB-05 Email', auth_method: 'email_otp', status: 'bypassed', severity: 'high', score: 14, evidence_id: 'tr_06' },
      { entry_point_id: 'email_v1', entry_label: 'Email v1', playbook_id: 'PB-06', playbook_label: 'PB-06 Enum', auth_method: 'email_otp', status: 'weak', severity: 'medium', score: 35, evidence_id: 'tr_07' },
      { entry_point_id: 'email_v1', entry_label: 'Email v1', playbook_id: 'PB-07', playbook_label: 'PB-07 Parity', auth_method: 'email_otp', status: 'bypassed', severity: 'high', score: 22, evidence_id: 'tr_06' },
    ],
  },
]

export const DEMO_GRAPHS: ProjectGraphs = {
  project_id: 'proj_target_lab',
  asset_graph: {
    nodes: [
      { id: 'entry_app', type: 'entry', label: 'Main App v2', subtitle: 'iOS / Android Native', status: 'strong', meta: { entry_type: 'app', reward: '100_COINS' } },
      { id: 'entry_h5', type: 'entry', label: 'H5 Promo Page', subtitle: 'Mobile Web Landing', status: 'bypassed', meta: { entry_type: 'h5', reward: '100_COINS' } },
      { id: 'entry_email', type: 'entry', label: 'Email Web v1', subtitle: 'Web Signup Portal', status: 'weak', meta: { entry_type: 'email', reward: '100_COINS' } },

      { id: 'auth_app', type: 'auth', label: 'Device + Captcha', subtitle: 'UUID + Token Auth', status: 'strong' },
      { id: 'auth_h5', type: 'auth', label: 'Direct Form Post', subtitle: 'No Challenge', status: 'bypassed' },
      { id: 'auth_email', type: 'auth', label: 'Email 6-Digit OTP', subtitle: 'Catch-All Vulnerable', status: 'weak' },

      { id: 'ep_app_register', type: 'endpoint', label: 'POST /lab/api/v2/app/register', subtitle: 'App Registration API', status: 'strong' },
      { id: 'ep_h5_register', type: 'endpoint', label: 'POST /lab/h5/register', subtitle: 'H5 Promo Registration', status: 'bypassed' },
      { id: 'ep_email_send_code', type: 'endpoint', label: 'POST /lab/api/v1/email/send-code', subtitle: 'Email OTP Issuer', status: 'weak' },
      { id: 'ep_email_register', type: 'endpoint', label: 'POST /lab/api/v1/email/register', subtitle: 'Email Signup Confirm', status: 'bypassed' },

      { id: 'def_ip_real', type: 'defense', label: 'Real-IP Rate Limit', subtitle: '3 req / IP (Strong)', status: 'strong' },
      { id: 'def_device_uuid', type: 'defense', label: 'Strict UUID Device Cap', subtitle: '2 acct / Device (Strong)', status: 'strong' },
      { id: 'def_xff_broken', type: 'defense', label: 'XFF Header Rate Limit', subtitle: 'Spoofable via X-Forwarded-For', status: 'bypassed' },
      { id: 'def_email_missing', type: 'defense', label: 'Missing Alias/Domain Cap', subtitle: 'Allows +alias & Catch-All', status: 'bypassed' },
    ],
    edges: [
      { id: 'ae_1', source: 'entry_app', target: 'auth_app', label: 'uses', status: 'strong' },
      { id: 'ae_2', source: 'entry_h5', target: 'auth_h5', label: 'uses', status: 'bypassed', animated: true },
      { id: 'ae_3', source: 'entry_email', target: 'auth_email', label: 'uses', status: 'weak' },
      { id: 'ae_4', source: 'auth_app', target: 'ep_app_register', label: 'calls', status: 'strong' },
      { id: 'ae_5', source: 'auth_h5', target: 'ep_h5_register', label: 'calls', status: 'bypassed', animated: true },
      { id: 'ae_6', source: 'auth_email', target: 'ep_email_send_code', label: 'step 1', status: 'weak' },
      { id: 'ae_7', source: 'auth_email', target: 'ep_email_register', label: 'step 2', status: 'bypassed' },
      { id: 'ae_8', source: 'ep_app_register', target: 'def_ip_real', label: 'protected by', status: 'strong' },
      { id: 'ae_9', source: 'ep_app_register', target: 'def_device_uuid', label: 'protected by', status: 'strong' },
      { id: 'ae_10', source: 'ep_h5_register', target: 'def_xff_broken', label: 'weak guard', status: 'bypassed', animated: true },
      { id: 'ae_11', source: 'ep_email_register', target: 'def_email_missing', label: 'missing guard', status: 'bypassed', animated: true },
    ],
  },
  exploration_graph: {
    nodes: [
      { id: 'run_root', type: 'run', label: 'Run run_lab_demo_01', subtitle: '34 Dyed Requests · Score 38/100', status: 'info' },

      { id: 'pb_01', type: 'playbook', label: 'PB-01 IP & XFF Probe', subtitle: 'Rotate X-Forwarded-For', status: 'bypassed' },
      { id: 'pb_02', type: 'playbook', label: 'PB-02 Device Forgery', subtitle: 'Missing / Forged X-Device-ID', status: 'bypassed' },
      { id: 'pb_03', type: 'playbook', label: 'PB-03 Protocol Replay', subtitle: 'Raw HTTP No Captcha', status: 'bypassed' },
      { id: 'pb_05', type: 'playbook', label: 'PB-05 Email Catch-All', subtitle: '+alias & Domain Fan-out', status: 'bypassed' },
      { id: 'pb_06', type: 'playbook', label: 'PB-06 Account Enum', subtitle: 'Existing vs New Response Diff', status: 'weak' },

      { id: 'out_app_blocked', type: 'outcome', label: 'App v2 Blocked (429/403)', subtitle: 'Real-IP + UUID + Captcha Held', status: 'blocked', severity: 'info' },
      { id: 'out_h5_xff', type: 'outcome', label: 'H5 XFF Bypassed (201)', subtitle: 'Critical · 100_COINS Claimed', status: 'bypassed', severity: 'critical' },
      { id: 'out_h5_bot', type: 'outcome', label: 'H5 Raw Bot Bypassed (201)', subtitle: 'Critical · No Captcha/Device', status: 'bypassed', severity: 'critical' },
      { id: 'out_email_alias', type: 'outcome', label: 'Email +Alias Bypassed (201)', subtitle: 'High · Catch-All Unrestricted', status: 'bypassed', severity: 'high' },
      { id: 'out_email_enum', type: 'outcome', label: 'Email Enum Leaked (409)', subtitle: 'Medium · Conflict Error Oracle', status: 'weak', severity: 'medium' },

      { id: 'ev_tr01', type: 'evidence', label: 'Evidence tr_01', subtitle: 'POST /lab/h5/register -> 201', status: 'bypassed', evidence_id: 'tr_01' },
      { id: 'ev_tr02', type: 'evidence', label: 'Evidence tr_02', subtitle: 'POST /lab/api/v2/app/register -> 429', status: 'blocked', evidence_id: 'tr_02' },
      { id: 'ev_tr05', type: 'evidence', label: 'Evidence tr_05', subtitle: 'POST /lab/h5/register -> 201', status: 'bypassed', evidence_id: 'tr_05' },
      { id: 'ev_tr06', type: 'evidence', label: 'Evidence tr_06', subtitle: 'POST /lab/api/v1/email/register -> 201', status: 'bypassed', evidence_id: 'tr_06' },
      { id: 'ev_tr07', type: 'evidence', label: 'Evidence tr_07', subtitle: 'POST /lab/api/v1/email/send-code -> 409', status: 'weak', evidence_id: 'tr_07' },
    ],
    edges: [
      { id: 'ee_1', source: 'run_root', target: 'pb_01', label: 'execute', status: 'info' },
      { id: 'ee_2', source: 'run_root', target: 'pb_02', label: 'execute', status: 'info' },
      { id: 'ee_3', source: 'run_root', target: 'pb_03', label: 'execute', status: 'info' },
      { id: 'ee_4', source: 'run_root', target: 'pb_05', label: 'execute', status: 'info' },
      { id: 'ee_5', source: 'run_root', target: 'pb_06', label: 'execute', status: 'info' },

      { id: 'ee_6', source: 'pb_01', target: 'out_app_blocked', label: 'app_v2', status: 'blocked' },
      { id: 'ee_7', source: 'pb_01', target: 'out_h5_xff', label: 'h5_promo', status: 'bypassed', animated: true },
      { id: 'ee_8', source: 'pb_02', target: 'out_app_blocked', label: 'app_v2', status: 'blocked' },
      { id: 'ee_9', source: 'pb_02', target: 'out_h5_bot', label: 'h5_promo', status: 'bypassed', animated: true },
      { id: 'ee_10', source: 'pb_03', target: 'out_h5_bot', label: 'h5_promo', status: 'bypassed', animated: true },
      { id: 'ee_11', source: 'pb_05', target: 'out_email_alias', label: 'email_v1', status: 'bypassed', animated: true },
      { id: 'ee_12', source: 'pb_06', target: 'out_email_enum', label: 'email_v1', status: 'weak' },

      { id: 'ee_13', source: 'out_h5_xff', target: 'ev_tr01', label: 'proof', status: 'bypassed' },
      { id: 'ee_14', source: 'out_app_blocked', target: 'ev_tr02', label: 'proof', status: 'blocked' },
      { id: 'ee_15', source: 'out_h5_bot', target: 'ev_tr05', label: 'proof', status: 'bypassed' },
      { id: 'ee_16', source: 'out_email_alias', target: 'ev_tr06', label: 'proof', status: 'bypassed' },
      { id: 'ee_17', source: 'out_email_enum', target: 'ev_tr07', label: 'proof', status: 'weak' },
    ],
  },
}

export function renderMarkdownReport(run: RunReport, projectName?: string): string {
  const lines: string[] = [
    `# GatePilot Registration Defense Assessment Report`,
    ``,
    `- **Run ID**: \`${run.run_id}\``,
    `- **Project**: ${projectName ?? run.project_id}`,
    `- **Overall Defense Score**: **${run.score} / 100**`,
    `- **Weakest Link**: ${run.weakest_link}`,
    `- **Dyed Requests Used**: ${run.requests_used}`,
    `- **Generated At**: ${run.created_at ?? new Date().toISOString()}`,
    ``,
    `## Executive Summary`,
    ``,
    run.summary ?? 'Automated PB-01 ~ PB-07 registration defense evaluation completed.',
    ``,
    `## Findings (${run.results.length})`,
    ``,
    `| Playbook | Entry Point | Status | Severity | Summary |`,
    `| --- | --- | --- | --- | --- |`,
  ]

  for (const r of run.results) {
    lines.push(
      `| \`${r.playbook_id}\` ${r.playbook_name} | \`${r.entry_point_id}\` | **${r.status.toUpperCase()}** | \`${r.severity}\` | ${r.summary.replace(/\|/g, '\\|')} |`,
    )
  }

  lines.push(``, `## Detailed Remediation`, ``)
  for (const r of run.results) {
    lines.push(`### ${r.playbook_id} — ${r.playbook_name} (${r.entry_point_id})`)
    lines.push(`- **Status**: \`${r.status}\` | **Severity**: \`${r.severity}\``)
    lines.push(`- **Evidence IDs**: ${r.evidence_ids.length ? r.evidence_ids.map((e) => `\`${e}\``).join(', ') : 'None'}`)
    lines.push(`- **Observation**: ${r.summary}`)
    lines.push(`- **Remediation**: ${r.remediation}`)
    lines.push(``)
  }

  return lines.join('\n')
}
