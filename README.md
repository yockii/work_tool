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

## 开发

```bash
go run .
```

开发构建没有更新信息，应用内「检查更新」入口自动隐藏。

## 构建

```bash
go tool mygo build -platform windows/amd64   # 产物在 out/windows-amd64/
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

## 已有工具

- **图片转 PDF**：拖入（或选择）图片，调整顺序，合并导出为一个 PDF。
  每张图片独占一页，页面尺寸随图片；支持 jpg / png / webp / tiff / avif。

## 新增工具

1. 在 `internal/tools/<tool-id>/` 下新建包；
2. 实现 `registry.Page`：`View(c *ui.Context)` 构建界面（状态自行持有）、
   `SetWindow(w)` 接收窗口引用（后台任务刷新界面用）；
3. 在包 `init` 中调用 `registry.Register(registry.Tool{Meta: ..., NewPage: ...})`；
4. 在 `main.go` 的 import 中以 `_` 引入该包。

入口卡片会自动出现在主界面，点击即弹出该工具的独立窗口；
同一工具重复点击只聚焦已打开的窗口。
