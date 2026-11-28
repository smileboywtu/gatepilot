<p align="center">
  <img src="assets/logo-wordmark.svg" alt="GatePilot Logo" width="440" />
</p>

<p align="center">
  <strong>在羊毛党薅空拉新预算前，像黑产一样自动化测出你的注册短板</strong><br />
  <em>Red-team your registration defenses before promo abusers drain your growth budget.</em>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Stage-MVP--1%20Active%20Build-06B6D4?style=flat-square" alt="Stage" />
  <img src="https://img.shields.io/badge/Stack-Go%20%7C%20Eino%20%7C%20PostgreSQL%20%7C%20Vue%203-10B981?style=flat-square" alt="Stack" />
  <img src="https://img.shields.io/badge/License-Apache--2.0-0F172A?style=flat-square" alt="License" />
</p>

---

> **项目状态**：已完成 **M1 – M4 开源 MVP-1 全链路闭环**（核心安全护栏与仿真靶场、PB-01 ~ PB-07 七大攻防剧本与 Cloudflare 邮箱二次校验、HAR/cURL 导入与资产/探索双图谱、AI 报告综合研判与 Vue 3 暗黑风控制台）。

## Quick Start

```bash
# 1. 启动本地 PostgreSQL（可选；不配置 GATEPILOT_DATABASE_URL 时默认使用零依赖内存模式）
docker compose up -d postgres

# 2. 启动 Go 后端服务（默认开启内置 Target Lab 仿真靶场，监听 127.0.0.1:8080）
mise run dev-backend

# 3. 启动 Vue 3 控制台（监听 http://localhost:5173，自动代理后端 API）
mise run dev-web

# 4. 运行全量 Go 单元测试与端到端集成测试
go test ./...
```

> 后端启动后在 `GATEPILOT_ENABLE_TARGET_LAB=true`（默认）模式下会自动初始化已授权的 **Built-in Target Lab** 示例项目，打开控制台即可一键运行 PB-01 ~ PB-07 评估、查看短板热力图与双图谱并回放全链路染色流量。

## 为什么做 GatePilot？

App 在拉新引流阶段普遍发放丰厚福利（新人金币/钻石、邀请返现、新人无门槛券、首单立减等），使**注册环节**成为黑灰产与羊毛党的头号攻击目标。垃圾注册会直接导致：

- **引流数据失真**：广告投放转化被机刷、工作室注水，无法评估真实 ROI；
- **无意义的广告与福利消耗**：CPA/oCPM 预算与新人补贴被批量薅空；
- **运营数据与生态失真**：大量假号拉低留存、破坏社交生态或抢空电商补贴。

更重要的是，现代 App 往往存在**多注册口**（iOS/Android 客户端、H5 落地页、小程序、Web、旧版 API）与**多注册方式**（短信、邮箱、一键登录、三方 OAuth），黑灰产专挑**最薄弱的环节（木桶短板）**集中突破。

**GatePilot** 是一个开源、单机自托管的 **AI 驱动 App 注册防御强度主动攻击评估工具（Registration Red-Teaming）**。它通过授权、无害化、带全链路流量染色的自动化评估，在投放与活动上线前主动暴露注册防线的真实短板，并输出可复现的流量证据链与修复建议。

---

## 开源版核心能力规划

### 1. 七大注册攻防评估维度（Playbooks）

| 编号 | 评估剧本 | 核心测试内容 |
| --- | --- | --- |
| **PB-01** | **IP 频控与 IP 伪造绕过** | 探测单 IP 并发与时间窗频控阈值；测试 `X-Forwarded-For`、`X-Real-IP`、`True-Client-IP`、`CF-Connecting-IP`、`Forwarded` 等代理头伪造能否重置计数 |
| **PB-02** | **设备频控与设备伪造绕过** | 探测单设备注册上限；测试设备参数剥离、同格式随机伪造（UUID/MD5/AndroidID）、画像矛盾伪造（如 iOS UA 配 Android 参数） |
| **PB-03** | **脚本类自动化注册对抗** | 覆盖**纯协议脚本**（跳过前端直调 API、毫秒级极速提交）、**裸奔无头浏览器（Playwright Headless）** 与 **轻度伪装脚本（Stealth）** 三档拦截率测试 |
| **PB-04** | **短信 / 发码机制缺陷** | 探测发码频控与轰炸风险、图形/滑块校验参数跳过或置空、验证码复用/并发竞争与会话绑定 |
| **PB-05** | **邮箱注册二次校验与泛域名绕过** | 依托 Cloudflare Email Routing + Worker（免费泛域名）或内置靶场 SMTP 自动收信提码/点链接，检测同域名无限前缀、Plus/点号别名绕过、一次性邮箱拦截与发码频控 |
| **PB-06** | **账号枚举探测** | 对比“已注册 vs 未注册”账号的响应码、报错文案与耗时差异，识别批量扫号风险 |
| **PB-07** | **多入口 × 多方式木桶短板对比** | 横向对所有已录入注册入口与方式执行对比评估，生成短板热力图，一键定位防护落差最大的“漏水口” |

### 2. 安全护栏、全链路流量染色与双图谱

- **Guardrails 安全护栏**：强制目标域名/接口白名单授权校验、单任务 QPS 与总请求预算硬上限，到达“可验证绕过”临界点即止损。
- **全链路流量染色（Traffic Dyeing）**：支持自定义 HTTP Header / Cookie / Query / 测试凭证前缀染色及 HMAC 防冒用签名，方便业务侧过滤 BI 报表、隔离真实资金与事后清理测试账号，同时**绝不绕过目标风控校验**。
- **资产 / 探索双图谱 + 流量回放**：基于 **CloudWeGo Eino SDK** 编排 Planner/Worker，全量留存脱敏请求/响应证据，支持修复后一键回归复测。

---

## 开源开发计划（MVP-1 Roadmap）

- [x] **Phase 0：品牌视觉与开源规划**
  - 完成 GatePilot 品牌定位、Logo 资产（[assets/logo.svg](assets/logo.svg) / [assets/logo-wordmark.svg](assets/logo-wordmark.svg)）、Apache-2.0 协议、安全合规声明与 MVP-1 开源路线图。
- [x] **M1：核心骨架、安全护栏与仿真靶场**
  - 初始化 `mise`（Go 1.25 / Node 22）、Go 工程骨架、Docker Compose + PostgreSQL 迁移；
  - 实现 Guardrails 安全护栏（Scope / Budget / 止损）、全链路流量染色层（含 HMAC-SHA256 签名）与 Traffic Recorder（流量录制与脱敏落库）；
  - 内置「多入口发福利」仿真靶场（Target Lab：包含主 App 强口、H5 弱口、邮箱弱口），用于本地零门槛联调与演示。
  - **验收标准**：`docker compose up` 一键起库，后端启动并能对内置靶场发出带染色标识的可录制评估流量。
- [x] **M2：7 大攻防剧本与邮箱二次校验闭环**
  - 实现 PB-01 ~ PB-07 确定性执行器（Protocol Worker + Playwright Headless/Stealth Worker）；
  - 实现内置 Go Catch-all SMTP（靶场/内网直连）与 **Cloudflare Email Routing + Worker 配置接入**（支持本地无公网 KV 轮询与公网 Webhook 推送），完成自动收信提码/点激活链接；
  - **验收标准**：通过 CLI / API 对内置靶场跑完全套 7 大剧本，自动定位 H5 弱口与邮箱泛域名绕过漏洞。
- [x] **M3：资产 / 探索双图谱与 Eino AI 研判**
  - 实现注册资产图谱（Asset Graph）与探索图谱（Exploration Graph）PostgreSQL 持久化；
  - 支持导入 HAR / cURL 自动解析注册入口与步骤；
  - 基于 CloudWeGo Eino Graph 编排 Planner/Worker（支持 OpenAI 兼容模型），输出防御强度综合评分、可复现证据链、修复建议并支持一键回归复测。
  - **验收标准**：导入抓包即可自动建图、完成评估并生成结构化短板报告。
- [x] **M4：Vue 3 控制台与 v0.1.0 公开首发**
  - 基于 `Vue 3 + Vite + TypeScript + shadcn-vue + Tailwind CSS + ECharts + Vue Flow` 构建暗黑风安全控制台；
  - 核心视图：项目与多入口管理、Cloudflare 邮箱配置页、任务实时进度、**入口 × 方式短板热力图**、资产/探索双图谱、流量证据回放抽屉与报告导出；
  - 完善中英文 Quick Start 文档与 Demo 演示，发布 **`v0.1.0`**。

---

## 技术栈与架构概览

- **环境管理**：`mise`（Go 1.25 / Node 22）
- **后端引擎**：`Go` + `CloudWeGo Eino SDK` + `PostgreSQL` + `Docker Compose`
- **前端控制台**：`Vue 3` + `Vite` + `TypeScript` + `shadcn-vue` + `Tailwind CSS` + `ECharts` + `Vue Flow`

```text
Web Console (Vue 3 / shadcn-vue / ECharts / Vue Flow)
        │  REST / SSE
        ▼
GatePilot Core (Go + CloudWeGo Eino SDK)
  ├── Guardrails + Traffic Dyeing（授权范围 / QPS 预算 / 流量染色）
  ├── Planner & Worker Orchestrator（Protocol / Playwright 执行器）
  ├── MailReceiver（Cloudflare Email Worker / 内置 Catch-all SMTP）
  └── Traffic Recorder（脱敏流量录制与证据锚点）
        │
        ▼
PostgreSQL（Asset Graph · Exploration Graph · Traffic Logs · Findings）
```

---

## 文档索引

- [品牌规范与开源路线图](docs/brand-and-oss-roadmap.md)
- [安全与合规使用声明](SECURITY.md)

---

## 合规声明与开源协议

- **合规底线**：GatePilot 仅用于**已获明确授权的安全评估与自身注册防线加固**。严禁对未授权的第三方系统发起任何测试或扫描。详见 [SECURITY.md](SECURITY.md)。
- **开源协议**：本项目基于 [Apache License 2.0](LICENSE) 开源。
