---
name: qrcode
description: 二维码生成与读取：文本生成二维码 PNG；从图片读取二维码内容。支持解析数电发票二维码（自动识别发票号码/金额/开票日期等字段）。
---

# 二维码（qrcode）

文本与二维码互转：**生成**（文本 → QR PNG）与**读取**（图片 → 文本）。
读取支持解析**数电发票二维码**（自动识别发票号码/金额/开票日期等字段）。

## 接入方式（二选一，可并存）

可执行文件 `work_tool.exe` 与 `work-tool-mcp.exe` 位于**本 skills 目录的上一级**。

### 方式一：CLI 直调（零注册）

```text
<工具目录>/work_tool.exe qrcode-gen 内容 -o qrcode.png [--size 512] [--level M]
<工具目录>/work_tool.exe qrcode-read 图片.png
```

- `qrcode-gen`：`--size` 输出边长像素（64–4096，默认 512）；`--level` 容错 L/M/Q/H（默认 M）
- `qrcode-read`：输出二维码原始内容；若为数电发票码，另打印发票号码/金额/日期

### 方式二：MCP（注册后自动发现工具）

```text
claude mcp add work-tool -- <工具目录>/work-tool-mcp.exe
```

注册后可用 MCP tools：

| Tool | 用途 |
|---|---|
| `qrcode_generate` | 文本生成二维码 PNG 文件（text/size/level/output，可加 fg/bg 颜色、dots 圆点、gradient 渐变（类型/方向/终点色）、eye 定位角配色、logo 中心图） |
| `qrcode_read` | 从图片文件读取二维码内容（含发票字段解析） |

样式参数说明：`fg`/`bg` 为 `#RRGGBB`；`dots: true` 数据区变圆点；
`gradient: true` 前景渐变：`fg2` 终点色（缺省为 fg 加深），`gradient_type` 为 `linear`（默认）或 `radial`，`gradient_dir` 为 `diagonal`（默认）/`horizontal`/`vertical`/`anti-diagonal`。`eye` 给定位角单独配色，`round_eye: true` 定位角画成圆形。`logo` 传图片路径时自动用 H 级容错。
美化样式仍保证可扫；带 Logo 时建议不要遮盖过大面积。

## 典型工作流

1. **生成**：把文本/网址/连接串变成二维码图片，交付或打印
2. **读取**：从图片恢复二维码内容（截图、照片均可，模糊时先放大再读）
3. **发票码解析**：读出发票二维码后，内容为逗号分隔字段：
   `版本,票种,发票代码(数电票为空),发票号码,金额,开票日期,校验码,校验字符`
   — 工具已按此格式解析出号码/金额/日期

## 更新与能力同步

- 应用**自带自更新**（签名校验，走 GitHub Releases）；更新后重启应用即生效
- **本 skills 目录由应用在启动时自动同步**：应用更新后，SKILL.md 会刷新为新版内容，
  新增的 MCP tools 与 CLI 子命令也会随之出现
- 因此**不要长期缓存本文件的副本**：每次任务开始时重新读取本目录
- 自查当前版本与可用子命令：`<工具目录>/work_tool.exe version` 与 `--help`
