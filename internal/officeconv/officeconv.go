// Package officeconv 把 Word / Excel / PPT（含 WPS、OpenDocument 格式）转成 PDF：
// 借用本机已装的 Microsoft Office、WPS 或 LibreOffice，在后台无窗口地打开、导出、
// 关闭，转完即释放内存。工具箱本身不带任何办公软件。
//
// 转换结果按「文件路径 + 大小 + 修改时间」缓存，同一个文件没改过就不再重复转换。
package officeconv

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Kind 是文档类别（决定用哪个组件打开）。
type Kind int

const (
	KindNone   Kind = iota
	KindWriter      // 文字：Word / WPS 文字
	KindSheet       // 表格：Excel / WPS 表格
	KindSlides      // 演示：PowerPoint / WPS 演示
)

var exts = map[string]Kind{
	".doc": KindWriter, ".docx": KindWriter, ".docm": KindWriter, ".dot": KindWriter, ".dotx": KindWriter,
	".rtf": KindWriter, ".wps": KindWriter, ".wpt": KindWriter, ".odt": KindWriter,
	".xls": KindSheet, ".xlsx": KindSheet, ".xlsm": KindSheet, ".xlsb": KindSheet, ".et": KindSheet,
	".ett": KindSheet, ".ods": KindSheet, ".csv": KindSheet,
	".ppt": KindSlides, ".pptx": KindSlides, ".pps": KindSlides, ".ppsx": KindSlides, ".dps": KindSlides,
	".odp": KindSlides,
}

// KindOf 按扩展名判断文档类别；不是办公文档返回 KindNone。
func KindOf(path string) Kind { return exts[strings.ToLower(filepath.Ext(path))] }

// Supported 判断文件是否是能转换的办公文档。
func Supported(path string) bool { return KindOf(path) != KindNone }

// Exts 返回支持的扩展名（升序，带点）。
func Exts() []string {
	out := make([]string, 0, len(exts))
	for e := range exts {
		out = append(out, e)
	}
	slices.Sort(out)
	return out
}

// engine 是一个可用的办公软件。
type engine struct {
	name    string
	convert func(ctx context.Context, kind Kind, src, dst string) error
	// docx 把文字文档另存为 .docx；nil=不支持
	docx func(ctx context.Context, src, dst string) error
	// sheets 把表格的每张可见工作表各导出为 PDF（写到 dir）；nil=不支持
	sheets func(ctx context.Context, src, dir string) ([]Sheet, error)
}

// Sheet 是表格里的一张工作表。
type Sheet struct {
	Name string `json:"name"`
	PDF  string `json:"pdf"` // 导出的 PDF；空=这张表没有内容
}

// ErrNoEngine 表示本机没有能转换办公文档的软件。
var ErrNoEngine = errors.New("本机没有找到 Microsoft Office、WPS 或 LibreOffice，无法打印 Word/Excel/PPT；请先用办公软件另存为 PDF")

// Timeout 是单个文件转换的最长时间：超时多半是办公软件弹了对话框（密码、修复提示），
// 此时结束本次启动的办公软件进程。
var Timeout = 3 * time.Minute

// Engines 返回本机可用的办公软件名（按使用优先级）。
func Engines() []string {
	var names []string
	for _, e := range engines() {
		names = append(names, e.name)
	}
	return names
}

// engines 列出可用的办公软件：Windows 上依次为 Microsoft Office、WPS、LibreOffice。
func engines() []engine {
	es := comEngines()
	if bin := sofficePath(); bin != "" {
		es = append(es, engine{name: "LibreOffice", convert: func(ctx context.Context, _ Kind, src, dst string) error {
			return libreConvert(ctx, bin, src, dst)
		}, docx: func(ctx context.Context, src, dst string) error {
			return libreConvert(ctx, bin, src, dst)
		}})
	}
	return es
}

// ToDocx 把旧格式的文字文档（.doc、.wps、.rtf、.odt 等）转成 .docx，返回缓存里的文件。
func ToDocx(ctx context.Context, src string) (string, error) {
	if KindOf(src) != KindWriter {
		return "", fmt.Errorf("不是文字文档：%s", filepath.Base(src))
	}
	abs, key, dir, err := cacheKey(src)
	if err != nil {
		return "", err
	}
	out := filepath.Join(dir, key+".docx")
	if fi, err := os.Stat(out); err == nil && fi.Size() > 0 {
		return out, nil
	}
	convMu.Lock()
	defer convMu.Unlock()
	var errs []string
	for _, e := range engines() {
		if e.docx == nil {
			continue
		}
		tmp := filepath.Join(dir, key+".tmp.docx")
		os.Remove(tmp)
		cctx, cancel := context.WithTimeout(ctx, Timeout)
		err := e.docx(cctx, abs, tmp)
		cancel()
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err == nil {
			if fi, serr := os.Stat(tmp); serr == nil && fi.Size() > 0 {
				return out, os.Rename(tmp, out)
			}
			err = errors.New("没有生成文件")
		}
		os.Remove(tmp)
		errs = append(errs, e.name+"："+err.Error())
	}
	if len(errs) == 0 {
		return "", ErrNoEngine
	}
	return "", fmt.Errorf("转换 %s 失败：%s", filepath.Base(src), strings.Join(errs, "；"))
}

// ErrNoSheets 表示可用的办公软件不支持按工作表导出（如只有 LibreOffice）。
var ErrNoSheets = errors.New("本机的办公软件不支持按工作表导出")

// SheetsToPDF 把表格文件的每张可见工作表各转成一个 PDF（顺序与文件一致，结果有缓存）。
// 没有支持的办公软件时返回 ErrNoSheets，此时可改用 ToPDF 导出整本。
func SheetsToPDF(ctx context.Context, src string) ([]Sheet, string, error) {
	if KindOf(src) != KindSheet {
		return nil, "", fmt.Errorf("不是表格文件：%s", filepath.Base(src))
	}
	abs, key, base, err := cacheKey(src)
	if err != nil {
		return nil, "", err
	}
	dir := filepath.Join(base, key+"-sheets")
	manifest := filepath.Join(dir, "sheets.json")
	if data, err := os.ReadFile(manifest); err == nil {
		var sheets []Sheet
		if json.Unmarshal(data, &sheets) == nil {
			now := time.Now()
			os.Chtimes(dir, now, now)
			return sheets, "缓存", nil
		}
	}

	convMu.Lock()
	defer convMu.Unlock()
	var errs []string
	for _, e := range engines() {
		if e.sheets == nil {
			continue
		}
		os.RemoveAll(dir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, "", err
		}
		cctx, cancel := context.WithTimeout(ctx, Timeout)
		sheets, err := e.sheets(cctx, abs, dir)
		timedOut := cctx.Err() == context.DeadlineExceeded
		cancel()
		if err == nil {
			data, _ := json.Marshal(sheets)
			if err := os.WriteFile(manifest, data, 0o644); err != nil {
				return nil, "", err
			}
			return sheets, e.name, nil
		}
		os.RemoveAll(dir)
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		if timedOut {
			err = errors.New("超时（文件可能有密码，或软件弹出了提示）")
		}
		errs = append(errs, e.name+"："+err.Error())
	}
	if len(errs) == 0 {
		return nil, "", ErrNoSheets
	}
	return nil, "", fmt.Errorf("转换 %s 失败：%s", filepath.Base(src), strings.Join(errs, "；"))
}

// cacheKey 返回源文件的绝对路径、缓存键（路径+大小+修改时间）与缓存目录。
func cacheKey(src string) (abs, key, dir string, err error) {
	if abs, err = filepath.Abs(src); err != nil {
		return
	}
	st, err := os.Stat(abs)
	if err != nil {
		return
	}
	if dir, err = cacheDir(); err != nil {
		return
	}
	sum := sha1.Sum([]byte(fmt.Sprintf("%s|%d|%d", strings.ToLower(abs), st.Size(), st.ModTime().UnixNano())))
	return abs, hex.EncodeToString(sum[:12]), dir, nil
}

// 办公软件的自动化接口不适合并发，同一时间只转一个文件。
var convMu sync.Mutex

// ToPDF 把办公文档转成 PDF，返回 PDF 路径（在缓存目录里，调用方不要删除）与所用软件名。
func ToPDF(ctx context.Context, src string) (pdf, engineName string, err error) {
	kind := KindOf(src)
	if kind == KindNone {
		return "", "", fmt.Errorf("不支持的文件类型：%s", filepath.Ext(src))
	}
	abs, key, dir, err := cacheKey(src)
	if err != nil {
		return "", "", err
	}
	out := filepath.Join(dir, key+".pdf")
	if fi, err := os.Stat(out); err == nil && fi.Size() > 0 {
		now := time.Now()
		os.Chtimes(out, now, now) // 刷新时间，免得被当作旧缓存清掉
		return out, "缓存", nil
	}

	convMu.Lock()
	defer convMu.Unlock()
	es := engines()
	if len(es) == 0 {
		return "", "", ErrNoEngine
	}
	var errs []string
	for _, e := range es {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		tmp := out + ".tmp.pdf"
		os.Remove(tmp)
		cctx, cancel := context.WithTimeout(ctx, Timeout)
		err := e.convert(cctx, kind, abs, tmp)
		timedOut := cctx.Err() == context.DeadlineExceeded
		cancel()
		if err == nil {
			if fi, serr := os.Stat(tmp); serr == nil && fi.Size() > 0 {
				if err := os.Rename(tmp, out); err != nil {
					return "", "", err
				}
				return out, e.name, nil
			}
			err = errors.New("没有生成 PDF")
		}
		os.Remove(tmp)
		if timedOut {
			err = errors.New("超时（文件可能有密码，或软件弹出了提示）")
		}
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		errs = append(errs, e.name+"："+err.Error())
	}
	return "", "", fmt.Errorf("转换 %s 失败：%s", filepath.Base(src), strings.Join(errs, "；"))
}

var cleanOnce sync.Once

// cacheDir 是转换结果的缓存目录；首次使用时清掉 7 天没用过的旧文件。
func cacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "work_tool", "office-pdf")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	cleanOnce.Do(func() {
		go func() {
			ents, _ := os.ReadDir(dir)
			for _, e := range ents {
				if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > 7*24*time.Hour {
					os.RemoveAll(filepath.Join(dir, e.Name()))
				}
			}
		}()
	})
	return dir, nil
}

// sofficePath 找 LibreOffice 的可执行文件；没有返回空串。
func sofficePath() string {
	for _, name := range []string{"soffice", "libreoffice"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	var cands []string
	switch runtime.GOOS {
	case "windows":
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
			if d := os.Getenv(env); d != "" {
				cands = append(cands, filepath.Join(d, "LibreOffice", "program", "soffice.exe"))
			}
		}
	case "darwin":
		cands = append(cands, "/Applications/LibreOffice.app/Contents/MacOS/soffice")
	}
	for _, c := range cands {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

// libreConvert 用 LibreOffice 无界面转换。用独立的配置目录，避免与用户正开着的
// LibreOffice 抢同一个实例（那样会转换失败或卡住）。
// libreConvert 用 LibreOffice 转换，目标格式由 dst 的扩展名决定。
func libreConvert(ctx context.Context, bin, src, dst string) error {
	format := strings.TrimPrefix(filepath.Ext(dst), ".")
	outDir, err := os.MkdirTemp("", "work-tool-lo-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(outDir)
	profile := filepath.ToSlash(filepath.Join(os.TempDir(), "work-tool-lo-profile"))
	if !strings.HasPrefix(profile, "/") {
		profile = "/" + profile // Windows：file:///C:/...
	}
	cmd := exec.CommandContext(ctx, bin, "-env:UserInstallation=file://"+profile,
		"--headless", "--norestore", "--nologo", "--nodefault", "--convert-to", format, "--outdir", outDir, src)
	// 转换用不到打印机。不关掉的话它会去连默认打印机，网络打印机较慢时
	// 会弹出「正在等待打印机连接…」
	cmd.Env = append(os.Environ(), "SAL_DISABLE_PRINTERLIST=1", "SAL_DISABLE_DEFAULTPRINTER=1")
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	res := filepath.Join(outDir, strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))+"."+format)
	if _, serr := os.Stat(res); serr != nil {
		msg := strings.TrimSpace(string(out))
		if err != nil && msg == "" {
			msg = err.Error()
		}
		if msg == "" {
			msg = "没有生成文件"
		}
		return errors.New(msg)
	}
	data, err := os.ReadFile(res)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o644)
}
