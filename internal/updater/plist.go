package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
)

// BundleInfo holds version metadata extracted from a macOS Info.plist.
type BundleInfo struct {
	ShortVersion string
	BuildVersion string
	BundleID     string
	BundleName   string
}

// ParseInfoPlist parses XML plist bytes in pure Go and extracts top-level string
// keys such as CFBundleShortVersionString and CFBundleVersion.
func ParseInfoPlist(data []byte) (BundleInfo, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return BundleInfo{}, fmt.Errorf("empty plist data")
	}

	dec := xml.NewDecoder(bytes.NewReader(data))
	var info BundleInfo
	inRootDict := false
	dictDepth := 0
	pendingKey := ""
	foundDict := false

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return BundleInfo{}, fmt.Errorf("parse xml plist: %w", err)
		}

		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "dict":
				dictDepth++
				if dictDepth == 1 {
					inRootDict = true
					foundDict = true
				}
			case "key":
				if inRootDict && dictDepth == 1 {
					var keyName string
					if err := dec.DecodeElement(&keyName, &t); err != nil {
						return BundleInfo{}, fmt.Errorf("decode plist key: %w", err)
					}
					pendingKey = strings.TrimSpace(keyName)
				}
			case "string":
				if inRootDict && dictDepth == 1 && pendingKey != "" {
					var val string
					if err := dec.DecodeElement(&val, &t); err != nil {
						return BundleInfo{}, fmt.Errorf("decode plist string for %s: %w", pendingKey, err)
					}
					val = strings.TrimSpace(val)
					switch pendingKey {
					case "CFBundleShortVersionString":
						info.ShortVersion = val
					case "CFBundleVersion":
						info.BuildVersion = val
					case "CFBundleIdentifier":
						info.BundleID = val
					case "CFBundleName":
						info.BundleName = val
					}
					pendingKey = ""
				}
			default:
				// Any other top-level value element clears pendingKey so it doesn't
				// accidentally bind to a later string element.
				if inRootDict && dictDepth == 1 && pendingKey != "" {
					pendingKey = ""
				}
			}
		case xml.EndElement:
			if t.Name.Local == "dict" {
				if dictDepth == 1 {
					inRootDict = false
				}
				if dictDepth > 0 {
					dictDepth--
				}
			}
		}
	}

	if !foundDict {
		return BundleInfo{}, fmt.Errorf("xml plist missing root <dict>")
	}
	return info, nil
}

// ParseInfoPlistFile reads an Info.plist file, parsing XML directly in pure Go
// and falling back to `plutil -convert xml1 -o -` if the file is a binary plist.
func ParseInfoPlistFile(ctx context.Context, plistPath string, runCmd func(context.Context, string, ...string) ([]byte, error)) (BundleInfo, error) {
	data, err := os.ReadFile(plistPath)
	if err != nil {
		return BundleInfo{}, err
	}
	return parseInfoPlistWithFallback(ctx, data, plistPath, runCmd)
}

func parseInfoPlistWithFallback(ctx context.Context, data []byte, plistPath string, runCmd func(context.Context, string, ...string) ([]byte, error)) (BundleInfo, error) {
	if !isBinaryPlist(data) {
		info, err := ParseInfoPlist(data)
		if err == nil {
			return info, nil
		}
		// If XML parsing failed and we have plutil available, try converting.
		converted, convErr := convertPlistToXML(ctx, data, plistPath, runCmd)
		if convErr == nil {
			return ParseInfoPlist(converted)
		}
		return BundleInfo{}, err
	}

	converted, err := convertPlistToXML(ctx, data, plistPath, runCmd)
	if err != nil {
		return BundleInfo{}, fmt.Errorf("convert binary plist: %w", err)
	}
	return ParseInfoPlist(converted)
}

func isBinaryPlist(data []byte) bool {
	return len(data) >= 6 && bytes.Equal(data[:6], []byte("bplist"))
}

func convertPlistToXML(ctx context.Context, data []byte, plistPath string, runCmd func(context.Context, string, ...string) ([]byte, error)) ([]byte, error) {
	if plistPath != "" {
		if runCmd != nil {
			return runCmd(ctx, "plutil", "-convert", "xml1", "-o", "-", plistPath)
		}
		cmd := exec.CommandContext(ctx, "plutil", "-convert", "xml1", "-o", "-", plistPath)
		return cmd.Output()
	}

	// In-memory plist (e.g. read from zip): pipe through plutil stdin.
	cmd := exec.CommandContext(ctx, "plutil", "-convert", "xml1", "-o", "-", "-")
	cmd.Stdin = bytes.NewReader(data)
	return cmd.Output()
}

// ReadInfoPlistFromZip opens a zip archive with the Go standard library and
// extracts BundleInfo from Antigravity.app/Contents/Info.plist (or any top-level
// *.app/Contents/Info.plist).
func ReadInfoPlistFromZip(ctx context.Context, zipPath string, runCmd func(context.Context, string, ...string) ([]byte, error)) (BundleInfo, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return BundleInfo{}, fmt.Errorf("open zip %s: %w", zipPath, err)
	}
	defer zr.Close()

	var target *zip.File
	for _, f := range zr.File {
		norm := normalizeZipEntryPath(f.Name)
		if norm == "Antigravity.app/Contents/Info.plist" {
			target = f
			break
		}
		if target == nil && isTopLevelAppInfoPlist(norm) {
			target = f
		}
	}
	if target == nil {
		return BundleInfo{}, fmt.Errorf("%w: Antigravity.app/Contents/Info.plist not found in archive", ErrInvalidBundle)
	}

	rc, err := target.Open()
	if err != nil {
		return BundleInfo{}, fmt.Errorf("open Info.plist in zip: %w", err)
	}
	defer rc.Close()

	// Cap read at 4 MiB to protect against zip bombs on plist entry.
	const maxPlistBytes = 4 << 20
	data, err := io.ReadAll(io.LimitReader(rc, maxPlistBytes+1))
	if err != nil {
		return BundleInfo{}, fmt.Errorf("read Info.plist in zip: %w", err)
	}
	if len(data) > maxPlistBytes {
		return BundleInfo{}, fmt.Errorf("Info.plist in zip exceeds %d bytes", maxPlistBytes)
	}

	return parseInfoPlistWithFallback(ctx, data, "", runCmd)
}

func normalizeZipEntryPath(name string) string {
	s := strings.ReplaceAll(name, `\`, "/")
	s = strings.TrimPrefix(s, "./")
	return path.Clean(s)
}

func isTopLevelAppInfoPlist(norm string) bool {
	parts := strings.Split(norm, "/")
	return len(parts) == 3 &&
		strings.HasSuffix(parts[0], ".app") &&
		parts[1] == "Contents" &&
		parts[2] == "Info.plist"
}
