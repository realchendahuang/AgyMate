package hub

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenURLInBrowserRejectsUnsafeSchemes(t *testing.T) {
	for _, raw := range []string{
		"",
		"   ",
		"javascript:alert(1)",
		"file:///etc/passwd",
		"ftp://example.com/a",
		"https:///missing-host",
	} {
		if err := openURLInBrowser(raw); err == nil {
			t.Errorf("openURLInBrowser(%q) = nil, want error", raw)
		}
	}
}

func TestHandleColabSessionExtendBoundsAddHours(t *testing.T) {
	srv := &Server{}
	tok := "test-token"
	srv.authToken = tok

	for _, body := range []string{
		`{"addHours": 25}`,
		`{"addHours": 1e308}`,
		`{"addHours": 1e10}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/colab/sessions/demo/extend", strings.NewReader(body))
		req.SetPathValue("name", "demo")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-AgyMate-Token", tok)
		rec := httptest.NewRecorder()
		srv.handleColabSessionExtend(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("handleColabSessionExtend(%s) status = %d, want 400 (body=%s)", body, rec.Code, rec.Body.String())
		}
	}
}
