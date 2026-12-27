package main

import (
	"bytes"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/team6083/doc-renderer/internal/testutil"
)

// The test binary doubles as the program: with DR_TEST_RUN_MAIN=1 it runs
// main() instead of the tests, so the real process exit status can be checked.
func TestMain(m *testing.M) {
	if os.Getenv("DR_TEST_RUN_MAIN") == "1" {
		assetsDir = testutil.RepoPath(".assets")
		main()
		return
	}
	os.Exit(m.Run())
}

func runMain(t *testing.T, env ...string) (int, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append([]string{"DR_TEST_RUN_MAIN=1", "PATH=" + os.Getenv("PATH")}, env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), stderr.String()
	}
	if err != nil {
		t.Fatal(err)
	}
	return 0, stderr.String()
}

func TestInvalidConfigurationListsEverythingAndExitsOne(t *testing.T) {
	code, stderr := runMain(t, "LOG_LEVEL=loud", "RENDER_CONCURRENCY=0")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	for _, want := range []string{"OIDC_ISSUER", "OIDC_AUDIENCE", "TEMPLATES_DIR", "LOG_LEVEL", "RENDER_CONCURRENCY"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr does not mention %s:\n%s", want, stderr)
		}
	}
}

func TestPortInUseExitsOne(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	code, stderr := runMain(t, append(validEnv(t), "LISTEN_ADDR="+ln.Addr().String(), "METRICS_LISTEN_ADDR=off")...)
	if code != 1 || !strings.Contains(stderr, "listen on") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestInvalidTemplatesExitOne(t *testing.T) {
	testutil.Assets(t)
	dir := t.TempDir()
	for _, d := range []string{"a/v1", "b/v1"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	code, stderr := runMain(t, append(validEnv(t), "TEMPLATES_DIR="+dir)...)
	if code != 1 || !strings.Contains(stderr, "a/v1: schema.json is missing") || !strings.Contains(stderr, "b/v1: main.typ is missing") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

// A template that passes every check but does not compile must stop the service
// at startup, listed together with the problems of other templates.
func TestTemplateThatDoesNotCompileExitsOne(t *testing.T) {
	testutil.Assets(t)
	dir := t.TempDir()
	for name, content := range map[string]string{
		"template.json": `{"name":"N","description":"D"}`, "sample.json": `{"a":"SAMPLE"}`,
		"main.typ":    "\n#panic(json(\"data.json\").a)",
		"schema.json": `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","additionalProperties":false,"properties":{"a":{"type":"string"}}}`,
	} {
		for _, tmpl := range []string{"broken", "incomplete"} {
			if tmpl == "incomplete" && name == "main.typ" {
				continue
			}
			p := filepath.Join(dir, tmpl, "v1", name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	code, stderr := runMain(t, append(validEnv(t), "TEMPLATES_DIR="+dir)...)
	if code != 1 || !strings.Contains(stderr, `broken/v1: rendering sample.json failed: typst exited with 1 (at "main.typ" line 2)`) ||
		!strings.Contains(stderr, "incomplete/v1: main.typ is missing") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if strings.Contains(stderr, "SAMPLE") {
		t.Errorf("stderr quotes data: %s", stderr)
	}
}

func validEnv(t *testing.T) []string {
	t.Helper()
	return []string{
		"OIDC_ISSUER=https://idp.example.test/realms/x",
		"OIDC_AUDIENCE=doc-renderer-api",
		"TEMPLATES_DIR=" + testutil.ExampleTemplates(),
	}
}
