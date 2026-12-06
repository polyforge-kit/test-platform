package macoselectron

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
)

const maxSymlinkTargetBytes = 4096

func validateArtifactArchive(path string) error {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return fmt.Errorf("open artifact zip: %w", err)
	}
	defer archive.Close()
	if len(archive.File) == 0 {
		return fmt.Errorf("artifact zip is empty")
	}

	for _, member := range archive.File {
		if err := validateArchiveMember(member); err != nil {
			return fmt.Errorf("unsafe zip member %q: %w", member.Name, err)
		}
	}
	return nil
}

func validateArchiveMember(member *zip.File) error {
	name := member.Name
	if name == "" || strings.ContainsRune(name, '\x00') {
		return fmt.Errorf("empty or invalid path")
	}
	if strings.Contains(name, `\`) {
		return fmt.Errorf("backslash path separators are not allowed")
	}
	if strings.HasPrefix(name, "/") || filepath.IsAbs(name) || filepath.VolumeName(name) != "" {
		return fmt.Errorf("absolute paths are not allowed")
	}

	clean := pathpkg.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("path escapes the extraction root")
	}

	mode := member.Mode()
	if mode&os.ModeSymlink != 0 {
		return validateSymlinkMember(member, clean)
	}
	if !mode.IsDir() && !mode.IsRegular() {
		return fmt.Errorf("unsupported file type")
	}
	return nil
}

func validateSymlinkMember(member *zip.File, cleanName string) error {
	reader, err := member.Open()
	if err != nil {
		return fmt.Errorf("open symlink: %w", err)
	}
	defer reader.Close()

	targetBytes, err := io.ReadAll(io.LimitReader(reader, maxSymlinkTargetBytes+1))
	if err != nil {
		return fmt.Errorf("read symlink target: %w", err)
	}
	if len(targetBytes) == 0 || len(targetBytes) > maxSymlinkTargetBytes {
		return fmt.Errorf("symlink target is empty or too long")
	}
	target := string(targetBytes)
	if strings.ContainsRune(target, '\x00') {
		return fmt.Errorf("symlink target contains NUL")
	}
	if pathpkg.IsAbs(target) || filepath.IsAbs(target) || filepath.VolumeName(target) != "" {
		return fmt.Errorf("absolute symlink target is not allowed")
	}

	resolved := pathpkg.Clean(pathpkg.Join(pathpkg.Dir(cleanName), target))
	if resolved == ".." || strings.HasPrefix(resolved, "../") {
		return fmt.Errorf("symlink target escapes the extraction root")
	}
	return nil
}

func findSingleAppBundle(root string) (string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", fmt.Errorf("read extracted artifact: %w", err)
	}

	var appPaths []string
	for _, entry := range entries {
		if shouldIgnoreArchiveMetadata(entry.Name()) {
			continue
		}
		if entry.IsDir() && strings.HasSuffix(entry.Name(), ".app") {
			appPaths = append(appPaths, filepath.Join(root, entry.Name()))
			continue
		}
		return "", fmt.Errorf("artifact root contains unexpected entry %q", entry.Name())
	}
	if len(appPaths) != 1 {
		return "", fmt.Errorf("artifact must contain exactly one top-level .app bundle")
	}

	info, err := os.Lstat(appPaths[0])
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("app bundle is not a real directory")
	}
	return appPaths[0], nil
}

func shouldIgnoreArchiveMetadata(name string) bool {
	switch name {
	case ".DS_Store", "__MACOSX":
		return true
	default:
		return false
	}
}
