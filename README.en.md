<div align="center">

<a href="https://remocode.cc"><img src="docs/assets/icon-256.png" width="112" alt="reRoute"></a>

# reRoute

### Direct multi-account switcher × local model gateway for every agent.

**Manage multiple accounts without a reverse proxy**: switch **Antigravity (Gemini)**, **Codex (ChatGPT)**, and **Claude Code (Claude)** official accounts right from the menu bar with live quota & reset countdowns.<br>
**Or route any model to any agent**: Claude Code on Kimi, Codex on DeepSeek, Gemini CLI on GLM — one local gateway serves them all and quietly fails over when a quota runs out.

[![Release](https://img.shields.io/github/v/release/BlueOriginAI/reRoute?label=release&color=111111)](https://github.com/BlueOriginAI/reRoute/releases/latest) [![Stars](https://img.shields.io/github/stars/BlueOriginAI/reRoute?style=flat&color=111111)](https://github.com/BlueOriginAI/reRoute/stargazers) [![License](https://img.shields.io/badge/license-Apache%202.0-111111)](LICENSE) [![LINUX DO](https://img.shields.io/badge/LINUX-DO-FFB003.svg)](https://linux.do)<br>
![macOS](https://img.shields.io/badge/macOS-000000?logo=apple&logoColor=white) ![Windows](https://img.shields.io/badge/Windows-0078D4?logo=windows&logoColor=white) ![Linux](https://img.shields.io/badge/Linux-FCC624?logo=linux&logoColor=black)

**[Download](https://remocode.cc)** &nbsp;·&nbsp; **[Releases](https://github.com/BlueOriginAI/reRoute/releases)** &nbsp;·&nbsp; **[Docs](https://remocode.cc/docs/start)** &nbsp;·&nbsp; **[Reference](docs/reference.md)** &nbsp;·&nbsp; **[Plugins](https://github.com/magpie-community/plugins)** &nbsp;·&nbsp; [简体中文](README.md) · **English**

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/agents-dark.png">
  <img src="docs/assets/agents-light.png" width="900" alt="reRoute's Agents page: Claude Code on Kimi K3, Codex on DeepSeek V4 Pro, Gemini CLI on GLM-5.3, each picked from one list">
</picture>

</div>

<br>

## Is reRoute for you?

Signing out and back into multiple subscriptions is tedious, and putting official clients behind a reverse proxy isn't always what you want. Meanwhile, every coding agent stores its own model config, keys, and base URLs in a different format. reRoute brings **proxy-free native account switching** and a **unified local model gateway** together in one native desktop app:

- **Switch official accounts directly — no reverse proxy required**: natively manage multiple **Gemini (Antigravity)**, **ChatGPT (Codex)**, and **Claude (Claude Code)** accounts. Credentials stay in your OS keychain and switch directly in the official client's native storage — zero proxy overhead, live remaining quotas, and exact reset countdowns.
- **Pick any model for any agent** from one list across 60+ agents. reRoute atomically edits only the key that matters in each agent's config.
- **Use one provider everywhere**: an API key, a local model, or the Claude, ChatGPT, Copilot, Gemini (Code Assist), or Grok plan you're signed in to (Antigravity official accounts are excluded and stay on proxy-free direct account switching only).
- **Keep going when a quota runs out**: in gateway mode, a provider's next account takes over and a routing group moves on to another model or provider, so the agent never sees the error. With one account and no group, errors pass through as-is.
- **Keep your secrets off vendor servers**: once you turn masking on in **Settings → Privacy** (off by default), keys, passwords, and emails in a prompt are masked locally before the request leaves your computer and restored in the reply.

Whether you simply want a clean, proxy-free way to manage and switch multiple Antigravity / ChatGPT / Claude accounts, or you run multiple agents across many providers, reRoute is built for you.

Native desktop app on macOS, Windows, and Linux — menu bar panel (one-click switch between Direct Accounts and Routing views), main window, and local gateway in one binary.

## Quick start

**1 · Install.** Download the desktop app from **[remocode.cc](https://remocode.cc)** or **[GitHub Releases](https://github.com/BlueOriginAI/reRoute/releases)**, or run:

```sh
curl -fsSL https://remocode.cc/install.sh | sh
```

<sub>The single Go reRoute desktop app includes native proxy-free account switching, all local gateway and creative features free, plus the optional Pro Hosted Remote Tunnel (Pro has no separate installer). The installer supports `--proxy` and `--mirror`.</sub>

**2 · Use either mode (or both together):**

- **Direct multi-account switching (no proxy)**: click the menu bar icon, choose **Gemini (Antigravity)**, **ChatGPT (Codex)**, or **Claude (Claude Code)**, and click **+ Add account** to sign in. Click any saved account to switch the official client directly and launch/reopen it — traffic goes straight to the vendor with no proxy in between.
- **Local gateway & model routing**: open **Providers → Add provider** (pick a preset and paste a key, or sign in with a subscription), then pick a model for each agent in the **menu bar routing view** or on the **Agents** page.

**3 · Cross-device access (optional)**: sign in to your Remocode account under **Account** to connect your laptop to your home or office desktop over **Remote Tunnel (Pro)**.

reRoute finds the subscriptions your agents are signed in to by reading their local sign-ins (Claude Code's and Codex's files, the Keychain). To keep it from reading them, turn off **Settings → Privacy → *Subscription accounts***, or set `REROUTE_NO_ACCOUNTS=1` for one launch without changing the saved setting. API-key providers work either way.

## Supported agents

<table>
<tr><td>

Claude Code · Claude Desktop · Claude Science · Codex · Gemini CLI · Antigravity CLI · OpenCode · OpenChamber · MiMo Code · DevEco Code · Pi · oh-my-pi · StepCode · MothX · Aside · OmO · Prime Agent · Goose · Cursor CLI · Cursor Private Inference · Zed · VS Code Chat · VS Code Insiders · VSCodium Chat · Zoo Code · JetBrains Air · Copilot (JetBrains) · Copilot CLI · Crush · DeepSeek Harness · Reasonix Studio · Command Code · fx · Devin · Hermes Agent · Mister Morph · Kimi Code · jcode · Qwen Code · Muse Code · Empryo · MiniMax Code · Droid · Cline · Qoder · Qoder CN · Grok Build · Grok App · ZCode · WorkBuddy · WorkBuddy AI · CodeBuddy Code · Pencil · OpenPencil · Raycast · Kiro Crew · T3 Code · OpenHanako · AtomCode · Snow CLI · Alma · Cindy · Lody · AionUi · Ante · AstrBot

</td></tr>
</table>

reRoute shows only the agents installed on your machine; setup notes for some of them are in the [reference](docs/reference.md#notes-on-some-agents). Anything else that takes a base URL can use the gateway too:

```sh
export OPENAI_BASE_URL=http://127.0.0.1:3425/v1     OPENAI_API_KEY=reRoute
export ANTHROPIC_BASE_URL=http://127.0.0.1:3425     ANTHROPIC_API_KEY=reRoute
export GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:3425 GEMINI_API_KEY=reRoute
```

## How it fits together

In direct account-switching mode, official clients talk straight to their own upstream servers while reRoute safely swaps their native credentials on demand. In gateway mode, the local gateway at `127.0.0.1:3425` speaks OpenAI Chat, OpenAI Responses, Anthropic Messages, and Gemini, translating seamlessly between them with streaming, tool calls, and reasoning support.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/architecture-dark.svg">
  <img src="docs/assets/architecture.svg" alt="How reRoute fits together: your agents send requests to the reRoute gateway at 127.0.0.1:3425, which routes them through routing groups and plugins to your API keys, subscriptions and local models.">
</picture>

## What it does

### Direct multi-account switching (No Reverse Proxy)

Sometimes you don't want to put an official client behind a proxy at all — you just want to manage multiple subscriptions cleanly and switch accounts in one click while staying 100% direct to the official backend. reRoute's menu bar panel ships with a built-in native account switcher:

| Feature | How it works |
| :-- | :-- |
| **Three official clients supported natively** | Switch **Gemini (Antigravity)**, **ChatGPT (Codex)**, and **Claude (Claude Code)** accounts from one menu bar panel, with live install & running-process detection |
| **100% direct, zero reverse proxy** | Leaves base URLs untouched and swaps only the official client's native login credentials; if a client is currently wired to reRoute's gateway proxy, the confirmation dialog warns you so you can disconnect it in **Agents** for pure direct mode |
| **Live remaining quota & reset countdown** | Displays each saved account's plan tier (Free / Plus / Pro, etc.), active badge, 5-hour / weekly / extra quota bars, and exact reset countdown, with one-click refresh |
| **Transactional switching & automatic rollback** | Detects running processes before switching, gracefully stops them, writes the target account's native credentials, verifies readback, and lets you reopen/restart the client in one click; automatically rolls back on any error |
| **Local OS keychain vault** | Saved account bundles are written atomically in bounded chunks to your local OS credential store (macOS Keychain / Windows Credential Manager), completely isolated from gateway configs and never uploaded |
| **Instant Accounts ↔ Routing toggle** | Flip between **Accounts** (proxy-free direct switching) and **Routing** (local gateway model routing) at any time from the top-right toggle in the menu bar panel |

### Any model, any agent

Click a value and a searchable list opens: every model of every provider you added, as `provider/model`. The agent's config is rewritten atomically, and its comments, order and formatting stay as they were. **Profiles** save every agent's setup under one name ("Budget", "Focus") and switch them all back in one move. Each agent can also have its own short list of models; a profile keeps that list too.

<table>
<tr>
<td width="50%">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/panel-dark.png">
  <img src="docs/assets/panel-light.png" alt="The menu bar panel">
</picture>
</td>
<td width="50%">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/picker-dark.png">
  <img src="docs/assets/picker-light.png" alt="The model picker">
</picture>
</td>
</tr>
</table>

### Privacy masking

Agents put what they read into the prompt: an `.env`, a config file, a log with a token in it. With masking on, reRoute swaps those values for placeholders on your computer before a request leaves it, and swaps them back in the reply. Your agent and your files keep the real values; the vendor never sees them.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/masking-dark.png">
  <img src="docs/assets/masking-light.png" width="900" alt="Insights › Masking: 5,812 values kept from vendors in 7 days, flowing from Claude Code and Codex through reRoute to OpenAI, Kimi and DeepSeek, and each request's masked values">
</picture>

| | |
| :-- | :-- |
| **Found two ways** | Rules for what is certain (API keys, private keys, tokens, emails, and card and ID numbers whose checksum adds up), and, if you want it, a model that runs on this computer for the names, addresses and passwords no rule can find (a 1.6 GB download, on the CPU) |
| **Put back everywhere** | A value becomes a placeholder such as `{{API_KEY_k3v9x2mq}}`, and every placeholder in the reply turns back into its value: streamed text and tool-call arguments too, so a command the agent runs has the real key |
| **Nothing breaks** | A value gets the same placeholder every time, so the conversation, the prompt cache and thinking signatures stay valid. A value masked once is masked wherever it shows up later |
| **Never on disk** | Values are held in memory only. The record keeps each value's kind, length and first characters. If masking is on and can't run, the request is held back (503), never sent as written |
| **You can check it** | **Insights › Masking** lists every request it changed, with what the vendor got instead, side by side, and **Try it** in Settings shows what a text would become |
| **Your rules** | Secrets and personal data each on or off, finer kinds (passport, IBAN, MAC, public IP…), your own words and patterns, and whether a value found is masked, only warned about, or held back (**Mask**, **Warn**, **Block**) |

The cost: the model sees `{{API_KEY_…}}`, not the key, so a task about the value itself (why is this token refused?) can't be done on it. Put such values under **Never mask**. Rules can be wrong now and then; the Masking page is where you'd see it. It's off until you turn it on in **Settings → Privacy**. Emails at names kept for examples (`example.com`, `.test`, `.invalid`) are left as written.

### Providers

Pick a preset, paste a key. Model lists come from the vendor, with names and reasoning levels filled in from [models.dev](https://models.dev), so a model released this morning is in your picker on the next refresh.

> **Presets include** Anthropic · OpenAI · Google Gemini · Google Vertex AI · Amazon Bedrock (runtime and Mantle) · DeepSeek · Kimi · Zhipu GLM · MiniMax · StepFun · Qwen · Baidu Qianfan · Tencent Cloud · Huawei Cloud MaaS · Volcengine Ark · Mistral · Groq · Nous Portal · xAI · OpenRouter · Together · Fireworks · SiliconFlow · NVIDIA NIM · ModelScope · Ollama · LM Studio … and any OpenAI- or Anthropic-compatible URL.

**Import** brings in the providers from CC Switch, Claude Code, Codex and Alma. **[Add to reRoute](https://remocode.cc/docs/import)** links let a provider's website hand its config to reRoute in one click. Each key and each account can go through a proxy of its own.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/add-dark.png">
  <img src="docs/assets/add-light.png" width="900" alt="Add provider: subscriptions to sign in to, vendors, relays and local servers">
</picture>

### Subscriptions

In gateway mode, the following signed-in subscriptions can be exposed as providers for other agents with automatic multi-account failover. **Antigravity (Gemini)** official accounts stay on proxy-free direct account switching and do not go through the local gateway, while **Codex (ChatGPT)** subscriptions can continue to be served through the local gateway for other agents:

- **Claude**: drives the real local `claude` binary and bridges your agent's tools over MCP
- **Codex / ChatGPT**: your ChatGPT plan's models, served to every other agent through the local gateway
- **GitHub Copilot**, **Gemini (Code Assist)**, **Grok (SuperGrok)** and more
- **Any OpenCode auth plugin or pi package** from npm

**Daily warm-up** starts each Claude and ChatGPT account's 5-hour window at the times you choose, or the moment the last one resets.

### Routing groups

When at least two providers expose the same upstream model name, reRoute lists one `auto/<model>` alongside the individual models. Pick the group in an agent to use the available providers for that model. The Routing page shows the group and its members.

### Plugins

Install OpenCode plugins, pi packages, or custom middleware directly from **Plugins › Discover** in the desktop app.

Plugins run on [Bun](https://bun.sh), downloaded the first time one needs it. A plugin signs in, lists its models and makes each request; agents use those models like any other provider's. Browse **[magpie-community/plugins](https://github.com/magpie-community/plugins)**, or [write your own](https://remocode.cc/docs/plugins).

A plugin can also be **gateway middleware**: JavaScript that sees what every agent sends and gets back. `onRequest` can rewrite a request or turn it away, `onEvent` sees each streamed event, `onResponse` the whole reply. A hook that throws or runs too long leaves the request as it was.

```js
// alias.middleware.js — install via Plugins › Discover
export function onRequest(body, ctx) {
  if (body.model === "fast") return { ...body, model: "deepseek/deepseek-chat" };
}
```

<details>
<summary><b>Ready-made middleware</b>, most of it what <a href="https://github.com/QuantumNous/new-api">New API</a> does for its channels, with the same JSON</summary>

<br>

| Package | What it does |
| :-- | :-- |
| `param-override` | New API's `param_override`: set, delete, move or rewrite request fields, under conditions, or turn a request away |
| `model-map` | New API's `model_mapping`: send a model under another name; replies keep the name asked for |
| `system-prompt` | Your system prompt on every request, or some agents' or models' |
| `word-guard` | New API's sensitive-word filter: turn away or mask words in what users send, and in replies |
| `think-tags` | Take `<think>…</think>` out of replies, or put `reasoning_content` into them |

Find them under **Plugins › Discover › Gateway middleware**. See [Gateway middleware](https://remocode.cc/docs/plugins#middleware).

</details>

### Usage and cost

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/usage-dark.png">
  <img src="docs/assets/usage-light.png" width="900" alt="The Usage page: balances, tokens, cache hit rate and cost">
</picture>

| | |
| :-- | :-- |
| **Tokens and cost** | Tokens, cache reads and writes, reasoning and calls, with cost at list price in dollars or yuan; set your own price for any model |
| **Quota** | Balances and quota windows for every key, plan and account in the **Usage** and **Providers** views, and a reminder before a window renews with much of it unused |
| **Sessions** | Every agent conversation with its cost and title, reopened in your terminal with one click |
| **Context** | How full each request's context window is, how much came from the cache, and what fills it |
| **Bills** | By account and by upstream key, and OTLP export to your own observability stack |

### Remote Tunnel (Pro) & Sharing

| | |
| :-- | :-- |
| **reRoute Pro — Remote Tunnel** | Connect your laptop's desktop reRoute to your home or office desktop reRoute under the same Remocode account. Traffic uses mutual TLS 1.3 with device public-key pinning over a managed zero-plaintext encrypted relay, reuses local `127.0.0.1:3425` (agents need no URL change), and keeps all provider keys and logins on the host machine. Plans support **4 / 8 / 16 devices** ($4.99 / $9.99 / $19.99 monthly, or $49.90 / $99.90 / $199.90 yearly; 30-day free trial includes 2 devices) |
| **Local network** | Turn on *Share on local network* and give each client a named gateway key with its own daily, weekly or monthly token and cost limit |
| **[Remote reRoute](https://remocode.cc/docs/remote)** | Connect to another reRoute on your own LAN or VPN; it uses that host's providers, accounts and groups while wiring local agents on the laptop |

### Also

- **Library**: write instructions, MCP servers, skills, and subagents once; reRoute syncs them into each agent's native format and removes only its own entries.
- **Web search for any model**: a model that can't search gets reRoute's search: a provider that can, or search APIs (Tavily, Brave, Exa, Firecrawl, You.com, DeepSeek, SearXNG), asked in the order you drag them into, each one able to be switched off without losing its key. An API can hold several keys: searches take turns over them (or use them in order with `pick=order`), a key refused lately is asked last, and Tavily keys show what each has used of its limit in Settings. Any agent can mount the same search as an MCP server, with a `web_search` tool and a `web_fetch` tool that reads a page by its URL.
- **Images and video (Free)**: image generation/editing, saved gallery, image MCP tools for any agent with the model you choose, and video creation with a Grok subscription are all included free in the desktop app.
- **Agents kept current**: the Agents page shows each CLI's version, updates it the way it was installed, and gives the commands for the ones you don't have.
- **WSL**: on Windows, agents inside WSL distros are wired too, and their sessions counted.
- **Keep awake**, light and dark, and your theme's look on [Omarchy](https://omarchy.org).

## Documentation

| | |
| :-- | :-- |
| **[Get started](https://remocode.cc/docs/start)** | The guided tour |
| **[Reference](docs/reference.md)** | Every agent, provider option, gateway endpoint and file |
| **[Plugins](https://remocode.cc/docs/plugins)** | Use plugins and write your own |
| **[Intent routing](https://remocode.cc/docs/intent)** | Route each turn by what it asks for |
| **[Import links](https://remocode.cc/docs/import)** | "Add to reRoute" buttons for provider websites |
| **[Remote reRoute](https://remocode.cc/docs/remote)** | Use one reRoute's providers and groups from your other computers |

## Privacy

- Your prompts, replies, API keys, subscription tokens, and saved multi-account keychain bundles stay on your computer and go only to the providers you choose. With [privacy masking](#privacy-masking) on, secrets never even reach the model vendor.
- Open-source reRoute builds send **no third-party usage telemetry** (`TelemetryEnabled = false`).
- Optional update checks fetch only the public release manifest and `SHA256SUMS.txt`. Remote Tunnel (Pro) connects to the Remocode control plane and end-to-end encrypted relay only after you sign in. See the [Reference](docs/reference.md) for details.

## Community

Questions, ideas, or a model that won't show up? Open an issue on **[GitHub Issues](https://github.com/BlueOriginAI/reRoute/issues)**.

If reRoute saved you from switching accounts by hand or editing one more config file, **a ⭐ helps others find it.**

## License & Acknowledgments

- **License:** [Apache License 2.0](LICENSE) (reRoute client & local gateway). Managed cloud services (account control plane, billing, and hosted relay infrastructure) are operated separately under Remocode.
- **Acknowledgments:** Portions of reRoute build upon upstream MIT-licensed work by `yetone` and open-source contributors. All upstream copyright and license notices are preserved verbatim in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
