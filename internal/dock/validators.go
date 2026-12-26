package dock

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const maxSteerMessageRunes = 4000

var (
	validTaskIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	validRecipeRe = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

	allowedGuardianModes = map[string]struct{}{
		"strict":   {},
		"balanced": {},
		"auto":     {},
		"off":      {},
		"all":      {},
		"managed":  {},
		"pause":    {},
	}
)

// CLIActionResult is the structured result of a native control-plane action.
type CLIActionResult struct {
	OK         bool   `json:"ok"`
	Command    string `json:"command"`
	ExitCode   int    `json:"exitCode"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Parsed     any    `json:"parsed,omitempty"`
	DurationMs int64  `json:"durationMs"`
}

// ValidateTaskID validates taskID / runID against the strict allowlist.
func ValidateTaskID(taskID string) error {
	if !validTaskIDRe.MatchString(taskID) {
		return fmt.Errorf("invalid taskID %q: must match ^[A-Za-z0-9._-]{1,128}$", taskID)
	}
	if taskID == "." || taskID == ".." || strings.HasPrefix(taskID, "-") {
		return fmt.Errorf("invalid taskID %q: leading dash or relative path segment not allowed", taskID)
	}
	return nil
}

// ValidateGuardianMode validates a Guardian mode value against the strict allowlist.
func ValidateGuardianMode(mode string) error {
	if _, ok := allowedGuardianModes[mode]; !ok {
		return fmt.Errorf("invalid guardian mode %q", mode)
	}
	return nil
}

// ValidateRecipe validates a Nightshift recipe name against the strict allowlist.
func ValidateRecipe(recipe string) error {
	if !validRecipeRe.MatchString(recipe) {
		return fmt.Errorf("invalid recipe %q: must match ^[a-z0-9-]{1,64}$", recipe)
	}
	if strings.HasPrefix(recipe, "-") {
		return fmt.Errorf("invalid recipe %q: leading dash not allowed", recipe)
	}
	return nil
}

// ValidateSteerMessage validates a steer message for non-emptiness, length <= 4000 runes, and absence of NUL bytes.
func ValidateSteerMessage(msg string) error {
	if strings.TrimSpace(msg) == "" {
		return errors.New("steer message must not be empty")
	}
	if strings.ContainsRune(msg, '\x00') {
		return errors.New("steer message must not contain NUL bytes")
	}
	if utf8.RuneCountInString(msg) > maxSteerMessageRunes {
		return fmt.Errorf("steer message exceeds maximum length of %d characters", maxSteerMessageRunes)
	}
	return nil
}
