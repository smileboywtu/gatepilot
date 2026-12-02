<p align="center">
  <img src="assets/logo-wordmark.svg" alt="GatePilot Logo" width="440" />
</p>

<p align="center">
  <strong>在羊毛党薅空拉新预算前，用 AI 自主红队测出你的注册与活动防线短板</strong><br />
  <em>Intent-driven autonomous AI red-teaming for registration &amp; promotion abuse defenses.</em>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Mode-Intent--Driven%20AI%20Red%20Team-06B6D4?style=flat-square" alt="Mode" />
  <img src="https://img.shields.io/badge/Console-100%25%20%E4%B8%AD%E6%96%87-10B981?style=flat-square" alt="Console" />
  <img src="https://img.shields.io/badge/License-Apache--2.0-0F172A?style=flat-square" alt="License" />
</p>

---

## 为什么做 GatePilot？

App 与 Web 产品在拉新、促活、大促等营销阶段普遍发放丰厚福利（新人金币、无门槛券、首单立减、邀请返现等），使**注册与活动领取环节**成为黑灰产与羊毛党的头号攻击目标。防线一旦被突破，会直接造成：

- **引流与投放数据失真**：机刷、工作室批量注册注水转化率，导致广告 ROI 难以评估；
- **营销预算与补贴被迅速薅空**：CPA 投放费用与新人福利在短时间内被自动化脚本消耗殆尽；
- **多端防线存在「木桶短板」**：同一产品往往同时存在 Web、H5、小程序、Android/iOS 客户端与历史旧版 API，只要其中任意一个入口风控薄弱，黑灰产就会集中从该入口突破。

**GatePilot** 是一个开源、单机自托管的 **AI 自主红队评估平台**。无需手工编写大量接口测试脚本，只需输入授权目标与测试意图，即可在严格的安全护栏下自动测绘多端入口、验证防线绕过风险，并沉淀可复现的流量证据与修复复测闭环。

---

## 项目状态

**当前版本：OSS 开源可用版（持续迭代中）**

- 已打通从 **任务创建 → 意图驱动自主探索 → 高危动作拦截审批 → 流量染色录制与回放 → 跨任务资产/漏洞复用 → 报告导出与一键复测** 的完整业务闭环。
- 提供开箱即用的 **100% 中文安全控制台**，支持零依赖内存体验模式与 PostgreSQL 持久化部署，并内置本地仿真靶场（`/lab`）便于安全演练。

---

## 核心特性

- **意图驱动 Agent 进行站点薅羊毛风险检测**：围绕用户设定的业务与红队目标，自主拆解探测路径、发现多端薄弱入口并验证可复现的绕过链路。
- **并发控制与全链路流量染色**：严格控制单目标并发度、QPS 与总请求预算；所有出站探测自动注入染色标记与签名，便于服务端日志审计、隔离压测脏数据与精准溯源。
- **高危风险动作拦截**：对破坏性操作、高频突刺探测与敏感接口自动触发拦截，支持**人工审批**与 **Agent 托管双轨审核**（低危可控自动放行、高危破坏直接阻断、边界操作升级人工复核）。
- **历史资产与漏洞复用**：按主域名沉淀目标工作区，自动合并历史子域与接口资产、对漏洞做指纹去重与人工研判（确认 / 误报 / 已修复 / 忽略），新任务自动复用历史基线避免重复探测。
- **执行过程中动态纠偏与目标调整**：任务运行期间可随时通过主控对话实时介入，下发临时线索、补充或修改战术目标与安全红线；已结束任务补充新目标后也可保留现场直接续跑。
- **内置注册与营销活动风险检测模板**：开箱即用覆盖 9 项中文检测模板与 4 套场景预设（含「复杂 Web 全栈深度对抗 L0→L2」），涵盖多入口木桶短板对比、IP 频控与代理头伪造、设备指纹伪造、自动化脚本对抗、领券与发码机制缺陷、账号枚举等常见场景。
- **协议强度分析（L0 被动传输指纹与请求头一致性）**：基于 `tls-client` 支持 `go_default`、`chrome_win`、`chrome_mac`、`safari_mac`、`firefox_win`、`safari_ios`、`okhttp_android` 等多档位 JA3/JA4 TLS、Akamai HTTP/2 与有序请求头/Client Hints 拟真对照与轮换，精准评估网关/WAF 对协议层指纹与跨层一致性的校验水位。
- **常用脚本自动化工具检测（L1 浏览器环境与 L2 端到端对抗）**：内置受控 Chromium（CDP `browser_probe`），从纯 HTTP 脚本、裸无头（`plain_headless`）、隐身伪造（`stealth_win_chrome`）到矛盾环境（`mismatch_env`）逐级探测，覆盖 `navigator.webdriver`/CDP 特征隐藏、反调试、Canvas/WebGL/Audio/算力指纹扰动、Cookie/Storage 风控 Token 剥离篡改与 L1→L0 降维重放，以及 `instant` / `human_like` 端到端自动化表单交互验证。
- **远程浏览器只读实时观察**：任务执行 `browser_probe` 期间按需开启 CDP Screencast（无观察者时零开销），经 WebSocket 二进制帧（`JSON + JPEG`）与前端 `OffscreenCanvas` Web Worker 零拷贝渲染实时画面；支持多 Session 切换、暂停/恢复、保存原图、关键帧时间轴回看，并提供内置 Noto CJK 字体的 `Dockerfile.browser` 镜像。
- **流量录制与回放，测试全程可跟踪**：完整记录每一笔探测请求与脱敏响应，支持按条件检索、查看染色头与完整报文、复制 cURL 及针对单条漏洞一键回放验证修复效果。
- **支持邮件 / 短信 OTP 强度验证**：覆盖发码频控、空值/错码/重放与账号绑定校验；内置 Cloudflare 泛域名邮箱与本地 SMTP 收信通道，可验证激活闭环、一次性域名与 `+alias` 别名绕过。
- **支持 Android 常见 App 攻击测试**：支持导入移动端抓包（HAR / cURL）还原客户端接口，围绕 Android 旧版 API、设备标识（`Device-Id` / 指纹）伪造、客户端风控参数剥离与多端防护水位差异开展针对性对抗测试。

---

## 功能预览

<table>
  <tr>
    <td align="center" width="50%">
      <img src="assets/screenshots/01-exploration-graph.png" alt="意图驱动探索链路" width="100%" /><br />
      <strong>意图驱动自主探索 & 因果链路图谱</strong><br />
      <sub>从任务目标自动拆解探索意图、沉淀关键事实并证成防线短板，实时可见并发与预算状态</sub>
    </td>
    <td align="center" width="50%">
      <img src="assets/screenshots/02-mainagent-steering.png" alt="执行中动态纠偏与目标调整" width="100%" /><br />
      <strong>执行中动态纠偏 & 目标实时调整</strong><br />
      <sub>通过主控指挥台随时下发新线索、增删改战术子目标与安全约束，即时引导探测方向</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="assets/screenshots/03-approvals-custody.png" alt="高危动作拦截与双轨审批" width="100%" /><br />
      <strong>高危风险动作拦截 & 人工/Agent 双轨审批</strong><br />
      <sub>全局汇聚待审高危调用与超时倒计时，支持人工放行/拒绝与 Agent 托管自动审计</sub>
    </td>
    <td align="center" width="50%">
      <img src="assets/screenshots/04-target-workspace.png" alt="目标工作区与历史资产漏洞复用" width="100%" /><br />
      <strong>目标工作区：历史资产与漏洞跨任务复用</strong><br />
      <sub>按主域名归并多端资产与去重漏洞，支持人工处置研判与回归复测追踪</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="assets/screenshots/05-traffic-dyeing.png" alt="全链路流量染色录制与回放" width="100%" /><br />
      <strong>全链路流量染色录制 & 证据回放</strong><br />
      <sub>完整留存染色 Header、脱敏请求/响应报文与耗时，支持一键复制 cURL 与漏洞复测</sub>
    </td>
    <td align="center" width="50%">
      <img src="assets/screenshots/06-templates-config.png" alt="内置注册与营销活动检测模板" width="100%" /><br />
      <strong>内置注册 / 营销活动风险检测模板</strong><br />
      <sub>单屏配置目标地址、多端对抗模板、OTP 校验专项与一键场景预设</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="assets/screenshots/07-remote-browser-live.png" alt="远程浏览器只读实时观察" width="100%" /><br />
      <strong>远程浏览器只读实时观察（WS Binary + Worker）</strong><br />
      <sub>实时观看受控 Chromium 执行 L1/L2 自动化探测画面，支持多 Session 切换、暂停与关键帧回看</sub>
    </td>
    <td align="center" width="50%">
      <img src="assets/screenshots/08-protocol-automation-probe.png" alt="协议强度分析与脚本自动化探针证据" width="100%" /><br />
      <strong>协议强度分析（L0 TLS/H2）& 自动化探针证据</strong><br />
      <sub>流量详情留存 TLS/Header/Browser 指纹档位与全链路染色头，支持对照验证脚本与浏览器防线水位</sub>
    </td>
  </tr>
</table>

---

## 快速开始与安装

### 方式一：Docker Compose 一键启动（推荐）

```bash
# 1. 复制环境变量模板并按需修改（.env 已被 .gitignore 忽略，不会提交到仓库）
cp env.sample .env

# 2. 一键拉起 PostgreSQL (15432) + Noto CJK Chromium (browser:9222) + Go API (18888) + 中文控制台 (5173)
# 持久化数据默认存放在 ./data（可在 .env 中通过 GATEPILOT_DATA_HOST_DIR 覆盖）
docker compose -f docker-compose.dev.yml up -d --build
```

### 方式二：本地开发模式（`mise` + Go / Node）

```bash
# 1. 启动本地 PostgreSQL（可选；不配置 GATEPILOT_DATABASE_URL 时默认使用内存模式）
docker compose up -d postgres

# 2. 启动后端服务（默认监听 127.0.0.1:8080）
mise run dev-backend

# 3. 启动中文 Web 控制台（监听 http://localhost:5173）
mise run dev-web

# 4. 运行单元测试与集成测试
go test -race ./...
```

启动后访问 `http://localhost:5173`，在左侧 **LLM 配置** 页面填入至少一个模型 API Key（支持 OpenAI / Anthropic / DeepSeek / Ollama 及任意 OpenAI 兼容接口），即可对内置仿真靶场（`/lab`）或已授权目标发起评估。

### 常用环境变量

| 变量名 | 说明 | 默认值 |
| --- | --- | --- |
| `GATEPILOT_ENV` | 运行环境标识（`dev` / `prod`） | `dev` |
| `GATEPILOT_ADDR` | 后端监听地址 | `127.0.0.1:8080` |
| `GATEPILOT_DATABASE_URL` | PostgreSQL 连接串（留空使用内存模式） | 空 |
| `GATEPILOT_DATA_DIR` | 本地状态与配置持久化目录（可选） | 空 |
| `GATEPILOT_ENABLE_TARGET_LAB` | 是否挂载内置仿真靶场 `/lab/*` 便于本地演练 | `true` |
| `GATEPILOT_DYE_HMAC_SECRET` | 全链路流量染色默认 HMAC 签名密钥（建议授权预发/生产测试时配置） | 空 |
| `GATEPILOT_LLM_PROVIDER` | 默认模型提供商：`openai` 或 `anthropic`（也可在控制台配置多模型） | `openai` |
| `GATEPILOT_LLM_BASE_URL` | OpenAI 兼容或 Anthropic 接口地址 | 提供商默认地址 |
| `GATEPILOT_LLM_API_KEY` | 模型 API Key（支持在控制台动态配置与脱敏管理） | 空 |
| `GATEPILOT_LLM_MODEL` | 模型名称（如 `gpt-4o-mini` / `deepseek-chat` / `claude-3-5-sonnet-latest`） | 提供商默认模型 |
| `GATEPILOT_BROWSER_CDP_URL` | 受控 Chromium CDP 地址（Docker Compose 默认 `http://browser:9222`；留空自动探测本机 Chrome） | 空 |
| `GATEPILOT_BROWSER_MAX_PAGES` | 受控浏览器最大并发页面数 | `3` |
| `GATEPILOT_BROWSER_LIVE_FPS` | 远程浏览器只读观察推流帧率上限（`1`–`10`） | `6` |

---

## 文档索引

- [品牌规范与开源路线图](docs/brand-and-oss-roadmap.md)
- [安全与合规使用声明](SECURITY.md)
- [Cloudflare Email Routing Worker 模板](deploy/cloudflare-mail-worker/worker.js)

---

## 合规声明与开源协议

- **合规底线**：GatePilot 仅用于**已获明确授权的安全评估与自身业务防线加固**。严禁对未授权的第三方系统发起任何测试或扫描。详见 [SECURITY.md](SECURITY.md)。
- **开源协议**：本项目基于 [Apache License 2.0](LICENSE) 开源。
