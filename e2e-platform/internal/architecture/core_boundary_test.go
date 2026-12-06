package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const concretePluginImportPrefix = "github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/plugins/"

// TestProperty1PlatformCoreHasNoConcretePluginKnowledge 把扩展边界变成机器守护的
// 不变式，而不是文档约定：平台核不认识任何具体 Test_Plugin、测试框架或目标平台。
func TestProperty1PlatformCoreHasNoConcretePluginKnowledge(t *testing.T) {
	root := e2ePlatformRoot(t)

	// 平台核的全部包。它们只能认识 testtarget 契约，不得出现具体目标/框架知识。
	corePackages := []string{
		"internal/app",
		"internal/artifactinput",
		"internal/jobstore",
		"internal/mcpfacade",
		"internal/platform",
		"internal/reportstore",
		"internal/testtarget",
	}
	// 具体测试目标或框架的字面知识。平台核里出现任意一个即违反零知识。
	forbiddenText := []string{
		"playwright",
		"electron",
		"appium",
		"xcuitest",
		"espresso",
		"macos-electron",
		"ditto",
		"plutil",
		"cfbundleexecutable",
		"info.plist",
	}

	for _, packagePath := range corePackages {
		dir := filepath.Join(root, packagePath)
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read core package %s: %v", packagePath, err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			content := strings.ToLower(string(data))
			for _, forbidden := range forbiddenText {
				if strings.Contains(content, forbidden) {
					t.Errorf("platform core file %s contains concrete target knowledge %q", path, forbidden)
				}
			}
			for _, imported := range importsInFile(t, path) {
				if strings.Contains(imported, "/internal/plugins/") {
					t.Errorf("platform core file %s imports concrete plugin %q", path, imported)
				}
			}
		}
	}

	// 全仓扫描：只有 cmd/e2e-platform/main.go 可以 import 具体 plugin。
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if entry.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			return nil
		}
		for _, imported := range importsInFile(t, path) {
			if !strings.HasPrefix(imported, concretePluginImportPrefix) {
				continue
			}
			relative, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			if filepath.ToSlash(relative) != "cmd/e2e-platform/main.go" {
				t.Errorf("concrete test plugins may only be assembled by cmd/e2e-platform/main.go, got %s", relative)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk e2e-platform: %v", err)
	}
}

func e2ePlatformRoot(t *testing.T) string {
	t.Helper()
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve test file")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(currentFile), "..", ".."))
}

func importsInFile(t *testing.T, path string) []string {
	t.Helper()
	parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("parse imports in %s: %v", path, err)
	}
	var imports []string
	ast.Inspect(parsed, func(node ast.Node) bool {
		if importSpec, ok := node.(*ast.ImportSpec); ok {
			imports = append(imports, strings.Trim(importSpec.Path.Value, `"`))
		}
		return true
	})
	return imports
}
