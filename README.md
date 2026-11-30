<p align="center">
  <img src="assets/logo-wordmark.svg" alt="GatePilot Logo" width="440" />
</p>

<p align="center">
  <strong>在羊毛党薅空拉新预算前，用 AI 自主红队测出你的注册防线短板</strong><br />
  <em>Template-guided autonomous AI red-teaming for registration abuse defenses.</em>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Architecture-Multi--Agent%20%2B%20Dual%20Graph-06B6D4?style=flat-square" alt="Architecture" />
  <img src="https://img.shields.io/badge/Stack-Go%201.25%20%7C%20Eino%20%7C%20Vue%203%20%7C%20PostgreSQL%20%7C%20SSE-10B981?style=flat-square" alt="Stack" />
  <img src="https://img.shields.io/badge/License-Apache--2.0-0F172A?style=flat-square" alt="License" />
</p>

---

> **项目状态**：已完成 **多 Agent 自主探索引擎（MainAgent / Goal Decomposer / Planner / 并发 Worker Pool）+ 高危操作双轨拦截审批（人工 / Agent 托管）+ 目标工作区与资产/探索双图谱 + 全链路流量染色复测 + 100% 中文 Vue 3 安全控制台** 完整闭环。

## 快速开始（Quick Start）

### 方式一：本地开发模式（`mise` + Go / Node）

```bash
# 1. 启动本地 PostgreSQL（可选；不配置 GATEPILOT_DATABASE_URL 时默认使用零依赖内存模式）
docker compose up -d postgres

# 2. 启动 Go 后端服务（默认监听 127.0.0.1:8080；支持在控制台「LLM 配置」页动态管理模型池）
mise run dev-backend

# 3. 启动中文 Vue 3 控制台（监听 http://localhost:5173，自动代理后端 REST 与 SSE）
mise run dev-web

# 4. 运行全量 Go 单元测试与端到端集成测试
go test -race ./...
```

### 方式二：Docker Compose 全栈容器启动（PostgreSQL + API + Web）

```bash
# 1. 复制环境变量模板并按需修改（.env 已被 .gitignore 忽略，不会提交到仓库）
cp .env.sample .env

# 2. 一键拉起 PostgreSQL (15432) + Go API (18888) + Vue 3 控制台 (5173)
# 持久化数据默认存放在 ./data（可在 .env 中通过 GATEPILOT_DATA_HOST_DIR 覆盖）
docker compose -f docker-compose.dev.yml up -d --build
```

启动后访问 `http://localhost:5173`，在 **LLM 配置** 页面添加至少一个模型（支持 OpenAI / Anthropic / DeepSeek / Ollama 及任意 OpenAI 兼容接口），即可基于内置仿真靶场（`/lab`）或已授权目标发起自主测试。

### 环境变量

| 变量名 | 说明 | 默认值 |
| --- | --- | --- |
| `GATEPILOT_ENV` | 运行环境标识（`dev` / `prod`） | `dev` |
| `GATEPILOT_ADDR` | 后端监听地址 | `127.0.0.1:8080` |
| `GATEPILOT_DATABASE_URL` | PostgreSQL 连接串（留空使用内存模式） | 空 |
| `GATEPILOT_DATA_DIR` | 本地状态与配置持久化目录（可选） | 空 |
| `GATEPILOT_ENABLE_TARGET_LAB` | 是否挂载内置多入口仿真靶场 `/lab/*` 便于本地演练 | `true` |
| `GATEPILOT_DYE_HMAC_SECRET` | 全链路流量染色默认 HMAC 签名密钥（建议在授权预发/生产测试时配置） | 空 |
| `GATEPILOT_LLM_PROVIDER` | 默认模型提供商：`openai` 或 `anthropic`（也可在控制台多模型池配置） | `openai` |
| `GATEPILOT_LLM_BASE_URL` | OpenAI 兼容或 Anthropic 接口地址 | 提供商默认地址 |
| `GATEPILOT_LLM_API_KEY` | 模型 API Key（控制台支持多配置与脱敏管理） | 空 |
| `GATEPILOT_LLM_MODEL` | 模型名称（如 `gpt-4o-mini` / `claude-3-5-sonnet-latest` / `deepseek-chat`） | 提供商默认模型 |

---

## 为什么做 GatePilot？

App 在拉新引流阶段普遍发放丰厚福利（新人金币/钻石、邀请返现、新人无门槛券、首单立减等），使**注册环节**成为黑灰产与羊毛党的头号攻击目标。垃圾注册会直接导致：

- **引流数据失真**：广告投放转化被机刷、工作室注水，无法评估真实 ROI；
- **无意义的广告与福利消耗**：CPA/oCPM 预算与新人补贴被批量薅空；
- **运营数据与生态失真**：大量假号拉低留存、破坏社交生态或抢空电商补贴。

更重要的是，现代应用往往存在**多注册入口**（iOS/Android 客户端、H5 落地页、小程序、Web、旧版 API）与**多认证方式**（短信、邮箱、密码、三方 OAuth），黑灰产专挑**最薄弱的环节（木桶短板）**集中突破。

**GatePilot** 是一个开源、单机自托管的 **模板引导 + AI 自主探索注册防御评估平台**。无需编写固定接口脚本，只需填入目标地址并勾选中文测试模板（可选导入 HAR/cURL 线索），多 Agent 引擎将自动拆解目标、测绘页面与同源 JS、执行带全链路流量染色的安全探测、实时绘制资产/探索双图谱，并支持修复后一键证据回放复测。

---

## 核心能力

### 1. 7 项内置中文测试模板 & 一键场景预设

在「新建测试任务」向导中可按需勾选单个模板，或使用 **上线前全面体检 / 快速冒烟排查 / 邮箱注册专项** 一键预设：

| 模板 ID | 模板名称 | 测试目标 |
| --- | --- | --- |
| `multi_entry_discovery` | **注册面测绘与多入口木桶短板对比** | 自动抓取页面与同源 JS，动态发现 Web/H5/API 注册与发码入口，对比不同入口的风控强度差异 |
| `ip_ratelimit_spoof` | **IP 频控与代理头伪造绕过** | 探测单 IP 限流阈值，验证服务端是否错误信任 `X-Forwarded-For`、`X-Real-IP`、`CF-Connecting-IP` 等代理头 |
| `device_spoof` | **设备频控与设备伪造对抗** | 识别设备指纹与 `Device-ID` 字段，验证缺失或随机伪造设备标识能否绕过设备风控 |
| `script_automation` | **脚本类自动化注册对抗** | 检测是否可跳过前端直调注册接口、篡改/移除前端风控参数或绕过人机校验 |
| `code_captcha_bypass` | **短信/发码与验证码机制缺陷** | 检测发码冷却频控、空值/错码校验缺陷、复用与账号绑定漏洞 |
| `email_verification_bypass` | **邮箱二次校验与泛域名/别名绕过** | 结合 Cloudflare Email Routing 或内置 SMTP 通道，检测未验证激活、`+alias` 别名与一次性域名绕过 |
| `account_enumeration` | **账号枚举探测** | 对比已存在与不存在账号的状态码、报错文案与响应延迟，识别批量扫号风险 |

### 2. 多 Agent 自主探索引擎与人机协同

- **两级目标体系 & MainAgent 指挥台**：启动任务时由 `Goal Decomposer` 将业务目标拆解为主目标 + 战术子目标；支持通过 **MainAgent 主控对话**（支持流式中止、上传文本/日志/HAR/JSON/代码等白名单附件）实时下达指令、增删改目标与约束，并内置**侧边问答（Side Question）**快速咨询任务进展。
- **事件驱动 Planner + 并发 Worker Pool**：Planner 按轮次聚合思考与工具调用轨迹，结合共享 `TodoList`、后台冷图谱压缩与只读并行工具调度，持续派发高优先级意图（`Intent`）给并发 Worker；任务必须所有未取消子目标全部证成才会自动结束，防止提前收尾。
- **Trace 分层持久化 & 任务无缝续跑**：Worker 轨迹（`worker_traces`，支持 Summary / Detail 三级渐进展开）与非 Worker 角色轨迹（`agent_traces`：Planner / MainAgent / Goals / Retester）独立持久化至 PostgreSQL；任务完成后，若通过对话或面板补充/修改未完成目标，或点击「继续探索」，系统将保留已有图谱、资产、发现与已证成目标并直接唤醒续跑。

### 3. 高风险操作拦截与双轨审批（人工 / Agent 托管）

- **内置 + 自定义高危规则库**：覆盖破坏性 HTTP 方法（`DELETE`/`PUT`/`PATCH` 等）、高并发/高频重复探测、敏感凭据操作与自定义正则规则。
- **双轨审批与升级机制**：支持纯人工审批与 **Agent 托管审批**（基于「操作可逆性 × 目标资产」双轴安全策略与 Few-Shot 校准，自动放行只读/可逆探测、拦截高危破坏、边界场景升级人工），提供全局倒计时提醒横幅、独立审批中心与分页审计台账。

### 4. 目标工作区、双图谱与全链路流量复测

- **目标工作区（Target Workspace）**：按主域名跨任务聚合历史基线、指纹去重与人工 Triage 研判（确认 / 误报 / 已修复 / 忽略），新任务自动继承同目标历史基线并严格隔离跨站点数据。
- **双图谱可视化**：提供 **资产星型图（Domain → URL）** 与 **探索意图图谱**，支持 4 套明暗高对比主题、全屏探索与悬停路径聚焦，并支持 **公司 → 域名 → URL** 三级资产库下钻与 HAR/cURL 抓包导入。
- **安全护栏与全链路染色**：所有出站探测强制经过 `guardrails.Guard`（域名白名单、QPS/总请求预算、止损）与 `recorder.Transport`（染色 Header + HMAC 签名 + 敏感字段自动脱敏），支持单条 Finding 一键证据回放复测（`POST /api/v1/findings/{id}/retest`）及 Markdown / JSON 评估报告导出。

### 5. 多模型 LLM 池、MCP 与工具生态

- **CloudWeGo Eino LLM 运行时**：支持多模型配置池、Thinking 思考模式、按角色（Planner / Worker / MainAgent / Custody）故障切换与上下文自动压缩，内置 **按模型** 与 **近 30 天按天（M 单位）** Token 用量统计柱状图。
- **37+ 内置领域工具 & MCP 扩展**：涵盖页面/JS 测绘、HTTP 探测、双图谱与未测覆盖查询、历史轨迹检索、流量证据回放、内置 Web 搜索、请求/搜索/LLM 代理隔离，以及 **Streamable HTTP / SSE MCP Server** 动态接入。
- **邮箱验证通道**：支持 Cloudflare Email Routing（含可直接部署的 [Worker 模板](deploy/cloudflare-mail-worker/worker.js)）与内置 Catch-all SMTP 收信器，自动提取验证码与激活链接。

---

## 技术栈与架构概览

- **环境管理**：`mise`（Go 1.25 / Node 22）
- **后端引擎**：`Go 1.25` + `CloudWeGo Eino SDK` + `PostgreSQL` + `SSE`
- **前端控制台**：`Vue 3` + `Vite` + `TypeScript` + `Tailwind CSS v4` + `ECharts` + `Vue Flow`

```text
Web Console (100% 中文 · Vue 3 / Vue Flow / ECharts / 4 套主题 / SSE 实时推送)
        │  REST + Server-Sent Events (/api/v1/tasks/{id}/events)
        ▼
GatePilot Core (Go + Eino SDK)
  ├── Templates & Presets（7 项中文模板 -> 主目标/子目标 + 安全约束）
  ├── Multi-Agent Engine（MainAgent / Goal Decomposer / Event-Driven Planner / Worker Pool）
  ├── High-Risk Intercept Gate（规则库 + 人工审批 / Agent 托管双轴审核）
  ├── Guardrails + Traffic Dyeing（白名单 / QPS & 请求预算 / 全链路染色与脱敏录制）
  ├── LLM Pool & ToolBox（多模型故障切换 / 37+ 领域工具 / MCP / Web Search / 代理隔离）
  ├── MailChannel（Cloudflare Email Routing Pull/Push / Catch-all SMTP）
  └── Target Workspace & Retester（跨任务基线 / 指纹去重 / 人工 Triage / 一键回放复测 / 报告导出）
        │
        ▼
PostgreSQL / Memory Storage
  (Targets · Asset Graph · Exploration Graph · Findings · Worker/Agent Traces · Traffic Logs)
```

---

## 文档索引

- [品牌规范与开源路线图](docs/brand-and-oss-roadmap.md)
- [安全与合规使用声明](SECURITY.md)
- [Cloudflare Email Routing Worker 模板](deploy/cloudflare-mail-worker/worker.js)

---

## 合规声明与开源协议

- **合规底线**：GatePilot 仅用于**已获明确授权的安全评估与自身注册防线加固**。严禁对未授权的第三方系统发起任何测试或扫描。详见 [SECURITY.md](SECURITY.md)。
- **开源协议**：本项目基于 [Apache License 2.0](LICENSE) 开源。
