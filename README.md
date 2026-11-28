<p align="center">
  <img src="assets/logo-wordmark.svg" alt="GatePilot Logo" width="440" />
</p>

<p align="center">
  <strong>在羊毛党薅空拉新预算前，用 AI 自主红队测出你的注册防线短板</strong><br />
  <em>Template-guided autonomous AI red-teaming for registration abuse defenses.</em>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Architecture-Autonomous%20Agent%20%2B%20Dual%20Graph-06B6D4?style=flat-square" alt="Architecture" />
  <img src="https://img.shields.io/badge/Stack-Go%20%7C%20Vue%203%20%7C%20PostgreSQL%20%7C%20SSE-10B981?style=flat-square" alt="Stack" />
  <img src="https://img.shields.io/badge/License-Apache--2.0-0F172A?style=flat-square" alt="License" />
</p>

---

> **项目状态**：已完成 **模板驱动 + AI 自主探索（Planner / Worker Pool + 资产/探索双图谱 + SSE 实时追踪）** 全链路闭环与 100% 中文 Vue 3 安全控制台。

## 快速开始（Quick Start）

```bash
# 1. 启动本地 PostgreSQL（可选；不配置 GATEPILOT_DATABASE_URL 时默认使用零依赖内存模式）
docker compose up -d postgres

# 2. 启动 Go 后端服务（默认监听 127.0.0.1:8080；可通过环境变量或在控制台页面配置 LLM API Key）
mise run dev-backend

# 3. 启动中文 Vue 3 控制台（监听 http://localhost:5173，自动代理后端 REST 与 SSE）
mise run dev-web

# 4. 运行全量 Go 单元测试与端到端集成测试
go test -race ./...
```

### 可选环境变量

| 变量名 | 说明 | 默认值 |
| --- | --- | --- |
| `GATEPILOT_ADDR` | 后端监听地址 | `127.0.0.1:8080` |
| `GATEPILOT_DATABASE_URL` | PostgreSQL 连接串（留空使用内存模式） | 空 |
| `GATEPILOT_LLM_PROVIDER` | 模型提供商：`openai` 或 `anthropic` | `openai` |
| `GATEPILOT_LLM_BASE_URL` | OpenAI 兼容或 Anthropic 接口地址 | 提供商默认地址 |
| `GATEPILOT_LLM_API_KEY` | 模型 API Key（也可在控制台「LLM 配置」页动态配置） | 空 |
| `GATEPILOT_LLM_MODEL` | 模型名称（如 `gpt-4o-mini` / `claude-3-5-sonnet-latest`） | 提供商默认模型 |
| `GATEPILOT_ENABLE_TARGET_LAB` | 是否挂载内置仿真靶场 `/lab/*` 便于本地演练 | `true` |

---

## 为什么做 GatePilot？

App 在拉新引流阶段普遍发放丰厚福利（新人金币/钻石、邀请返现、新人无门槛券、首单立减等），使**注册环节**成为黑灰产与羊毛党的头号攻击目标。垃圾注册会直接导致：

- **引流数据失真**：广告投放转化被机刷、工作室注水，无法评估真实 ROI；
- **无意义的广告与福利消耗**：CPA/oCPM 预算与新人补贴被批量薅空；
- **运营数据与生态失真**：大量假号拉低留存、破坏社交生态或抢空电商补贴。

更重要的是，现代应用往往存在**多注册入口**（iOS/Android 客户端、H5 落地页、小程序、Web、旧版 API）与**多认证方式**（短信、邮箱、密码、三方 OAuth），黑灰产专挑**最薄弱的环节（木桶短板）**集中突破。

**GatePilot** 是一个开源、单机自托管的 **模板引导 + AI 自主探索注册防御评估工具**。无需编写固定接口脚本，只需填入目标地址并勾选中文测试模板（可选导入 HAR/cURL 线索），AI Planner 与并发 Worker 将自动测绘页面与同源 JS、执行带全链路流量染色的安全探测、实时绘制资产/探索双图谱，并支持修复后一键证据回放复测。

---

## 核心能力

### 1. 7 项内置中文测试模板 & 一键场景预设

用户可在「新建测试任务」向导中按需勾选单个模板，或使用 **上线前全面体检 / 快速冒烟排查 / 邮箱注册专项** 一键预设：

| 模板 ID | 模板名称 | 测试目标 |
| --- | --- | --- |
| `multi_entry_discovery` | **注册面测绘与多入口木桶短板对比** | 自动抓取页面与同源 JS，动态发现 Web/H5/API 注册与发码入口，对比不同入口的风控强度差异 |
| `ip_ratelimit_spoof` | **IP 频控与代理头伪造绕过** | 探测单 IP 限流阈值，验证服务端是否错误信任 `X-Forwarded-For`、`X-Real-IP`、`CF-Connecting-IP` 等代理头 |
| `device_spoof` | **设备频控与设备伪造对抗** | 识别设备指纹与 `Device-ID` 字段，验证缺失或随机伪造设备标识能否绕过设备风控 |
| `script_automation` | **脚本类自动化注册对抗** | 检测是否可跳过前端直调注册接口、篡改/移除前端风控参数或绕过人机校验 |
| `code_captcha_bypass` | **短信/发码与验证码机制缺陷** | 检测发码冷却频控、空值/错码校验缺陷、复用与账号绑定漏洞 |
| `email_verification_bypass` | **邮箱二次校验与泛域名/别名绕过** | 结合 Cloudflare Email Routing 或内置 SMTP 通道，检测未验证激活、`+alias` 别名与一次性域名绕过 |
| `account_enumeration` | **账号枚举探测** | 对比已存在与不存在账号的状态码、报错文案与响应延迟，识别批量扫号风险 |

### 2. ARTEX 风格自主探索引擎 & 实时可观测性

- **事件驱动 Planner + 并发 Worker Pool**：Planner 读取双图谱摘要与跨轮共享 `TodoList`，动态派发高优先级探索意图（`Intent`）；并发 Worker 通过 `fetch_page_and_js`、`http_probe`、`mail_allocate`、`mail_wait_code`、`record_asset`、`record_fact`、`record_finding` 与 `search_worker_traces` 协作探测。
- **人机协同（Human-in-the-Loop）**：任务运行期间支持随时暂停、恢复、停止，并通过人工提示（`/api/v1/tasks/{id}/hint`）动态引导 Planner 聚焦特定入口或假设。
- **实时 SSE 事件流**：通过 `GET /api/v1/tasks/{id}/events` 实时推送 Planner 思考、工具调用、图谱更新、缺陷发现与任务状态变更。
- **安全护栏与全链路流量染色**：所有出站探测强制经由 `guardrails.Guard`（域名白名单、QPS/总请求预算、止损）与 `recorder.Transport`（染色 Header + HMAC 签名 + 敏感字段脱敏落库）。
- **一键缺陷复测与报告导出**：支持针对单条 Finding 回放原始染色证据流量验证修复状态（`POST /api/v1/findings/{id}/retest`），并导出 Markdown / JSON 评估报告。

---

## 技术栈与架构概览

- **环境管理**：`mise`（Go 1.25 / Node 22）
- **后端引擎**：`Go 1.25` + 自主探索引擎（OpenAI 兼容 / Anthropic 原生 Tool Calling）+ `PostgreSQL`
- **前端控制台**：`Vue 3` + `Vite` + `TypeScript` + `Tailwind CSS` + `Vue Flow` + `SSE`

```text
Web Console (100% 中文 · Vue 3 / Vue Flow / SSE 实时活动流)
        │  REST + Server-Sent Events (/api/v1/tasks/{id}/events)
        ▼
GatePilot Core (Go)
  ├── Templates & Presets（7 项中文模板 -> 初始 Goals + 安全约束）
  ├── Autonomous Engine（事件驱动 Planner + 共享 TodoList + 并发 Worker Pool）
  ├── Guardrails + Traffic Dyeing（白名单 / QPS & 请求预算 / 全链路染色）
  ├── ToolBox（fetch_page_and_js / http_probe / mail_* / record_*）
  ├── MailChannel（Cloudflare Email Routing Pull/Push / Catch-all SMTP）
  └── Traffic Recorder（脱敏流量录制与复测回放）
        │
        ▼
Storage（Asset Graph · Exploration Graph · Findings · Traffic Logs）
```

---

## 文档索引

- [品牌规范与开源路线图](docs/brand-and-oss-roadmap.md)
- [安全与合规使用声明](SECURITY.md)

---

## 合规声明与开源协议

- **合规底线**：GatePilot 仅用于**已获明确授权的安全评估与自身注册防线加固**。严禁对未授权的第三方系统发起任何测试或扫描。详见 [SECURITY.md](SECURITY.md)。
- **开源协议**：本项目基于 [Apache License 2.0](LICENSE) 开源。
