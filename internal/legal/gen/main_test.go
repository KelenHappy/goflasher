package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func writeFiles(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLicenseFilesIncludeNestedMaterial(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, "LICENSE", "README.md", "licenses.go", "a/font/LICENSE_Inter.txt", "glfw/LICENSE.md", "ico/LICENSE-reader",
		"testdata/LICENSE", "font/testdata/LICENSE", "cmd/tool/COPYING", "LICENSE.go")
	got, err := licenseFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"LICENSE", "glfw/LICENSE.md", "ico/LICENSE-reader", "a/font/LICENSE_Inter.txt"}
	if !slices.Equal(got, want) {
		t.Fatalf("licenseFiles() = %q, want %q", got, want)
	}
}

func TestModuleWithoutRootLicenseFails(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, "font/LICENSE.txt")
	g := generator{texts: t.TempDir()}
	if _, err := g.copyModuleLicenses(module{path: "example.com/m", dir: dir}); err == nil {
		t.Fatal("a module with only a nested license was accepted")
	}
}
