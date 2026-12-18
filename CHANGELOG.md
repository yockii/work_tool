# Changelog

## 0.1.2

### 新增
- **MCP 服务端**：`work-tool-mcp.exe`（控制台子系统，stdio），把工具能力开放给 AI Agent；
  现有 tools：img2pdf_inspect（检查图片与检测四角）、img2pdf_convert（转换导出，
  支持 rectify/enhance/on_exists/corners 参数）
- **Agent Skills**：启动时自动把全部工具的 SKILL.md 物化到安装目录 `skills/` 下
  （含自动维护的 README.md），Agent 扫描安装目录即可发现并接入
- **CLI 子命令**：`work_tool.exe convert 图片... -o 输出.pdf`（与 GUI/MCP 同一
  管线，支持 --no-rectify/--no-enhance/--append），可脚本化批量转换
- 架构规范化：每工具 core（纯逻辑）/gui（界面）/mcp/skill 四件套，
  core 禁止依赖 UI，GUI 与 MCP/CLI 共用同一份管线

### 修复
- 更新通道支持 gh-proxy 镜像兜底（直连 GitHub 失败时自动切换，internal/ghfetch）

## 0.1.1

### 新增
- 图片转 PDF 支持「拍照矫正」：自动检测纸张四角，透视拉正、裁掉桌面等背景，
  导出的 PDF 只含文档本体
- 「扫描增强」：背景压白，拍照发灰/灯光偏黄的文档恢复白底黑字观感
- 大图查看窗口：点击缩略图打开，与导出结果同一管线
- 手动锚定四角：自动检测不准时，在原图上拖拽空心圆手柄精确定位
  （滚轮缩放、拖图平移，检测失败也能手动框选矫正）
- 「拍照矫正 / 扫描增强」独立开关（默认开启），检测失败的单张自动回退原图

## 0.1.0

### 新增
- 首个版本：主窗口为启动器，工具卡片弹出独立窗口（自绘标题栏：置顶 / 最小化 / 关闭，空白处可拖动）
- 图片转 PDF：拖入图片，卡片网格拖拽排序，按序合并导出为一个 PDF
- 应用内自动更新：启动时静默检查，主界面可手动检查 / 安装（优先增量包）/ 进度显示 / 一键重启
- 应用图标（exe 资源 + 任务栏）、Windows 版本信息与 PerMonitorV2 DPI 清单
- Windows 为 GUI 子系统，双击运行不弹黑控制台
