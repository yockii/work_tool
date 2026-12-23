---
name: scan
description: 扫描（仅 Windows）：控制扫描仪从平板或进纸器扫描，可选彩色/灰度/黑白、分辨率、幅面、双面，保存为 PDF 或 PNG/JPG，可压白去灰底与背面透字。
---

# 扫描（scan）

可执行文件 `work_tool.exe` 与 `work-tool-mcp.exe` 位于**本 skills 目录的上一级**。

## 命令行

```text
<工具目录>/work_tool.exe scan-list
<工具目录>/work_tool.exe scan -o 合同.pdf --source feeder --duplex
<工具目录>/work_tool.exe scan -o 证件.jpg --source flatbed --dpi 300 --enhance
```

- `--source flatbed|feeder`：平板扫一页（默认）；进纸器扫完所有纸
- `--duplex`：双面，仅进纸器；`--color color|gray|bw`；`--dpi`（缺省 300）；`--paper A4|A3|A5|B5|Letter|max`
- `--enhance`：压白；`--scanner`：扫描仪名称的一部分，缺省第一台
- 输出按扩展名：`.pdf` 合成一个；`.png`/`.jpg` 每页一张（`名称_01.png`…）。同名文件不覆盖，另取名字

## MCP

| Tool | 用途 |
|---|---|
| `scanner_list` | 列出扫描仪与能力 |
| `scan_document` | 扫描并保存（output 必填；scanner、source、duplex、color、dpi、paper、enhance） |

## 使用约定

1. **会启动真实设备**：只在用户明确要求扫描时调用；先请用户把纸放好，并确认用平板还是进纸器
2. 不确定用哪台时先列出扫描仪让用户选
3. 需要多次放纸、调整顺序或删页时，请用户在图形界面的「扫描」里操作
