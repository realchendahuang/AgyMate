package updater

import (
	"archive/zip"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ComputeFileSHA512Base64 computes the base64-encoded SHA-512 digest of a file,
// matching the format stored in Electron update-info.json.
func ComputeFileSHA512Base64(filePath string) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha512.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(h.Sum(nil)), nil
}

// ValidateZipSafe scans every entry in zipPath to reject zip-slip path traversal
// (absolute paths, ".." segments, drive-letter paths, or symlinks escaping destDir).
func ValidateZipSafe(zipPath, destDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	defer zr.Close()

	cleanDest := filepath.Clean(destDir)
	for _, f := range zr.File {
		targetPath, err := safeJoinZipPath(cleanDest, f.Name)
		if err != nil {
			return err
		}

		// If the entry is a symlink, inspect its link target to ensure it stays within destDir.
		if f.Mode()&os.ModeSymlink != 0 {
			linkTarget, err := readZipSymlinkTarget(f)
			if err != nil {
				return fmt.Errorf("read symlink %q: %w", f.Name, err)
			}
			if err := validateSymlinkTarget(cleanDest, targetPath, linkTarget); err != nil {
				return err
			}
		}
	}
	return nil
}

// ExtractZipSafe safely extracts zipPath into destDir using pure Go archive/zip,
// preventing zip-slip attacks while preserving symlinks and executable permissions.
func ExtractZipSafe(zipPath, destDir string) error {
	if err := ValidateZipSafe(zipPath, destDir); err != nil {
		return err
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	defer zr.Close()

	cleanDest := filepath.Clean(destDir)
	if err := os.MkdirAll(cleanDest, 0o755); err != nil {
		return fmt.Errorf("create dest dir %s: %w", cleanDest, err)
	}
	realDest, err := filepath.EvalSymlinks(cleanDest)
	if err != nil {
		return fmt.Errorf("resolve dest dir %s: %w", cleanDest, err)
	}

	for _, f := range zr.File {
		targetPath, err := safeJoinZipPath(cleanDest, f.Name)
		if err != nil {
			return err
		}

		mode := f.Mode()
		if f.FileInfo().IsDir() {
			dirPerm := mode.Perm()
			if dirPerm == 0 {
				dirPerm = 0o755
			}
			if err := os.MkdirAll(targetPath, dirPerm); err != nil {
				return fmt.Errorf("create dir %s: %w", targetPath, err)
			}
			if err := ensureWithinRealDest(realDest, targetPath); err != nil {
				return err
			}
			continue
		}

		parentDir := filepath.Dir(targetPath)
		if err := os.MkdirAll(parentDir, 0o755); err != nil {
			return fmt.Errorf("create parent dir for %s: %w", targetPath, err)
		}
		if err := ensureWithinRealDest(realDest, parentDir); err != nil {
			return err
		}

		if mode&os.ModeSymlink != 0 {
			linkTarget, err := readZipSymlinkTarget(f)
			if err != nil {
				return fmt.Errorf("read symlink %q: %w", f.Name, err)
			}
			if err := validateSymlinkTarget(cleanDest, targetPath, linkTarget); err != nil {
				return err
			}
			_ = os.Remove(targetPath)
			if err := os.Symlink(linkTarget, targetPath); err != nil {
				return fmt.Errorf("create symlink %s -> %s: %w", targetPath, linkTarget, err)
			}
			continue
		}

		filePerm := mode.Perm()
		if filePerm == 0 {
			filePerm = 0o644
		}
		if err := extractZipFile(f, targetPath, filePerm); err != nil {
			return err
		}
	}
	return nil
}

func ensureWithinRealDest(realDest, pathToCheck string) error {
	resolved, err := filepath.EvalSymlinks(pathToCheck)
	if err != nil {
		return fmt.Errorf("%w: failed to resolve path %q: %v", ErrZipSlip, pathToCheck, err)
	}
	rel, err := filepath.Rel(realDest, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("%w: resolved path %q escapes destination", ErrZipSlip, pathToCheck)
	}
	return nil
}

func extractZipFile(f *zip.File, targetPath string, perm os.FileMode) error {
	rc, err := f.Open()
	if err != nil {
		return fmt.Errorf("open zip entry %s: %w", f.Name, err)
	}
	defer rc.Close()

	out, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return fmt.Errorf("create file %s: %w", targetPath, err)
	}
	if _, err := io.Copy(out, rc); err != nil {
		_ = out.Close()
		return fmt.Errorf("write file %s: %w", targetPath, err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("close file %s: %w", targetPath, err)
	}
	// Explicitly chmod to preserve executable bits regardless of process umask.
	if err := os.Chmod(targetPath, perm); err != nil {
		return fmt.Errorf("chmod file %s: %w", targetPath, err)
	}
	return nil
}

func readZipSymlinkTarget(f *zip.File) (string, error) {
	rc, err := f.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()

	const maxLinkLen = 4096
	b, err := io.ReadAll(io.LimitReader(rc, maxLinkLen+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxLinkLen {
		return "", fmt.Errorf("%w: symlink target too long", ErrZipSlip)
	}
	return string(b), nil
}

func safeJoinZipPath(destDir, entryName string) (string, error) {
	if strings.ContainsRune(entryName, '\x00') {
		return "", fmt.Errorf("%w: NUL byte in entry %q", ErrZipSlip, entryName)
	}
	// Normalize Windows-style backslashes to catch cross-platform traversal payloads.
	normalized := strings.ReplaceAll(entryName, `\`, "/")
	if strings.HasPrefix(normalized, "/") {
		return "", fmt.Errorf("%w: absolute path %q", ErrZipSlip, entryName)
	}
	// Reject Windows drive prefixes like "C:/..."
	if len(normalized) >= 2 && normalized[1] == ':' &&
		((normalized[0] >= 'a' && normalized[0] <= 'z') || (normalized[0] >= 'A' && normalized[0] <= 'Z')) {
		return "", fmt.Errorf("%w: drive-prefixed path %q", ErrZipSlip, entryName)
	}
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: parent traversal in %q", ErrZipSlip, entryName)
		}
	}

	target := filepath.Join(destDir, filepath.FromSlash(normalized))
	rel, err := filepath.Rel(destDir, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("%w: path %q escapes destination", ErrZipSlip, entryName)
	}
	return target, nil
}

func validateSymlinkTarget(destDir, linkPath, linkTarget string) error {
	if linkTarget == "" {
		return fmt.Errorf("%w: empty symlink target", ErrZipSlip)
	}
	if filepath.IsAbs(linkTarget) || strings.HasPrefix(linkTarget, "/") {
		return fmt.Errorf("%w: absolute symlink target %q", ErrZipSlip, linkTarget)
	}
	resolved := filepath.Clean(filepath.Join(filepath.Dir(linkPath), filepath.FromSlash(linkTarget)))
	rel, err := filepath.Rel(destDir, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("%w: symlink %q -> %q escapes destination", ErrZipSlip, linkPath, linkTarget)
	}
	return nil
}
