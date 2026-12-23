---
name: docformat
description: 公文排版：把 Word 文档排成规范的公文格式（GB/T 9704：字体字号、行距、页边距、各级标题、落款、附件、页码），可套红头与版记；内置汇报材料、普通公文、红头文件三种模板，也支持用户自定义模板。只改格式、不改文字，另存为新文件。
---

# 公文排版（docformat）

可执行文件 `work_tool.exe` 与 `work-tool-mcp.exe` 位于**本 skills 目录的上一级**。

## 命令行

```text
<工具目录>/work_tool.exe format-doc 通知.docx --check
<工具目录>/work_tool.exe format-doc 通知.docx --template 普通公文 [-o 输出文件夹]
<工具目录>/work_tool.exe format-doc 通知.docx --template 红头文件 --org 某某公司文件 --number 某发〔2026〕1号 --cc 各监事 --issuer 综合管理部 --issue-date 2026年1月5日
```

- `--template`：`汇报材料`（默认）、`普通公文`、`红头文件`，或用户在界面里另存的模板名
- `--check`：只列出每段被识别成什么、编号有无问题，不生成文件
- `--seal` / `--no-seal`：落款是否按加盖印章排；`--signer` 签发人（仅上行文）；`--serial` 份号、`--secret` 密级、`--urgent` 紧急程度
- 结果为「原名_排版.docx」，不覆盖原文件；`.doc`、`.wps` 等旧格式借用本机的 Office、WPS 或 LibreOffice 转换

## MCP

| Tool | 用途 |
|---|---|
| `format_document` | 排版（path、template、check、roles、output_dir、seal、org、number、signer、cc、issuer、issue_date） |

## 典型工作流

1. 先 `check: true`，看段落识别与编号提醒；识别不对的用 `roles` 指定，如 `{"3": "正文", "5": "一级标题"}`
2. 编号不连续、跳级等属于内容问题，**告诉用户、不要自行改文字**
3. 套红需要发文机关与发文字号，**向用户询问，不要编造**
4. 生成后提醒用户打开核对；返回 `missing_fonts` 时，说明要安装这些字体才能正确显示
