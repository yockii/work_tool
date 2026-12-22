package officeconv

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKindOf(t *testing.T) {
	cases := map[string]Kind{"a.DOCX": KindWriter, "b.wps": KindWriter, "c.xlsx": KindSheet, "d.et": KindSheet,
		"e.pptx": KindSlides, "f.pdf": KindNone, "g": KindNone}
	for f, want := range cases {
		if got := KindOf(f); got != want {
			t.Errorf("KindOf(%q) = %v，期望 %v", f, got, want)
		}
	}
	if !Supported("报价.xls") || Supported("发票.pdf") {
		t.Error("Supported 判断错误")
	}
}

func writeZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	f.Close()
}

// 最小的 docx：一段中文。
func writeDocx(t *testing.T, path string) {
	writeZip(t, path, map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>报价单测试</w:t></w:r></w:p><w:p><w:r><w:br w:type="page"/></w:r></w:p><w:p><w:r><w:t>第二页</w:t></w:r></w:p></w:body></w:document>`,
	})
}

// 最小的 xlsx：一张表两格。
func writeXlsx(t *testing.T, path string) {
	writeZip(t, path, map[string]string{
		"[Content_Types].xml":        `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`,
		"_rels/.rels":                `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
		"xl/workbook.xml":            `<?xml version="1.0" encoding="UTF-8"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="报价" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/worksheets/sheet1.xml":   `<?xml version="1.0" encoding="UTF-8"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>品名</t></is></c><c r="B1"><v>128.5</v></c></row></sheetData></worksheet>`,
	})
}

// 用本机每个可用的办公软件分别转一遍（会在后台启动 Office/WPS/LibreOffice，需显式开启）。
func TestEnginesConvert(t *testing.T) {
	if os.Getenv("WORK_TOOL_OFFICE_TEST") != "1" {
		t.Skip("设置 WORK_TOOL_OFFICE_TEST=1 运行（会在后台启动本机的办公软件）")
	}
	es := engines()
	if len(es) == 0 {
		t.Skip("本机没有办公软件")
	}
	dir := t.TempDir()
	docx := filepath.Join(dir, "报价.docx")
	xlsx := filepath.Join(dir, "清单.xlsx")
	writeDocx(t, docx)
	writeXlsx(t, xlsx)
	for _, e := range es {
		for _, src := range []string{docx, xlsx} {
			dst := filepath.Join(dir, e.name+"-"+filepath.Base(src)+".pdf")
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			start := time.Now()
			err := e.convert(ctx, KindOf(src), src, dst)
			cancel()
			if err != nil {
				t.Errorf("%s 转换 %s 失败：%v", e.name, filepath.Base(src), err)
				continue
			}
			fi, err := os.Stat(dst)
			if err != nil || fi.Size() < 500 {
				t.Errorf("%s 转换 %s 没有有效输出", e.name, filepath.Base(src))
				continue
			}
			t.Logf("%s：%s → %d 字节，%v", e.name, filepath.Base(src), fi.Size(), time.Since(start).Round(time.Millisecond))
		}
	}
}

// ToPDF 的缓存：第二次直接命中；文件修改后重新转换。
func TestToPDFCache(t *testing.T) {
	if os.Getenv("WORK_TOOL_OFFICE_TEST") != "1" {
		t.Skip("设置 WORK_TOOL_OFFICE_TEST=1 运行（会在后台启动本机的办公软件）")
	}
	if len(engines()) == 0 {
		t.Skip("本机没有办公软件")
	}
	src := filepath.Join(t.TempDir(), "清单.xlsx")
	writeXlsx(t, src)
	pdf, eng, err := ToPDF(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(pdf)
	if eng == "缓存" {
		t.Fatal("首次转换不应命中缓存")
	}
	pdf2, eng2, err := ToPDF(context.Background(), src)
	if err != nil || pdf2 != pdf || eng2 != "缓存" {
		t.Errorf("第二次应命中缓存: %s %s %v", pdf2, eng2, err)
	}
	later := time.Now().Add(time.Minute)
	os.Chtimes(src, later, later)
	pdf3, eng3, err := ToPDF(context.Background(), src)
	if err != nil || pdf3 == pdf || eng3 == "缓存" {
		t.Errorf("文件修改后应重新转换: %s %s %v", pdf3, eng3, err)
	}
	os.Remove(pdf3)
}

func TestToPDFUnsupported(t *testing.T) {
	if _, _, err := ToPDF(context.Background(), "a.pdf"); err == nil {
		t.Error("pdf 不应交给办公软件")
	}
}

// 多张表的 xlsx：每张表 rows 行；state 为空、hidden 或 veryHidden。
type testSheet struct {
	name, state string
	rows        int
	landscape   bool
}

func writeWorkbook(t *testing.T, path string, sheets []testSheet) {
	const head = `<?xml version="1.0" encoding="UTF-8"?>`
	const rns = `http://schemas.openxmlformats.org/officeDocument/2006/relationships`
	files := map[string]string{
		"_rels/.rels": head + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="` + rns + `/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
	}
	var types, list, rels strings.Builder
	for i, s := range sheets {
		n := i + 1
		fmt.Fprintf(&types, `<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, n)
		state := ""
		if s.state != "" {
			state = ` state="` + s.state + `"`
		}
		fmt.Fprintf(&list, `<sheet name="%s" sheetId="%d"%s r:id="rId%d"/>`, s.name, n, state, n)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="%s/worksheet" Target="worksheets/sheet%d.xml"/>`, n, rns, n)
		var rows strings.Builder
		for r := 1; r <= s.rows; r++ {
			fmt.Fprintf(&rows, `<row r="%d"><c r="A%d" t="inlineStr"><is><t>%s-%d</t></is></c><c r="B%d"><v>%d</v></c></row>`, r, r, s.name, r, r, r*10)
		}
		setup := ""
		if s.landscape {
			setup = `<pageSetup paperSize="9" orientation="landscape"/>`
		}
		files[fmt.Sprintf("xl/worksheets/sheet%d.xml", n)] = head + `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` + rows.String() + `</sheetData>` + setup + `</worksheet>`
	}
	files["[Content_Types].xml"] = head + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` + types.String() + `</Types>`
	files["xl/workbook.xml"] = head + `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="` + rns + `"><sheets>` + list.String() + `</sheets></workbook>`
	files["xl/_rels/workbook.xml.rels"] = head + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + rels.String() + `</Relationships>`
	writeZip(t, path, files)
}

// 逐张工作表导出：隐藏的不列出，空表标为没有内容，第二次命中缓存。
func TestSheetsToPDF(t *testing.T) {
	if os.Getenv("WORK_TOOL_OFFICE_TEST") != "1" {
		t.Skip("设置 WORK_TOOL_OFFICE_TEST=1 运行（会在后台启动本机的办公软件）")
	}
	dir := os.Getenv("WORK_TOOL_OFFICE_DIR") // 可指定目录以保留样例文件
	if dir == "" {
		dir = t.TempDir()
	}
	src := filepath.Join(dir, "多表.xlsx")
	writeWorkbook(t, src, []testSheet{{"报价", "", 20, false}, {"明细", "", 130, false}, {"空表", "", 0, false},
		{"隐藏", "hidden", 5, false}, {"深隐藏", "veryHidden", 5, false}, {"汇总", "", 10, true}})
	start := time.Now()
	sheets, eng, err := SheetsToPDF(context.Background(), src)
	if errors.Is(err, ErrNoSheets) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s：%v", eng, time.Since(start).Round(time.Millisecond))
	var got []string
	for _, s := range sheets {
		got = append(got, fmt.Sprintf("%s:%v", s.Name, s.PDF != ""))
	}
	if want := "报价:true 明细:true 空表:false 汇总:true"; strings.Join(got, " ") != want {
		t.Errorf("工作表 = %v，期望 %s", got, want)
	}
	if _, eng, err := SheetsToPDF(context.Background(), src); err != nil || eng != "缓存" {
		t.Errorf("第二次应命中缓存: %s %v", eng, err)
	}
}
