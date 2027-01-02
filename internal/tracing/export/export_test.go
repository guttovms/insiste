package export

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/guttovms/insiste/internal/tracing"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace/noop"
)

// The last export can still write after the time to stop is over.
type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func sendOne(t *testing.T, endpoint string) (string, time.Duration) {
	t.Helper()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", endpoint)
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })
	var logs safeBuffer
	stop, err := Start(t.Context(), "insiste", slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	_, span := tracing.Start(t.Context(), "receive")
	span.End()
	began := time.Now()
	stop()
	return logs.String(), time.Since(began)
}

func TestSendsWhatIsLeftBeforeStopping(t *testing.T) {
	var path, body string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		path, body = r.URL.Path, string(data)
	}))
	defer server.Close()
	logs, _ := sendOne(t, server.URL)
	if path != "/v1/traces" || !strings.Contains(body, "insiste") || !strings.Contains(body, "receive") {
		t.Fatalf("got %q at %q", body, path)
	}
	if logs != "" {
		t.Fatalf("got %s", logs)
	}
}

func TestAFailureIsOnlyAWarning(t *testing.T) {
	answer := func(status int) string {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		t.Cleanup(server.Close)
		return server.URL
	}
	hang := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer hang.Close()
	cases := []struct {
		name     string
		endpoint string
		longest  time.Duration
	}{
		{"wrong key", answer(http.StatusForbidden), 500 * time.Millisecond},
		{"too busy, without a new attempt", answer(http.StatusServiceUnavailable), 500 * time.Millisecond},
		{"down", "http://127.0.0.1:1", 500 * time.Millisecond},
		{"no answer", hang.URL, 1500 * time.Millisecond},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			logs, took := sendOne(t, c.endpoint)
			if !strings.Contains(logs, `"level":"WARN"`) || strings.Contains(logs, `"level":"ERROR"`) {
				t.Fatalf("got %s", logs)
			}
			if took > c.longest {
				t.Fatalf("waited %s", took)
			}
		})
	}
}
