// Package clipimg 从系统剪贴板取图片，交给按文件路径处理图片的工具。
//
// 剪贴板里的图片有两种来源：
//   - 复制的文件（资源管理器里选中图片按 Ctrl+C）：直接用原路径；
//   - 图片本身（网页右键「复制图片」、截图工具、PrintScreen、Office）：
//     mygo 统一转成 PNG，这里存成临时文件再交出路径。
//
// 网页上的「复制图片地址」只有网址，不含图片，这里不去下载。
package clipimg

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

// ErrEmpty 表示剪贴板里既没有复制的文件，也没有图片。
var ErrEmpty = errors.New("剪贴板里没有图片（网页图片请用右键「复制图片」，不是「复制图片地址」）")

// keepFor 是临时粘贴图片的保留时长：导出前图片列表仍引用这些文件，
// 所以只清理足够旧的。
const keepFor = 7 * 24 * time.Hour

// Paste 读取剪贴板，返回可交给工具的图片文件路径。
// 必须在主线程调用（mygo 的剪贴板读取在主线程进行）。
func Paste() ([]string, error) {
	files, _ := mygo.Clipboard.ReadFiles()
	if len(files) > 0 {
		return Resolve(files, nil, Dir(), time.Now())
	}
	return Resolve(nil, mygo.Clipboard.ReadImage(), Dir(), time.Now())
}

// Dir 是粘贴图片的临时目录。
func Dir() string {
	return filepath.Join(os.TempDir(), "work_tool", "paste")
}

// Resolve 是 Paste 的纯逻辑部分：有复制的文件就原样返回；否则把 PNG
// 数据存成 dir 下的新文件（顺带清理过期的旧粘贴图片）。
func Resolve(files []string, png []byte, dir string, now time.Time) ([]string, error) {
	if len(files) > 0 {
		return files, nil
	}
	if len(png) == 0 {
		return nil, ErrEmpty
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	cleanup(dir, now)
	base := "剪贴板图片-" + now.Format("20060102-150405")
	path := filepath.Join(dir, base+".png")
	for i := 2; fileExists(path); i++ { // 同一秒内多次粘贴
		path = filepath.Join(dir, fmt.Sprintf("%s-%d.png", base, i))
	}
	if err := os.WriteFile(path, png, 0o644); err != nil {
		return nil, err
	}
	return []string{path}, nil
}

// cleanup 删除 dir 里超过保留时长的粘贴图片。
func cleanup(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "剪贴板图片-") {
			continue
		}
		if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > keepFor {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
