---
name: screenshot
description: 截图（仅 Windows）：截取屏幕区域或某个窗口存为 PNG/JPG；长截图自动滚动目标窗口并拼成一张长图。屏幕内容敏感，仅在用户明确要求时使用。
---

# 截图（screenshot）

可执行文件 `work_tool.exe` 与 `work-tool-mcp.exe` 位于**本 skills 目录的上一级**。

## 命令行

```text
<工具目录>/work_tool.exe screenshot -o 屏幕.png
<工具目录>/work_tool.exe screenshot -o 窗口.png --window "记事本"
<工具目录>/work_tool.exe screenshot -o 一块.png --region 100,100,800,600 --delay 500
<工具目录>/work_tool.exe screenshot-scroll -o 长图.png --region 0,0,1200,900
```

- 坐标都是**物理像素**的虚拟桌面坐标，主屏左上角为原点；`--region x,y,w,h`
- `--window 标题片段`：截标题包含这段文字的窗口，**取的是窗口自己的画面，被别的窗口挡住也截得到、不用把它提到前台**；窗口最小化了、或画面取不到（Chrome 这类 GPU 合成的窗口偶尔截出全黑）就自动退回屏幕上看得到的部分，标准错误输出一行说明。`--monitor N`：第 N 台显示器（0 起，主屏为 0）；都不给截主屏
- `--delay 毫秒`：等一会儿再截（给用户时间把窗口摆好）；`--format png|jpg`，不给 `-o` 时存为 `screenshot-时间.png`
- `screenshot-scroll`：先截区域的第一屏，再把鼠标挪到区域中央、发滚轮，逐帧拼成长图；`--step` 每步几格（约 120 像素一格，缺省 3）、`--max-height` 成图上限（缺省 30000）
- 输出一行：文件路径（长截图再跟 尺寸 与 帧数，制表符分开）

## MCP

| Tool | 用途 |
|---|---|
| `screenshot_monitors` | 列显示器边界、主屏、缩放与可见窗口标题，用来定 region / window |
| `screenshot` | 截一块存文件（output 必填；region、window、monitor、delay_ms；`return_image` 才附带 base64，大图很占上下文）。给 window 时取窗口自己的画面，被挡住也截得到；note 说明最后用的是窗口画面还是屏幕上可见的部分 |
| `screenshot_scroll` | 长截图（output、region 必填；step、max_height） |

## 使用约定

1. **屏幕内容可能敏感**：只在用户明确要求截图、并说清截哪里时调用；不要为了"看一眼屏幕"随意调用
2. 区域坐标先用 `screenshot_monitors` 查，不要猜；多显示器或高分屏尤其如此
3. 要截某个窗口又不想打断用户（窗口在别的窗口后面）：用 `window` 参数按标题截，不用把它切到前台；目标窗口别最小化
4. **长截图会真的滚动那个窗口**并挪动鼠标：调用前告诉用户期间别动鼠标键盘；目标窗口要先放到前台，否则会报「没有响应滚轮」
5. 吸顶表头、固定表脚会被自动识别并只保留一次；滚不动的区域（没滚动条）只会得到一屏
6. 要圈重点、加文字、保存历史：请用户在图形界面的「截图」面板里操作（快捷键缺省 `Ctrl+Alt+P`）
