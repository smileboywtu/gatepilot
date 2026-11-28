<p align="center">
  <img src="assets/logo-wordmark.svg" alt="GatePilot Logo" width="440" />
</p>

<p align="center">
  <strong>在羊毛党薅空拉新预算前，像黑产一样自动化测出你的注册短板</strong><br />
  <em>Red-team your registration defenses before promo abusers drain your growth budget.</em>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Stage-MVP--1%20Planning%20%26%20Build-06B6D4?style=flat-square" alt="Stage" />
  <img src="https://img.shields.io/badge/Stack-Go%20%7C%20Eino%20%7C%20PostgreSQL%20%7C%20Vue%203-10B981?style=flat-square" alt="Stack" />
  <img src="https://img.shields.io/badge/License-Apache--2.0-0F172A?style=flat-square" alt="License" />
</p>

---

## 为什么做 GatePilot？

App 在拉新引流阶段普遍发放丰厚福利（新人金币/钻石、邀请返现、新人无门槛券、首单立减等），使**注册环节**成为黑灰产与羊毛党的头号攻击目标。垃圾注册会直接导致：
- **引流数据失真**：广告投放转化被机刷、工作室注水，无法评估真实 ROI；
- **无意义的广告与福利消耗**：CPA/oCPM 预算与新人补贴被批量薅空；
- **运营数据与生态失真**：大量假号拉低留存、破坏社交生态或抢空电商补贴。

更重要的是，现代 App 往往存在**多注册口**（iOS/Android 客户端、H5 落地页、小程序、Web、旧版 API）与**多注册方式**（短信、邮箱、一键登录、三方 OAuth），黑灰产专挑**最薄弱的环节（木桶短板）**集中突破。

**GatePilot** 是一个开源的 **AI 驱动 App 注册防御强度主动攻击评估工具（Registration Red-Teaming）**，通过授权、无害化、带全链路流量染色的自动化评估，在投放和活动上线前主动暴露注册防线的真实短板并给出可复现证据链与修复建议。

---

## 核心能力（MVP-1）

- **多入口 × 多方式木桶短板对比**：横向评估所有注册入口与注册方式，一眼定位防护落差最大的“漏水口”。
- **IP / 设备频控与伪造对抗**：探测并发与时间窗频控阈值，测试 `X-Forwarded-For` 等代理头伪造，以及设备 ID 剥离、同格式随机伪造、画像矛盾伪造。
- **脚本类自动化注册对抗**：覆盖**纯协议脚本**（跳过前端直调 API、毫秒级极速提交）、**裸奔无头浏览器（Playwright Headless）** 与 **轻度伪装脚本（Stealth）** 三档检测。
- **邮箱注册二次校验（支持 Cloudflare 免费泛域名配置）**：提供 Cloudflare Email Routing + Worker 配置入口（兼顾本地无公网出站拉取与公网 Webhook 推送）及内置靶场 SMTP，自动收信提码/点链接，检测同域名无限前缀、Plus/点号别名绕过、一次性邮箱拦截与发码频控。
- **Guardrails 护栏与全链路流量染色**：强制目标授权范围与请求预算上限；支持自定义 Header/Cookie/Query/凭证前缀染色与 HMAC 防冒用签名，确保线上/预发实测不污染 BI 报表与真实资金，且**绝不绕过目标风控校验**。
- **资产/探索双图谱 + 流量证据回放**：基于 **CloudWeGo Eino SDK** 编排 Planner/Worker，全量留存脱敏请求证据，支持修复后一键回归复测。

---

## 技术栈

- **环境管理**：`mise`（Go 1.25 / Node 22）
- **后端引擎**：`Go` + `CloudWeGo Eino SDK` + `PostgreSQL` + `Docker Compose`
- **前端控制台**：`Vue 3` + `Vite` + `TypeScript` + `shadcn-vue` + `Tailwind CSS` + `ECharts` + `Vue Flow`

---

## 开源路线图（MVP-1）

- [x] **Phase 0**：完成品牌视觉、Logo 规范与 MVP-1 开源路线规划
- [ ] **M1（核心骨架与靶场）**：Go + Eino 骨架、PostgreSQL 双图谱迁移、Guardrails + 流量染色层、Traffic Recorder、内置「多入口发福利」仿真靶场
- [ ] **M2（7 大攻防剧本 + 邮箱收信）**：IP/设备频控与伪造、协议/Playwright 脚本对抗、发码/账号枚举、Cloudflare 邮箱配置与二次校验闭环
- [ ] **M3（双图谱 + Eino AI 研判）**：HAR/cURL 导入解析、Planner/Worker 编排、防御强度评分报告与一键复测
- [ ] **M4（Vue 3 控制台与 v0.1.0 发布）**：资产/探索图谱、入口 × 方式短板热力图、流量证据回放、Cloudflare 邮箱配置页与开源发布

---

## 文档索引

- [品牌规范与开源路线图](docs/brand-and-oss-roadmap.md)
- [安全与合规使用声明](SECURITY.md)

---

## 合规声明

GatePilot 仅用于**已获明确授权的安全评估与自身注册防线加固**。严禁对未授权的第三方系统发起任何测试或扫描。详见 [SECURITY.md](SECURITY.md)。
