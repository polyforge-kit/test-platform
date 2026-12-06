package artifactinput

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
	"pgregory.net/rapid"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func writeTempFile(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "artifact.bin")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write temp file: %v", err)
	}
	return path
}

func codeOf(t *testing.T, err error) string {
	t.Helper()
	var coded testtarget.CodedError
	if !errors.As(err, &coded) {
		t.Fatalf("error is not coded: %v", err)
	}
	return coded.ErrorCode()
}

func TestInspectRejectsBadSHA256Format(t *testing.T) {
	stager := New()
	path := writeTempFile(t, []byte("hello"))
	for _, bad := range []string{"", "xyz", "deadbeef"} {
		if _, err := stager.Inspect(path, bad); err == nil {
			t.Fatalf("expected %q to be rejected", bad)
		} else if codeOf(t, err) != testtarget.ErrorInvalidArgument {
			t.Fatalf("expected invalid_argument for %q, got %s", bad, codeOf(t, err))
		}
	}
}

func TestInspectMissingFile(t *testing.T) {
	stager := New()
	_, err := stager.Inspect(filepath.Join(t.TempDir(), "nope.bin"), sha256Hex([]byte("x")))
	if err == nil || codeOf(t, err) != testtarget.ErrorArtifactUnavailable {
		t.Fatalf("expected artifact_unavailable, got %v", err)
	}
}

func TestInspectRejectsSymlink(t *testing.T) {
	stager := New()
	dir := t.TempDir()
	real := filepath.Join(dir, "real.bin")
	if err := os.WriteFile(real, []byte("payload"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	link := filepath.Join(dir, "link.bin")
	if err := os.Symlink(real, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	_, err := stager.Inspect(link, sha256Hex([]byte("payload")))
	if err == nil || codeOf(t, err) != testtarget.ErrorArtifactUnavailable {
		t.Fatalf("expected artifact_unavailable for symlink, got %v", err)
	}
}

func TestInspectChecksumMismatch(t *testing.T) {
	stager := New()
	path := writeTempFile(t, []byte("payload"))
	_, err := stager.Inspect(path, sha256Hex([]byte("different")))
	if err == nil || codeOf(t, err) != testtarget.ErrorArtifactChecksumMismatch {
		t.Fatalf("expected artifact_checksum_mismatch, got %v", err)
	}
}

func TestInspectAndStageHappyPath(t *testing.T) {
	stager := New()
	data := []byte("the artifact bytes")
	path := writeTempFile(t, data)
	input, err := stager.Inspect(path, sha256Hex(data))
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if input.SizeBytes != int64(len(data)) || input.SHA256 != sha256Hex(data) {
		t.Fatalf("inspect result mismatch: %+v", input)
	}
	dest := filepath.Join(t.TempDir(), "staged", "artifact.bin")
	staged, err := stager.Stage(context.Background(), input, dest)
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	if staged.SHA256 != input.SHA256 || staged.SizeBytes != input.SizeBytes {
		t.Fatalf("staged mismatch: %+v", staged)
	}
	gotBytes, err := os.ReadFile(staged.Path)
	if err != nil {
		t.Fatalf("read staged: %v", err)
	}
	if string(gotBytes) != string(data) {
		t.Fatalf("staged content differs from source")
	}
}

// Property: 任意字节序列的 Inspect 摘要与 Stage 后摘要一致，且 staged 内容与源一致。
func TestPropertyStagePreservesSHA256(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		data := rapid.SliceOfN(rapid.Byte(), 1, 4096).Draw(rt, "data")
		stager := New()
		source := filepath.Join(t.TempDir(), "src.bin")
		if err := os.WriteFile(source, data, 0o600); err != nil {
			rt.Fatalf("write source: %v", err)
		}
		input, err := stager.Inspect(source, sha256Hex(data))
		if err != nil {
			rt.Fatalf("inspect: %v", err)
		}
		dest := filepath.Join(t.TempDir(), "dst.bin")
		staged, err := stager.Stage(context.Background(), input, dest)
		if err != nil {
			rt.Fatalf("stage: %v", err)
		}
		if staged.SHA256 != sha256Hex(data) {
			rt.Fatalf("staged SHA-256 mismatch")
		}
	})
}

// Property: 单字节翻转必然改变 SHA-256，使 Inspect 以 checksum_mismatch 拒绝。
func TestPropertySingleByteFlipBreaksChecksum(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		data := rapid.SliceOfN(rapid.Byte(), 1, 2048).Draw(rt, "data")
		index := rapid.IntRange(0, len(data)-1).Draw(rt, "index")
		original := sha256Hex(data)

		mutated := make([]byte, len(data))
		copy(mutated, data)
		mutated[index] ^= 0xFF
		if sha256Hex(mutated) == original {
			rt.Skip("flip produced identical bytes (impossible with xor 0xFF)")
		}

		stager := New()
		path := filepath.Join(t.TempDir(), "mutated.bin")
		if err := os.WriteFile(path, mutated, 0o600); err != nil {
			rt.Fatalf("write: %v", err)
		}
		_, err := stager.Inspect(path, original)
		if err == nil || codeOf(t, err) != testtarget.ErrorArtifactChecksumMismatch {
			rt.Fatalf("expected checksum mismatch after single-byte flip, got %v", err)
		}
	})
}
