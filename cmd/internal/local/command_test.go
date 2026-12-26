package localcmd

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/zane-xin/sparq-protocol/plugin"
	"github.com/zane-xin/sparq-tool/internal/plugin/localplugins"
)

func TestLocalCommandSurface(t *testing.T) {
	command := New()
	if command.Use != "local" {
		t.Fatalf("command use = %q, want local", command.Use)
	}
	got := make([]string, 0, len(command.Commands()))
	for _, child := range command.Commands() {
		got = append(got, child.Name())
	}
	sort.Strings(got)
	want := []string{"check", "list", "sync"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("local commands = %v, want %v", got, want)
	}
}

func TestLocalListCommandReadsGoWorkPlugins(t *testing.T) {
	t.Setenv("GOWORK", "")
	root := t.TempDir()
	writeLocalCommandFile(t, filepath.Join(root, "go.work"), "use ./plugins/cms\n")
	writeLocalCommandFile(t, filepath.Join(root, "plugins", "cms", "plugin.yaml"), `apiVersion: sparq.io/v1
kind: Plugin
metadata:
  id: cms
  code: cms
  name: CMS
  version: 0.1.0
sparq:
  protocol: ">=0.1.0 <0.2.0"
`)
	writeLocalCommandFile(t, filepath.Join(root, "plugins", "cms", "go.mod"), "module example.com/cms\n")

	dir := filepath.Join(root, "plugins", "cms")
	writeLocalCommandFile(t, filepath.Join(dir, "manifest", "manifest.go"), "package manifest\nfunc Compose(a int)(int,error){return a,nil}")
	if err := localplugins.SaveIndex(dir, plugin.RuntimeLocal); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	command := newListCommand()
	command.SetOut(&output)
	command.SetArgs([]string{root})
	if err := command.Execute(); err != nil {
		t.Fatalf("local list command failed: %v", err)
	}
	if !strings.Contains(output.String(), "cms\t0.1.0\texample.com/cms\tplugins/cms") {
		t.Fatalf("command output = %s", output.String())
	}
}

func writeLocalCommandFile(t *testing.T, path string, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
}
