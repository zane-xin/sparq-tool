//go:build !windows

package updater

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	protocolrelease "github.com/zane-xin/sparq-protocol/release"
)

func TestExecuteStartsRuntimeAndAcceptsMatchingConfirmation(t *testing.T) {
	root := t.TempDir()
	artifact := testArtifact(t, root, protocolrelease.ArtifactRuntime, "release/bin/sparq")
	writeTestFile(t, artifact.TargetPath, "old")
	// 模拟快速启动的新宿主。更新器在启动进程之前就应完成待确认状态的写入。
	writeTestFile(t, artifact.SourcePath, `#!/bin/sh
set -e
grep -q '"status": "confirming"' "$2"
printf '{"id":"update-1","status":"completed"}' > "$2"
printf '{"format":"sparq.update.confirmation.v1","transaction_id":"update-1","confirmed_at":"2026-08-19T12:00:00Z"}' > "$1"
exec sleep 5
`)
	plan := testPlan(root, artifact)
	transactionPath := filepath.Join(filepath.Dir(plan.Process.ConfirmationPath), "transaction.json")
	plan.Process.Arguments = []string{plan.Process.ConfirmationPath, transactionPath}

	result, err := Execute(plan)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(result.RuntimePID, syscall.SIGKILL) })
	if body := readTestFile(t, transactionPath); !strings.Contains(body, `"status":"completed"`) {
		t.Fatalf("host result overwritten: %s", body)
	}
	if result.RuntimePID <= 0 || readTestFile(t, artifact.TargetPath)[:9] != "#!/bin/sh" {
		t.Fatalf("Execute() = %#v", result)
	}
}

func TestExecuteRollsBackWhenRuntimeExitsBeforeConfirmation(t *testing.T) {
	root := t.TempDir()
	artifact := testArtifact(t, root, protocolrelease.ArtifactRuntime, "release/bin/sparq")
	marker := filepath.Join(root, "restored-runtime.started")
	writeTestFile(t, artifact.TargetPath, "#!/bin/sh\nprintf restored > \"$1\"\n")
	writeTestFile(t, artifact.SourcePath, "#!/bin/sh\nexit 1\n")
	plan := testPlan(root, artifact)
	plan.Process.Arguments = []string{marker}

	if _, err := Execute(plan); err == nil || !strings.Contains(err.Error(), "exited before startup confirmation") ||
		strings.Contains(err.Error(), "did not exit") || errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("expected only the original startup failure, got %v", err)
	}
	if !strings.HasPrefix(readTestFile(t, artifact.TargetPath), "#!/bin/sh") {
		t.Fatal("startup failure did not restore previous runtime")
	}
	if _, err := os.Stat(filepath.Clean(artifact.SourcePath)); err != nil {
		t.Fatalf("failed runtime was not retained: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(filepath.Dir(plan.Process.ConfirmationPath), "transaction.json"))
	if err != nil {
		t.Fatal(err)
	}
	var transaction protocolrelease.UpdateTransaction
	if err := json.Unmarshal(body, &transaction); err != nil {
		t.Fatal(err)
	}
	if transaction.Status != protocolrelease.UpdateStatusRolledBack {
		t.Fatalf("transaction status = %s, want rolled_back", transaction.Status)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if body, readErr := os.ReadFile(marker); readErr == nil && string(body) == "restored" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("restored runtime was not restarted")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
