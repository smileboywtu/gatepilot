# GatePilot 品牌规范与开源路线图

> 状态：v1.0（开源仓库首发基线）

---

## 1. 品牌定位与核心信息

- **品牌名称**：**GatePilot**
- **名称寓意**：
  - **Gate（入口之门）**：聚焦 App 流量安全的第一道关卡——注册入口（覆盖多注册口与多注册方式）。
  - **Pilot（领航员 / 自动化探测引擎）**：由 AI Agent 驱动的自动化红队领航员，在黑灰产动手之前，先帮你巡航探测每一处薄弱短板。
- **一句话定位（Slogan）**：
  - **中文**：在羊毛党薅空拉新预算前，像黑产一样自动化测出你的注册短板。
  - **English**：*Red-team your registration defenses before promo abusers drain your growth budget.*
- **品牌调性**：专业、克制、工程师友好、实战导向（无黑盒玄学，一切结论用可复现流量证据说话）。

---

## 2. 视觉识别与 Logo 规范

### 2.1 Logo 资产
- 图标版（头像 / Favicon / App Icon）：[assets/logo.svg](../assets/logo.svg)
- 横版组合标志（README / 文档 / 官网）：[assets/logo-wordmark.svg](../assets/logo-wordmark.svg)
- **图形含义**：外框拱门象征 App 的多入口注册防线（Gate），中心锐利箭标与探测点象征 AI 红队领航员（Pilot）主动穿透检验防线强度、精准定位木桶短板。

### 2.2 品牌色板（适配暗黑安全控制台 & 浅色文档）

| 角色 | 色值 | 用途 |
| --- | --- | --- |
| **Deep Obsidian** | `#020617` / `#0F172A` | 控制台暗黑底色、品牌主背景 |
| **Pilot Cyan** | `#06B6D4` | 探测动效、主品牌渐变起点、图谱连线 |
| **Guard Emerald** | `#10B981` / `#059669` | 防御通过状态、品牌主强调色 |
| **Weak-Link Amber** | `#F59E0B` | 中危短板、待验证提示 |
| **Breach Coral** | `#EF4444` | 高危击穿、最薄弱环节告警 |
| **Slate Neutral** | `#64748B` / `#1E293B` | 次级文字、边框与网格线 |

### 2.3 字体建议
- UI 无衬线：`Inter`, `-apple-system`, `BlinkMacSystemFont`, `PingFang SC`, `sans-serif`
- 流量证据 / 代码 / 指标读数：`JetBrains Mono`, `Fira Code`, `monospace`

---

## 3. 开源版建仓与演进计划

### 3.1 开源许可与定位
- **开源协议**：**Apache License 2.0**（商业友好，洁净室自研代码）。
- **核心定位**：面向 App 研发、测试与业务安全工程师的**轻量单机自托管注册防御体检工具**（`mise + Go + Eino SDK + PostgreSQL + Docker + Vue 3 / shadcn-vue`）。
- **聚焦价值**：零付费基础设施即可把高频基础短板测出来——包括 **IP/设备频控与伪造、协议与无头浏览器脚本对抗、邮箱二次校验（支持 Cloudflare 免费泛域名配置入口）与多注册口木桶短板对比**。

### 3.2 开源公开路线图（MVP-1 四阶段里程碑）

| 阶段 | 代号 | 核心交付物 | 验收标准 |
| --- | --- | --- | --- |
| **M1** | **核心骨架与靶场** | `mise.toml`、Go + Eino SDK 骨架、PostgreSQL 迁移、Docker Compose、Guardrails 安全护栏 + **全链路流量染色**、Traffic Recorder、内置「多入口发福利」仿真靶场（Target Lab） | `docker compose up` 一键起库，后端启动并能对内置靶场发出带染色标识的录制流量 |
| **M2** | **攻防剧本与邮箱收信** | 7 大核心评估剧本（IP 频控/伪造、设备频控/伪造、协议/Playwright 脚本对抗、短信发码机制、邮箱二次校验、账号枚举、多入口短板对比）+ **Cloudflare 邮箱配置入口**（含 Worker 模板）+ 内置靶场 SMTP 收信器 | CLI / API 可对靶场跑完全套 7 大剧本，自动找出 H5 弱口与邮箱泛域名漏洞 |
| **M3** | **双图谱与 Eino AI 研判** | 注册资产图谱 + 探索图谱持久化、HAR/cURL 导入解析、基于 Eino Graph 的 Planner/Worker 编排、防御强度评分与修复建议报告、一键回归复测 | 导入抓包即可自动生成资产图谱、完成评估并输出可复现证据链报告 |
| **M4** | **Vue 3 控制台与 v0.1 发布** | `Vue 3 + Vite + shadcn-vue + Tailwind + ECharts + Vue Flow` 控制台（项目与入口管理、Cloudflare 邮箱配置页、**入口 × 方式短板热力图**、双图谱视图、流量回放抽屉、报告导出） | 完成首个公开 Release（`v0.1.0`），提供完整中英文快速上手文档与 Demo 演示 |
