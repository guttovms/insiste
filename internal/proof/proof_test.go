package proof

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guttovms/insiste/internal/fake"
	"github.com/guttovms/insiste/internal/provider"
	"github.com/guttovms/insiste/internal/shop"
)

var closed = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func at(minutes int, key string) Arrival {
	return Arrival{Key: key, At: closed.Add(time.Duration(minutes) * time.Minute)}
}

func TestCompareFindsWhatIsMissingRepeatedAndEarly(t *testing.T) {
	sent := []Arrival{at(1, "stripe/a"), at(2, "stripe/b"), at(3, "stripe/c"), at(4, "stripe/lost")}
	accepted := []Arrival{
		at(-5, "stripe/a"),
		at(200, "stripe/a"), at(302, "stripe/b"), at(350, "stripe/c"), at(360, "stripe/b"), at(301, "stripe/stranger"),
	}
	r := Compare(sent, accepted, closed, closed.Add(5*time.Hour))
	if r.Sent != 4 || r.Delivered != 3 || !slices.Equal(r.Missing, []string{"stripe/lost"}) {
		t.Fatalf("got %+v", r)
	}
	if r.Repeated != 1 || r.Unlisted != 1 || r.Early != 1 {
		t.Fatalf("got %+v", r)
	}
	if !r.Last.Equal(closed.Add(350 * time.Minute)) {
		t.Fatalf("a repeated delivery changed the last arrival: %v", r.Last)
	}
}

func TestReadSentRefusesABrokenList(t *testing.T) {
	got, err := ReadSent(strings.NewReader("2026-12-30T12:01:00.5Z\tstripe/a\n"))
	if err != nil || len(got) != 1 || got[0].Key != "stripe/a" {
		t.Fatalf("got %v, %v", got, err)
	}
	for _, cut := range []string{"2026-12-30T12:0\tstripe/a", "2026-12-30T12:01:00Z"} {
		if _, err := ReadSent(strings.NewReader(cut)); err == nil {
			t.Fatalf("%q was accepted", cut)
		}
	}
}

func TestReadAcceptedUnderstandsTheLogOfTheShop(t *testing.T) {
	var logs bytes.Buffer
	s := &shop.Shop{
		Providers: map[provider.Name]provider.Provider{provider.Shopify: provider.NewShopify("secret")},
		Log:       slog.New(slog.NewJSONHandler(&logs, nil)),
	}
	h, body := fake.Notice(provider.Shopify, "secret", "delivery-1", time.Now())
	r := httptest.NewRequest(http.MethodPost, "/shopify", bytes.NewReader(body))
	r.Header = h
	s.ServeHTTP(httptest.NewRecorder(), r)

	lines, err := json.Marshal([]string{"START RequestId: 1\n", logs.String(), `{"msg":"start"}`})
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadAccepted(bytes.NewReader(lines))
	if err != nil || len(got) != 1 || got[0].Key != "shopify/delivery-1" || time.Since(got[0].At) > time.Minute {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestChartIsValidAndNamesTheOutage(t *testing.T) {
	points, err := ReadPoints(strings.NewReader(`[
		{"Timestamp":"2026-12-30T17:30:00+00:00","Maximum":0.0,"Unit":"Count"},
		{"Timestamp":"2026-12-30T09:00:00-03:00","Maximum":0.0,"Unit":"Count"},
		{"Timestamp":"2026-12-30T14:30:00+00:00","Maximum":1000.0,"Unit":"Count"}]`))
	if err != nil {
		t.Fatal(err)
	}
	if !points[0].At.Equal(closed) || points[1].Count != 1000 {
		t.Fatalf("points out of order: %v", points)
	}
	var out bytes.Buffer
	if err := Chart(&out, points, closed, closed.Add(5*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Shop closed", "Shop open", "1,000"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("the chart does not show %q", want)
		}
	}
	reader := xml.NewDecoder(&out)
	for {
		if _, err := reader.Token(); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
}

func TestChartNeedsPoints(t *testing.T) {
	if err := Chart(io.Discard, nil, closed, closed.Add(time.Hour)); err == nil {
		t.Fatal("an empty chart was drawn")
	}
}
