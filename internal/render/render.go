// Package render turns a template version plus data into a PDF by running the
// bundled Typst compiler in a private temporary directory.
package render

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/team6083/doc-renderer/internal/metrics"
	"github.com/team6083/doc-renderer/internal/template"
)

var (
	// ErrBusy: no compile slot became free within the timeout.
	ErrBusy = errors.New("no render slot available")
	// ErrTimeout: compiling did not finish within the timeout.
	ErrTimeout = errors.New("render timed out")
	// ErrCanceled: the caller went away.
	ErrCanceled = errors.New("render canceled")
)

// CompileError is a failed compilation. It deliberately leaves out Typst's
// messages, which can quote the caller's data.
type CompileError struct {
	ExitCode int
	// File is a file of the template (or "" when the error is elsewhere, such
	// as in a package) and Line the line in it.
	File string
	Line int
}

func (e *CompileError) Error() string {
	return fmt.Sprintf("typst exited with %d (at %q line %d)", e.ExitCode, e.File, e.Line)
}

// Assets locates the Typst binary, fonts and packages.
type Assets struct{ Dir string }

func (a Assets) typst() string    { return filepath.Join(a.Dir, "bin", "typst") }
func (a Assets) fonts() string    { return filepath.Join(a.Dir, "fonts") }
func (a Assets) packages() string { return filepath.Join(a.Dir, "packages") }

// TextFonts are the files that must all have a glyph for a printed character.
func (a Assets) TextFonts() []string {
	return []string{
		filepath.Join(a.fonts(), "NotoSansCJKtc-Regular.otf"),
		filepath.Join(a.fonts(), "NotoSansCJKtc-Bold.otf"),
	}
}

// Options configures a Renderer.
type Options struct {
	Assets      Assets
	Timeout     time.Duration // waiting for a slot plus compiling
	Concurrency int
	Metrics     *metrics.Metrics
	// TempDir is where work directories are created; "" is the system default.
	TempDir string
}

// Renderer runs compilations, at most Concurrency at a time.
type Renderer struct {
	o     Options
	slots chan struct{}
}

const workDirPattern = "doc-renderer-*"

// New checks that Typst can be run and work directories can be created.
func New(o Options) (*Renderer, error) {
	fi, err := os.Stat(o.Assets.typst())
	if err != nil {
		return nil, fmt.Errorf("typst: %w", err)
	}
	if fi.IsDir() || fi.Mode()&0o111 == 0 {
		return nil, fmt.Errorf("typst: %s is not executable", o.Assets.typst())
	}
	if fi, err := os.Stat(o.Assets.packages()); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("typst packages: %s is not a directory", o.Assets.packages())
	}
	dir, err := os.MkdirTemp(o.TempDir, workDirPattern)
	if err != nil {
		return nil, fmt.Errorf("work directory: %w", err)
	}
	if err := os.Remove(dir); err != nil {
		return nil, fmt.Errorf("work directory: %w", err)
	}
	return &Renderer{o: o, slots: make(chan struct{}, o.Concurrency)}, nil
}

// Render compiles v with data, which must have passed v.Validate. The error is
// ErrBusy, ErrTimeout, ErrCanceled, a *CompileError, or an internal error that
// holds no caller data.
func (r *Renderer) Render(ctx context.Context, v *template.Version, data any) ([]byte, error) {
	version := strconv.Itoa(v.Number)
	pdf, took, err := r.render(ctx, v, data)
	if err != nil {
		r.o.Metrics.RenderFailures.WithLabelValues(v.Template, version, reason(err)).Inc()
		return nil, err
	}
	r.o.Metrics.RenderDuration.WithLabelValues(v.Template, version).Observe(took.Seconds())
	return pdf, nil
}

// Try renders v with its sample data at startup, exactly like a request but
// without counting it in the metrics.
func (r *Renderer) Try(v *template.Version, sample any) error {
	_, _, err := r.render(context.Background(), v, sample)
	return err
}

func reason(err error) string {
	var ce *CompileError
	switch {
	case errors.Is(err, ErrBusy):
		return "busy"
	case errors.Is(err, ErrTimeout):
		return "timeout"
	case errors.Is(err, ErrCanceled):
		return "canceled"
	case errors.As(err, &ce):
		return "compile_error"
	default:
		return "internal"
	}
}

func (r *Renderer) render(caller context.Context, v *template.Version, data any) ([]byte, time.Duration, error) {
	ctx, cancel := context.WithTimeout(caller, r.o.Timeout)
	defer cancel()

	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		if caller.Err() != nil {
			return nil, 0, ErrCanceled
		}
		return nil, 0, ErrBusy
	}

	start := time.Now()
	pdf, err := r.compile(ctx, v, data)
	if err != nil {
		switch {
		case caller.Err() != nil:
			err = ErrCanceled
		case ctx.Err() != nil:
			err = ErrTimeout
		}
		return nil, 0, err
	}
	return pdf, time.Since(start), nil
}

func (r *Renderer) compile(ctx context.Context, v *template.Version, data any) (pdf []byte, err error) {
	dir, err := os.MkdirTemp(r.o.TempDir, workDirPattern) // mode 0700
	if err != nil {
		return nil, err
	}
	defer func() {
		if rerr := os.RemoveAll(dir); rerr != nil && err == nil {
			pdf, err = nil, rerr
		}
	}()

	raw, err := template.Encode(data)
	if err != nil {
		return nil, errors.New("encode template data")
	}
	files := append([]template.File{{Path: template.DataFile, Data: raw}}, v.Files...)
	for _, f := range files {
		p := filepath.Join(dir, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(p, f.Data, 0o600); err != nil {
			return nil, err
		}
	}

	var stdout bytes.Buffer
	stderr := &limitedBuffer{max: 64 << 10}
	cmd := exec.CommandContext(ctx, r.o.Assets.typst(), "compile",
		"--root", dir,
		"--font-path", r.o.Assets.fonts(),
		"--ignore-system-fonts",
		"--package-path", r.o.Assets.packages(),
		// Never exists, so nothing is downloaded or picked up from a cache.
		"--package-cache-path", filepath.Join(dir, "no-package-cache"),
		"--diagnostic-format", "short",
		filepath.Join(dir, template.MainFile), "-")
	cmd.Dir = dir
	cmd.Env = []string{} // not nil: nil would inherit this process's environment
	cmd.Stdout, cmd.Stderr = &stdout, stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			file, line := locate(stderr.Bytes(), v)
			return nil, &CompileError{ExitCode: ee.ExitCode(), File: file, Line: line}
		}
		return nil, err
	}
	if !bytes.HasPrefix(stdout.Bytes(), []byte("%PDF-")) {
		return nil, errors.New("typst succeeded without producing a PDF")
	}
	return stdout.Bytes(), nil
}

var diagnosticRe = regexp.MustCompile(`(?m)^(.+?):(\d+):\d+: error: `)

// locate finds the position of the first error. Only names of the template's
// own files are returned: anything else in the output may be caller data.
func locate(stderr []byte, v *template.Version) (string, int) {
	m := diagnosticRe.FindSubmatch(stderr)
	if m == nil {
		return "", 0
	}
	for _, f := range v.Files {
		if string(m[1]) == f.Path {
			line, _ := strconv.Atoi(string(m[2]))
			return f.Path, line
		}
	}
	return "", 0
}

// limitedBuffer keeps the first max bytes and discards the rest.
// The buffer is not embedded: its ReadFrom method would bypass the limit.
type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Bytes() []byte { return b.buf.Bytes() }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}
