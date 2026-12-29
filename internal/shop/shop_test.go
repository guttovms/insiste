package shop

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/guttovms/insiste/internal/fake"
	"github.com/guttovms/insiste/internal/provider"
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

func TestTheLogNamesOnlyWhatWasAccepted(t *testing.T) {
	var logs bytes.Buffer
	s := &Shop{
		Providers: map[provider.Name]provider.Provider{provider.Stripe: provider.NewStripe("right")},
		Log:       slog.New(slog.NewJSONHandler(&logs, nil)),
	}
	for id, secret := range map[string]string{"evt_good": "right", "evt_forged": "wrong"} {
		h, body := fake.Notice(provider.Stripe, secret, id, time.Now())
		r := httptest.NewRequest(http.MethodPost, "/stripe", bytes.NewReader(body))
		r.Header = h
		s.ServeHTTP(httptest.NewRecorder(), r)
	}
	got := logs.String()
	if !strings.Contains(got, `"msg":"accepted","event":"stripe/evt_good"`) || strings.Contains(got, "evt_forged") {
		t.Fatalf("got %s", got)
	}
	if strings.Contains(got, fake.Customer) {
		t.Fatal("the log shows the customer")
	}
}
