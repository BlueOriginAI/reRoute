<div align="center">

<a href="https://remocode.cc"><img src="docs/assets/icon-256.png" width="112" alt="reRoute"></a>

# reRoute

### Every agent's model. One place.

**Claude Code on Kimi. Codex on DeepSeek. Gemini CLI on GLM. OpenCode on your ChatGPT plan.**<br>
Switch any of them from the menu bar. One local gateway serves them all,<br>
and when a quota runs out, it quietly moves on to your next account.

[![Release](https://img.shields.io/github/v/release/BlueOriginAI/reRoute?label=release&color=111111)](https://github.com/BlueOriginAI/reRoute/releases/latest) [![Stars](https://img.shields.io/github/stars/BlueOriginAI/reRoute?style=flat&color=111111)](https://github.com/BlueOriginAI/reRoute/stargazers) [![License](https://img.shields.io/badge/license-Apache%202.0-111111)](LICENSE)<br>
![macOS](https://img.shields.io/badge/macOS-000000?logo=apple&logoColor=white) ![Windows](https://img.shields.io/badge/Windows-0078D4?logo=windows&logoColor=white) ![Linux](https://img.shields.io/badge/Linux-FCC624?logo=linux&logoColor=black)

**[Download](https://remocode.cc)** &nbsp;·&nbsp; **[Releases](https://github.com/BlueOriginAI/reRoute/releases)** &nbsp;·&nbsp; **[Docs](https://remocode.cc/docs/start)** &nbsp;·&nbsp; **[Reference](docs/reference.md)** &nbsp;·&nbsp; **[Plugins](https://github.com/magpie-community/plugins)** &nbsp;·&nbsp; **English** · [简体中文](README.zh-CN.md)

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/agents-dark.png">
  <img src="docs/assets/agents-light.png" width="900" alt="reRoute's Agents page: Claude Code on Kimi K3, Codex on DeepSeek V4 Pro, Gemini CLI on GLM-5.3, each picked from one list">
</picture>

</div>

<br>

## Is reRoute for you?

Each agent keeps its model in its own file, in its own format, with its own keys and base URLs. A subscription you pay for works in one agent and nowhere else. reRoute puts all of that behind one app and one local gateway:

- **Pick any model for any agent** from one list. reRoute edits the one key that matters in the agent's own config.
- **Use one provider everywhere**: an API key, a local model, or the Claude, ChatGPT, Copilot, Gemini or Grok plan you're signed in to.
- **Keep going when a quota runs out**: a provider's next account takes over, and a routing group moves on to another model or provider, so the agent never sees the error. With one account and no group there is nothing to move to, and the error reaches the agent.
- **Keep your secrets off the vendor's servers**: once you turn masking on in **Settings → Privacy** (it's off by default), keys, passwords and emails in a prompt are masked on your computer before the request leaves it, and put back in the reply.

It's for you if you use more than one agent, more than one provider, or more than one account. If you use one agent on its vendor's own plan and that's enough, you don't need it.

Native desktop app on macOS, Windows and Linux — menu bar panel, main window, and local gateway in one binary.

## Quick start

**1 · Install.** Download the desktop app from **[remocode.cc](https://remocode.cc)**, or run:

```sh
curl -fsSL https://remocode.cc/install.sh | sh
```

<sub>The single Go reRoute desktop app includes all local and creative features free plus the optional Pro Hosted Remote Tunnel; Pro has no separate installer. Go downloads remain unavailable until a complete release is verified in [BlueOriginAI/reRoute](https://github.com/BlueOriginAI/reRoute/releases). The installer supports `--proxy` and `--mirror`.</sub>

**2 · Add a provider.** Open reRoute and go to **Providers → Add provider**. Pick a preset and paste a key, or sign in with a subscription.

**3 · Pick a model** for each agent in the **menu bar panel** or on the **Agents** page. Start a new session and it's on the new model. _(Optional)_ Sign in to your Remocode account under **Account** to connect your laptop to your home or office desktop over **Remote Tunnel (Pro)**.

reRoute finds the subscriptions your agents are signed in to by reading their sign-ins (Claude Code's and Codex's files, the Keychain). To keep it from reading them, turn off **Settings → Privacy → *Subscription accounts***, or set `REROUTE_NO_ACCOUNTS=1` for one launch without changing the saved setting. API-key providers work either way.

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

The gateway at `127.0.0.1:3425` speaks OpenAI Chat, OpenAI Responses, Anthropic Messages and Gemini, and translates between them, streaming, tool calls and reasoning included.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/architecture-dark.svg">
  <img src="docs/assets/architecture.svg" alt="How reRoute fits together: your agents send requests to the reRoute gateway at 127.0.0.1:3425, which routes them through routing groups and plugins to your API keys, subscriptions and local models.">
</picture>


## What it does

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

An agent you're signed in to is a subscription with models behind it, so reRoute offers it as a provider to every other agent. Add several accounts per subscription and reRoute fails over between them.

- **Claude**: drives the real local `claude` binary and bridges your agent's tools over MCP
- **Codex / ChatGPT**: your ChatGPT plan's models, in every other agent
- **GitHub Copilot**, **Gemini (Code Assist)**, **Antigravity**, **Grok (SuperGrok)** and more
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

Your prompts, replies, keys and accounts go only to the providers you use, and with [privacy masking](#privacy-masking) on, the secrets in them don't go even there. Once a day a released reRoute tells us it is in use: a random id, its version and system, and which agents, providers and models it is used with, by reRoute's own ids (a provider you added yourself is only `custom`), and for each partner marked as sponsored in the add sheet, how many times a day it was shown, opened and added (counts only). No names, URLs, accounts, keys, prompts or usage. Turn part or all of it off in **Settings → Privacy**, or with `DO_NOT_TRACK=1`. A partner's website and key links go through `remocode.cc/go/…`, which counts the click, and remocode.cc counts fetches of the partner list; the server sees these whatever the settings, and keeps no id or address. Icons named by a plugin, an import link or the library are fetched through `remocode.cc/api/icon`, so their hosts see Cloudflare's address, not yours; the server only passes the picture on, and counts and keeps nothing. The [Privacy page](https://remocode.cc/docs/privacy) lists everything reRoute sends by itself, with an example and every switch; the [reference](docs/reference.md#counting-users) has the rules.

## Community

Questions, ideas, or a model that won't show up? Open an issue on **[GitHub Issues](https://github.com/BlueOriginAI/reRoute/issues)**.

If reRoute saved you from editing one more config file, **a ⭐ helps others find it.**

## License & Acknowledgments

- **License:** [Apache License 2.0](LICENSE) (reRoute client & local gateway). Managed cloud services (account control plane, billing, and hosted relay infrastructure) are operated separately under Remocode.
- **Acknowledgments:** Portions of reRoute build upon upstream MIT-licensed work by `yetone` and open-source contributors. All upstream copyright and license notices are preserved verbatim in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
