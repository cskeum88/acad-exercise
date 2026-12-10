package rulefile_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"campusmobility/internal/adapter/rulefile"
)

func TestReadsRulesFileInFolder(t *testing.T) {
	dir := t.TempDir()
	src := rulefile.Source{Dir: dir}
	if _, _, err := src.Read(context.Background()); err == nil {
		t.Fatal("파일이 없으면 오류여야 함")
	}
	if err := os.WriteFile(filepath.Join(dir, rulefile.FileName), []byte("[time]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, mod, err := src.Read(context.Background())
	if err != nil || string(b) != "[time]\n" || mod.IsZero() {
		t.Fatalf("Read = %q, %v, %v", b, mod, err)
	}
}
