package shop

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNobodyControlsAPublicShop(t *testing.T) {
	for _, route := range [][2]string{{"POST", "/off"}, {"POST", "/on"}, {"GET", "/accepted"}} {
		s := &Shop{}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(route[0], route[1], nil))
		if w.Code != http.StatusNotFound || s.closed {
			t.Fatalf("%v: got %d, closed %v", route, w.Code, s.closed)
		}
	}
}
