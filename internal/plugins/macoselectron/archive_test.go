package macoselectron

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

// zipMember 描述要写入测试 zip 的一个成员。
type zipMember struct {
	name     string
	content  string
	symlink  string // 非空则写成符号链接，content 被忽略
	dir      bool
}

func buildZip(t *testing.T, members []zipMember) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "artifact.zip")
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	defer file.Close()
	writer := zip.NewWriter(file)
	for _, member := range members {
		header := &zip.FileHeader{Name: member.name, Method: zip.Deflate}
		switch {
		case member.dir:
			header.Name = member.name
			header.SetMode(os.ModeDir | 0o755)
		case member.symlink != "":
			header.SetMode(os.ModeSymlink | 0o777)
		default:
			header.SetMode(0o644)
		}
		w, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatalf("create header %s: %v", member.name, err)
		}
		if member.symlink != "" {
			if _, err := w.Write([]byte(member.symlink)); err != nil {
				t.Fatalf("write symlink %s: %v", member.name, err)
			}
		} else if !member.dir {
			if _, err := w.Write([]byte(member.content)); err != nil {
				t.Fatalf("write %s: %v", member.name, err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return path
}

func TestValidateArtifactArchiveAcceptsSafeMembers(t *testing.T) {
	path := buildZip(t, []zipMember{
		{name: "Sample.app/Contents/Info.plist", content: "<plist/>"},
		{name: "Sample.app/Contents/MacOS/Sample", content: "binary"},
	})
	if err := validateArtifactArchive(path); err != nil {
		t.Fatalf("expected safe archive to pass, got %v", err)
	}
}

func TestValidateArtifactArchiveRejectsAbsolutePath(t *testing.T) {
	path := buildZip(t, []zipMember{{name: "/etc/passwd", content: "x"}})
	if err := validateArtifactArchive(path); err == nil {
		t.Fatal("expected absolute path member to be rejected")
	}
}

func TestValidateArtifactArchiveRejectsTraversal(t *testing.T) {
	path := buildZip(t, []zipMember{{name: "../../escape.txt", content: "x"}})
	if err := validateArtifactArchive(path); err == nil {
		t.Fatal("expected traversal member to be rejected")
	}
}

func TestValidateArtifactArchiveRejectsEscapingSymlink(t *testing.T) {
	path := buildZip(t, []zipMember{{name: "Sample.app/link", symlink: "../../../../etc/passwd"}})
	if err := validateArtifactArchive(path); err == nil {
		t.Fatal("expected escaping symlink to be rejected")
	}
}

func TestValidateArtifactArchiveRejectsEmpty(t *testing.T) {
	path := buildZip(t, nil)
	if err := validateArtifactArchive(path); err == nil {
		t.Fatal("expected empty archive to be rejected")
	}
}

func TestFindSingleAppBundle(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "Sample.app", "Contents"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	app, err := findSingleAppBundle(root)
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if filepath.Base(app) != "Sample.app" {
		t.Fatalf("unexpected app path: %s", app)
	}
}

func TestFindSingleAppBundleIgnoresMetadata(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "Sample.app"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "__MACOSX"), 0o755); err != nil {
		t.Fatalf("mkdir macosx: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".DS_Store"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write dsstore: %v", err)
	}
	if _, err := findSingleAppBundle(root); err != nil {
		t.Fatalf("expected metadata to be ignored, got %v", err)
	}
}

func TestFindSingleAppBundleRejectsZeroOrMany(t *testing.T) {
	// 零个
	empty := t.TempDir()
	if _, err := findSingleAppBundle(empty); err == nil {
		t.Fatal("expected zero .app to be rejected")
	}
	// 多个
	many := t.TempDir()
	for _, name := range []string{"A.app", "B.app"} {
		if err := os.MkdirAll(filepath.Join(many, name), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", name, err)
		}
	}
	if _, err := findSingleAppBundle(many); err == nil {
		t.Fatal("expected multiple .app to be rejected")
	}
}

func TestFindSingleAppBundleRejectsUnexpectedEntry(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "Sample.app"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "stray.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write stray: %v", err)
	}
	if _, err := findSingleAppBundle(root); err == nil {
		t.Fatal("expected unexpected top-level entry to be rejected")
	}
}
