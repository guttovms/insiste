package shop

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/guttovms/insiste/internal/provider"
)

type Shop struct {
	Providers map[provider.Name]provider.Provider
	Controls  bool
	Log       *slog.Logger

	mu       sync.Mutex
	closed   bool
	accepted map[string]int
}

func (s *Shop) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch route := r.Method + " " + r.URL.Path; {
	case s.Controls && route == "POST /off":
		s.closed = true
	case s.Controls && route == "POST /on":
		s.closed = false
	case s.Controls && route == "GET /accepted":
		json.NewEncoder(w).Encode(s.accepted)
	default:
		w.WriteHeader(s.receive(r))
	}
}

func (s *Shop) Accepted() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	copied := make(map[string]int, len(s.accepted))
	for key, times := range s.accepted {
		copied[key] = times
	}
	return copied
}

func (s *Shop) receive(r *http.Request) int {
	name := strings.TrimPrefix(r.URL.Path, "/")
	p, known := s.Providers[provider.Name(name)]
	if !known {
		return http.StatusNotFound
	}
	if s.closed {
		return http.StatusServiceUnavailable
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return http.StatusBadRequest
	}
	if p.Verify(r.Header, body, time.Now()) != nil {
		return http.StatusUnauthorized
	}
	id, err := p.EventID(r.Header, body)
	if err != nil {
		return http.StatusBadRequest
	}
	if s.accepted == nil {
		s.accepted = map[string]int{}
	}
	s.accepted[name+"/"+id]++
	s.Log.InfoContext(r.Context(), "accepted", "event", name+"/"+id)
	return http.StatusOK
}
