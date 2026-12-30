package screenshot

import (
	"errors"
	"image"
	"math"
)

// 长截图的拼接。
//
// 每滚一步截一帧，相邻两帧之间有一段重叠：找出上一帧的第 dy 行与这一帧的第 0 行
// 对齐，就知道滚了多远，把这一帧新露出来的行接在后面即可。难点有三：
//   - 吸顶的表头、固定的表脚、半透明的任务栏在每一帧的同一位置基本不动，拿它们去匹配
//     会得出「没滚」。所以找出逐帧不动的行，匹配时跳过它们，成图里各保留一次。
//     「不动」要容得下两件事：半透明材质随底下的内容有细微起伏（逐字节比较会把它
//     当成在变），以及时钟这类偶尔跳一下的（变化不到两成就算不动）；
//   - 内容可能有周期（表格横线、重复的列表行），同一个位移上有好几个候选：
//     以 exactNeed 为门槛留下全部候选，优先取与上一步相近的，其次取最大的；
//   - 文字差半个像素渲染就面目全非：行哈希对不上时先按灰度差找，再把相邻两行
//     平均了找一次，后者对半像素错位不敏感。

const (
	stitchMinOverlap = 0.25  // 相邻两帧至少重叠四分之一，否则视为滚动步长过大
	exactNeed        = 0.985 // 行哈希完全一致的非静止行占到这么多，才算精确匹配
	tolerantDiff     = 8.0   // 容差匹配：采样点灰度平均差不超过它
	blurDiff         = 6.0   // 相邻两行平均后再比（抗半像素错位）时的门槛
	tolerantRows     = 0.80  // 且至少这么多比例的行对得上
	sameDiff         = 0.5   // 平均灰度差不到它，认为两帧相同（到底了）
	staticDiff       = 5.0   // 一行的灰度平均差不超过它，这一帧对里这一行就算没变（半透明材质的细微起伏）
	staticShare      = 5     // 变化次数乘以它不超过帧对数（变化不到两成）才算静止行
)

// addState 是新截到的一帧相对上一帧的变化。
type addState int

const (
	addChanged addState = iota // 内容向上滚动了 dy 像素
	addSame                    // 与上一帧相同：到底了，或者目标没理滚轮
	addNoMatch                 // 对不上位：步长过大，或画面被别的操作改变
)

var errStitchSingle = errors.New("只有一帧，没有可拼接的内容")

// frameData 是一帧用于匹配的采样：每行在等距的 cols 个列上取 RGB，
// 由此算出行哈希（内容相同则哈希相同）、灰度，以及与下一行平均后的灰度。
type frameData struct {
	w, h    int
	step    int // 采样列间隔
	cols    int // 每行采样点数
	px      []byte
	gray    []uint8
	gray2   []uint8 // 本行与下一行的平均
	rowHash []uint64
}

func newFrameData(img *image.RGBA) *frameData {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	step := max(1, w/256)
	cols := (w + step - 1) / step
	fd := &frameData{w: w, h: h, step: step, cols: cols,
		px: make([]byte, h*cols*3), gray: make([]uint8, h*cols), gray2: make([]uint8, h*cols), rowHash: make([]uint64, h)}
	for y := 0; y < h; y++ {
		row := img.Pix[y*img.Stride:]
		hv := uint64(14695981039346656037)
		for i := 0; i < cols; i++ {
			x := min(i*step, w-1)
			r, g, b := row[x*4], row[x*4+1], row[x*4+2]
			j := (y*cols + i) * 3
			fd.px[j], fd.px[j+1], fd.px[j+2] = r, g, b
			fd.gray[y*cols+i] = uint8((299*int(r) + 587*int(g) + 114*int(b)) / 1000)
			hv = (hv ^ uint64(r)) * 1099511628211
			hv = (hv ^ uint64(g)) * 1099511628211
			hv = (hv ^ uint64(b)) * 1099511628211
		}
		fd.rowHash[y] = hv
	}
	for y := 0; y < h; y++ {
		yn := min(y+1, h-1)
		for i := 0; i < cols; i++ {
			fd.gray2[y*cols+i] = uint8((int(fd.gray[y*cols+i]) + int(fd.gray[yn*cols+i])) / 2)
		}
	}
	return fd
}

// rowSame 判断两帧的第 y 行是不是没变：灰度平均差不超过 staticDiff。
func rowSame(a, b *frameData, y int) bool {
	sum := 0
	for i := 0; i < a.cols; i++ {
		x := y*a.cols + i
		sum += absDiff(int(a.gray[x]), int(b.gray[x]))
	}
	return float64(sum) <= staticDiff*float64(a.cols)
}

// stitcher 逐帧累积一张长图。
type stitcher struct {
	// Expect 是每一步预计滚动的像素数（滚轮格数 × 每格约 120 像素），只是提示：
	// 第一步没有先验时，用它在与上一步位移无关的候选里挑最接近的。
	Expect     int
	frames     []*image.RGBA
	data       []*frameData
	pairs      int    // 比较过的相邻帧对数
	rowChanges []int  // 每一行在多少对相邻帧里变过
	rowStatic  []bool // 静止行（表头、表脚、空白边）：几乎每对里都没变
	dy         []int  // 每一步的位移
}

// Add 加入新截到的一帧，返回它相对上一帧的变化；只有变化了的帧才会被拼进去，
// 也只有它才计入静止行的统计：对不上位的帧多半是滚动动画、悬停高亮的一瞬，
// 拿它记一笔会把本来不动的表头表脚当成在变的内容。
func (s *stitcher) Add(img *image.RGBA) (int, addState) {
	fd := newFrameData(img)
	if len(s.data) == 0 {
		s.frames, s.data = []*image.RGBA{img}, []*frameData{fd}
		s.rowChanges, s.rowStatic = make([]int, fd.h), make([]bool, fd.h)
		for y := range s.rowStatic {
			s.rowStatic[y] = true
		}
		return 0, addChanged
	}
	prev := s.data[len(s.data)-1]
	if prev.w != fd.w || prev.h != fd.h {
		return 0, addNoMatch
	}
	// 按这一对算出的静止行先不落账，对上了位才算
	same := make([]bool, fd.h)   // 本帧对里没变的行
	static := make([]bool, fd.h) // 累积判定的静止行（吸顶表头、固定表脚、空白边）
	mask := make([]bool, fd.h)   // 匹配时跳过的行：没变的，或静止的（表头刚出现那一对也不拿它匹配）
	for y := range same {
		same[y] = rowSame(prev, fd, y)
		changes := s.rowChanges[y]
		if !same[y] {
			changes++
		}
		static[y] = changes*staticShare <= s.pairs+1
		mask[y] = same[y] || static[y]
	}
	if sameFrame(prev, fd, static) { // 「没变」：到底了，或者目标没理滚轮
		return 0, addSame
	}
	top, bot := bands(static)
	dy, ok := matchOffset(prev, fd, mask, top, fd.h-bot, s.preferDy())
	if !ok {
		return 0, addNoMatch
	}
	s.pairs++
	for y, unchanged := range same {
		if !unchanged {
			s.rowChanges[y]++
		}
	}
	s.rowStatic = static
	s.frames, s.data, s.dy = append(s.frames, img), append(s.data, fd), append(s.dy, dy)
	return dy, addChanged
}

// preferDy 是挑候选时的倾向：上一步的位移，没有就用调用方给的预计步长。
func (s *stitcher) preferDy() int {
	if n := len(s.dy); n > 0 {
		return s.dy[n-1]
	}
	return s.Expect
}

// stitchStats 是拼接的结果说明。
type stitchStats struct {
	Frames         int   // 参与拼接的帧数
	Height         int   // 成图高度（像素）
	Segments       int   // 因画面跳变断成的段数（单独一次拼接恒为 1）
	Steps          []int // 每一步的位移（像素）
	Header, Footer int   // 顶部、底部静止带的高度（吸顶表头、固定表脚）
	// WheelErr 是发滚轮时遇到的错误（如目标以管理员身份运行、系统拦下了注入），
	// 仅供界面提示为什么没滚动。
	WheelErr error
}

// height 是成图的高度，不必拼出来就能算。
func (s *stitcher) height() int {
	if len(s.frames) == 0 {
		return 0
	}
	h := s.data[0].h
	for _, d := range s.dy {
		h += d
	}
	return h
}

// Image 把累积的帧拼成一张长图：首帧整幅在顶部，之后每帧接上新露出的行，
// 末帧的表脚收尾。
func (s *stitcher) Image() (*image.RGBA, stitchStats, error) {
	if len(s.frames) < 2 {
		if len(s.frames) == 1 {
			return cloneRGBA(s.frames[0]), stitchStats{Frames: 1, Height: s.height(), Segments: 1}, nil
		}
		return nil, stitchStats{}, errStitchSingle
	}
	first := s.data[0]
	w, h := first.w, first.h
	_, bot := bands(s.rowStatic)
	total := h
	for _, d := range s.dy {
		total += d
	}
	out := image.NewRGBA(image.Rect(0, 0, w, total))
	copyFrameRows(out, 0, s.frames[0], 0, h-bot)
	y := h - bot
	for i, d := range s.dy {
		copyFrameRows(out, y, s.frames[i+1], h-bot-d, d)
		y += d
	}
	copyFrameRows(out, y, s.frames[len(s.dy)], h-bot, bot)
	return out, stitchStats{Frames: len(s.frames), Height: total, Segments: 1, Steps: append([]int(nil), s.dy...),
		Header: bandTop(s.rowStatic), Footer: bot}, nil
}

// copyFrameRows 把 src 的 rows [at, at+n) 复制到 dst 的第 y 行起。
func copyFrameRows(dst *image.RGBA, y int, src *image.RGBA, at, n int) {
	if n <= 0 {
		return
	}
	copy(dst.Pix[y*dst.Stride:], src.Pix[at*src.Stride:(at+n)*src.Stride])
}

// cloneRGBA 复制一张图。src 可能是从别的图上裁下来的一块（SubImage）：它的像素缓冲还是
// 原图的、行距也是原图的，整块 copy 会把右边和下一行的像素拷进来，所以要一行一行拷。
func cloneRGBA(src *image.RGBA) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, src.Rect.Dx(), src.Rect.Dy()))
	w := src.Rect.Dx() * 4
	for y := 0; y < src.Rect.Dy(); y++ {
		i := src.PixOffset(src.Rect.Min.X, src.Rect.Min.Y+y)
		copy(out.Pix[y*out.Stride:y*out.Stride+w], src.Pix[i:i+w])
	}
	return out
}

// bands 返回首尾两条静止带的高度；整帧都静止时两者都算 0（没有可匹配的内容）。
func bands(rowStatic []bool) (top, bot int) {
	top = bandTop(rowStatic)
	for bot < len(rowStatic)-top && rowStatic[len(rowStatic)-1-bot] {
		bot++
	}
	return top, bot
}

func bandTop(rowStatic []bool) int {
	n := 0
	for n < len(rowStatic) && rowStatic[n] {
		n++
	}
	if n >= len(rowStatic) {
		return 0
	}
	return n
}

// sameFrame 判断两帧是不是相同：非静止行上的灰度几乎没有差别。
// 光标闪烁、小图标动一两下不影响判断。
func sameFrame(a, b *frameData, rowStatic []bool) bool {
	sum, n := 0, 0
	for y := 0; y < a.h; y++ {
		if rowStatic[y] {
			continue
		}
		for i := 0; i < a.cols; i++ {
			x := y*a.cols + i
			sum += absDiff(int(a.gray[x]), int(b.gray[x]))
			n++
		}
	}
	return n == 0 || float64(sum)/float64(n) < sameDiff
}

func absDiff(a, b int) int {
	if a > b {
		return a - b
	}
	return b - a
}

// matchOffset 求 b 相对 a 向下滚动的像素数：a 的第 y+dy 行应与 b 的第 y 行相同。
// 只在内容窗口 [lo, hi) 内比较，且跳过静止行。
func matchOffset(a, b *frameData, rowStatic []bool, lo, hi, prevDy int) (int, bool) {
	maxDy := int(math.Floor(float64(hi-lo) * (1 - stitchMinOverlap)))
	if maxDy < 1 {
		return 0, false
	}
	// 有上一步位移时先在它附近找：滚动步长通常前后一致
	dLo, dHi := 1, maxDy
	if prevDy > 0 {
		dLo, dHi = max(1, prevDy*3/5), min(maxDy, prevDy*7/5)
	}
	if dy, ok := matchWithin(a, b, rowStatic, lo, hi, dLo, dHi, prevDy); ok {
		return dy, true
	}
	if dLo == 1 {
		return 0, false
	}
	dy, ok := matchWithin(a, b, rowStatic, lo, hi, 1, maxDy, prevDy)
	return dy, ok
}

// matchWithin 在 [dLo, dHi] 里找位移：行哈希精确匹配 → 灰度容差 → 两行平均后的容差。
func matchWithin(a, b *frameData, rowStatic []bool, lo, hi, dLo, dHi, prevDy int) (int, bool) {
	if dy, ok := exactMatch(a, b, rowStatic, lo, hi, dLo, dHi, prevDy); ok {
		return dy, true
	}
	if dy, ok := tolerantMatch(a.gray, b.gray, a.cols, rowStatic, lo, hi, dLo, dHi, tolerantDiff); ok {
		return dy, true
	}
	return tolerantMatch(a.gray2, b.gray2, a.cols, rowStatic, lo, hi, dLo, dHi, blurDiff)
}

// exactMatch 用行哈希找位移：返回的 dy 处，几乎全部非静止行都逐点相同。
func exactMatch(a, b *frameData, rowStatic []bool, lo, hi, dLo, dHi, prevDy int) (int, bool) {
	best := 0.0
	var cands []int
	for dy := dLo; dy <= dHi; dy++ {
		match, total := 0, 0
		for y := lo; y+dy < hi; y++ {
			if rowStatic[y] || rowStatic[y+dy] {
				continue
			}
			total++
			if a.rowHash[y+dy] == b.rowHash[y] {
				match++
			}
		}
		if total == 0 {
			continue
		}
		r := float64(match) / float64(total)
		if r > best {
			best = r
		}
		if r >= exactNeed {
			cands = append(cands, dy)
		}
	}
	if len(cands) == 0 {
		return 0, false
	}
	// 只留与最高分不相上下的候选
	top := cands[:0]
	for _, dy := range cands {
		if ratioAt(a, b, rowStatic, lo, hi, dy) >= best-0.01 {
			top = append(top, dy)
		}
	}
	if prevDy > 0 { // 与上一步最近的一个
		pick := top[0]
		for _, dy := range top[1:] {
			if absDiff(dy, prevDy) < absDiff(pick, prevDy) {
				pick = dy
			}
		}
		return pick, true
	}
	return top[len(top)-1], true // 没有先验时取最大的：内容有周期时，小位移会把内容重复拼进去
}

func ratioAt(a, b *frameData, rowStatic []bool, lo, hi, dy int) float64 {
	match, total := 0, 0
	for y := lo; y+dy < hi; y++ {
		if rowStatic[y] || rowStatic[y+dy] {
			continue
		}
		total++
		if a.rowHash[y+dy] == b.rowHash[y] {
			match++
		}
	}
	if total == 0 {
		return 0
	}
	return float64(match) / float64(total)
}

// tolerantMatch 在行哈希对不上时按灰度差找位移：ga、gb 是两帧的灰度（或两行平均后的灰度）。
// 逐像素粗搜（文字行错开一个像素就面目全非，隔一个取一个会漏掉真位移），
// 再在最佳位置附近用全部采样点精修。
func tolerantMatch(ga, gb []uint8, cols int, rowStatic []bool, lo, hi, dLo, dHi int, limit float64) (int, bool) {
	bestDy, best := -1, math.Inf(1)
	for dy := dLo; dy <= dHi; dy++ {
		c := meanDiff(ga, gb, cols, rowStatic, lo, hi, dy, 2, 4)
		if c < best {
			bestDy, best = dy, c
		}
	}
	if bestDy < 0 {
		return 0, false
	}
	best = math.Inf(1)
	pick := bestDy
	for dy := max(dLo, bestDy-2); dy <= min(dHi, bestDy+2); dy++ {
		c := meanDiff(ga, gb, cols, rowStatic, lo, hi, dy, 1, 1)
		if c < best {
			pick, best = dy, c
		}
	}
	if best > limit || rowAgreement(ga, gb, cols, rowStatic, lo, hi, pick) < tolerantRows {
		return 0, false
	}
	return pick, true
}

// meanDiff 是位移 dy 处非静止行的灰度平均差；yStep、xStep 是粗搜时的行、点间隔。
func meanDiff(ga, gb []uint8, cols int, rowStatic []bool, lo, hi, dy, yStep, xStep int) float64 {
	sum, n := 0.0, 0
	for y := lo; y+dy < hi; y += yStep {
		if rowStatic[y] || rowStatic[y+dy] {
			continue
		}
		for i := 0; i < cols; i += xStep {
			x := y*cols + i
			sum += float64(absDiff(int(ga[x+dy*cols]), int(gb[x])))
			n++
		}
	}
	if n == 0 {
		return math.Inf(1)
	}
	return sum / float64(n)
}

// rowAgreement 是位移 dy 处「对得上」的行的比例：一行上各采样点的平均差很小。
func rowAgreement(ga, gb []uint8, cols int, rowStatic []bool, lo, hi, dy int) float64 {
	ok, total := 0, 0
	for y := lo; y+dy < hi; y++ {
		if rowStatic[y] || rowStatic[y+dy] {
			continue
		}
		total++
		sum := 0
		for i := 0; i < cols; i++ {
			x := y*cols + i
			sum += absDiff(int(ga[x+dy*cols]), int(gb[x]))
		}
		if sum <= cols*20 {
			ok++
		}
	}
	if total == 0 {
		return 0
	}
	return float64(ok) / float64(total)
}
