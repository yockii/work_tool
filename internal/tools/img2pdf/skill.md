---
name: img2pdf
description: 把图片按顺序合并导出为一个 PDF；默认原图直出，拍照矫正（自动纸张检测、透视拉正）与背景压白为按需选项，可手动锚定四角。
---

# 图片转 PDF（img2pdf）

把多张图片按指定顺序合并导出为一个 PDF：每张图片独占一页，页面尺寸随图片。
**默认原图直出（不检测、不矫正、不增强）**；拍照矫正与背景压白是按需选项——
只对显式要求的图片生效，扫描件等本身端正的图不会被误矫正。

## 接入方式（二选一，可并存）

可执行文件 `work_tool.exe` 位于**本 skills 目录的上一级**。

### 方式一：CLI 直调（零注册）

Agent 直接以子进程调用即可，无需任何注册：

```text
<工具目录>/work_tool.exe convert 图片1.jpg 图片2.png -o 输出.pdf
<工具目录>/work_tool.exe convert 手机拍的.jpg -o 输出.pdf --rectify --enhance
```

- `-o 输出.pdf`：输出路径，缺 `.pdf` 后缀会自动补上
- `--rectify`：拍照矫正（自动检测纸张并透视拉正、裁背景）——只对歪斜的拍照件用
- `--enhance`：背景压白增强
- `--append`：追加到已存在的 PDF 末尾（保留原内容）

### 方式二：MCP（注册后自动发现工具）

Claude Code 一条命令注册：

```text
claude mcp add work-tool -- <工具目录>/work-tool-mcp.exe
```

通用 mcpServers 配置（其它宿主）：

```json
{ "mcpServers": { "work-tool": { "command": "<工具目录>/work-tool-mcp.exe" } } }
```

注册后可用 MCP tools：

| Tool | 用途 |
|---|---|
| `img2pdf_inspect` | 检查每张图片：尺寸、自动检测的纸张四角、成败——先探后转 |
| `img2pdf_convert` | 转换导出：paths（有序）、output、rectify/enhance（默认 false）、on_exists（fail/overwrite/append）、corners（按路径手动指定四角，指定即对该图启用矫正） |

## 典型工作流

1. **普通图片/扫描件合并**：直接 `convert 图片... -o out.pdf`（默认原图直出，顺序即参数顺序）。
2. **手机拍的文档照片**：先 `img2pdf_inspect` 看 `quad` 检测结果——
   四角合理再加 `rectify=true`（+`enhance=true` 压白）导出；
   检测失败或四角不准时，让用户提供纸的四个角（原图像素坐标），
   通过 convert 的 `corners` 参数传入。
3. **往已有 PDF 里加页**：convert 时 `on_exists: "append"`（保留原内容接在末尾）；
   默认 `on_exists: "fail"` 防误覆盖，确认替换才用 `"overwrite"`。
4. **多批追加**：对同一输出路径重复 append，即分批合成。

## 决策指引

- **默认不开 rectify**：扫描件、截图、本身端正的图开矫正只会帮倒忙
  （2026-12-21 修复：白底白纸场景自动检测可能误判并被矫正变形）
- 拍照件（有桌面/背景、明显歪斜）：inspect 确认四角后再开 rectify + enhance
- 覆盖别人的 PDF 是破坏性操作：对 agent 默认 fail，除非用户明确要求覆盖

## 更新与能力同步

- 应用**自带自更新**（签名校验，走 GitHub Releases）；更新后重启应用即生效
- **本 skills 目录由应用在启动时自动同步**：应用更新后，SKILL.md 会刷新为新版内容，
  新增的 MCP tools 与 CLI 子命令也会随之出现
- 因此**不要长期缓存本文件的副本**：每次任务开始时重新读取本目录
- 自查当前版本与可用子命令：`<工具目录>/work_tool.exe version` 与 `--help`
