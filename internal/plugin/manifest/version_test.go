package manifest

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseVersionAndBump(t *testing.T) {
	current, err := ParseVersion("1.2.3-beta.1+build.7")
	if err != nil {
		t.Fatal(err)
	}
	if current.String() != "1.2.3-beta.1+build.7" {
		t.Fatalf("version = %s", current)
	}
	wants := map[string]string{"patch": "1.2.4", "minor": "1.3.0", "major": "2.0.0"}
	for kind, want := range wants {
		next, bumpErr := current.Bump(kind)
		if bumpErr != nil {
			t.Fatalf("Bump(%s): %v", kind, bumpErr)
		}
		if next.String() != want {
			t.Fatalf("Bump(%s) = %s, want %s", kind, next, want)
		}
	}
}

func TestParseVersionRejectsInvalidSemVer(t *testing.T) {
	for _, value := range []string{"1", "1.2", "01.2.3", "1.02.3", "1.2.03", "1.2.3-01", "1.2.3-", "1.2.3+", "v1.2.3", "1.2.3_4", " 1.2.3"} {
		if _, err := ParseVersion(value); err == nil {
			t.Fatalf("ParseVersion(%q) error = nil", value)
		}
	}
}

func TestUpdateVersionPreservesPackageMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plugin.json")
	body := `{"code":"cms","name":"CMS","version":"1.2.3","authors":[{"name":"Sparq Team"}],"docs_url":"https://example.com/cms","protocol":{"range":">=0.1.0 <0.2.0"}}`
	if err := os.WriteFile(path, []byte(body), 0o640); err != nil {
		t.Fatal(err)
	}
	target, err := ParseVersion("1.3.0-beta.1")
	if err != nil {
		t.Fatal(err)
	}
	previous, err := UpdateVersion(path, target)
	if err != nil {
		t.Fatal(err)
	}
	if previous != "1.2.3" {
		t.Fatalf("previous = %q", previous)
	}
	updated, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Version != target.String() || updated.Code != "cms" || updated.Name != "CMS" ||
		updated.DocsURL != "https://example.com/cms" || len(updated.Authors) != 1 ||
		updated.Authors[0].Name != "Sparq Team" || updated.Protocol.Range != ">=0.1.0 <0.2.0" {
		t.Fatalf("版本更新后插件信息不匹配: %+v", updated)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}
}
