# <img src="assets/icon.png" width="28" align="top">&nbsp; work_tool（办公小工具箱）

基于 [MyGo](https://github.com/egoist/mygo) 原生 UI（纯 Go，无 WebView、无 cgo）
的办公小工具集合。主窗口是启动器，点击工具卡片弹出独立工具窗口；
工具窗口带自绘标题栏（工具名 + 置顶 / 最小化 / 关闭，空白处可拖动窗口）。

## 下载

到 [Releases](../../releases) 页下载对应平台的制品（Windows / Linux / macOS，
推送 `v*` 标签时由 GitHub Actions 自动构建发布）：

- Windows x64：`work_tool-v*-windows-amd64.exe`，直接双击运行
- Linux / macOS：`chmod +x` 后运行

## 开发

```bash
go run .
```

## 构建

```bash
go build -trimpath -ldflags="-s -w -H=windowsgui" -o work_tool.exe .
```

（`-H=windowsgui` 是 Windows 专属：GUI 子系统，双击运行不弹黑控制台；
Linux/macOS 构建时去掉该参数。根目录的 `resource_windows_amd64.syso`
携带应用图标 / 版本信息 / DPI 清单，`go build` 会自动链接。）

## 图标

源文件 [assets/icon.svg](assets/icon.svg)，重新生成 ICO/PNG：

```bash
go run ./cmd/genicon
```

Windows 资源对象（.syso）由 goversioninfo 从 `assets/versioninfo.json`
生成：`goversioninfo -o resource_windows_amd64.syso assets/versioninfo.json`。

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
