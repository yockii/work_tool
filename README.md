# <img src="assets/icon.png" width="28" align="top">&nbsp; work_tool（办公小工具箱）

基于 [MyGo](https://github.com/egoist/mygo) 原生 UI（纯 Go，无 WebView、无 cgo）
的办公小工具集合。主窗口是启动器，点击工具卡片弹出独立工具窗口；
工具窗口带自绘标题栏（工具名 + 置顶 / 最小化 / 关闭，空白处可拖动窗口）。

## 下载

到 [Releases](../../releases) 页下载对应平台的制品：

- Windows x64：`work-tool-setup-*-amd64.exe` 安装包（推荐，支持应用内自动更新），
  或同版本的 `work-tool-*-windows-amd64.tar.gz` 便携版
- Linux / macOS：对应平台的 `.tar.gz`（macOS 为 `.app` 包 / DMG）

安装后首次启动会自动在安装目录生成 `skills/` 文件夹（供 AI Agent 接入，见下文）；
macOS 上放在 `~/Library/Application Support/work_tool`，不改动应用包。

## 一个工具，三种入口

每个工具自动拥有三种入口，共用同一份核心管线：

| 入口 | 面向 | 说明 |
|---|---|---|
| GUI | 人 | 主窗口启动器 / 桌面悬浮球 → 独立工具窗口；关闭可缩到任务栏托盘 |
| **MCP** | AI Agent | `work-tool-mcp.exe`（stdio），Agent 宿主以子进程拉起，自动发现 tools |
| **CLI** | 人 / 脚本 / Agent | 子命令直调，可脚本化批量处理 |

### 工具

| 工具 | 功能 |
|---|---|
| 图片转 PDF | 图片合并导出为 PDF（拖入、选择或 Ctrl+V 粘贴）；默认原图直出，拍照件的歪斜文档可在单图编辑里开启矫正（自动/手动四角）；「全部压白」去灰底与背面透字 |
| 二维码 | 文本生成二维码并实时预览（颜色/渐变/圆点/定位角/中心 Logo）；从图片读取二维码内容（拖入、粘贴，含数电发票字段解析） |
| 发票打印 | PDF 电子发票与发票照片/扫描件混合，一张 A4 拼 1/2/4 张（方向自动跟随发票），直接打印或导出拼版 PDF；图片发票可矫正、压白 |
| 批量打印 | PDF、图片、Word、Excel、PPT 混在一起一次打完；每个文件可设页码范围与多条打印方案（如 3 份 A3 彩色 + 2 份 A4 彩色 + 3 份 A4 黑白），可选单双面与打印机，Excel 可按方案勾选工作表。Word/Excel/PPT 借用本机的 Office、WPS 或 LibreOffice 在后台转换，工具箱不自带办公软件 |
| 公文排版 | Word 文档拖进来，自动识别标题、主送、各级标题、落款、附件并可手动改正，一键套用公文格式（GB/T 9704：字体字号、行距、页边距、页码）；内置汇报材料、普通公文、红头文件三种模板，可改参数另存为自己的模板；检查编号跳号跳级。只改格式不改文字，另存为新文件 |
| 扫描（仅 Windows） | 从扫描仪的平板或进纸器扫描（彩色/灰度/黑白、分辨率、幅面、双面），可反复追加、拖动排序、旋转、删除并提示空白页；存成 PNG/JPG 或合成一个 PDF，可压白；没保存就关掉，下次打开会恢复 |
| 截图（仅 Windows） | 按 `Ctrl+Alt+P`（可改）拖拽框选或单击选窗口，自动复制并留在面板里；按 `Tab` 从所有打开的窗口里挑一个，被别的窗口挡住的也能截到；长截图自动滚动目标窗口逐帧拼接（吸顶表头只留一次，网页下拉后还在跳的会等它停稳，画面跳变会暂停问你）；面板里可圈矩形、椭圆、箭头，加文字、打马赛克，标注随时能改、关掉就是原图，历史可回看；可发到图片转 PDF |
| C 盘清理（仅 Windows） | 扫描系统盘，看清空间被谁占了；临时文件、浏览器缓存、回收站、旧安装包逐项列出，由用户勾选并确认后才清理；微信、桌面、系统更新等给出占用与操作步骤 |

### 桌面悬浮球

- 单击弹出工具面板，按住可拖到屏幕任意位置（位置会记住）
- 把文件拖到球上，面板自动弹出，继续拖到某个工具上松手即打开并带入文件
- 强调色呼吸灯，可在设置中关闭；也可整个隐藏悬浮球

### 外观

设置 → 外观：明暗（跟随系统/浅色/深色）、窗口材质（不透明/云母/亚克力，
需 Windows 11 22H2 及以上）与透明度、强调色（预设/跟随系统/自定义），即时生效。

### 任务栏托盘与设置

- **托盘**：常驻图标，右键菜单可快速打开主窗口/各工具/检查更新/设置/退出；
  左键点击恢复主窗口
- **关闭缩托盘**：默认开启——关闭主窗口只是隐藏，应用常驻托盘；
  托盘菜单「退出」才是真正退出
- **设置窗口**（托盘菜单）：自动更新检测间隔（默认 72 小时，可选 24h/72h/7 天
  或关闭）、关闭缩托盘开关、立即检查更新、当前版本号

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

应用启动时会把全部工具的 SKILL.md 物化到安装目录的 `skills/` 下：

```
<安装目录>/skills/
├── README.md            ← 自动维护：版本、工具清单、更新说明
└── img2pdf/SKILL.md
└── qrcode/SKILL.md
```

对 Agent 说「我装了个工具在 xxx，帮我接入」时，Agent 扫描该目录即可
发现 SKILL.md 并自行完成接入。应用自带自更新，更新后本目录内容会自动刷新。

### CLI

下面以 `work_tool.exe` 代称程序；实际文件名 Windows 安装版是 `办公小工具箱.exe`，Linux 是 `work-tool`
（安装目录 `skills/` 里的说明会自动写成实际的名字）。

```bash
work_tool.exe convert 图片1.jpg 图片2.png -o 输出.pdf
# 顺序即页序；默认原图直出，--rectify 矫正拍照件、--enhance 背景压白；--append 追加到已有 PDF
work_tool.exe qrcode-gen 内容 -o qrcode.png
work_tool.exe qrcode-read 图片.png
```

## 自动更新

应用启动时自动检查更新（默认每 72 小时一次，可在设置中调整），发现新版本后
主界面出现「安装并重启」按钮，优先下载增量包。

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
Windows 上使用 GUI 子系统（双击不弹黑控制台），并生成签名更新包。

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
   并在 `internal/mcpsrv` 里调用；
6. **CLI**（可选）：实现 `registry.CLICommand` 并放进 `Tool.CLI`；
7. 在包 `init` 中 `registry.Register(...)`，并在 main.go 的 import 里
   以 `_` 引入该包。

入口卡片、安装目录的 skills 物化、子命令分发都会自动带上它。
注意：构建期中途修改共享状态会读到脏数据，状态变更一律经
`page.later` 入队到下一帧（img2pdf 的 `later` 注释里有详细说明）。

## 发布（维护者）

更新 CHANGELOG.md（补 `## x.y.z` 小节）→ `git tag -a vx.y.z` →
`git push origin vx.y.z` → CI 自动构建并发布。
