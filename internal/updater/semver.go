package updater

import (
	"strconv"
	"strings"
)

type parsedSemver struct {
	parts      []int
	prerelease []string
}

// CompareSemver compares two version strings (e.g. "2.41.3" vs "2.43.1",
// with optional leading "v", pre-release suffixes, and build metadata).
// Returns -1 if a < b, 0 if a == b, and 1 if a > b.
func CompareSemver(a, b string) int {
	pa := parseSemver(a)
	pb := parseSemver(b)

	maxLen := len(pa.parts)
	if len(pb.parts) > maxLen {
		maxLen = len(pb.parts)
	}
	for i := 0; i < maxLen; i++ {
		va, vb := 0, 0
		if i < len(pa.parts) {
			va = pa.parts[i]
		}
		if i < len(pb.parts) {
			vb = pb.parts[i]
		}
		if va < vb {
			return -1
		}
		if va > vb {
			return 1
		}
	}

	// Core numeric parts are equal; compare prerelease identifiers per SemVer 2.0.0.
	// A version without prerelease has higher precedence than one with prerelease.
	if len(pa.prerelease) == 0 && len(pb.prerelease) == 0 {
		return 0
	}
	if len(pa.prerelease) == 0 {
		return 1
	}
	if len(pb.prerelease) == 0 {
		return -1
	}

	minPre := len(pa.prerelease)
	if len(pb.prerelease) < minPre {
		minPre = len(pb.prerelease)
	}
	for i := 0; i < minPre; i++ {
		ia, ib := pa.prerelease[i], pb.prerelease[i]
		if ia == ib {
			continue
		}
		na, errA := strconv.Atoi(ia)
		nb, errB := strconv.Atoi(ib)
		switch {
		case errA == nil && errB == nil:
			if na < nb {
				return -1
			}
			return 1
		case errA == nil && errB != nil:
			// Numeric identifiers always have lower precedence than non-numeric.
			return -1
		case errA != nil && errB == nil:
			return 1
		default:
			if ia < ib {
				return -1
			}
			return 1
		}
	}

	if len(pa.prerelease) < len(pb.prerelease) {
		return -1
	}
	if len(pa.prerelease) > len(pb.prerelease) {
		return 1
	}
	return 0
}

func parseSemver(raw string) parsedSemver {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")

	// Strip build metadata (+...)
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}

	var pre []string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		preStr := s[idx+1:]
		s = s[:idx]
		if preStr != "" {
			pre = strings.Split(preStr, ".")
		}
	}

	var parts []int
	if s != "" {
		for _, tok := range strings.Split(s, ".") {
			tok = strings.TrimSpace(tok)
			if tok == "" {
				parts = append(parts, 0)
				continue
			}
			n, err := strconv.Atoi(tok)
			if err != nil {
				// Fallback: parse leading numeric prefix if any.
				n = parseLeadingInt(tok)
			}
			parts = append(parts, n)
		}
	}

	return parsedSemver{
		parts:      parts,
		prerelease: pre,
	}
}

func parseLeadingInt(s string) int {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0
	}
	n, _ := strconv.Atoi(s[:i])
	return n
}
