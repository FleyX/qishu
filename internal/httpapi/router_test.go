package httpapi

import (
	"net/http/httptest"
	"qishu/internal/modules/network"
	"strings"
	"testing"
	"testing/fstest"
)

func TestRoutes(t *testing.T) {
	handler := New(fstest.MapFS{"index.html": {Data: []byte("app")}}, nil, nil, nil, nil, nil, nil, nil, nil, network.Reader{})
	for _, tc := range []struct {
		method, url string
		status      int
		fragment    string
	}{
		{"GET", "/api/health", 200, `"status":"ok"`},
		{"POST", "/api/health", 405, "method_not_allowed"},
		{"GET", "/api/unknown", 404, "not_found"},
		{"GET", "/storage", 200, "app"},
		{"GET", "/assets/missing.js", 404, "404"},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(tc.method, tc.url, nil))
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.fragment) {
			t.Errorf("%s %s: %d %s", tc.method, tc.url, w.Code, w.Body)
		}
	}
}
