## Summary

- What does this PR change and why?

## Verification

- [ ] `gofmt -l cmd internal` (clean)
- [ ] `make version-check`
- [ ] `go vet ./...`
- [ ] `make test-race` (or `go test -race ./...`)
- [ ] `make cross-check` (CGO_ENABLED=0 across macOS/Linux/Windows)
- [ ] `make js-check` (if frontend/HUD/plugin JS changed)
