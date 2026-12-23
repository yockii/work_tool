//go:build windows

// office_windows.go 经 COM 自动化调用 Microsoft Office 与 WPS：在后台（不显示窗口）
// 打开文档、导出 PDF、关闭；只在应用里没有用户自己打开的文档时才退出它，
// 不会关掉用户正在编辑的 Word/WPS。宏一律禁用。
package officeconv

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// suite 是一套办公软件：各类文档对应的 COM 组件（按优先级）与该软件自己的进程名。
type suite struct {
	name  string
	progs map[Kind][]string
	exes  map[string]bool
}

// WPS 安装时常把 Word.Application 等也注册成自己（兼容 Office 的插件与脚本），
// 所以按 COM 组件实际指向的程序判断是哪个软件，而不是按组件名。
var suites = []suite{
	{"Microsoft Office",
		map[Kind][]string{KindWriter: {"Word.Application"}, KindSheet: {"Excel.Application"}, KindSlides: {"PowerPoint.Application"}},
		map[string]bool{"winword.exe": true, "excel.exe": true, "powerpnt.exe": true}},
	{"WPS",
		map[Kind][]string{KindWriter: {"KWps.Application", "Word.Application"}, KindSheet: {"KET.Application", "Excel.Application"},
			KindSlides: {"KWpp.Application", "PowerPoint.Application"}},
		map[string]bool{"wps.exe": true, "et.exe": true, "wpp.exe": true}},
}

// serverExe 返回 COM 组件实际启动的程序名（小写，如 winword.exe）；未注册返回空串。
func serverExe(progID string) string {
	k, err := registry.OpenKey(registry.CLASSES_ROOT, progID+`\CLSID`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	clsid, _, err := k.GetStringValue("")
	k.Close()
	if err != nil || clsid == "" {
		return ""
	}
	for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
		k, err := registry.OpenKey(registry.CLASSES_ROOT, `CLSID\`+clsid+`\LocalServer32`, registry.QUERY_VALUE|view)
		if err != nil {
			continue
		}
		cmd, _, err := k.GetStringValue("")
		k.Close()
		if err != nil || cmd == "" {
			continue
		}
		return exeOf(cmd)
	}
	return ""
}

// exeOf 从 LocalServer32 的命令行里取出程序文件名：`"C:\a b\wps.exe" /Automation` → wps.exe。
func exeOf(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if strings.HasPrefix(cmd, `"`) {
		if end := strings.Index(cmd[1:], `"`); end >= 0 {
			cmd = cmd[1 : end+1]
		}
	} else if i := strings.Index(strings.ToLower(cmd), ".exe"); i >= 0 {
		cmd = cmd[:i+4]
	}
	return strings.ToLower(filepath.Base(cmd))
}

func comEngines() []engine {
	var es []engine
	for _, s := range suites {
		type target struct{ prog, exe string }
		targets := map[Kind]target{}
		for kind, progs := range s.progs {
			for _, p := range progs {
				if exe := serverExe(p); s.exes[exe] {
					targets[kind] = target{p, exe}
					break
				}
			}
		}
		if len(targets) == 0 {
			continue
		}
		es = append(es, engine{name: s.name, convert: func(ctx context.Context, kind Kind, src, dst string) error {
			t, ok := targets[kind]
			if !ok {
				return errors.New("没有装对应的组件")
			}
			return comConvert(ctx, t.prog, t.exe, kind, src, exportWhole(kind, dst))
		}, docx: func(ctx context.Context, src, dst string) error {
			t, ok := targets[KindWriter]
			if !ok {
				return errors.New("没有装对应的组件")
			}
			return comConvert(ctx, t.prog, t.exe, KindWriter, src, func(_, doc *ole.IDispatch) error {
				// wdFormatXMLDocument=12；WPS 与旧版 Word 没有 SaveAs2
				if _, err := oleutil.CallMethod(doc, "SaveAs2", dst, 12); err == nil {
					return nil
				}
				if _, err := oleutil.CallMethod(doc, "SaveAs", dst, 12); err != nil {
					return fmt.Errorf("另存为 docx 失败：%v", oleMsg(err))
				}
				return nil
			})
		}, sheets: func(ctx context.Context, src, dir string) ([]Sheet, error) {
			t, ok := targets[KindSheet]
			if !ok {
				return nil, errors.New("没有装对应的组件")
			}
			var out []Sheet
			err := comConvert(ctx, t.prog, t.exe, KindSheet, src, exportSheets(dir, &out))
			return out, err
		}})
	}
	return es
}

// comConvert 在独立的 COM 线程上转换；超时或取消时结束本次新启动的办公软件进程，
// 让卡住的 COM 调用返回。
// export 在文档打开后执行（在 COM 线程上）。
func comConvert(ctx context.Context, prog, exe string, kind Kind, src string, export exportFunc) error {
	before := pidsOf(exe)
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); err != nil {
			if oe, ok := err.(*ole.OleError); !ok || oe.Code() != 1 { // S_FALSE：已初始化
				done <- err
				return
			}
		}
		defer ole.CoUninitialize()
		done <- convertOnThread(prog, kind, src, export)
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		killNew(exe, before)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
		}
		return ctx.Err()
	}
}

// 各类文档的自动化差异。
type automation struct {
	collection string                         // Documents / Workbooks / Presentations
	alerts     interface{}                    // DisplayAlerts 的「不提示」取值
	hideApp    bool                           // 能否设 Visible=false（PowerPoint 不允许）
	open       func(src string) []interface{} // Open 的参数
	export     [][]interface{}                // 导出方法与参数（依次尝试），dst 由 "\x00dst" 占位
	close      []interface{}                  // Close 的参数
}

const dstMark = "\x00dst"

// 一个不会是真密码的口令：文档有密码时让 Open 直接报错，而不是弹窗等人输入。
const noPassword = "\x01work-tool"

var automations = map[Kind]automation{
	KindWriter: {
		collection: "Documents", alerts: 0, hideApp: true,
		// Open(FileName, ConfirmConversions, ReadOnly, AddToRecentFiles, PasswordDocument)
		open: func(src string) []interface{} { return []interface{}{src, false, true, false, noPassword} },
		// ExportAsFixedFormat(OutputFileName, wdExportFormatPDF, OpenAfterExport, wdExportOptimizeForPrint)
		export: [][]interface{}{{"ExportAsFixedFormat", dstMark, 17, false, 0}, {"SaveAs", dstMark, 17}},
		close:  []interface{}{0}, // wdDoNotSaveChanges
	},
	KindSheet: {
		collection: "Workbooks", alerts: false, hideApp: true,
		// Open(Filename, UpdateLinks=不更新, ReadOnly, Format, Password)
		open: func(src string) []interface{} { return []interface{}{src, 0, true, 5, noPassword} },
		// ExportAsFixedFormat(xlTypePDF, Filename)：按各表自己的页面设置与打印区域
		export: [][]interface{}{{"ExportAsFixedFormat", 0, dstMark}},
		close:  []interface{}{false},
	},
	KindSlides: {
		collection: "Presentations", alerts: 1, hideApp: false, // ppAlertsNone
		// Open(FileName, ReadOnly=msoTrue, Untitled=msoFalse, WithWindow=msoFalse)
		open:   func(src string) []interface{} { return []interface{}{src, -1, 0, 0} },
		export: [][]interface{}{{"SaveAs", dstMark, 32}}, // ppSaveAsPDF
		close:  nil,
	},
}

func convertOnThread(prog string, kind Kind, src string, export exportFunc) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("办公软件出错：%v", r)
		}
	}()
	a := automations[kind]
	unk, err := oleutil.CreateObject(prog)
	if err != nil {
		return fmt.Errorf("启动失败：%v", oleMsg(err))
	}
	defer unk.Release()
	app, err := unk.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return fmt.Errorf("启动失败：%v", oleMsg(err))
	}
	defer app.Release()

	colV, err := oleutil.GetProperty(app, a.collection)
	if err != nil {
		return fmt.Errorf("打开失败：%v", oleMsg(err))
	}
	col := colV.ToIDispatch()
	defer col.Release()
	// 有的软件（WPS、PowerPoint）会连到用户已开着的那个实例：此时不改它的界面设置
	shared := true
	if n, err := oleutil.GetProperty(col, "Count"); err == nil && n.Val == 0 {
		shared = false
	}

	// 以下设置失败不影响转换（WPS 不一定都支持）
	oleutil.PutProperty(app, "AutomationSecurity", 3) // msoAutomationSecurityForceDisable：禁用宏
	if !shared {
		oleutil.PutProperty(app, "DisplayAlerts", a.alerts)
		if a.hideApp {
			oleutil.PutProperty(app, "Visible", false)
		}
		if kind == KindSheet {
			oleutil.PutProperty(app, "AskToUpdateLinks", false)
			oleutil.PutProperty(app, "EnableEvents", false)
		}
	}
	// 退出前确认只剩我们自己：用户可能正开着这个软件编辑别的文档
	defer func() {
		if n, err := oleutil.GetProperty(col, "Count"); err == nil && n.Val == 0 {
			oleutil.CallMethod(app, "Quit")
		}
	}()

	docV, err := oleutil.CallMethod(col, "Open", a.open(src)...)
	if err != nil {
		return fmt.Errorf("打开失败：%v", oleMsg(err))
	}
	doc := docV.ToIDispatch()
	if doc == nil {
		return errors.New("打开失败")
	}
	defer doc.Release()
	defer oleutil.CallMethod(doc, "Close", a.close...)

	return export(app, doc)
}

// exportFunc 从已打开的文档导出；app 是办公软件本身，doc 是打开的文档。
type exportFunc func(app, doc *ole.IDispatch) error

// exportWhole 把整个文档导出为一个 PDF。
func exportWhole(kind Kind, dst string) exportFunc {
	return func(_, doc *ole.IDispatch) error {
		var lastErr error
		for _, call := range automations[kind].export {
			args := make([]interface{}, len(call)-1)
			for i, v := range call[1:] {
				if v == dstMark {
					v = dst
				}
				args[i] = v
			}
			if _, err := oleutil.CallMethod(doc, call[0].(string), args...); err != nil {
				lastErr = err
				continue
			}
			return nil
		}
		return fmt.Errorf("导出 PDF 失败：%v", oleMsg(lastErr))
	}
}

// exportSheets 把每张可见的工作表各导出为一个 PDF（写到 dir），结果追加到 out；
// 没有内容的表 PDF 为空。隐藏的表不列出（与直接打印整本一致）。
func exportSheets(dir string, out *[]Sheet) exportFunc {
	return func(app, doc *ole.IDispatch) error {
		sheetsV, err := oleutil.GetProperty(doc, "Sheets")
		if err != nil {
			return fmt.Errorf("读取工作表失败：%v", oleMsg(err))
		}
		sheets := sheetsV.ToIDispatch()
		defer sheets.Release()
		cntV, err := oleutil.GetProperty(sheets, "Count")
		if err != nil {
			return fmt.Errorf("读取工作表失败：%v", oleMsg(err))
		}
		n := int(int32(cntV.Val))
		for i := 1; i <= n; i++ {
			sh, err := exportSheet(app, sheets, i, filepath.Join(dir, fmt.Sprintf("sheet-%03d.pdf", i)))
			if err != nil {
				return err // 宁可整体失败（可改为导出整本），也不悄悄少一张表
			}
			if sh != nil {
				*out = append(*out, *sh)
			}
		}
		return nil
	}
}

// exportSheet 导出第 i 张工作表；隐藏的返回 nil。
func exportSheet(app, sheets *ole.IDispatch, i int, dst string) (*Sheet, error) {
	itemV, err := oleutil.GetProperty(sheets, "Item", i)
	if err != nil {
		return nil, fmt.Errorf("读取第 %d 张工作表失败：%v", i, oleMsg(err))
	}
	ws := itemV.ToIDispatch()
	defer ws.Release()
	// xlSheetVisible=-1、xlSheetHidden=0、xlSheetVeryHidden=2；只看低 16 位，兼容返回布尔的实现
	if v, err := oleutil.GetProperty(ws, "Visible"); err == nil && (int16(v.Val) == 0 || int16(v.Val) == 2) {
		return nil, nil
	}
	sh := &Sheet{}
	if v, err := oleutil.GetProperty(ws, "Name"); err == nil {
		sh.Name = v.ToString()
	}
	if sheetEmpty(app, ws) {
		return sh, nil
	}
	// xlTypePDF；按该表自己的页面设置与打印区域
	if _, err := oleutil.CallMethod(ws, "ExportAsFixedFormat", 0, dst); err != nil {
		return sh, fmt.Errorf("导出工作表「%s」失败：%v", sh.Name, oleMsg(err))
	}
	if fi, err := os.Stat(dst); err != nil || fi.Size() == 0 {
		return nil, fmt.Errorf("导出工作表「%s」失败：没有生成 PDF", sh.Name)
	}
	sh.PDF = dst
	return sh, nil
}

// sheetEmpty 判断工作表没有单元格内容也没有图形（导出会报错或得到空白页）；
// 图表工作表没有单元格区域，视为非空。
func sheetEmpty(app, ws *ole.IDispatch) bool {
	rngV, err := oleutil.GetProperty(ws, "UsedRange")
	if err != nil {
		return false
	}
	rng := rngV.ToIDispatch()
	if rng == nil {
		return false
	}
	defer rng.Release()
	fnV, err := oleutil.GetProperty(app, "WorksheetFunction")
	if err != nil {
		return false
	}
	fn := fnV.ToIDispatch()
	defer fn.Release()
	cnt, err := oleutil.CallMethod(fn, "CountA", rng)
	if err != nil {
		return false
	}
	if f, ok := cnt.Value().(float64); !ok || f > 0 {
		return false
	}
	shpV, err := oleutil.GetProperty(ws, "Shapes")
	if err != nil {
		return true
	}
	shp := shpV.ToIDispatch()
	defer shp.Release()
	c, err := oleutil.GetProperty(shp, "Count")
	return err != nil || c.Val == 0
}

// oleMsg 取出办公软件给的错误说明（OleError 的 Description），没有时用原错误。
func oleMsg(err error) string {
	if err == nil {
		return ""
	}
	if oe, ok := err.(*ole.OleError); ok {
		if sub := oe.SubError(); sub != nil {
			if d := strings.TrimSpace(sub.Error()); d != "" {
				return d
			}
		}
	}
	return err.Error()
}

// pidsOf 列出指定进程名（不分大小写）的进程号。
func pidsOf(exe string) map[uint32]bool {
	pids := map[uint32]bool{}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return pids
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), exe) {
			pids[e.ProcessID] = true
		}
	}
	return pids
}

// killNew 结束转换期间新出现的同名进程（即本次启动、卡住的那个）。
func killNew(exe string, before map[uint32]bool) {
	for pid := range pidsOf(exe) {
		if before[pid] {
			continue
		}
		if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid); err == nil {
			windows.TerminateProcess(h, 1)
			windows.CloseHandle(h)
		}
	}
}

// hideWindow 让子进程不弹出控制台窗口。
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
