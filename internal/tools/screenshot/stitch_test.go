package screenshot

import (
	"bytes"
	"errors"
	"image"
	"math/rand"
	"slices"
	"testing"
)

// synthPage 造一张像网页的长图：白底，每隔 28 像素一行「文字」（随机长短的
// 深色色块），行与行之间是空白——空白行在每一帧里都长一样，正好考验静止行的处理。
func synthPage(w, h int, seed int64) *image.RGBA {
	rng := rand.New(rand.NewSource(seed))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 255, 255, 255, 255
	}
	for y := 0; y+14 <= h; y += 28 {
		for x := 8 + rng.Intn(20); x < w-8-rng.Intn(w/2); {
			gw := 6 + rng.Intn(12)
			for gy := 0; gy < 14; gy++ {
				for gx := 0; gx < gw && x+gx < w; gx++ {
					if rng.Intn(3) == 0 {
						i := (y+gy)*img.Stride + (x+gx)*4
						img.Pix[i], img.Pix[i+1], img.Pix[i+2] = 20, 20, 20
					}
				}
			}
			x += gw + 3
		}
	}
	return img
}

// frameOf 取页面从 y 起的一屏。top、bot 大于 0 时，这一屏的顶部与底部换成固定
// 不动的表头、表脚（吸顶的导航栏、固定的页脚）。
func frameOf(page *image.RGBA, y, h, top, bot int) *image.RGBA {
	w := page.Rect.Dx()
	f := image.NewRGBA(image.Rect(0, 0, w, h))
	copyFrameRows(f, top, page, y+top, h-top-bot)
	for r := 0; r < top; r++ {
		for x := 0; x < w; x++ {
			i := r*f.Stride + x*4
			f.Pix[i], f.Pix[i+1], f.Pix[i+2], f.Pix[i+3] = byte(r), 60, 180, 255
		}
	}
	for r := h - bot; r < h; r++ {
		for x := 0; x < w; x++ {
			i := r*f.Stride + x*4
			f.Pix[i], f.Pix[i+1], f.Pix[i+2], f.Pix[i+3] = 240, byte(h-r), 40, 255
		}
	}
	return f
}

func rowsEqual(a, b *image.RGBA, a0, b0, n int) bool {
	return bytes.Equal(a.Pix[a0*a.Stride:(a0+n)*a.Stride], b.Pix[b0*b.Stride:(b0+n)*b.Stride])
}

func TestStitchPlain(t *testing.T) {
	page := synthPage(600, 6000, 1)
	var s stitcher
	if _, st := s.Add(frameOf(page, 0, 800, 0, 0)); st != addChanged {
		t.Fatalf("首帧：%v", st)
	}
	for _, y := range []int{360, 720, 1080, 1440} {
		dy, st := s.Add(frameOf(page, y, 800, 0, 0))
		if st != addChanged || dy != 360 {
			t.Fatalf("偏移 %d：dy=%d state=%v", y, dy, st)
		}
	}
	out, stats, err := s.Image()
	if err != nil {
		t.Fatal(err)
	}
	if out.Bounds() != image.Rect(0, 0, 600, 800+1440) || stats.Frames != 5 {
		t.Fatalf("成图 %v，%+v", out.Bounds(), stats)
	}
	if !rowsEqual(out, page, 0, 0, 800+1440) {
		t.Fatal("成图与原页面不一致")
	}
}

// 到底后再截到的帧与上一帧相同，不拼进去。
func TestStitchSameFrameAtEnd(t *testing.T) {
	page := synthPage(400, 3000, 2)
	var s stitcher
	s.Add(frameOf(page, 0, 600, 0, 0))
	s.Add(frameOf(page, 300, 600, 0, 0))
	if dy, st := s.Add(frameOf(page, 300, 600, 0, 0)); st != addSame || dy != 0 {
		t.Fatalf("相同的帧：dy=%d state=%v", dy, st)
	}
	if len(s.frames) != 2 {
		t.Fatalf("相同的帧不该拼进去，现有 %d 帧", len(s.frames))
	}
	// 小图标动一下之类的小动画不影响「相同」的判断
	blink := cloneRGBA(frameOf(page, 300, 600, 0, 0))
	for y := 20; y < 32; y++ {
		for x := 20; x < 32; x++ {
			i := y*blink.Stride + x*4
			blink.Pix[i], blink.Pix[i+1], blink.Pix[i+2] = 255, 0, 0
		}
	}
	if _, st := s.Add(blink); st != addSame {
		t.Fatalf("小动画：state=%v", st)
	}
}

// 吸顶表头与固定表脚逐帧不动：匹配时跳过，成图里各留一次。
func TestStitchStickyBands(t *testing.T) {
	const top, bot, h = 80, 40, 800
	page := synthPage(500, 6000, 3)
	var s stitcher
	s.Add(frameOf(page, 0, h, top, bot))
	for _, y := range []int{360, 720, 1080} {
		if dy, st := s.Add(frameOf(page, y, h, top, bot)); st != addChanged || dy != 360 {
			t.Fatalf("偏移 %d：dy=%d state=%v", y, dy, st)
		}
	}
	out, stats, err := s.Image()
	if err != nil {
		t.Fatal(err)
	}
	if stats.Header != top || stats.Footer != bot {
		t.Fatalf("静止带识别错了：%+v", stats)
	}
	wantH := top + 1080 + (h - top - bot) + bot
	if out.Bounds() != image.Rect(0, 0, 500, wantH) {
		t.Fatalf("成图 %v，应为高 %d", out.Bounds(), wantH)
	}
	if !rowsEqual(out, page, top, top, 1080+h-top-bot) {
		t.Fatal("表头以下的内容与原页面不一致")
	}
	first, last := frameOf(page, 0, h, top, bot), frameOf(page, 1080, h, top, bot)
	if !rowsEqual(out, first, 0, 0, top) {
		t.Fatal("顶部应是首帧的表头")
	}
	if !rowsEqual(out, last, wantH-bot, h-bot, bot) {
		t.Fatal("底部应是末帧的表脚")
	}
}

// 内容有周期（横线纸）：同一个位移上有许多候选（10、50、90…），按预计步长挑中真的那个。
func TestStitchPeriodic(t *testing.T) {
	page := image.NewRGBA(image.Rect(0, 0, 300, 5000))
	for i := 0; i < len(page.Pix); i += 4 {
		page.Pix[i], page.Pix[i+1], page.Pix[i+2], page.Pix[i+3] = 255, 255, 255, 255
	}
	for y := 0; y < 5000; y += 40 {
		for x := 0; x < 300; x++ {
			i := y*page.Stride + x*4
			page.Pix[i], page.Pix[i+1], page.Pix[i+2] = 90, 90, 200
		}
	}
	var s stitcher
	s.Expect = 360 // 发了 3 格滚轮，预计 360 像素上下
	s.Add(frameOf(page, 0, 800, 0, 0))
	for _, y := range []int{350, 700} {
		if dy, st := s.Add(frameOf(page, y, 800, 0, 0)); st != addChanged || dy != 350 {
			t.Fatalf("偏移 %d：dy=%d state=%v", y, dy, st)
		}
	}
	out, _, err := s.Image()
	if err != nil || out.Bounds().Dy() != 800+700 {
		t.Fatalf("成图高度 %v（%v），应为 1500", out.Bounds(), err)
	}
}

// 行哈希对不上（画面有轻微的重绘差异）时按灰度差仍能找到位移。
func TestStitchTolerant(t *testing.T) {
	page := synthPage(480, 4000, 4)
	var s stitcher
	s.Add(frameOf(page, 0, 700, 0, 0))
	noisy := cloneRGBA(frameOf(page, 360, 700, 0, 0))
	rng := rand.New(rand.NewSource(9))
	for i := 0; i < len(noisy.Pix); i += 4 {
		for c := 0; c < 3; c++ {
			noisy.Pix[i+c] = noisy.Pix[i+c] ^ byte(rng.Intn(4)) // 每个采样点都变一点
		}
	}
	if dy, st := s.Add(noisy); st != addChanged || dy != 360 {
		t.Fatalf("带噪声的帧：dy=%d state=%v", dy, st)
	}
}

func TestStitchNoMatch(t *testing.T) {
	page := synthPage(400, 3000, 5)
	t.Run("步长过大", func(t *testing.T) {
		var s stitcher
		s.Add(frameOf(page, 0, 800, 0, 0))
		if _, st := s.Add(frameOf(page, 700, 800, 0, 0)); st != addNoMatch {
			t.Fatalf("重叠不足四分之一时应判为对不上：%v", st)
		}
	})
	t.Run("方向反了", func(t *testing.T) {
		var s stitcher
		s.Add(frameOf(page, 600, 800, 0, 0))
		if _, st := s.Add(frameOf(page, 200, 800, 0, 0)); st != addNoMatch {
			t.Fatalf("向上滚时对不上：%v", st)
		}
	})
	t.Run("换了一页", func(t *testing.T) {
		var s stitcher
		s.Add(frameOf(page, 0, 800, 0, 0))
		other := synthPage(400, 800, 6)
		if _, st := s.Add(other); st != addNoMatch {
			t.Fatalf("完全不同的画面：%v", st)
		}
	})
	t.Run("尺寸不同", func(t *testing.T) {
		var s stitcher
		s.Add(frameOf(page, 0, 800, 0, 0))
		if _, st := s.Add(frameOf(page, 0, 700, 0, 0)); st != addNoMatch {
			t.Fatalf("尺寸不同：%v", st)
		}
	})
}

// 只有一帧时成图就是这一帧的副本，改动成图不影响原帧。
func TestStitchSingleFrame(t *testing.T) {
	page := synthPage(200, 400, 7)
	var s stitcher
	s.Add(page)
	out, stats, err := s.Image()
	if err != nil || stats.Frames != 1 || !rowsEqual(out, page, 0, 0, 400) {
		t.Fatalf("单帧成图：%+v %v", stats, err)
	}
	out.Pix[0] = 0
	if page.Pix[0] == 0 {
		t.Fatal("成图应是副本")
	}
	if _, _, err := new(stitcher).Image(); !errors.Is(err, errStitchSingle) {
		t.Fatalf("空帧应报错：%v", err)
	}
}

// 步长不一致也能拼：每一步各算各的。
func TestStitchUnevenSteps(t *testing.T) {
	page := synthPage(400, 5000, 8)
	var s stitcher
	s.Add(frameOf(page, 0, 700, 0, 0))
	for _, y := range []int{240, 490, 1000, 1280} {
		if _, st := s.Add(frameOf(page, y, 700, 0, 0)); st != addChanged {
			t.Fatalf("偏移 %d：%v", y, st)
		}
	}
	out, stats, err := s.Image()
	if err != nil || !slices.Equal(stats.Steps, []int{240, 250, 510, 280}) {
		t.Fatalf("步长 %v（%v）", stats.Steps, err)
	}
	if !rowsEqual(out, page, 0, 0, 700+1280) {
		t.Fatal("成图与原页面不一致")
	}
}

// noisyFooterFrame 像带表脚的一屏，但表脚每帧都有细微起伏（半透明材质随底下的内容变）。
func noisyFooterFrame(page *image.RGBA, y, h, bot, seed int) *image.RGBA {
	f := frameOf(page, y, h, 0, bot)
	rng := rand.New(rand.NewSource(int64(seed)))
	w := page.Rect.Dx()
	for r := h - bot; r < h; r++ {
		for x := 0; x < w; x++ {
			i := r*f.Stride + x*4
			n := byte(rng.Intn(9)) // -4..+4
			for c := 0; c < 3; c++ {
				v := int(f.Pix[i+c]) - 4 + int(n)
				f.Pix[i+c] = byte(clampInt(v, 0, 255))
			}
		}
	}
	return f
}

// 表脚每帧都有细微起伏：逐字节比较会把它当成在变的内容，每帧重复拼进去；
// 按灰度容差判静止后，表脚只在末尾出现一次。
func TestStitchNoisyFooter(t *testing.T) {
	page := synthPage(600, 6000, 31)
	const h, bot = 800, 90
	var s stitcher
	s.Add(noisyFooterFrame(page, 0, h, bot, 1))
	for i, y := range []int{360, 720, 1080} {
		if dy, st := s.Add(noisyFooterFrame(page, y, h, bot, i+2)); st != addChanged || dy != 360 {
			t.Fatalf("偏移 %d：dy=%d state=%v", y, dy, st)
		}
	}
	out, stats, err := s.Image()
	if err != nil {
		t.Fatal(err)
	}
	if stats.Footer != bot {
		t.Fatalf("表脚 %d 像素应被识别为静止带，实际 %d", bot, stats.Footer)
	}
	want := h + 1080
	if out.Bounds().Dy() != want {
		t.Fatalf("成图高 %d，应为 %d（表脚只留一次）", out.Bounds().Dy(), want)
	}
	if !rowsEqual(out, page, 0, 0, want-bot) {
		t.Fatal("内容部分应与页面一致")
	}
}

// 表脚里有一块（时钟）只在某一帧对里跳了一次：变化不到两成，仍算静止。
func TestStitchFooterClockTicks(t *testing.T) {
	page := synthPage(600, 9000, 33)
	const h, bot = 800, 90
	var s stitcher
	s.Add(frameOf(page, 0, h, 0, bot))
	for i := 0; i < 6; i++ {
		f := frameOf(page, (i+1)*360, h, 0, bot)
		if i >= 2 { // 第 3 帧起「时钟」跳到新数字并停在那里（真实时钟只变一次）
			for r := h - bot + 10; r < h-bot+30; r++ { // 「时钟」那一块整个换色
				for x := 500; x < 590; x++ {
					j := r*f.Stride + x*4
					f.Pix[j], f.Pix[j+1], f.Pix[j+2] = 255, 255, 255
				}
			}
		}
		if dy, st := s.Add(f); st != addChanged || dy != 360 {
			t.Fatalf("第 %d 帧：dy=%d state=%v", i+1, dy, st)
		}
	}
	_, stats, err := s.Image()
	if err != nil {
		t.Fatal(err)
	}
	if stats.Footer != bot {
		t.Fatalf("跳过一次的表脚仍应是静止带：%d", stats.Footer)
	}
}

// 对不上位的帧（滚动动画中的一瞬、悬停高亮）不计入静止行的统计：否则每步的重试都会把
// 表脚「变过」的次数刷上去，表脚不再算静止带，每一帧都重复拼进成图（任务栏就是这样回来的）。
func TestStitchSkipsNoMatchInStats(t *testing.T) {
	page := synthPage(600, 6000, 37)
	const h, bot = 800, 90
	var s stitcher
	s.Add(noisyFooterFrame(page, 0, h, bot, 1))
	noise := rand.New(rand.NewSource(5))
	for i, y := range []int{360, 720, 1080} {
		for k := 0; k < 2; k++ { // 两次对不上的重试：满屏雪花
			junk := image.NewRGBA(image.Rect(0, 0, 600, h))
			for j := range junk.Pix {
				junk.Pix[j] = byte(noise.Intn(256))
			}
			if _, st := s.Add(junk); st != addNoMatch {
				t.Fatalf("雪花帧不该对上位：%v", st)
			}
		}
		if dy, st := s.Add(noisyFooterFrame(page, y, h, bot, i+2)); st != addChanged || dy != 360 {
			t.Fatalf("偏移 %d：dy=%d state=%v", y, dy, st)
		}
	}
	out, stats, err := s.Image()
	if err != nil {
		t.Fatal(err)
	}
	want := h + 1080
	if stats.Footer != bot || out.Bounds().Dy() != want {
		t.Fatalf("表脚 %d 应为 %d，成图高 %d 应为 %d", stats.Footer, bot, out.Bounds().Dy(), want)
	}
	if !rowsEqual(out, page, 0, 0, want-bot) {
		t.Fatal("内容部分应与页面一致（表脚只留一次）")
	}
}
