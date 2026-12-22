---
name: batchprint
description: 批量打印：PDF、图片、Word、Excel、PPT 混在一起一次打完；每个文件可设页码范围与多条打印方案（份数、纸张 A4/A3 等、彩色/黑白、单双面、打印机）。也可把 Word/Excel/PPT 转成 PDF。
---

# 批量打印（batchprint）

把一批文件按顺序发送到打印机：

- 文件：**PDF、图片、Word、Excel、PPT**（含 WPS 的 wps/et/dps 与 OpenDocument 格式），可混合
- 每个文件：页码范围（如 `1-3,5`）、纸张方向（自动/纵向/横向）、缩放（适合纸张/缩小过大页面/实际大小）
- 每个文件可有**多条打印方案**，例如同一份 Excel：3 份 A3 彩色 + 2 份 A4 彩色 + 3 份 A4 黑白
- Word/Excel/PPT 借用本机的 **Microsoft Office、WPS 或 LibreOffice** 在后台转成 PDF（不开窗口，转完即退出）；
  Excel 按各表自己的页面设置与打印区域。本机三者都没有时无法打印这些文件，需先另存为 PDF

## 接入方式（二选一，可并存）

可执行文件 `work_tool.exe` 与 `work-tool-mcp.exe` 位于**本 skills 目录的上一级**。

### 方式一：CLI 直调（零注册）

```text
<工具目录>/work_tool.exe invoice-printers
<工具目录>/work_tool.exe batch-print 报价.xlsx 合同.docx 附件.pdf --scheme 3:A3:彩色 --scheme 2:A4:黑白:长边 --dry-run
<工具目录>/work_tool.exe batch-print 报价.xlsx --pages 1-2 --scheme 1:A4:黑白 [--printer 打印机名]
<工具目录>/work_tool.exe office-to-pdf 报价.xlsx [-o 报价.pdf]
```

- `--scheme 份数:纸张:颜色[:单双面[:打印机]]` 可重复，作用于全部文件；缺省 1 份 A4 彩色单面
  - 纸张 A4/A3/A5/B5/Letter；颜色 `彩色`/`黑白`（或 color/mono）；单双面 `单面`/`长边`/`短边`
  - 只打 Excel 的某几张工作表：前面加 `表名1,表名2=`，如 `--scheme 报价,汇总=3:A3:彩色 --scheme 明细=3:A4:黑白`；
    不写就是全部可见的表。表名与各表的页码可用 `--dry-run` 查看（表名含逗号时请用 MCP）
- `--pages 1-3,5`、`--orient auto|portrait|landscape`、`--scale fit|shrink|actual`、`--printer 名称`
- Excel 的页码按整个文件编号，与工作表同时指定时取交集
- `--dry-run`：只转换并列出每个文件的页数、工作表、方案与预计用纸，不打印

### 方式二：MCP（注册后自动发现工具）

```text
claude mcp add work-tool -- <工具目录>/work-tool-mcp.exe
```

| Tool | 用途 |
|---|---|
| `invoice_printers` | 列出本机打印机（名称、是否默认、脱机/缺纸等问题） |
| `batch_print` | 批量打印（files 每项可带 pages、schemes，方案里用 worksheets 选 Excel 工作表；顶层 schemes/orient/scale/printer；dry_run 只检查） |
| `office_to_pdf` | Word/Excel/PPT 转 PDF（path、output） |

## 典型工作流

1. 先 `batch_print` 加 `dry_run: true`，把每个文件的页数、方案与预计用纸告诉用户确认
2. 用 `invoice_printers` 确认打印机正常（脱机、缺纸时先提醒）
3. 用户确认后再去掉 dry_run 实际打印
4. **打印会实际出纸**：除非用户明确要求打印，否则只做 dry_run 或 office_to_pdf

## 更新与能力同步

- 应用**自带自更新**（签名校验，走 GitHub Releases）；更新后重启应用即生效
- **本 skills 目录由应用在启动时自动同步**：应用更新后，SKILL.md 会刷新为新版内容，
  新增的 MCP tools 与 CLI 子命令也会随之出现
- 因此**不要长期缓存本文件的副本**：每次任务开始时重新读取本目录
- 自查当前版本与可用子命令：`<工具目录>/work_tool.exe version` 与 `--help`
