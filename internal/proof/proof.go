package proof

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

type Arrival struct {
	Key string
	At  time.Time
}

type Report struct {
	Sent      int
	Delivered int
	Repeated  int
	Unlisted  int
	Early     int
	Missing   []string
	Last      time.Time
}

// Compare counts an acceptance as early when the shop was supposed to be closed.
func Compare(sent, accepted []Arrival, closed, opened time.Time) Report {
	times := map[string]int{}
	for _, a := range sent {
		times[a.Key] = 0
	}
	r := Report{Sent: len(times)}
	for _, a := range accepted {
		if a.At.Before(closed) {
			continue
		}
		before, listed := times[a.Key]
		if !listed {
			r.Unlisted++
			continue
		}
		times[a.Key]++
		if before > 0 {
			r.Repeated++
			continue
		}
		if a.At.Before(opened) {
			r.Early++
		}
		if a.At.After(r.Last) {
			r.Last = a.At
		}
	}
	for key, n := range times {
		if n == 0 {
			r.Missing = append(r.Missing, key)
		}
	}
	slices.Sort(r.Missing)
	r.Delivered = r.Sent - len(r.Missing)
	return r
}

func ReadSent(in io.Reader) ([]Arrival, error) {
	var sent []Arrival
	lines := bufio.NewScanner(in)
	for lines.Scan() {
		at, key, _ := strings.Cut(lines.Text(), "\t")
		when, err := time.Parse(time.RFC3339Nano, at)
		if err != nil || key == "" {
			return nil, fmt.Errorf("line %d of the sent list is not a time and a name", len(sent)+1)
		}
		sent = append(sent, Arrival{Key: key, At: when})
	}
	return sent, lines.Err()
}

// ReadAccepted reads the log lines of the shop as a JSON list of texts.
func ReadAccepted(in io.Reader) ([]Arrival, error) {
	var lines []string
	if err := json.NewDecoder(in).Decode(&lines); err != nil {
		return nil, err
	}
	var accepted []Arrival
	for _, line := range lines {
		var entry struct {
			Time  time.Time `json:"time"`
			Msg   string    `json:"msg"`
			Event string    `json:"event"`
		}
		if json.Unmarshal([]byte(line), &entry) != nil || entry.Msg != "accepted" {
			continue
		}
		accepted = append(accepted, Arrival{Key: entry.Event, At: entry.Time})
	}
	return accepted, nil
}
