<div align="center">

<img src="./public/brand.png" alt="yShell Logo" width="96" height="96" />

# yShell

**轻量、安全、AI 驱动的桌面 SSH / SFTP 与可视化运维工作流工作台**

[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![Wails v2](https://img.shields.io/badge/Wails-v2-df0000?style=flat-square)](https://wails.io/)
[![Vue 3](https://img.shields.io/badge/Vue-3.5-4FC08D?style=flat-square&logo=vuedotjs&logoColor=white)](https://vuejs.org/)
[![License](https://img.shields.io/badge/License-MIT-34c769?style=flat-square)](./LICENSE)
[![Platform](https://img.shields.io/badge/Platform-macOS%20%7C%20Windows-222222?style=flat-square)]()

[简体中文](./README.md) | [English](./README.en.md)

</div>

---

## 为什么选择 yShell

**yShell** 是为个人开发者与运维工程师打造的原生桌面端服务器工作台。项目核心由 Electron 完整重构为 **Go + Wails v2 + Vue 3** 原生桌面架构：

- **极致轻量**：macOS Apple Silicon 安装包（`.dmg`）仅约 **5.1 MB**，启动迅速，常驻内存占用极低。
- **一体化工作台**：将多标签 SSH 终端（xterm.js）、SFTP 文件管理器（支持在线编辑与自动备份）、AI 运维助手与可视化 DAG 工作流编排无缝整合在同一个工作区中。
- **安全第一**：凭据全部使用 **AES-256-GCM + 系统钥匙串** 本地加密保存，内置高危删除命令拦截、SSH 主机指纹校验与执行权限分级审批。

---

## 核心功能与界面预览

> 以下所有截图均使用虚构演示主机与 RFC 5737 示例 IP（`192.0.2.x` / `198.51.100.x` / `203.0.113.x`）渲染生成。

### 1. SSH 主机资产管理与多会话支持

- 支持**密码**与 **私钥（含口令）** 认证，支持分组树筛选、关键词实时检索（名称 / IP / 分组）及一键复制连接地址。
- 连接过程提供按钮、状态列与顶部进度条同步 Loading 反馈；同一台主机可开启多个独立终端标签页。
- **主机指纹优先协商 `ssh-ed25519`**：兼容常规 OpenSSH / `ssh2` 指纹顺序，首次连接弹窗确认，指纹变化时自动安全拦截。
- 支持一键导出标准化 JSON 服务器配置，方便迁移与备份。

![SSH 主机管理](./docs/screenshots/01-hosts.png)

---

### 2. 三栏协同工作台（SFTP + 终端 + AI 运维助手）

进入会话后，左、中、右三栏宽度支持自由拖拽调节与一键折叠，所有面板比例持久化保存：

- **左侧 SFTP 文件管理**：
  - 左侧停靠栏支持 **190px ~ 600px 自由拖拽调宽** 并记忆宽度；文件树支持深层目录与长文件名**横向自由滚动**完整展示，不再强截断。
  - 树形浏览远程目录、多文件上传下载、进度追踪、新建目录/文件、重命名与高效递归删除。
  - 支持原生拖放本地文件上传，同名冲突自动询问覆盖或跳过；支持远程 ZIP / TAR 归档安全解压（内置路径穿越与符号链接校验）。
- **中间 xterm.js 终端**：
  - 基于 `@xterm/xterm` 与自适应大小调整（`FitAddon`）、终端内关键词搜索（`SearchAddon`），并可与右侧 AI 助手联动（选中终端输出一键发给 AI 分析）。
- **右侧 AI 运维助手**：
  - 支持「**对话命令**」与「**任务规划**」双模式，感知当前远程工作目录与选中文件。
  - 提供「**请求批准**」与「**完全访问**」两种执行权限模式，每条建议命令均可选择 **填入终端** 或 **确认执行**，执行完毕后自动输出诊断结论。

![三栏协同工作台](./docs/screenshots/02-workbench.png)

---

### 3. 远程文本在线编辑与自动备份回滚

点击左侧 SFTP 文件树中的任意配置文件或脚本即可直接在工作台上方打开内置编辑器，无需在终端里反复切 `vim` / `nano`：

- **多标签编辑与上下分屏**：支持同时打开多个远程文件标签页（显示未保存修改圆点提醒与关闭防误触确认），编辑器与下方终端之间支持**拖拽调整上下分屏比例**，双击分隔条或点击「全屏」可一键切换纯终端视图。
- **行号、快捷键与编码保护**：提供实时行号显示、支持 `Cmd/Ctrl + S` 快捷保存；内置二进制文件拦截、UTF-8 编码检查与混合换行符保护（最高支持 1 MB 文本文件），保存时**原样保留文件的 BOM、CRLF/LF 换行格式以及原有 Linux 权限与属主**。
- **并发防覆盖与自动备份回滚**：保存前先基于 SHA-256 内容哈希校验远程文件是否已被他人修改，确认无冲突后通过临时文件原子替换写入，并自动在同目录生成时间戳备份（`*.workbench-backup-*`）；随时点击右上角「**备份与恢复**」即可查看历史备份并一键回滚。

![远程文本在线编辑与分屏终端](./docs/screenshots/06-editor.png)

---

### 4. 可视化运维工作流编排（DAG 引擎）

内置基于 **Vue Flow** 与 Go 并行 DAG 引擎的可视化工作流系统，支持将复杂的部署、巡检与告警流程画成有向无环图，并支持 **AI 一句话自动生成整张工作流**：

| 分类 | 内置节点类型（14 种） | 说明 |
| --- | --- | --- |
| **流程控制** | `开始`、`结束`、`条件分支 (if_else)`、`意图识别 (classifier)` | 定义文件/文本输入变量、多条件与正则路由、LLM 语义路由分支 |
| **SSH / SFTP** | `上传文件`、`移动文件`、`解压归档`、`查看日志 (tail)`、`自定义命令` | 强制绑定目标服务器会话执行，支持捕获错误输出后走异常处理分支 |
| **AI 能力** | `AI 分析 (llm)`、`文本模板 (template)` | 引用上游变量 `{{#nodeId.field#}}` 拼装上下文并调用大模型分析汇总 |
| **运维常用** | `人工审批 (approval)`、`延时等待 (delay)`、`HTTP 请求 (http)` | 危险操作前暂停等待确认、服务重启后等待就绪、Webhook 告警推送 |

- 画布内置**一键自动排版**、右键/连线快捷插点、后台最小化运行以及历史回放联动。

![可视化工作流编排](./docs/screenshots/03-workflow.png)

---

### 5. 运行历史追踪与回放

- 自动记录每次**工作流执行**、**AI 助手操作**与**快捷任务**，保留多维分类（工作流 / AI 操作 / 快捷任务）、执行状态、时间分段（今天 / 昨天 / 近 7 天 / 更早）与关键词检索。
- 右侧详细面板完整呈现**逐步执行耗时条、节点输出、错误堆栈**，并支持一键**「在画布中查看」**回到工作流视图核对执行路径。

![运行历史追踪](./docs/screenshots/04-history.png)

---

### 6. OpenAI 兼容多模型管理

- 内置 **DeepSeek**、**OpenAI**、**Google Gemini** 等常用服务模板，同时兼容任何遵循 OpenAI `/models` 与 `/chat/completions` 规范的第三方中转或本地模型（如 Ollama / vLLM，本地模型支持空 API Key）。
- 支持维护多套模型方案并在顶部状态栏及助手输入框随时一键切换。

![模型与凭据配置](./docs/screenshots/05-model-settings.png)

---

## 安全与隐私设计

yShell 默认在**完全本地环境**下运行，无任何后台遥测或配置上报：

1. **高强度本地凭据加密**（[backend/crypto.go](./backend/crypto.go)）：
   - 服务器 SSH 密码、私钥口令与模型 API Key 均采用 **AES-256-GCM**（`v1:` 密文格式）加密存储在本地，随机 32 字节主密钥在 macOS 上优先存入 **系统钥匙串**（`com.yoyong.ssh.masterkey`）。
   - 向前端传输的公开状态自动剥离密文，仅暴露 `hasSecret` / `hasKey` 标记。
2. **高危命令与相对通配符拦截**（[backend/assistant.go](./backend/assistant.go) / [backend/workflow.go](./backend/workflow.go)）：
   - 自动识别 `rm` / `rmdir` / `shred` / `find -delete` / `docker ... rm|rmi|prune` / `git clean` 等危险操作，即便处于「完全访问」模式也会强制弹出确认审批。
   - 严厉拦截相对路径删除通配符（如 `rm -rf ./*`、`cd /tmp && rm -rf *.log`），要求必须显式指定非根目录的绝对路径。
3. **SSH 主机指纹校验**（[backend/ssh.go](./backend/ssh.go)）：
   - 优先按 `ssh-ed25519 → ecdsa → rsa-sha2-512 → rsa-sha2-256` 顺序协商主机密钥；首次连接需确认指纹，后续指纹变更将阻止连接并警告提示。
4. **SFTP 压缩包解压防护**（[backend/types.go](./backend/types.go)）：
   - 解压远程归档前校验条目类型，阻止 `../` 路径穿越及恶意符号链接释放。

---

## 技术栈与项目结构

- **原生宿主与后端**：Go `1.26+`、Wails `v2`、`golang.org/x/crypto/ssh`、`github.com/pkg/sftp`
- **桌面前端**：Vue `3.5`、Vite `6`、`@xterm/xterm`、`@vue-flow/core`、`lucide-vue-next`

```text
.
├── main.go                       # Wails v2 应用入口与窗口/Mac 菜单栏配置
├── wails.json                    # Wails 构建配置
├── backend/
│   ├── app.go                    # 暴露给前端的 Wails 绑定 API 与生命周期管理
│   ├── ssh.go                    # SSH 会话管理、交互终端、Ed25519 优先指纹校验
│   ├── sftp.go                   # SFTP 文件传输、原子写入备份、远程压缩包解压
│   ├── workflow.go               # DAG 工作流拓扑校验、AI 生成与并行执行引擎
│   ├── assistant.go              # AI 命令安全规则校验、审批流控制
│   ├── model.go                  # OpenAI 兼容模型列表拉取、连接测试与对话调用
│   ├── runner.go                 # 快捷步骤编排与预检执行器
│   ├── store.go                  # workspace.json 持久化、macOS 旧目录自动迁移
│   ├── crypto.go                 # AES-256-GCM + macOS Keychain 主密钥加密盒
│   └── backend_test.go           # Go 后端单元测试
├── src/
│   ├── App.vue                   # 主界面框架（主机管理 / 三栏工作台 / 弹窗体系）
│   ├── bridge/wailsBridge.js     # Wails 运行时与 window.workbench 适配桥接层
│   ├── components/HistoryView.vue# 运行历史多维筛选与 Trace 详情面板
│   ├── history/historyHelpers.js # 运行历史分类、状态归一化与耗时统计辅助函数
│   └── workflow/                 # Vue Flow 可视化画布、节点检查器、自动排版与状态管理
├── scripts/
│   └── package-wails-macos.cjs   # macOS arm64/universal 编译、临时签名与 DMG 打包脚本
├── build/                        # 应用图标（appicon.png）与 Info.plist 模板
└── tests/                        # 前端模块与工作流引擎单元测试
```

---

## 本地开发与构建

### 环境要求

- **Go** `1.26+`
- **Node.js** `20+`
- **Wails CLI** `v2`：
  ```bash
  go install github.com/wailsapp/wails/v2/cmd/wails@latest
  wails doctor
  ```

### 启动开发模式

```bash
# 1. 安装前端依赖
npm install

# 2. 启动 Wails 实时热更新桌面开发窗口
npm run wails:dev
```

### 运行测试

```bash
# 运行 Go 后端全部单元测试
go test -v ./backend/...

# 运行前端与工作流核心测试
node --test \
  tests/server-config.test.cjs \
  tests/sftp-refresh.test.cjs \
  tests/history-view.test.cjs \
  tests/panel-layout.test.cjs \
  tests/chat-scroll.test.cjs \
  tests/remote-delete.test.cjs \
  tests/workflow-engine.test.cjs
```

### 打包 macOS 安装包（`.dmg`）

```bash
# 构建 arm64 原生应用并打包输出到 release/ 目录
npm run package:wails:mac
```

> 注：默认脚本使用本机 `ad-hoc` 临时签名以便个人本地测试；如需公开发发给其他 macOS 用户安装使用，建议搭配 Apple Developer 证书签名并完成公证（Notarization）。

---

## 本地数据存储位置

应用的所有状态（已加密的服务器列表、工作流模板、运行历史与模型配置）均保存在本机应用数据目录下：

- **macOS**：`~/Library/Application Support/yoyong-ssh/workspace.json`
- **Windows**：`%APPDATA%\yoyong-ssh\workspace.json`
- **Linux**：`$XDG_CONFIG_HOME/yoyong-ssh/workspace.json`（或 `~/.config/yoyong-ssh/workspace.json`）

---

## 开源协议

本项目基于 [MIT License](./LICENSE) 开源。
