package factory_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildConfig_CIはテストを回しタグでparacell_factoryをリリースする(t *testing.T) {
	expected := map[string][]string{
		".github/workflows/test.yml":    {"pull_request:", "run: go build ./...", "run: go vet ./...", "run: go test ./..."},
		".github/workflows/release.yml": {"tags:\n      - \"v*\"", "run: go test ./...", "uses: goreleaser/goreleaser-action@", "args: release --clean"},
		".goreleaser.yml":               {"project_name: paracell-factory", "main: ./cmd/paracell-factory", "binary: paracell-factory", "{{ .Binary }}_{{ .Os }}_{{ .Arch }}"},
		".github/dependabot.yml":        {"package-ecosystem: gomod", "package-ecosystem: github-actions"},
	}
	for file, fragments := range expected {
		content, err := os.ReadFile(filepath.Join(moduleRoot, file))
		if err != nil {
			t.Fatal(err)
		}
		for _, fragment := range fragments {
			if !strings.Contains(string(content), fragment) {
				t.Errorf("%s does not contain %q", file, fragment)
			}
		}
	}
}

func TestBuildConfig_go_modのモジュールはparacell_factory(t *testing.T) {
	content, err := os.ReadFile(filepath.Join(moduleRoot, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}

	if first, _, _ := strings.Cut(string(content), "\n"); first != "module "+factoryModulePath {
		t.Fatalf("go.mod starts with %q, want module %s", first, factoryModulePath)
	}
}
