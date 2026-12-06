package artifactinput

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/xt-line/polyforge-kit/test-platform/e2e-platform/internal/testtarget"
)

type Stager struct{}

func New() *Stager {
	return &Stager{}
}

func (s *Stager) Inspect(path, expectedSHA256 string) (testtarget.ArtifactInput, error) {
	expected := strings.ToLower(strings.TrimSpace(expectedSHA256))
	if len(expected) != sha256.Size*2 {
		return testtarget.ArtifactInput{}, invalid("artifact_sha256 must be 64 hexadecimal characters")
	}
	if _, err := hex.DecodeString(expected); err != nil {
		return testtarget.ArtifactInput{}, invalid("artifact_sha256 must be 64 hexadecimal characters")
	}

	absolute, err := filepath.Abs(strings.TrimSpace(path))
	if err != nil {
		return testtarget.ArtifactInput{}, unavailable("artifact path is invalid", err)
	}
	info, err := os.Lstat(absolute)
	if err != nil {
		return testtarget.ArtifactInput{}, unavailable("artifact is not accessible", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return testtarget.ArtifactInput{}, unavailable("artifact must be a regular file, not a symlink", nil)
	}
	if info.Size() <= 0 {
		return testtarget.ArtifactInput{}, unavailable("artifact must not be empty", nil)
	}
	actual, err := fileSHA256(absolute)
	if err != nil {
		return testtarget.ArtifactInput{}, unavailable("artifact could not be read", err)
	}
	if actual != expected {
		return testtarget.ArtifactInput{}, &testtarget.TestError{
			Code:    testtarget.ErrorArtifactChecksumMismatch,
			Message: "artifact SHA-256 does not match artifact_sha256",
		}
	}
	return testtarget.ArtifactInput{
		SourcePath:     absolute,
		SizeBytes:      info.Size(),
		SHA256:         actual,
		ExpectedSHA256: expected,
	}, nil
}

func (s *Stager) Stage(ctx context.Context, input testtarget.ArtifactInput, destination string) (testtarget.Artifact, error) {
	if err := ctx.Err(); err != nil {
		return testtarget.Artifact{}, err
	}
	absolute, err := filepath.Abs(destination)
	if err != nil {
		return testtarget.Artifact{}, &testtarget.TestError{
			Code:    testtarget.ErrorInternal,
			Message: "staged artifact path is invalid",
			Cause:   err,
		}
	}
	if err := os.MkdirAll(filepath.Dir(absolute), 0o700); err != nil {
		return testtarget.Artifact{}, &testtarget.TestError{
			Code:    testtarget.ErrorInternal,
			Message: "could not create artifact staging directory",
			Cause:   err,
		}
	}

	source, err := os.Open(input.SourcePath)
	if err != nil {
		return testtarget.Artifact{}, unavailable("artifact is not accessible", err)
	}
	defer source.Close()
	sourceInfo, err := source.Stat()
	if err != nil || !sourceInfo.Mode().IsRegular() {
		return testtarget.Artifact{}, unavailable("artifact must be a regular file", err)
	}

	temp, err := os.CreateTemp(filepath.Dir(absolute), ".artifact-*.tmp")
	if err != nil {
		return testtarget.Artifact{}, &testtarget.TestError{
			Code:    testtarget.ErrorInternal,
			Message: "could not create temporary staged artifact",
			Cause:   err,
		}
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return testtarget.Artifact{}, stageInternal("could not set staged artifact permissions", err)
	}

	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(temp, hasher), &contextReader{ctx: ctx, reader: source})
	if copyErr == nil {
		copyErr = temp.Sync()
	}
	closeErr := temp.Close()
	if copyErr != nil {
		return testtarget.Artifact{}, stageInternal("could not copy artifact into job workspace", copyErr)
	}
	if closeErr != nil {
		return testtarget.Artifact{}, stageInternal("could not close staged artifact", closeErr)
	}

	actual := hex.EncodeToString(hasher.Sum(nil))
	if written != input.SizeBytes || actual != input.ExpectedSHA256 {
		return testtarget.Artifact{}, &testtarget.TestError{
			Code:    testtarget.ErrorArtifactChecksumMismatch,
			Message: "staged artifact does not match the validated source artifact",
		}
	}
	if err := os.Rename(tempPath, absolute); err != nil {
		return testtarget.Artifact{}, stageInternal("could not publish staged artifact", err)
	}
	return testtarget.Artifact{
		Path:      absolute,
		SizeBytes: written,
		SHA256:    actual,
	}, nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func invalid(message string) error {
	return &testtarget.TestError{Code: testtarget.ErrorInvalidArgument, Message: message}
}

func unavailable(message string, cause error) error {
	return &testtarget.TestError{Code: testtarget.ErrorArtifactUnavailable, Message: message, Cause: cause}
}

func stageInternal(message string, cause error) error {
	return &testtarget.TestError{Code: testtarget.ErrorInternal, Message: message, Cause: cause}
}
