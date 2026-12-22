//go:build windows

package diskclean

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// 临时文件至少闲置这么久才列出：正在运行的程序也会把东西放在临时文件夹里。
const tempMinAge = 3 * 24 * time.Hour

var browserProcs = map[string]string{"Google\\Chrome": "chrome.exe", "Microsoft\\Edge": "msedge.exe"}

func isInstaller(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".exe", ".msi", ".msix", ".msixbundle", ".appx", ".appxbundle", ".iso":
		return true
	}
	return false
}

// Scan 只读扫描系统盘并归类。ctx 取消时返回其错误。
func Scan(ctx context.Context, prog *Progress) (*Result, error) {
	start := time.Now()
	drive := systemDrive()
	total, free, err := diskSpace(drive)
	if err != nil {
		return nil, fmt.Errorf("读取 %s 盘信息失败：%w", drive, err)
	}
	prog.used = total - free
	s := newScanner(ctx, prog)
	clean, advice := s.addRules(drive)
	s.run(drive + `\`)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if prog.Files() == 0 {
		return nil, errors.New("没有读到任何文件")
	}

	res := &Result{Drive: drive, Total: total, Free: free, System: s.system, Files: prog.Files(), Denied: s.denied.Load()}
	if size, items := recycleBin(drive); items > 0 {
		res.Clean = append(res.Clean, &CleanGroup{ID: "trash", Name: "回收站", Bin: true,
			Note:    "已经删除、但还占着空间的文件。清空后无法恢复，建议先打开回收站看一眼。",
			Entries: []*Entry{{Name: fmt.Sprintf("回收站里的 %d 项", items), Size: size}}})
	}
	for _, g := range clean {
		if g.finish(start); len(g.Entries) > 0 {
			res.Clean = append(res.Clean, g)
		}
	}
	for _, a := range advice {
		if a.Size >= a.min {
			res.Advice = append(res.Advice, a)
		}
	}
	other := &Advice{ID: "others", Name: "其它占得多的文件夹",
		Note: "没有归入上面各类的文件夹，多是某个软件的数据。",
		Steps: []string{"点名字打开所在位置，看看是哪个软件的", "软件还在用：到它自己的设置里清理或更改存储位置",
			"软件早就卸载了、确认不需要：可以自己删掉", "不认识的不要删"}}
	for dir, size := range s.others {
		if size >= 1<<30 {
			other.Top = insertTop(other.Top, File{Path: dir, Size: size}, bigFileMax)
		}
	}
	for _, f := range other.Top {
		other.Size += f.Size
	}
	if len(other.Top) > 0 {
		res.Advice = append(res.Advice, other)
	}
	slices.SortStableFunc(res.Advice, func(a, b *Advice) int {
		return int(min(max(b.Size-a.Size, -1), 1))
	})
	if len(s.big) > 0 {
		big := &Advice{ID: "big", Name: "大文件", Top: s.big,
			Note:  "单个超过 300 MB 的文件（不含系统与已安装的软件），可能与上面几项重复。",
			Steps: []string{"点文件名打开它所在的文件夹，确认是什么", "不再需要的删除；要留着的移到其它硬盘", "不认识的文件不要删，可能是某个软件的数据"}}
		for _, f := range s.big {
			big.Size += f.Size
		}
		res.Advice = append(res.Advice, big)
	}
	res.Elapsed = time.Since(start)
	return res, nil
}

// addRules 登记归类规则，返回按展示顺序排列的清理类别与建议。
func (s *scanner) addRules(drive string) ([]*CleanGroup, []*Advice) {
	local, roaming := os.Getenv("LOCALAPPDATA"), os.Getenv("APPDATA")
	s.home, _ = os.UserHomeDir()
	win := os.Getenv("SystemRoot")
	target, targetFree := otherDrive(drive)

	// ---- 可以清理 ----
	temp := &CleanGroup{ID: "temp", Name: "临时文件", minAge: tempMinAge,
		Note: "软件用完没有删掉的临时内容，只列出 3 天以上没有变动的。"}
	if dir := longPath(os.TempDir()); safeTemp(dir) {
		s.mark(dir, &rule{clean: temp, split: splitChild})
	}
	browser := []*CleanGroup{}
	for _, b := range []struct{ id, dir, name string }{{"chrome", `Google\Chrome`, "Chrome 浏览器缓存"}, {"edge", `Microsoft\Edge`, "Edge 浏览器缓存"}} {
		g := &CleanGroup{ID: b.id, Name: b.name, Procs: []string{browserProcs[b.dir]},
			Note: "网页图片等缓存，删后会自动重新下载。不影响收藏夹、密码与登录状态。清理前要先关闭浏览器。"}
		browser = append(browser, g)
		if local == "" {
			continue
		}
		for _, sub := range []string{"Cache", "Code Cache", "GPUCache"} {
			dirs, _ := filepath.Glob(filepath.Join(local, b.dir, "User Data", "*", sub))
			for _, d := range dirs {
				s.mark(d, &rule{clean: g, split: splitRoot})
			}
		}
	}
	dumps := &CleanGroup{ID: "dumps", Name: "软件崩溃记录", Note: "软件出错时留下的诊断文件，普通用户用不到。"}
	if local != "" {
		s.mark(filepath.Join(local, "CrashDumps"), &rule{clean: dumps, split: splitFile})
		s.mark(filepath.Join(local, `Microsoft\Windows\WER`), &rule{clean: dumps, split: splitChild})
	}
	installers := &CleanGroup{ID: "installers", Name: "下载的安装包", ToTrash: true, accept: isInstaller,
		Note: "「下载」文件夹里的安装程序，软件装好后一般就用不到了；免安装的绿色软件不要勾。会移到回收站，清空回收站后才真正释放空间。"}

	// ---- 建议 ----
	var advice []*Advice
	add := func(a *Advice, minSize int64) *Advice {
		a.min = max(minSize, 1)
		advice = append(advice, a)
		return a
	}
	const mb, gb = int64(1) << 20, int64(1) << 30

	chat := func(id, name string, steps []string, folders ...string) {
		a := add(&Advice{ID: id, Name: name, Steps: steps,
			Note: "聊天里收发的文件、图片和视频。不要直接删文件夹，聊天记录也在里面。"}, 200*mb)
		for _, f := range folders {
			s.names[strings.ToLower(f)] = &rule{advice: a}
		}
	}
	chat("wechat", "微信", []string{
		"打开微信 → 左下角菜单 → 设置，找到「存储空间」或「文件管理」（不同版本名称不同）",
		"先用里面的清理功能，清掉缓存和不要的聊天文件",
		moveStep("还想腾空间，就在同一处更改存储位置，", target, "微信文件"),
		"按提示重启微信，确认聊天记录和文件都在",
	}, "WeChat Files", "xwechat_files")
	chat("wecom", "企业微信", []string{
		"打开企业微信 → 头像或左下角菜单 → 设置 → 文件管理（或存储管理）",
		"先清理缓存",
		moveStep("再更改文件保存位置，", target, "企业微信文件"),
	}, "WXWork")
	chat("qq", "QQ", []string{
		"打开 QQ → 左下角菜单 → 设置 → 存储管理（或文件管理）",
		"先清理缓存，再按需更改存储位置",
	}, "Tencent Files")
	if roaming != "" {
		for _, c := range []struct{ id, name, dir string }{{"dingtalk", "钉钉", "DingTalk"}, {"feishu", "飞书", "LarkShell"}} {
			a := add(&Advice{ID: c.id, Name: c.name, Note: "缓存与收发的文件。不要直接删文件夹。",
				Steps: []string{"打开" + c.name + " → 头像 → 设置，找到缓存或存储管理", "在里面清理缓存"}}, 200*mb)
			s.mark(filepath.Join(roaming, c.dir), &rule{advice: a})
		}
	}

	for _, f := range []struct {
		id, name string
		folder   *windows.KNOWNFOLDERID
	}{{"desktop", "桌面", windows.FOLDERID_Desktop}, {"documents", "文档", windows.FOLDERID_Documents},
		{"downloads", "下载", windows.FOLDERID_Downloads}, {"pictures", "图片", windows.FOLDERID_Pictures},
		{"videos", "视频", windows.FOLDERID_Videos}} {
		dir := knownFolder(f.folder)
		if dir == "" || !strings.EqualFold(filepath.VolumeName(dir), drive) {
			continue // 已经不在系统盘
		}
		a := add(&Advice{ID: f.id, Name: f.name + "文件夹", Open: dir, Steps: moveFolderSteps(f.name, dir, target, targetFree)}, 200*mb)
		a.Note = "「" + f.name + "」默认就放在 " + drive + " 盘。"
		if inOneDrive(dir) {
			a.Note = "「" + f.name + "」由 OneDrive 同步，同时也占着 " + drive + " 盘。"
			a.Steps = []string{
				"不要直接移动这个文件夹，否则可能影响同步",
				"在资源管理器里右键不常用的文件夹 → 「释放空间」，内容留在云端，用到时再下载",
				"或者点任务栏的 OneDrive 图标 → 设置 → 同步和备份，停止备份这个文件夹后再搬",
			}
		}
		r := &rule{advice: a}
		if f.id == "downloads" {
			r.clean, r.split = installers, splitFile
		}
		s.mark(dir, r)
	}

	update := add(&Advice{ID: "update", Name: "Windows 更新与系统临时文件", Open: "ms-settings:storagesense",
		Note: "系统升级留下的旧版本、更新安装包等，需要系统自己来清。",
		Steps: []string{
			"打开 设置 → 系统 → 存储 → 临时文件（点下面的按钮可直接打开存储页）",
			"等它统计完，勾选「Windows 更新清理」「以前的 Windows 安装」等",
			"「下载」这一项如果被勾上，请先取消，免得删掉自己下载的文件",
			"点「删除文件」。删掉旧版 Windows 后，就不能再退回升级前的版本了",
		}}, 500*mb)
	for _, d := range []string{drive + `\Windows.old`, drive + `\$WINDOWS.~BT`, drive + `\$Windows.~WS`,
		filepath.Join(win, `SoftwareDistribution\Download`), filepath.Join(win, "Temp")} {
		s.mark(d, &rule{advice: update, noBig: true})
	}

	apps := add(&Advice{ID: "apps", Name: "已安装的软件", Open: "ms-settings:appsfeatures",
		Note: "软件不能直接搬文件夹，要卸载或重装到其它硬盘。",
		Steps: []string{
			"打开 设置 → 应用 → 安装的应用，按「大小」排序",
			"卸载不再使用的软件",
			"还要用的大软件，可以卸载后重新安装，安装时把位置改到其它硬盘",
		}}, 2*gb)
	for _, d := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), filepath.Join(local, "Programs")} {
		if filepath.IsAbs(d) {
			s.mark(d, &rule{advice: apps, noBig: true})
		}
	}

	// 休眠文件在盘根，按大小直接取
	hib := add(&Advice{ID: "hibernate", Name: "休眠文件", min: 1,
		Note: "电脑休眠时用来保存内存内容。笔记本常用休眠的话建议保留。",
		Steps: []string{
			"确认平时不用「休眠」；关掉后「快速启动」也会失效，开机可能稍慢",
			"右键开始菜单 → 终端（管理员）",
			"输入 powercfg /h off 后回车，文件会自动删除",
			"以后想恢复，输入 powercfg /h on",
		}}, 1)
	if fi, err := os.Lstat(drive + `\hiberfil.sys`); err == nil {
		hib.Size = fi.Size()
	}

	s.mark(win, &rule{noBig: true, system: true})
	s.mark(drive+`\$Recycle.Bin`, &rule{noBig: true}) // 单独统计
	s.mark(drive+`\System Volume Information`, &rule{noBig: true})
	s.mark(drive+`\`, &rule{noBig: true, system: true}) // 盘根的 pagefile.sys 等由系统管理；子目录另行归类
	s.rootOnly(drive + `\`)

	return append(append([]*CleanGroup{temp}, browser...), dumps, installers), advice
}

// rootOnly 让盘根的规则不沿用到子目录。
func (s *scanner) rootOnly(root string) {
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		dir := filepath.Join(root, e.Name())
		if e.IsDir() && s.marks[strings.ToLower(dir)] == nil {
			s.mark(dir, &rule{})
		}
	}
}

func moveStep(prefix, target, folder string) string {
	if target == "" {
		return "电脑上没有其它硬盘可放时，把重要文件拷到移动硬盘后再清理"
	}
	return prefix + "选到其它硬盘，例如 " + target + `\` + folder
}

// moveFolderSteps 是用系统自带功能搬移桌面、文档等文件夹的步骤。
func moveFolderSteps(name, dir, target string, free int64) []string {
	if target == "" {
		return []string{
			"这台电脑没有其它硬盘，搬移帮不上忙",
			"删掉不要的文件；不常用的拷到移动硬盘或网盘",
		}
	}
	dst := target + `\` + name
	return []string{
		fmt.Sprintf("在 %s 盘新建文件夹 %s（%s 盘还有 %s 可用）", target, dst, target, FormatSize(free)),
		fmt.Sprintf("关掉正在使用这些文件的软件，在资源管理器里找到 %s，右键 → 属性 → 「位置」选项卡", dir),
		fmt.Sprintf("点「移动」，选中 %s，确定；不要直接选 %s 盘根目录", dst, target),
		"问是否移动全部文件时选「是」，等它完成，期间不要关机",
		"搬完后用法和原来一样，只是文件放到了 " + target + " 盘",
	}
}

func inOneDrive(dir string) bool {
	for _, env := range []string{"OneDrive", "OneDriveCommercial", "OneDriveConsumer"} {
		if root := os.Getenv(env); root != "" && within(root, dir) {
			return true
		}
	}
	return false
}

// longPath 把 8.3 短路径（TEMP 常见的 FOX-C~1 之类）还原成完整路径，否则对不上扫描到的路径。
func longPath(p string) string {
	in, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return p
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetLongPathName(in, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		return p
	}
	return filepath.Clean(windows.UTF16ToString(buf[:n]))
}

// safeTemp 防止 TEMP 被设成了奇怪的位置（如盘根、用户目录）而把别的文件当成临时文件。
func safeTemp(dir string) bool {
	switch strings.ToLower(filepath.Base(dir)) {
	case "temp", "tmp":
		return filepath.IsAbs(dir) && filepath.Dir(dir) != dir
	}
	return false
}

// within 判断 path 是否在 root 之内（或就是 root）。
func within(root, path string) bool {
	rel, err := filepath.Rel(strings.ToLower(filepath.Clean(root)), strings.ToLower(filepath.Clean(path)))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, `..\`)
}

// FormatSize 把字节数写成易读的大小。
func FormatSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	case n > 0:
		return fmt.Sprintf("%d KB", max(n>>10, 1))
	}
	return "0"
}
