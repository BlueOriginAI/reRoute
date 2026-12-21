# Go 版构建与发布

## 唯一产品与版本

`BlueOriginAI/reRoute` 是 Go 版 reRoute 的开源客户端仓库及安装包发布仓库（Apache-2.0）；云端托管服务（计费、控制面、中继与官网）独立维护与部署。桌面名称为 `reRoute`，macOS 包为 `reRoute.app`，包内和终端可执行文件为 `reroute`，Windows 可执行文件为 `reroute.exe`。Pro 仅表示 Remocode 账户的托管远程穿透订阅能力，不再提供独立 Pro 安装包、分支、版本后缀或发布仓库。旧 Rust/Tauri tag 和 Release 保留作历史记录，不参与 Go 版下载。

正式标签仅接受 `vX.Y.Z`。`build/release.mjs` 是版本校验、产物清单和校验和的来源；开发构建只显示 `dev-<commit>[-dirty]`，不从旧 `-pro` 标签派生版本。稳定标签必须位于 `origin/main`，同一提交只允许一个正式标签。首个 Go 候选版本采用 `3.0.0`；本地构建和草稿上传不自动创建正式标签。

## 构建入口

- `make build` / `make app`：本机桌面程序 / macOS 应用包，用于本地构建，不执行安装或发布。
- `make release-windows VERSION=3.0.0`、`make release-linux VERSION=3.0.0`：对应桌面产物。
- `make release-macos VERSION=3.0.0`：在干净的本地 Mac 检出中生成并验证 arm64 和 amd64 两份桌面 DMG。两种架构共用本机 macOS SDK。
- `make release-checksums` / `make release-verify`：生成 / 检查完整产物和 `SHA256SUMS.txt`，拒绝缺项、额外文件、空文件及哈希不符。

macOS 上的 `make release` 等同于 `make release-macos`。其他宿主构建当前平台的桌面包。Windows 使用系统 WebView2，Linux 原生构建依赖 GTK3 和 WebKitGTK 4.1，macOS 使用原生 macOS SDK。

## 产物合同

每个完整 Release 包含 6 个桌面程序包和 1 个校验文件：

| 类型 | 文件 |
| --- | --- |
| macOS 桌面 | `reroute-darwin-arm64.dmg`、`reroute-darwin-amd64.dmg`，内含 `reRoute.app/Contents/MacOS/reroute` |
| Linux 桌面 | `reroute-linux-amd64`、`reroute-linux-arm64` |
| Windows 桌面 | `reroute-windows-amd64.exe`、`reroute-windows-arm64.exe` |
| 校验 | `SHA256SUMS.txt`，逐项 SHA-256 |

macOS 公共包必须签名、公证和装订公证票据。`build/package-macos.sh` 缺凭据时失败，不以临时签名冒充正式产物，并拒绝在 GitHub Actions 中运行。本机未指定身份时，仅在恰好一个有效 Developer ID Application 身份时自动选择；存在多个身份时必须设置 `MACOS_SIGN_IDENTITY`。本机通过 `APPLE_NOTARY_PROFILE` 指定公证钥匙串配置。

Developer ID 私钥和公证凭据保留在本机，不导出、不上传 GitHub Secrets。Release workflow 只构建 Linux/Windows 桌面。旧 Tauri updater 私钥不参与 Go 发布。应用的 Clerk 会话仍保存在私有文件中，与开发者签名凭据分开。

## macOS 桌面发布

macOS 桌面版在本机完成构建、签名、公证和验包，GitHub Releases 用于分发。此路径以本地测试和产物核验为发布依据。

1. 确认版本号尚未占用，从干净的 `origin/main` 提交执行 `make release-macos VERSION=X.Y.Z`，并记录在该提交运行的相关本地测试。打包命令会验证两份 DMG 及应用的签名、公证票据、Gatekeeper、版本、架构和应用内嵌的构建提交。
2. 获准上传后，在公开仓库 `BlueOriginAI/reRoute` 创建 `vX.Y.Z` 草稿，说明适用平台和构建提交。公开标签指向公开仓库自身的提交。只上传 `dist/reroute-darwin-arm64.dmg` 和 `dist/reroute-darwin-amd64.dmg`，比对 GitHub 资产的 SHA-256 与本地文件。
3. 两份 DMG 校验通过后发布。如果它是版本号最高的稳定发布，将其设为 Latest。发布后核对下载链接和下载文件。GitHub Actions 的运行结果不影响此流程。

## 完整跨平台发布

完整跨平台发布沿用 7 文件合同和手动触发的 `.github/workflows/release.yml`。先运行工作流的 `publish=false` 阶段核对并补齐资产，验收后以 `publish=true` 发布。完整发布仍须验证同一源码提交的 CI、完整清单和下载内容哈希。

macOS 桌面版直接从 GitHub 发布页下载。官网安装器和自动更新仍使用完整跨平台产物与校验合同，分发仓库为 `BlueOriginAI/reRoute`。开源后源码、CI 与 Release 位于同一仓库 `BlueOriginAI/reRoute`，工作流直接使用默认 `github.token` 校验测试并发布资产。产品官网、支付服务和云端中继独立部署，不在此流程隐式发布。

## 验证

`node --test build/release.test.mjs` 覆盖稳定版本、旧 Pro tag 隔离、完整资产与哈希、危险版本字符串及草稿工作流合同；`make -n` 检查各平台构建命令。跨平台编译仅证明可编译，不能代替签名、公证、安装和原生运行。

macOS 桌面下载使用 `.dmg` 磁盘映像，内含已公证的 `reRoute.app` 与指向 `/Applications` 的快捷方式。磁盘映像自身也签名、公证并装订票据；ZIP 只用于应用的中间公证提交，不作为最终安装包上传。安装脚本只读挂载 DMG、复制应用并卸载；自动更新的预备路径采用相同格式。
