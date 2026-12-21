# 跨设备端到端加密远程穿透（Remote Tunnel）

reRoute Pro 的核心增值能力是同一 Remocode 账户下的多台桌面端 **Client-to-Client 端到端加密远程穿透**：无需公网 IP、端口转发或凭据同步，即可在随身设备上直接调用家里或办公室主节点（Host）的本地订阅、API Keys 与模型路由能力。

## 职责与架构

```mermaid
flowchart LR
  subgraph Client["随身桌面端 (reRoute Client)"]
    A["本地 Agents"] --> G1["本地网关 (IsRemoteReroute)"]
    G1 --> L1["127.0.0.1 临时回环端口"]
    L1 --> TC["Tunnel Client (mTLS 1.3 + yamux)"]
  end

  subgraph Cloud["reRoute 控制面与 Remocode 共享隧道"]
    CP["托管云端控制面\n(reroute.remocode.cc/v1/tunnel/*)"]
    RL["Remocode 共享隧道\n托管分配的主机地址"]
  end

  subgraph Host["家里/办公室桌面端 (reRoute Host)"]
    TH["Tunnel Host (mTLS 1.3 + yamux)"] --> GG["GatewayGuard 路由白名单"]
    GG --> G2["本地网关 Handler\n(仅推理与远端额度接口)"]
  end

  TC -. 控制信令 .-> CP
  TH -. 控制信令 .-> CP
  CP -. 申请主机地址 .-> RL
  TC <== "WSS 密文帧" ==> RL
  RL <== "共享连接器" ==> TH
```

| 组件 | 职责 | 源码 |
| --- | --- | --- |
| 控制面服务 | 经账户控制面校验桌面 OAuth 凭证、经订阅计费服务校验 Pro 状态并读取套餐设备上限（4 / 8 / 16 台，试用 2 台）、按 `accountId` 隔离维护设备清单、维护在线 WebSocket、签发 5 分钟 HMAC-SHA256 Relay Ticket、预留 v1.5 `signal` 信令转发 | 托管云端控制面服务 |
| Go 中继节点 | 无状态 WSS 密文转发服务：验证 HMAC Ticket、执行 `jti` 单次防重放、按房间与账户限流，只转发二进制密文帧 | 托管云端中继服务与客户端本地共享转发 [`internal/tunnel/relay.go`](../../internal/tunnel/relay.go) |
| 桌面端穿透引擎 | 按账户生成持久化 ECDSA P-256 设备密钥对、建立双向认证 TLS 1.3（mTLS + SPKI 公钥固定）、`yamux` 多路复用、Client `127.0.0.1:0` 桥接与托管 `remote-reroute`（`tunnel-<short>`）自动注册/清理 | [`internal/tunnel/identity.go`](../../internal/tunnel/identity.go)、[`transport.go`](../../internal/tunnel/transport.go)、[`manager.go`](../../internal/tunnel/manager.go) |
| 宿主最小权限边界 | 基于 `gateway.ClientPath` 并额外限制 `/v1/reroute/*` 仅开放远端额度/限额只读接口，阻断 `/api/*`、`/_reroute/*`、pprof/trace/usage 及非规范路径；清洗转发与占位鉴权头 | [`internal/tunnel/guard.go`](../../internal/tunnel/guard.go) |
| 桌面端集成与账户页 | `remocodeaccount.Client.AccessToken`、网关生命周期启停、`POST /api/reroute/tunnel/*`、账户页「Remote tunnel」开关与设备列表 | [`internal/gui/reroute.go`](../../internal/gui/reroute.go)、[`page.js`](../../internal/gui/assets/plugins/reroute/page.js) |

账户页「当前订阅」中的「跨设备安全远程穿透」整行可点击。图文弹窗以笔记本调用家中电脑模型为例，展示加密中继、凭据存放位置和连接步骤。所有订阅状态都可查看说明，打开弹窗不会发起连接。

## 安全与约束

客户端通过设备行上的连接开关记录期望连接状态（`desiredPeers` 按账户持久化在 `tunnel.json`），与实时链路状态（`connected` / `connecting` / `reconnecting` / `failed`）分开维护。前端仅在订阅有效且远端设备在线并开启远程调用（`online === true`）时允许打开连接开关；处于「在线 · 未开启远程调用」或「离线」状态时，连接开关保持未开启（`aria-disabled="true"`），点击开关会被拦截并弹出提示对话框提醒用户先在目标设备上开启「允许远程连接」。后端 `ConnectPeer` 也会对未加入 `desiredPeers` 且处于未开启共享（`ErrHostDisabled`）或离线（`ErrHostOffline`）的目标设备直接拒绝，避免列表刷新前的竞态误开启。已打开连接开关的设备若之后被主机关闭共享、或遇到网络/凭证校验暂时失败，开关仍保持开启且可随时手动关闭，设备行显示「连接失败 · 自动重试中」并在后台持续退避重试；应用重启时也会自动恢复已开启的远端设备会话。一旦控制面推送 `devices_updated` 通知主机重新在线共享，或手动刷新，会立即唤醒重试并在连上后更新为「已连接」（账户页在存在开启的远端连接时会自动轮询刷新状态）。

同一账户重新登录后，若安装标识发生变化，设备登记接口返回 120 秒有效的一次性挑战。本机用该账户持久保存的 P-256 私钥对协议标识、账户、设备 ID、当前安装标识和挑战签名。AccountHub 核对已登记的公钥、设备 ID 和签名，原位换绑并释放旧在线连接和路由。新安装使用原设备名额和创建时间；缺少私钥的客户端继续收到归属错误。共享隧道由 Remocode Connect 提供，设备登记与归属校验由 reRoute 控制面处理。

账户页刷新设备时，登记与失败后的列表查询各有 15 秒 HTTP 超时，用户取消或上层截止时间对两次请求都有效。登记遇到传输错误时，客户端用最新列表核对本机安装、设备 ID、公钥、名称、平台和共享开关。匹配后按已登记处理；明确的服务端拒绝（如设备数达到上限）仍随设备列表展示。

同一 Pro 账号下，已登记并运行的桌面端通过控制服务的 WebSocket 每 25 秒发送心跳；`AccountHub` 记录每个连接的最近活跃时间，在 90 秒无心跳时自动踢除僵死 WebSocket、清理对应 `hostRoutes` 并广播 `devices_updated`，避免休眠或静默断网的主机持续显示在线并返回 `NO_RELAY_AVAILABLE`。主机通过 `/v1/tunnel/host/attach` 挂接共享隧道后也会广播 `devices_updated` 以立即唤醒等待重连的客户端。设备在线和允许共享模型是两个独立状态。控制连接中断会退避重连；模型流量使用独立的加密数据隧道。应用启动（`Manager.Start`）和桌面登录完成（`Manager.OnSignIn`）时若遇临时故障（离线网络或本机代理未就绪、过期会话或订阅租约刷新失败、控制面临时不可用），会按 2 秒起至 30 秒的指数退避在后台持续重试，直到拉起在线心跳并恢复 `desiredPeers`；遇到明确不可恢复状态（未登录、确认未订阅 Pro、设备数达上限、退出登录或关闭应用）时立即停止。

开启连接开关的客户端在本次运行中保留同一个回环端口和托管服务商。当控制面 `POST /v1/tunnel/sessions` 同时返回 `relayUrl` 与 `fallbackRelayUrl` 时，客户端先以 5 秒预算拨号主隧道地址（为远端主机 15 秒配对超时留出余量），主地址失败（如 Cloudflare 530 / 1033）或超时且上层上下文未取消时自动改拨 `fallbackRelayUrl`。经该本地桥接端口发出的 `>= 4 KiB` 已知长度模型 POST 请求会在出站传输层透明进行 `zstd` 压缩（仅在压缩后体积明显更小时启用，Host 网关内置解压缩；避免长上下文 JSON 上传阻塞单条中继 WebSocket），`yamux` 多路复用采用 30 秒心跳、60 秒写超时与 1 MiB 流窗口以耐受高延迟中继链路。数据隧道意外中断时，重新校验 Pro 授权、获取最新会话令牌并校验设备公钥，首次等待 200 毫秒、随后按 1、2、4 秒逐步退避到 30 秒；重连退避期间收到本地桥接请求时，会按 2 秒冷却防抖立即唤醒重连线程（`wakeReconnect`）。重连或连接失败期间本地桥接在完整读完客户端请求后返回带有 `X-Reroute-Tunnel-State: reconnecting` 的 HTTP 503，恢复后同一模型 ID 继续可用；隧道层不重放中断的请求，而本地网关对带有 `X-Reroute-Tunnel-State: reconnecting` 的 `remote-reroute` 503 会启用最长 30 秒的重连等待与重试预算（`tunnelReconnectWait`，流式请求超过 `keepHeldAfter` 时同步发送 SSE `: keepalive` 保活），不带该头的普通上游 503 仍保持常规重试次数。仅在用户主动关闭连接开关、移除设备、退出登录、控制服务返回设备已不存在（`DEVICE_NOT_FOUND`）或新主机经双向 TLS 明确告知已撤销时才停止恢复；其中明确撤销或设备不存在还会同步清除对应的 `desiredPeers` 持久化意图。旧主机静默拒绝时，客户端只能按链路暂不可用处理，主机仍拒绝访问。

1. **端到端加密（Zero Plaintext Relay）**：中继节点只交换 WebSocket 二进制帧；两端在转发通道内部直接完成 TLS 1.3 双向握手（`tls.VersionTLS13`、`ClientAuth: RequireAnyClientCert`），并使用控制面分发的对端 SPKI 公钥进行常数时间 Pinning 校验（`pinSPKI`）。
2. **订阅凭据不出原机**：Host 的上游 OAuth 凭据与 API Key 均留在原机；Client 侧仅新增一条指向本机 `127.0.0.1:<port>` 的临时托管 `remote-reroute` 服务商，退出或断开连接后自动销毁，应用启动时也会清理崩溃遗留的 `tunnel-*` 条目。仅有实际持有本地网关端口的进程会经 `gateway.WhileServing` 启动并管理 `tunnel.Manager`（`startTunnelWhileServing`）；当另一个 `reroute` 实例（如 `reroute web`）伴随已运行的桌面端启动而未接管网关时，从属实例不会启动 `tunnel.Manager`、响应 `/api/reroute/tunnel*` 修改，或清理/覆盖 `providers.json` 中的 `tunnel-*` 条目，直至原实例退出并由 `watchGateway` 接管网关为止。更新交接（handover）退出旧进程时调用 `CloseKeepingProviders()` 关闭旧连接而不删除新进程接管的 `tunnel-*` 条目。
3. **防滥用与账户隔离**：
   - 控制面按 Remocode `accountId` 隔离 `AccountHub` Durable Object；同一 Pro 账户按所购档位严格限制绑定设备上限（4 台 `$4.99/月·$49.9/年`、8 台 `$9.99/月·$99.9/年`、16 台 `$19.99/月·$199.9/年`，30 天试用为 2 台）。
   - 中继节点使用单次消费 `jti` 的短有效期（300 秒）Ticket，限制单账户并发房间数。
   - 未启用 Pro 或退出登录后立即拒绝创建 Host/Client 会话并停止已有连接。

### 每台设备访问本机模型的权限

局域网共享请求和由隧道进入主机的请求仅可调用本地配置的上游。网关会跳过 Remote reRoute 服务商，包括自动建立的隧道服务商。模型目录隐藏远程模型，混合路由组仍可用本机成员，失败回退和辅助模型调用遵守同一限制。本机直接使用远程模型的方式保持不变。

主机根据 TLS 验证的设备公钥 ID 在所有入站会话间合计并发。每台设备固定 16 个并发，主机代码统一执行。名额全满时按到达顺序等待，最多再排 16 个，最长 60 秒。队满或等候超时返回 HTTP 429，流式响应结束或取消时释放名额。查询模型列表或读取额度不占用名额。取消会移出队列，撤销访问会清除该设备的排队请求。

账户页本机行汇总当前账号设备中今日访问本机的设备数、调用数、输入与输出 Token 数，以及当前入站调用数。每台远端设备的行按其隧道服务商 ID 汇总今日出站用量，进行中数量跟踪该桥接端口实际发出的模型请求直到响应关闭。设备用量行只显示调用数、Token 和进行中的请求。撤销仅影响该设备访问本机的方向，取消已有入站会话并拒绝同一设备身份的新会话，直到主机恢复访问。撤销记录按账号存放在主机上，重启后继续生效。由 [peer_access.go](../../internal/tunnel/peer_access.go) 管理。

## v1.5 P2P 直连扩展点

`AccountHub` 已保留 `{"type": "signal", "toDeviceId": ...}` 同账户信令转发通道，后续 v1.5 可在 `transport.go` / `manager.go` 的 `DialRelay` 之前优先尝试 STUN/UDP `quic-go` 直连打洞并在失败或超时时无缝回退到当前中继通道。

## 验证命令

```sh
go test -race -v ./internal/tunnel
```
