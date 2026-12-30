package screenshot

import (
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yockii/work_tool/internal/screencap"
)

// 命令行：screenshot 截一块屏幕；screenshot-scroll 截一块会滚动的区域拼成长图。
// 坐标都是物理像素的虚拟桌面坐标，主显示器左上角为原点。

func runShotCLI(args []string) error {
	a, err := parseCLI(args, "-o", "--region", "--window", "--monitor", "--delay", "--format")
	if err != nil {
		return err
	}
	format := a.get("--format")
	if format == "" {
		format = "png"
	}
	if format != "png" && format != "jpg" {
		return errors.New("--format 只能是 png 或 jpg")
	}
	monitor, err := a.int("--monitor")
	if err != nil {
		return err
	}
	delay, err := a.int("--delay")
	if err != nil {
		return err
	}
	r, win, err := cliTarget(a.get("--region"), a.get("--window"), monitor)
	if err != nil {
		return err
	}
	if delay > 0 {
		time.Sleep(time.Duration(delay) * time.Millisecond)
	}
	img, note, err := captureTarget(r, win)
	if err != nil {
		return err
	}
	out := a.get("-o")
	if out == "" {
		out = "screenshot-" + time.Now().Format("20060102-150405") + "." + format
	}
	if err := writeImage(out, img, format); err != nil {
		return err
	}
	fmt.Println(out)
	if note != "" {
		fmt.Fprintln(os.Stderr, note)
	}
	return nil
}

func runScrollCLI(args []string) error {
	a, err := parseCLI(args, "-o", "--region", "--step", "--max-height")
	if err != nil {
		return err
	}
	out := a.get("-o")
	if out == "" {
		return errors.New("要用 -o 给出输出文件")
	}
	r, err := parseRect(a.get("--region"))
	if err != nil {
		return fmt.Errorf("要用 --region x,y,w,h 给出要截的区域：%w", err)
	}
	step, err := a.int("--step")
	if err != nil {
		return err
	}
	maxH, err := a.int("--max-height")
	if err != nil {
		return err
	}
	target := uintptr(0)
	if w, ok := screencap.WindowAt(centerOf(r)); ok {
		target = w.Handle
	}
	run := newScrollRun(r, target, scrollOptions{Notches: step, MaxHeight: maxH}, newScrollControl(), nil)
	img, stats, why := run.run()
	switch why {
	case endNoRespond:
		return errors.New("区域里的窗口没有响应滚轮，没法滚动；可先把那个窗口点到前台再试")
	case endCancelled, endFailed:
		return errors.New("截不到屏幕画面")
	}
	if err := writeImage(out, img, "png"); err != nil {
		return err
	}
	fmt.Printf("%s\t%d×%d\t%d 帧\n", out, img.Rect.Dx(), img.Rect.Dy(), stats.Frames)
	return nil
}

// cliArgs 是手写的开关解析：每个开关后面跟一个值。
type cliArgs struct{ vals map[string]string }

func parseCLI(args []string, flags ...string) (cliArgs, error) {
	m := map[string]string{}
	for i := 0; i < len(args); i++ {
		k := args[i]
		if !slices.Contains(flags, k) {
			return cliArgs{}, fmt.Errorf("不认识的参数 %q", k)
		}
		if i+1 >= len(args) {
			return cliArgs{}, fmt.Errorf("%s 后面要跟一个值", k)
		}
		i++
		m[k] = args[i]
	}
	return cliArgs{vals: m}, nil
}

func (a cliArgs) get(k string) string { return a.vals[k] }

// int 读一个整数开关；不给或为空都是 0。
func (a cliArgs) int(k string) (int, error) {
	v := a.get(k)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s 要是整数，收到 %q", k, v)
	}
	return n, nil
}

// cliRect 解析 x,y,w,h。
func parseRect(s string) (image.Rectangle, error) {
	if s == "" {
		return image.Rectangle{}, errors.New("区域不能为空")
	}
	parts := strings.Split(s, ",")
	if len(parts) != 4 {
		return image.Rectangle{}, fmt.Errorf("区域要写成 x,y,w,h，收到 %q", s)
	}
	n := make([]int, 4)
	for i, p := range parts {
		v, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return image.Rectangle{}, fmt.Errorf("区域要写成 x,y,w,h，收到 %q", s)
		}
		n[i] = v
	}
	if n[2] <= 0 || n[3] <= 0 {
		return image.Rectangle{}, fmt.Errorf("区域的宽高要是正数，收到 %q", s)
	}
	return image.Rect(n[0], n[1], n[0]+n[2], n[1]+n[3]), nil
}

// cliTarget 按参数决定截什么：--region 优先，其次 --window，再次 --monitor，都没有就主屏。
// 按 --window 截时把窗口也返回：截的是窗口自己的画面，被别的窗口挡住的部分也有。
func cliTarget(region, title string, monitor int) (image.Rectangle, *screencap.Window, error) {
	if region != "" {
		r, err := parseRect(region)
		if err != nil {
			return r, nil, err
		}
		r, err = clipToDesktop(r)
		return r, nil, err
	}
	if title != "" {
		w, err := findWindow(title)
		if err != nil {
			return image.Rectangle{}, nil, err
		}
		r, err := clipToDesktop(w.Bounds)
		if err != nil {
			return r, nil, err
		}
		return r, &w, nil
	}
	mons := screencap.Monitors()
	if monitor < 0 || monitor >= len(mons) {
		return image.Rectangle{}, nil, fmt.Errorf("只有 %d 台显示器，没有第 %d 台（从 0 数）", len(mons), monitor)
	}
	return mons[monitor].Bounds, nil, nil
}

// findWindow 找标题包含 title 的窗口，从最上层的找起。
func findWindow(title string) (screencap.Window, error) {
	for _, w := range screencap.Windows() {
		if strings.Contains(w.Title, title) {
			return w, nil
		}
	}
	return screencap.Window{}, fmt.Errorf("找不到标题包含 %q 的窗口", title)
}

// captureTarget 截 r 这一块。给了窗口 w（r 就是它的范围）时先取窗口自己的画面——被别的
// 窗口挡住的部分也截得到，不用把它提到前台；取不到或截坏了就退回屏幕上看得见的那一块。
// note 说明最后用的是哪种。
func captureTarget(r image.Rectangle, w *screencap.Window) (img *image.RGBA, note string, err error) {
	snap, err := screencap.Capture(r)
	if err != nil {
		return nil, "", err
	}
	if w == nil {
		return snap, "", nil
	}
	if img, ok := windowImage(*w, snap, r); ok {
		return img, "取的是窗口自己的画面，被别的窗口挡住的部分也有", nil
	}
	return snap, "窗口自己的画面取不到（或截坏了），取的是屏幕上看得到的部分", nil
}

// clipToDesktop 把区域夹在桌面（所有显示器的并集）里，夹没了就报错。
func clipToDesktop(r image.Rectangle) (image.Rectangle, error) {
	var all image.Rectangle
	for i, m := range screencap.Monitors() {
		if i == 0 {
			all = m.Bounds
		} else {
			all = all.Union(m.Bounds)
		}
	}
	if all.Empty() {
		return r, errors.New("找不到显示器")
	}
	r = r.Intersect(all)
	if r.Empty() {
		return r, fmt.Errorf("区域 %v 不在任何显示器上", r)
	}
	return r, nil
}

// writeImage 按格式写文件；目录不存在就建。
func writeImage(path string, img image.Image, format string) error {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if format == "jpg" {
		return jpeg.Encode(f, img, &jpeg.Options{Quality: 92})
	}
	data, err := pngBytes(img)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return err
}
