---
name: invoiceprint
description: 发票打印：PDF 电子发票与发票照片/扫描件可混合，按每张 A4 放 1/2/4 张拼版，直接发送到打印机或导出拼版 PDF。可列出本机打印机。
---

# 发票打印（invoiceprint）

把发票拼到 A4 纸上打印，省纸、好裁切：

- 输入：**PDF 电子发票**（多页 PDF 的每页都算一张）与**图片发票**（照片、扫描件、截图），可混合、按给定顺序排版
- 版式：每张纸 1 / 2 / 4 张（默认 2：一张 A4 上下两张数电发票）；纸张方向默认自动（跟随发票形状，发票不会被横竖转向）；每格留白与裁切框线
- PDF 发票保持矢量，打印清晰；拍照的发票可做矫正（拉正、裁掉桌面背景）与背景压白

## 接入方式（二选一，可并存）

可执行文件 `work_tool.exe` 与 `work-tool-mcp.exe` 位于**本 skills 目录的上一级**。

### 方式一：CLI 直调（零注册）

```text
<工具目录>/work_tool.exe invoice-printers
<工具目录>/work_tool.exe invoice-print 发票1.pdf 发票2.jpg -o 拼版.pdf [--per-page 2] [--orient auto]
<工具目录>/work_tool.exe invoice-print 发票1.pdf 发票2.pdf [--printer 打印机名] [--copies 1]
```

- 给了 `-o` 就只导出拼版 PDF；不给则直接打印（`--printer` 缺省为系统默认打印机）
- `--per-page 1|2|4`、`--orient auto|portrait|landscape`、`--margin 毫米`、`--no-border`
- `--rectify` / `--enhance`：对图片发票做拍照矫正 / 背景压白（PDF 不受影响）

### 方式二：MCP（注册后自动发现工具）

```text
claude mcp add work-tool -- <工具目录>/work-tool-mcp.exe
```

| Tool | 用途 |
|---|---|
| `invoice_printers` | 列出本机打印机（名称、是否默认、脱机/缺纸等问题） |
| `invoice_compose` | 拼版导出 PDF（files/per_page/orient/margin_mm/no_border/rectify/enhance/output） |
| `invoice_print` | 拼版并直接打印（参数同上，另有 printer、copies） |

## 典型工作流

1. 先 `invoice_compose` 导出拼版 PDF 给用户确认版式（或直接说明将打印几张纸）
2. 需要打印时用 `invoice_printers` 确认打印机正常，再 `invoice_print`
3. **打印会实际出纸**：除非用户明确要求打印，否则只导出 PDF

## 更新与能力同步

- 应用**自带自更新**（签名校验，走 GitHub Releases）；更新后重启应用即生效
- **本 skills 目录由应用在启动时自动同步**：应用更新后，SKILL.md 会刷新为新版内容，
  新增的 MCP tools 与 CLI 子命令也会随之出现
- 因此**不要长期缓存本文件的副本**：每次任务开始时重新读取本目录
- 自查当前版本与可用子命令：`<工具目录>/work_tool.exe version` 与 `--help`
