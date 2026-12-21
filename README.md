# <img src="assets/icon.png" width="28" align="top">&nbsp; work_tool（办公小工具箱）

基于 [MyGo](https://github.com/egoist/mygo) 原生 UI（纯 Go，无 WebView、无 cgo）
的办公小工具集合。主窗口是启动器，点击工具卡片弹出独立工具窗口；
工具窗口带自绘标题栏（工具名 + 置顶 / 最小化 / 关闭，空白处可拖动窗口）。

## 下载

到 [Releases](../../releases) 页下载对应平台的制品（推送 `v*` 标签时由
GitHub Actions 用 `mygo build` 签名构建并发布）：

- Windows x64：`work-tool-setup-*-amd64.exe` 安装包（推荐，装在
  `%LOCALAPPDATA%\Programs` 并支持应用内自动更新），或同版本的
  `work-tool-*-windows-amd64.tar.gz` 便携版
- Linux / macOS：对应平台的 `.tar.gz`（macOS 为 `.app` 包 / DMG）

## 一个工具，三种入口

每个工具自动拥有三种入口，共用同一份 core 管线：

| 入口 | 面向 | 说明 |
|---|---|---|
| GUI | 人 | 主窗口启动器 → 独立工具窗口；关闭可缩到任务栏托盘 |
| **MCP** | AI Agent | `work-tool-mcp.exe`（控制台子系统，stdio），Agent 宿主以子进程拉起，自动发现 tools |
| **CLI** | 人 / 脚本 / Agent | 子命令直调，可脚本化批量处理 |

### 任务栏托盘与设置

- **托盘**：常驻图标，右键菜单可快速打开主窗口/各工具/检查更新/设置/退出；
  左键点击恢复主窗口
- **关闭缩托盘**：默认开启——关闭主窗口只是隐藏，应用常驻托盘；
  托盘菜单「退出」才是真正退出
- **设置窗口**（托盘菜单或主界面入口）：自动更新检测间隔
  （默认 72 小时，可选 24h/72h/7 天或关闭）、关闭缩托盘开关、
  立即检查更新、当前版本号
- 更新检查状态已持久化：重启应用尊重上次检查时间，不会频繁打扰

### MCP 接入

Claude Code 一条命令：

```bash
claude mcp add work-tool -- "<安装目录>/work-tool-mcp.exe"
```

其它 MCP 宿主的通用配置：

```json
{ "mcpServers": { "work-tool": { "command": "<安装目录>/work-tool-mcp.exe" } } }
```

### Agent Skills

应用**每次启动**会把全部工具的 SKILL.md 物化到安装目录的 `skills/` 下：

```
<安装目录>/skills/
├── README.md            ← 自动维护：版本、工具清单、更新说明
└── img2pdf/SKILL.md
```

对 Agent 说「我装了个工具在 xxx，帮我接入」时，Agent 扫描该目录即可
发现 SKILL.md 并自行完成接入（agent 会自己决定装到它的哪个技能目录）。
应用自带自更新，更新后本目录内容会自动刷新。

### CLI

```bash
work_tool.exe convert 图片1.jpg 图片2.png -o 输出.pdf
# 顺序即页序；--no-rectify 关拍照矫正；--no-enhance 关增强；--append 追加到已有 PDF
# GUI 子系统下交互输出不可见，重定向（> 日志.txt）或以退出码/产物判断即可
```

## 开发

```bash
go run .        # 图形界面
go test ./...   # 全部测试
```

## 构建

```bash
go tool mygo build -platform windows/amd64   # 产物在 dist/windows-amd64/
```

`mygo build` 自动嵌入图标、版本信息与 DPI 清单（配置见 mygo.json），
Windows 上使用 GUI 子系统（双击不弹黑控制台），并按 mygo.json 的
`updates` 生成签名更新包（需要密钥，见下）。

## 自动更新与发布

- 密钥：`go tool mygo keygen`。公钥已写入 mygo.json；私钥在本机
  `%APPDATA%\mygo\update-keys\`，并配置到 GitHub 仓库 Secrets 的
  `MYGO_UPDATER_PRIVATE_KEY`，绝不能提交进仓库
- 应用内更新：启动时静默检查，主界面可手动「检查更新 / 安装并重启」，
  优先下载增量包
- 发布：更新 CHANGELOG.md（补 `## x.y.z` 小节）→ `git tag -a vx.y.z -m ...`
  → `git push origin vx.y.z` → CI 签名构建并上传草稿 Release，
  全平台成功后自动发布

## 图标

源文件 [assets/icon.svg](assets/icon.svg)，重新生成 PNG：

```bash
go run ./cmd/genicon
```

## 新增工具（三件套规范）

每个工具自动拥有 GUI / MCP / Skill / CLI 四个出口，共用同一份 core 管线：

1. 在 `internal/tools/<tool-id>/` 下新建包；
2. **core**：纯逻辑（禁止 import ui/mygo），供其余入口共用；
3. **GUI**：实现 `registry.Page`（`View` + `SetWindow`），状态自行持有；
4. **skill.md**：SKILL.md 文档（frontmatter + 接入方式 + 工作流），
   `//go:embed` 后放进 `registry.Tool.SkillMD`；
5. **MCP**：`RegisterMCP(s *mcp.Server)` 注册 tools（调 core），
   并在 main.go 的 `runMCP` 里调用；
6. **CLI**（可选）：实现 `registry.CLICommand` 并放进 `Tool.CLI`；
7. 在包 `init` 中 `registry.Register(...)`，并在 main.go 的 import 里
   以 `_` 引入该包。

入口卡片、安装目录的 skills 物化、子命令分发都会自动带上它。
注意：构建期中途修改共享状态会读到脏数据，状态变更一律经
`page.later` 入队到下一帧（img2pdf 的 `later` 注释里有详细说明）。
