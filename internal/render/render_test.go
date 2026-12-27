package render_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/oned"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/team6083/doc-renderer/internal/metrics"
	"github.com/team6083/doc-renderer/internal/render"
	"github.com/team6083/doc-renderer/internal/template"
	tu "github.com/team6083/doc-renderer/internal/testutil"
)

type env struct {
	*render.Renderer
	metrics *metrics.Metrics
	tmp     string
}

func newRenderer(t *testing.T, assets render.Assets, timeout time.Duration, concurrency int) env {
	t.Helper()
	e := env{metrics: metrics.New(), tmp: t.TempDir()}
	r, err := render.New(render.Options{Assets: assets, Timeout: timeout, Concurrency: concurrency, Metrics: e.metrics, TempDir: e.tmp})
	if err != nil {
		t.Fatal(err)
	}
	e.Renderer = r
	return e
}

// assertClean fails when a work directory is left behind.
func (e env) assertClean(t *testing.T) {
	t.Helper()
	left, err := os.ReadDir(e.tmp)
	if err != nil || len(left) != 0 {
		t.Errorf("work directories left behind: %v %v", left, err)
	}
}

func (e env) failures(name, reason string) float64 {
	return testutil.ToFloat64(e.metrics.RenderFailures.WithLabelValues(name, "1", reason))
}

func data(t *testing.T, v *template.Version, fields map[string]any) any {
	t.Helper()
	var m map[string]any
	for _, f := range v.Files {
		if f.Path == "sample.json" {
			if err := json.Unmarshal(f.Data, &m); err != nil {
				t.Fatal(err)
			}
		}
	}
	for k, x := range fields {
		m[k] = x
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	d, err := template.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if errs := v.Validate(d); len(errs) > 0 {
		t.Fatalf("invalid test data: %+v", errs)
	}
	return d
}

func renderExample(t *testing.T, name string, fields map[string]any) []byte {
	t.Helper()
	e := newRenderer(t, tu.Assets(t), 30*time.Second, 1)
	v := tu.Examples(t).Find(name, 1)
	pdf, err := e.Render(context.Background(), v, data(t, v, fields))
	if err != nil {
		t.Fatal(err)
	}
	e.assertClean(t)
	return pdf
}

// tool runs a poppler program on the PDF.
func tool(t *testing.T, pdf []byte, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Stdin = bytes.NewReader(pdf)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s (from poppler-utils): %v", name, err)
	}
	return string(out)
}

// pages returns the text of each page without the zero-width spaces that the
// templates insert as break opportunities.
func pages(t *testing.T, pdf []byte) []string {
	t.Helper()
	text := strings.ReplaceAll(tool(t, pdf, "pdftotext", "-layout", "-", "-"), "\u200b", "")
	return strings.Split(strings.TrimSuffix(text, "\f"), "\f")
}

func TestReceiptHasTwoCopiesOnOnePage(t *testing.T) {
	longest := map[string]any{
		"number": strings.Repeat("W", 20), "className": strings.Repeat("班", 30), "payerName": strings.Repeat("W", 50),
		"itemName": strings.Repeat("測", 100), "amount": "999999999999",
	}
	for name, fields := range map[string]map[string]any{"sample": nil, "longest": longest} {
		pp := pages(t, renderExample(t, "receipt", fields))
		if len(pp) != 1 {
			t.Fatalf("%s: %d pages", name, len(pp))
		}
		for s, want := range map[string]int{
			"收據 RECEIPT": 2, "付款人": 2, "班級": 2, "款項": 2, "元整": 2, "收款人簽名": 2, "2026 年": 2, "收執聯": 1, "存根聯": 1,
		} {
			if n := strings.Count(pp[0], s); n != want {
				t.Errorf("%s: %q appears %d times, want %d:\n%s", name, s, n, want, pp[0])
			}
		}
		if a, b := strings.Index(pp[0], "收執聯"), strings.Index(pp[0], "存根聯"); a > b {
			t.Errorf("%s: the copies are in the wrong order:\n%s", name, pp[0])
		}
		// The text must end above the signature line in both copies.
		if a, b := strings.Index(pp[0], "元整"), strings.Index(pp[0], "收款人簽名"); a > b {
			t.Errorf("%s: text runs into the signature line:\n%s", name, pp[0])
		}
	}
	if s := pages(t, renderExample(t, "receipt", map[string]any{"amount": "1234567"}))[0]; !strings.Contains(s, "$1,234,567 ") {
		t.Errorf("no thousands separators:\n%s", s)
	}
}

func TestReceiptWithoutClassName(t *testing.T) {
	e := newRenderer(t, tu.Assets(t), 30*time.Second, 1)
	v := tu.Examples(t).Find("receipt", 1)
	d := data(t, v, nil).(map[string]any)
	delete(d, "className")
	if errs := v.Validate(d); len(errs) > 0 {
		t.Fatalf("className is not optional: %+v", errs)
	}
	pdf, err := e.Render(context.Background(), v, d)
	if err != nil {
		t.Fatal(err)
	}
	if s := pages(t, pdf)[0]; strings.Contains(s, "班級") {
		t.Errorf("the row is printed without a value:\n%s", s)
	}
}

// raster draws the first page in gray at the given resolution.
func raster(t *testing.T, pdf []byte, dpi int) *image.Gray {
	t.Helper()
	// A PGM file: a short header, then one byte per pixel.
	out := tool(t, pdf, "pdftoppm", "-r", strconv.Itoa(dpi), "-gray", "-singlefile", "-")
	var w, h int
	if _, err := fmt.Sscanf(out, "P5\n%d %d\n255\n", &w, &h); err != nil || len(out) < w*h {
		t.Fatalf("unexpected image: %v", err)
	}
	return &image.Gray{Pix: []byte(out[len(out)-w*h:]), Stride: w, Rect: image.Rect(0, 0, w, h)}
}

func TestReceiptBarcode(t *testing.T) {
	const dpi = 508 // 20 pixels per millimeter
	const mm = 20
	// Eight digits give the widest bars, 20 mixed characters the narrowest.
	for _, number := range []string{"TEST-2501-001", "ABCDEFGH", "01234567", "01234567890123456789", "ABCDEFGHIJKLMNOP-0Z9"} {
		t.Run(number, func(t *testing.T) {
			t.Parallel()
			pdf := renderExample(t, "receipt", map[string]any{"number": number})
			page := raster(t, pdf, dpi)
			dark := func(x, y int) bool { return page.GrayAt(x, y).Y < 128 }

			// Like a phone camera with few pixels per bar.
			low := raster(t, pdf, 150)
			for name, top := range map[string]int{"upper": 0, "lower": low.Bounds().Dy() / 2} {
				w := low.Bounds().Dx()
				half := low.SubImage(image.Rect(w/2-w/20, top, w, top+low.Bounds().Dy()/8))
				bmp, err := gozxing.NewBinaryBitmapFromImage(half)
				if err != nil {
					t.Fatal(err)
				}
				res, err := oned.NewCode128Reader().Decode(bmp, nil)
				if err != nil {
					t.Errorf("%s, %s copy: %v", number, name, err)
				} else if res.GetText() != number {
					t.Errorf("%s copy: barcode reads %q, want %q", name, res.GetText(), number)
				}
			}

			// A line through the bars, 18 mm below the top edge of the page.
			w, y := page.Bounds().Dx(), 18*mm
			left, right := -1, -1
			for x := range w {
				if dark(x, y) {
					if left < 0 {
						left = x
					}
					right = x + 1
				}
			}
			if left < 0 {
				t.Errorf("%s: no barcode found", number)
				return
			}
			if width := right - left; width < 80*mm-5 || width > 80*mm+5 {
				t.Errorf("%s: %.2f mm wide, want 80", number, float64(width)/mm)
			}
			top, bottom := y, y
			for dark(left+1, top-1) {
				top--
			}
			for dark(left+1, bottom) {
				bottom++
			}
			if height := bottom - top; height < 15*mm {
				t.Errorf("%s: bars are %.2f mm high, want at least 15", number, float64(height)/mm)
			}
			// Every Code 128 symbol starts with a bar of two modules.
			start := left
			for dark(start, y) {
				start++
			}
			if module := float64(start-left) / 2; module*10 > 11*mm {
				t.Errorf("%s: 11 mm is less than ten times the narrowest bar, %.2f mm", number, module/mm)
			}
			if right+11*mm > w {
				t.Errorf("%s: less than 11 mm to the edge of the paper", number)
				return
			}
			for y := top; y < bottom; y++ {
				for d := 2; d <= 11*mm; d++ {
					if dark(left-d, y) || dark(right-1+d, y) {
						t.Fatalf("%s: something is printed %.2f mm beside the barcode", number, float64(d)/mm)
					}
				}
			}
		})
	}
}

func TestTryReportsErrorsWithoutCountingThem(t *testing.T) {
	good := newRenderer(t, tu.Assets(t), 30*time.Second, 1)
	v := tu.Examples(t).Find("receipt", 1)
	if err := good.Try(v, data(t, v, nil)); err != nil {
		t.Fatal(err)
	}
	good.assertClean(t)
	bad := newRenderer(t, tu.FakeTypst(t, "exit 3"), 5*time.Second, 1)
	var ce *render.CompileError
	if err := bad.Try(v, data(t, v, nil)); !errors.As(err, &ce) {
		t.Fatalf("err = %v", err)
	}
	if n := testutil.CollectAndCount(good.metrics.RenderDuration) + testutil.CollectAndCount(bad.metrics.RenderFailures); n != 0 {
		t.Errorf("startup renders are counted: %d series", n)
	}
}

func TestBorrowRequestPaging(t *testing.T) {
	for _, n := range []int{1, 20, 100} {
		items := make([]any, n)
		for i := range items {
			items[i] = map[string]any{"name": fmt.Sprintf("測試物品%d", i+1), "quantity": 3, "partNumber": strings.Repeat("LONG-PART-NUMBER", 4)}
		}
		pp := pages(t, renderExample(t, "borrow-request", map[string]any{"items": items}))
		if (n == 1) != (len(pp) == 1) {
			t.Errorf("%d items: %d pages", n, len(pp))
		}
		all := strings.Join(pp, "")
		for i, p := range pp {
			if want := fmt.Sprintf("第 %d 頁／共 %d 頁", i+1, len(pp)); !strings.Contains(p, want) {
				t.Errorf("%d items, page %d lacks %q", n, i+1, want)
			}
			if strings.Contains(p, "測試物品") && !strings.Contains(p, "品名") {
				t.Errorf("%d items, page %d has no table header", n, i+1)
			}
		}
		// pdftotext guesses whether the gap between Chinese and digits is a space.
		all = strings.ReplaceAll(all, " ", "")
		if !strings.Contains(all, fmt.Sprintf("共%d項", n)) || !strings.Contains(all, fmt.Sprintf("測試物品%d", n)) {
			t.Errorf("%d items: total or last item is missing", n)
		}
	}
}

func TestDataIsPrintedLiterally(t *testing.T) {
	const s = `#read("/etc/passwd") *x* _y_ $a$ "q" 'r' \ <b> & @z // = [w] ~ -- `
	items := []any{map[string]any{"name": strings.TrimSpace(s), "quantity": 1}}
	text := strings.Join(pages(t, renderExample(t, "borrow-request", map[string]any{"note": s, "items": items})), "")
	if !strings.Contains(text, strings.TrimSpace(s)) {
		t.Errorf("note is not literal:\n%s", text)
	}
	if s := pages(t, renderExample(t, "borrow-request", map[string]any{"note": " "}))[0]; !strings.Contains(s, "無") {
		t.Errorf("empty note is not printed as 無:\n%s", s)
	}
}

func TestPartNumbersCanBeCopiedFromThePDF(t *testing.T) {
	if s := tool(t, renderExample(t, "borrow-request", nil), "pdftotext", "-layout", "-", "-"); !strings.Contains(s, "EX-23-P-0401") || !strings.Contains(s, "0900-000-000") {
		t.Errorf("part number or phone number is broken up:\n%s", s)
	}
}

func TestSameDataGivesTheSameBytes(t *testing.T) {
	a := renderExample(t, "borrow-request", nil)
	time.Sleep(1100 * time.Millisecond) // PDF dates have a resolution of one second
	if !bytes.Equal(a, renderExample(t, "borrow-request", nil)) {
		t.Error("rendering twice gave different files")
	}
}

func TestSuccessIsObserved(t *testing.T) {
	e := newRenderer(t, tu.Assets(t), 30*time.Second, 1)
	v := tu.Examples(t).Find("receipt", 1)
	if _, err := e.Render(context.Background(), v, data(t, v, nil)); err != nil {
		t.Fatal(err)
	}
	if n := testutil.CollectAndCount(e.metrics.RenderDuration); n != 1 {
		t.Errorf("%d duration series", n)
	}
}

// alive reports whether the process whose id is in file still runs.
func alive(t *testing.T, file string) bool {
	t.Helper()
	pid, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	_, err = os.Stat("/proc/" + strings.TrimSpace(string(pid)))
	return err == nil
}

func hanging(t *testing.T) (render.Assets, string) {
	pid := filepath.Join(t.TempDir(), "pid")
	return tu.FakeTypst(t, "echo $$ > "+pid+"; exec /bin/sleep 60"), pid
}

func waitFor(t *testing.T, file string) {
	t.Helper()
	for range 500 {
		if b, err := os.ReadFile(file); err == nil && len(b) > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the compiler was not started")
}

func TestTimeoutKillsTheCompiler(t *testing.T) {
	assets, pid := hanging(t)
	e := newRenderer(t, assets, 500*time.Millisecond, 1)
	v := tu.Examples(t).Find("receipt", 1)
	if _, err := e.Render(context.Background(), v, data(t, v, nil)); !errors.Is(err, render.ErrTimeout) {
		t.Fatalf("err = %v", err)
	}
	if alive(t, pid) {
		t.Error("the compiler still runs")
	}
	e.assertClean(t)
	if e.failures("receipt", "timeout") != 1 {
		t.Error("the timeout is not counted")
	}
}

func TestCallerDisconnectKillsTheCompiler(t *testing.T) {
	assets, pid := hanging(t)
	e := newRenderer(t, assets, 30*time.Second, 1)
	v := tu.Examples(t).Find("receipt", 1)
	d := data(t, v, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		waitFor(t, pid)
		cancel()
	}()
	if _, err := e.Render(ctx, v, d); !errors.Is(err, render.ErrCanceled) {
		t.Fatalf("err = %v", err)
	}
	if alive(t, pid) {
		t.Error("the compiler still runs")
	}
	e.assertClean(t)
}

func TestBusyWhenNoSlotIsFree(t *testing.T) {
	assets, pid := hanging(t)
	e := newRenderer(t, assets, time.Second, 1)
	v := tu.Examples(t).Find("receipt", 1)
	d := data(t, v, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	wg.Go(func() { _, _ = e.Render(ctx, v, d) })
	waitFor(t, pid)
	// Waits for less time than the running render still has.
	short, stop := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer stop()
	if _, err := e.Render(short, v, d); !errors.Is(err, render.ErrCanceled) {
		t.Errorf("caller gave up while waiting: err = %v", err)
	}
	cancel()
	wg.Wait()

	// Two hanging renders: the second gets the slot too late to be useful or
	// not at all, never a result.
	errs := make(chan error, 2)
	for range 2 {
		wg.Go(func() { _, err := e.Render(context.Background(), v, d); errs <- err })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if !errors.Is(err, render.ErrBusy) && !errors.Is(err, render.ErrTimeout) {
			t.Errorf("err = %v", err)
		}
	}
	e.assertClean(t)
}

func TestSlotIsReleasedAfterFailure(t *testing.T) {
	e := newRenderer(t, tu.FakeTypst(t, "exit 3"), 5*time.Second, 1)
	v := tu.Examples(t).Find("receipt", 1)
	for range 3 {
		var ce *render.CompileError
		if _, err := e.Render(context.Background(), v, data(t, v, nil)); !errors.As(err, &ce) || ce.ExitCode != 3 {
			t.Fatalf("err = %v", err)
		}
	}
	if e.failures("receipt", "compile_error") != 3 {
		t.Error("failures are not counted")
	}
}

func TestCompilerDoesNotInheritTheEnvironment(t *testing.T) {
	t.Setenv("DR_SECRET", "SECRET-VALUE")
	out := filepath.Join(t.TempDir(), "env")
	e := newRenderer(t, tu.FakeTypst(t, "/usr/bin/env > "+out+"; echo %PDF-1.7"), 5*time.Second, 1)
	v := tu.Examples(t).Find("receipt", 1)
	if _, err := e.Render(context.Background(), v, data(t, v, nil)); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil || strings.Contains(string(b), "SECRET") || strings.Contains(string(b), "HOME=") {
		t.Fatalf("%v: %s", err, b)
	}
}

func loadOne(t *testing.T, main string, extra map[string]string) *template.Version {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"template.json": `{"name":"N","description":"D"}`, "main.typ": main, "sample.json": `{"a":"x"}`,
		"schema.json": `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","additionalProperties":false,"properties":{"a":{"type":"string"}}}`,
	}
	for k, x := range extra {
		files[k] = x
	}
	for name, content := range files {
		p := filepath.Join(root, "x", "v1", name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c, err := template.Load(root, tu.Glyphs(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	return c.Find("x", 1)
}

func TestCompileErrorsCarryNoData(t *testing.T) {
	lib := "\n#let fail(x) = panic(x)"
	for name, tc := range map[string]struct {
		main, file string
		line       int
	}{
		"main":            {"\n\n#panic(json(\"data.json\").a)", "main.typ", 3},
		"imported file":   {"#import \"lib/f.typ\": fail\n#fail(json(\"data.json\").a)", "lib/f.typ", 2},
		"missing package": {"#import \"@preview/nope:1.0.0\": x", "main.typ", 1},
		"outside root":    {"#read(\"/../../../etc/passwd\")", "main.typ", 1},
	} {
		v := loadOne(t, tc.main, map[string]string{"lib/f.typ": lib})
		e := newRenderer(t, tu.Assets(t), 30*time.Second, 1)
		_, err := e.Render(context.Background(), v, data(t, v, map[string]any{"a": "SECRET\nother.typ:7:1: error: SECRET"}))
		var ce *render.CompileError
		if !errors.As(err, &ce) || ce.ExitCode != 1 || ce.File != tc.file || ce.Line != tc.line {
			t.Errorf("%s: %+v (%v)", name, ce, err)
		}
		if err != nil && strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: error quotes data: %v", name, err)
		}
		e.assertClean(t)
	}
}

func TestNewChecksAssets(t *testing.T) {
	if _, err := render.New(render.Options{Assets: render.Assets{Dir: t.TempDir()}, Concurrency: 1}); err == nil {
		t.Error("missing typst was accepted")
	}
	if _, err := render.New(render.Options{Assets: tu.FakeTypst(t, ""), Concurrency: 1, TempDir: "/does/not/exist"}); err == nil {
		t.Error("unusable work directory was accepted")
	}
}
