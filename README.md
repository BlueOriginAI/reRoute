<div align="center">

<a href="https://remocode.cc/zh/"><img src="docs/assets/icon-256.png" width="112" alt="reRoute"></a>

# reRoute

### 官方多账号直连切换 × 全 Agent 本地模型网关。

**不反代也能管多号**：在菜单栏一键切换 **Antigravity (Gemini)**、**Codex (ChatGPT)**、**Claude Code (Claude)** 官方账号，实时看剩余额度与重置倒计时。<br>
**也能跨模型统一路由**：Claude Code 跑 Kimi，Codex 跑 DeepSeek，Gemini CLI 跑 GLM，所有 Agent 共用一个本地网关，额度用完悄悄切号。

[![Release](https://img.shields.io/github/v/release/BlueOriginAI/reRoute?label=release&color=111111)](https://github.com/BlueOriginAI/reRoute/releases/latest) [![Stars](https://img.shields.io/github/stars/BlueOriginAI/reRoute?style=flat&color=111111)](https://github.com/BlueOriginAI/reRoute/stargazers) [![License](https://img.shields.io/badge/license-Apache%202.0-111111)](LICENSE) [![LINUX DO](https://img.shields.io/badge/LINUX-DO-FFB003.svg)](https://linux.do)<br>
![macOS](https://img.shields.io/badge/macOS-000000?logo=apple&logoColor=white) ![Windows](https://img.shields.io/badge/Windows-0078D4?logo=windows&logoColor=white) ![Linux](https://img.shields.io/badge/Linux-FCC624?logo=linux&logoColor=black)

**[下载](https://remocode.cc/zh/)** &nbsp;·&nbsp; **[Releases](https://github.com/BlueOriginAI/reRoute/releases)** &nbsp;·&nbsp; **[文档](https://remocode.cc/docs/zh/start)** &nbsp;·&nbsp; **[完整参考（英文）](docs/reference.md)** &nbsp;·&nbsp; **[插件](https://github.com/magpie-community/plugins)** &nbsp;·&nbsp; **简体中文** · [English](README.en.md)

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/agents-zh-dark.png">
  <img src="docs/assets/agents-zh-light.png" width="900" alt="reRoute 的 Agents 页：Claude Code 用 Kimi K3，Codex 用 DeepSeek V4 Pro，Gemini CLI 用 GLM-5.3，都在一个列表里选">
</picture>

</div>

<br>

## reRoute 适合你吗？

多账号来回登出登录麻烦、不想给官方客户端挂反代怕触发风控；或者每个 Agent 配置文件各管各的、花钱买的订阅只能在一个工具里用——reRoute 把「**不反代直连切号**」与「**本地多模型网关**」合进同一个原生桌面应用：

- **不反代直连管理多账号**：原生支持 **Gemini (Antigravity)**、**ChatGPT (Codex)** 与 **Claude (Claude Code)**。不改 Base URL、不走反向代理，直接通过系统钥匙串与原生凭据安全切换官方客户端账号，并实时展示剩余额度与重置时间。
- **任意 Agent 用任意模型**：在一张表里为 60+ 款 Agent 选择任意模型，reRoute 只原子改写配置里该改的那一个键。
- **一个 provider 处处能用**：API key、本地模型，或者你登录着的 Claude、ChatGPT、Copilot、Gemini（Code Assist）、Grok 订阅，都能统一提供给其他 Agent 使用（Antigravity 官方账号除外，只做不反代直连切号）。
- **额度用完也不断**：网关模式下同一个服务商的下一个账号自动接上，路由组还能换到别的模型或服务商，Agent 看不到报错。只有一个账号又没建路由组时，报错原样回给 Agent。
- **密钥不出你的电脑**：在 **设置 → 隐私** 打开脱敏后（默认关闭），提示词里的密钥、密码、邮箱，在请求离开电脑前就在本地脱敏，回复里再换回原值。

无论你是只想用**不反代的方式**在多个 Antigravity / ChatGPT / Claude 账号间安全切换、看额度，还是同时使用多个 Agent 和多家模型服务商，reRoute 都适合你。

原生桌面应用，支持 macOS、Windows 和 Linux——菜单栏面板（账号直连切换 / 路由视图一键切换）、主窗口与本地网关合一。

## 快速开始

**1 · 安装**。从 **[remocode.cc](https://remocode.cc/zh/)** 或 **[GitHub Releases](https://github.com/BlueOriginAI/reRoute/releases)** 下载桌面应用，或者运行：

```sh
curl -fsSL https://remocode.cc/install.sh | sh
```

<sub>Go reRoute 桌面安装包免费包含官方多账号直连切换、全部本地网关与图像创作能力，以及可选的 Pro 托管远程安全穿透（Pro 无需单独安装包）。安装脚本支持 `--proxy` 和 `--mirror`。</sub>

**2 · 两种用法任选其一（也可同时使用）**：

- **不反代直连切号**：点击菜单栏图标打开面板，在顶部选择 **Gemini (Antigravity)**、**ChatGPT (Codex)** 或 **Claude (Claude Code)**，点击 **「+ 添加账号」** 登录多个账号；后续直接点账号即可安全切换并一键打开官方客户端，完全不经过本地代理。
- **本地统一网关路由**：打开主窗口 **Providers → 添加 provider**（选预设粘贴 key 或登录订阅），再在 **菜单栏路由视图** 或 **Agents** 页给每个 Agent 选模型，新开会话即生效。

**3 · 跨设备使用（可选）**：在 **账户中心** 登录 Remocode 账号开启 **远程安全穿透（Pro）**，让笔记本安全连回家里或公司的台式机。

reRoute 在启用订阅接入时会读取智能体本机的登录信息（Claude Code 和 Codex 的文件、钥匙串）。不想让它读取，可以在 **设置 → 隐私** 里关闭「订阅账号」，或设置环境变量 `REROUTE_NO_ACCOUNTS=1` 对这一次启动关闭（不改动保存的设置）。API Key 服务商不受影响。

## 支持的 Agent

<table>
<tr><td>

Claude Code · Claude Desktop · Claude Science · Codex · Gemini CLI · Antigravity CLI · OpenCode · OpenChamber · MiMo Code · DevEco Code · Pi · oh-my-pi · StepCode · MothX · Aside · OmO · Prime Agent · Goose · Cursor CLI · Cursor Private Inference · Zed · VS Code Chat · VS Code Insiders · VSCodium Chat · Zoo Code · JetBrains Air · Copilot (JetBrains) · Copilot CLI · Crush · DeepSeek Harness · Reasonix Studio · Command Code · fx · Devin · Hermes Agent · Mister Morph · Kimi Code · jcode · Qwen Code · Muse Code · Empryo · MiniMax Code · Droid · Cline · Qoder · Qoder CN · Grok Build · Grok App · ZCode · WorkBuddy · WorkBuddy AI · CodeBuddy Code · Pencil · OpenPencil · Raycast · Kiro Crew · T3 Code · OpenHanako · AtomCode · Snow CLI · Alma · Cindy · Lody · AionUi · Ante · AstrBot

</td></tr>
</table>

reRoute 只显示你电脑上装了的 Agent；部分 Agent 的配置说明见[参考文档](docs/reference.md#notes-on-some-agents)（英文）。其他任何能填 base URL 的工具也都能用这个网关：

```sh
export OPENAI_BASE_URL=http://127.0.0.1:3425/v1     OPENAI_API_KEY=reRoute
export ANTHROPIC_BASE_URL=http://127.0.0.1:3425     ANTHROPIC_API_KEY=reRoute
export GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:3425 GEMINI_API_KEY=reRoute
```

## 整体结构

不反代直连切号时，官方客户端直接连各自官方服务器，reRoute 只在切换瞬间安全替换本地原生凭据；开启模型路由时，`127.0.0.1:3425` 上的本地网关同时支持 OpenAI Chat、OpenAI Responses、Anthropic Messages 和 Gemini，并在它们之间互相转换，流式输出、工具调用和推理都支持。

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/architecture-zh-dark.svg">
  <img src="docs/assets/architecture-zh.svg" alt="reRoute 的整体结构：你的 Agent 把请求发到 127.0.0.1:3425 上的 reRoute 网关，经路由组和插件，再发往你的 API key、订阅和本地模型。">
</picture>

## 功能

### 官方多账号直连切换（不反代）

很多时候你并不想把官方客户端流量接到反代网关——只希望手里多个订阅账号能像切标签一样快速切换，同时保持 100% 官方直连。reRoute 菜单栏面板内置了原生多账号管理器：

| 特性 | 说明 |
| :-- | :-- |
| **三大官方客户端原生支持** | 菜单栏一屏切换 **Gemini（Antigravity）**、**ChatGPT（Codex）**、**Claude（Claude Code）**，自动识别客户端是否已安装及运行状态 |
| **纯直连、零反代** | 不拦截流量、不改 Base URL，直接切换官方客户端的原生登录凭据；若检测到客户端当前指向 reRoute 网关代理，会在切换确认时主动提醒你可前往「Agent」页断开以恢复纯官方直连 |
| **实时剩余额度与重置倒计时** | 每个已保存账号清晰展示套餐档位（Free / Plus / Pro 等）、当前「在用」标记、5 小时 / 本周 / Extra 剩余额度进度条与重置倒计时，支持一键刷新全部账号额度 |
| **事务式切换与失败回滚** | 切换前自动检测并列出正在运行的官方进程，安全结束进程 → 写入目标账号原生凭据 → 读回校验身份 → 一键打开或重启客户端；任一步骤异常自动回滚恢复原账号，绝不破坏已有登录态 |
| **本机系统钥匙串隔离保存** | 所有已保存账号的凭据通过分块原子写入保存在本机系统钥匙串（macOS Keychain / Windows 凭据管理器），与网关配置及云端完全隔离，绝不上传 |
| **账号视图 / 路由视图一键切换** | 菜单栏右上角点 **「路由」/「账号」** 即可在「不反代直连切号」与「全 Agent 网关路由」两种模式之间随时切换 |

### 任意模型，任意 Agent

点一下模型，弹出可搜索的列表：你添加的每个 provider 的每个模型，格式是 `provider/model`。选中后 reRoute 原子地改写 Agent 的配置，注释、顺序和格式原样保留。**方案**（Profile）把所有 Agent 的配置存成一个名字，比如「省钱」「专注」，一键全部切回去。每个 Agent 还可以有自己的常用模型短名单，方案也会一并保存。

<table>
<tr>
<td width="50%">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/panel-dark.png">
  <img src="docs/assets/panel-light.png" alt="菜单栏面板">
</picture>
</td>
<td width="50%">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/picker-dark.png">
  <img src="docs/assets/picker-light.png" alt="模型选择器">
</picture>
</td>
</tr>
</table>

### 隐私脱敏

Agent 会把读到的东西放进提示词：一个 `.env`、一份配置、一段带 token 的日志。打开脱敏后，请求离开电脑前，reRoute 在本地把这些值换成占位符，回复里再换回来。Agent 和你的文件里始终是真值，厂商一个也看不到。

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/masking-zh-dark.png">
  <img src="docs/assets/masking-zh-light.png" width="900" alt="观测 › 脱敏：7 天里没让厂商看到的 5,812 处，从 Claude Code 和 Codex 经 reRoute 流向 OpenAI、Kimi 和 DeepSeek，以及每个请求遮掉的值">
</picture>

| | |
| :-- | :-- |
| **两种方式找** | 规则管确定的：API key、私钥、token、邮箱，以及校验位对得上的银行卡号和证件号；需要的话，再加一个在这台电脑上运行的模型，找规则找不到的人名、地址和密码（下载 1.6 GB，用 CPU 跑） |
| **处处换回** | 值变成 `{{API_KEY_k3v9x2mq}}` 这样的占位符，回复里的占位符都换回原值，流式文本和工具调用参数也算，所以 Agent 执行的命令里是真的 key |
| **什么都不坏** | 同一个值每次的占位符都一样，对话上下文、提示词缓存和 thinking 签名都不受影响。一个值遮过一次，以后出现在哪里都会遮 |
| **从不落盘** | 原值只在内存里。记录只留每个值的类型、长度和开头几个字符。脱敏打开却运行不了时，请求会被拦下（503），绝不按原样发出 |
| **看得见** | **观测 › 脱敏** 列出它改过的每个请求，厂商实际收到了什么，左右对照；设置里的 **试一试** 能看一段文字会变成什么 |
| **你说了算** | 机密和个人信息各自开关，更细的类型（护照、IBAN、MAC、公网 IP…），自己的词和规则，以及找到值后是 **脱敏**、只 **提醒**，还是 **拦截** |

代价：模型看到的是 `{{API_KEY_…}}` 而不是 key，所以针对值本身的任务（比如这个 token 为什么被拒）没法做，这类值可以加进 **从不脱敏**。规则偶尔会判错，在脱敏页一眼就能看到。默认关闭，在 **设置 → 隐私** 里打开。专门留作示例的域名（`example.com`、`.test`、`.invalid`）下的邮箱不会脱敏。

### Provider

选一个预设，粘贴 key。模型列表直接来自厂商，名称和推理档位从 [models.dev](https://models.dev) 补全，今天早上刚发布的模型，下次刷新就出现在你的选择器里。

> **预设包括** Anthropic · OpenAI · Google Gemini · Google Vertex AI · Amazon Bedrock（runtime 与 Mantle）· DeepSeek · Kimi · 智谱 GLM · MiniMax · 阶跃星辰 · 通义千问 · 百度千帆 · 腾讯云 · 华为云 MaaS · 火山方舟 · Mistral · Groq · Nous Portal · xAI · OpenRouter · Together · Fireworks · 硅基流动 · NVIDIA NIM · 魔搭 · Ollama · LM Studio …… 以及任何兼容 OpenAI 或 Anthropic 的地址。

**导入**能读取你在 CC Switch、Claude Code、Codex 和 Alma 里配置的 provider。[**「添加到 reRoute」链接**](https://remocode.cc/docs/zh/import)让 provider 网站一键把配置交给 reRoute。每个 key 和每个账号都可以走自己的代理。

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/add-zh-dark.png">
  <img src="docs/assets/add-zh-light.png" width="900" alt="添加 provider：可登录的订阅、厂商、中转站和本地服务">
</picture>

### 订阅

网关模式下可以把以下已登录的订阅当成 provider 提供给其他 Agent 使用，并支持多账号自动轮换与故障转移；**Antigravity（Gemini）** 官方账号只做不反代直连切号，不走本地网关，而 **Codex（ChatGPT）** 订阅可以继续接入本地网关供其他 Agent 使用：

- **Claude**：驱动本机真正的 `claude` 程序，通过 MCP 桥接你的 Agent 的工具
- **Codex / ChatGPT**：你的 ChatGPT 订阅里的模型，通过本地网关给所有其他 Agent 用
- **GitHub Copilot**、**Gemini（Code Assist）**、**Grok（SuperGrok）** 等等
- **任何 OpenCode 登录插件或 pi 包**，直接从 npm 安装

**每日预热**会在你选定的时间，或者上一个窗口刚重置时，启动每个 Claude 和 ChatGPT 账号的 5 小时窗口。

### 路由组

至少两家供应商提供同名模型时，reRoute 会生成 `auto/<模型名>`。Agent 选择这个组后，可以通过组内的供应商调用同一个模型。在「路由组」中可以查看成员、开启或关闭自动成组。

### 插件

在桌面端的 **插件 › 发现** 中即可安装 OpenCode 插件、pi 包或网关中间件。

插件运行在 [Bun](https://bun.sh) 上，第一次需要时自动下载。插件负责登录、列出模型和发送请求，Agent 像用其他 provider 一样用它的模型。去 **[magpie-community/plugins](https://github.com/magpie-community/plugins)** 逛逛，或者[自己写一个](https://remocode.cc/docs/zh/plugins)。

插件还可以是**网关中间件**：一段 JavaScript，能看到每个 Agent 发出和收到的内容。`onRequest` 可以改写或拒绝请求，`onEvent` 看到每个流式事件，`onResponse` 看到完整回复。钩子抛错或超时，请求原样放行。

```js
// alias.middleware.js — 在「插件 › 发现」安装
export function onRequest(body, ctx) {
  if (body.model === "fast") return { ...body, model: "deepseek/deepseek-chat" };
}
```

<details>
<summary><b>现成的中间件</b>，大多对应 <a href="https://github.com/QuantumNous/new-api">New API</a> 给渠道做的事，JSON 格式也一样</summary>

<br>

| 包 | 作用 |
| :-- | :-- |
| `param-override` | New API 的 `param_override`：按条件设置、删除、移动或改写请求字段，或拒绝请求 |
| `model-map` | New API 的 `model_mapping`：把模型换个名字发出去，回复里仍是原来请求的名字 |
| `system-prompt` | 给所有请求，或某些 Agent、某些模型的请求加上你的系统提示词 |
| `word-guard` | New API 的敏感词过滤：在用户发送的内容和回复里拒绝或屏蔽敏感词 |
| `think-tags` | 去掉回复里的 `<think>…</think>`，或把 `reasoning_content` 放进回复 |

在「**插件 › 发现 › 网关中间件**」里可以找到它们。详见[网关中间件](https://remocode.cc/docs/zh/plugins#middleware)。

</details>

### 用量和花费

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/usage-zh-dark.png">
  <img src="docs/assets/usage-zh-light.png" width="900" alt="用量页：余额、token、缓存命中率和花费">
</picture>

| | |
| :-- | :-- |
| **token 和花费** | token、缓存读写、推理和调用次数，按官方价格算花费，美元或人民币；任何模型都能自定义价格 |
| **额度** | 在 **用量** 与 **Providers** 页查看每个 key、套餐和账号的余额和额度窗口，窗口还剩很多就要重置时提醒你 |
| **会话** | 每个 Agent 对话的花费和标题，一键在终端里重新打开 |
| **上下文** | 每个请求的上下文窗口用了多满、多少来自缓存、被什么占着 |
| **账单** | 按账号、按上游 key 统计，还能 OTLP 导出到你自己的可观测性系统 |

### 远程安全穿透（Pro）与共享

| | |
| :-- | :-- |
| **reRoute Pro — 远程安全穿透** | 将同一 Remocode 账户下的随身笔记本与家里/公司桌面端 reRoute 安全互联：采用双向认证 TLS 1.3（mTLS）与设备公钥 Pinning 端到端加密，经托管零明文中继节点转发；复用本地 `127.0.0.1:3425`（Agent 无需改任何 URL），所有密钥与登录状态永不出原机。提供 **4 / 8 / 16 台设备** 三档套餐（月付 $4.99 / $9.99 / $19.99，年付 $49.90 / $99.90 / $199.90；30 天免费试用含 2 台设备） |
| **局域网** | 打开「局域网共享」，给每个客户端一个命名的网关 key，各自设每天、每周或每月的 token 和花费上限 |
| **[远程 reRoute](https://remocode.cc/docs/zh/remote)** | 在同一局域网或自建 VPN 内连接另一台电脑上的 reRoute：复用它的 provider、账号和路由组，同时本地 Agent 照常使用 |

### 还有

- **资料库**：指令、MCP 服务器、技能和子代理只写一次，reRoute 按每个 Agent 的格式写进它的文件，删除时只删自己写的部分。
- **任何模型都能联网搜索**：不能搜索的模型由 reRoute 代为搜索，用能搜索的 provider 或搜索 API（Tavily、Brave、Exa、Firecrawl、You.com、DeepSeek、SearXNG），按你拖好的顺序调用，每个都能单独关闭而不删除密钥。一个 API 可以填多个密钥：搜索默认轮流使用（`pick=order` 则按顺序），最近被拒的密钥最后才用；Tavily 的每个密钥用了多少额度在设置页就能看到。任何 Agent 都能把同一个搜索挂成 MCP 服务器，提供 `web_search` 工具和按 URL 读取网页的 `web_fetch` 工具。
- **图片和视频（免费）**：图片生成与编辑、已保存图库、给任何 Agent 通过 MCP 调用的生图工具，以及搭配 Grok 订阅的视频生成工具，均在桌面端免费开放。
- **Agent 保持最新**：Agents 页显示每个 CLI 的版本，按当初的安装方式更新，没装的也给出安装命令。
- **WSL**：在 Windows 上，WSL 发行版里的 Agent 一样能配置，会话也一样统计。
- **保持唤醒**、浅色和深色，在 [Omarchy](https://omarchy.org) 上跟随你的主题。

## 文档

| | |
| :-- | :-- |
| **[快速上手](https://remocode.cc/docs/zh/start)** | 入门导览 |
| **[完整参考](docs/reference.md)**（英文） | 每个 Agent、provider 选项、网关接口和文件 |
| **[插件](https://remocode.cc/docs/zh/plugins)** | 使用插件和编写插件 |
| **[意图路由](https://remocode.cc/docs/zh/intent)** | 按每轮对话的内容选择模型 |
| **[导入链接](https://remocode.cc/docs/zh/import)** | 给 provider 网站用的「添加到 reRoute」按钮 |
| **[远程 reRoute](https://remocode.cc/docs/zh/remote)** | 在其他电脑上用同一个 reRoute 的 provider 和路由组 |

## 隐私

- 你的提示词、回复、API Key、订阅凭据和多账号钥匙串数据始终只保存在本机并只发给你选用的供应商；打开[隐私脱敏](#隐私脱敏)后，其中的密钥和敏感信息连供应商也收不到。
- reRoute 开源客户端默认**不发送**第三方遥测统计（`TelemetryEnabled = false`）。
- 可选的自动更新检查仅拉取公开版本清单与 `SHA256SUMS.txt`；如需使用远程穿透（Pro），仅在你主动登录 Remocode 账号后才与账户控制面和端到端加密中继通信。更多详情见[完整参考](docs/reference.md)。

## 社区

有问题、有想法，或者某个模型就是不出现？欢迎在 **[GitHub Issues](https://github.com/BlueOriginAI/reRoute/issues)** 提交反馈。

本项目也在 **[LINUX DO](https://linux.do)** 社区分享交流，感谢社区的支持与认可。

如果 reRoute 帮你少切了一次号或少改了一次配置文件，**点个 ⭐ 能让更多人发现它。**

## 开源许可与致谢

- **许可协议**：本仓库中的 reRoute 客户端与本地网关源码基于 [Apache License 2.0](LICENSE) 开源；托管云端服务（账户控制面、计费与远程中继基础设施）由 Remocode 独立运维。
- **致谢**：reRoute 的部分基础代码演进自 `yetone` 及开源社区的 MIT 许可项目，所有原始版权与许可声明均完整保留于 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
