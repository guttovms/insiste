package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/guttovms/insiste/internal/proof"
)

func main() {
	dir := flag.String("dir", "build/proof", "folder with the files of the proof")
	flag.Parse()
	if err := run(*dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(dir string) error {
	closed, err := read(dir, "closed", moment)
	if err != nil {
		return err
	}
	opened, err := read(dir, "opened", moment)
	if err != nil {
		return err
	}
	sent, err := read(dir, "sent.tsv", proof.ReadSent)
	if err != nil {
		return err
	}
	accepted, err := read(dir, "accepted.json", proof.ReadAccepted)
	if err != nil {
		return err
	}
	points, err := read(dir, "queue.json", proof.ReadPoints)
	if err != nil {
		return err
	}
	chart, err := os.Create(filepath.Join(dir, "chart.svg"))
	if err != nil {
		return err
	}
	if err := errors.Join(proof.Chart(chart, points, closed, opened), chart.Close()); err != nil {
		return err
	}

	r := proof.Compare(sent, accepted, closed, opened)
	fmt.Printf("closed for       %s\n", opened.Sub(closed).Round(time.Second))
	fmt.Printf("sent             %d\n", r.Sent)
	fmt.Printf("delivered        %d\n", r.Delivered)
	fmt.Printf("repeated         %d\n", r.Repeated)
	fmt.Printf("while closed     %d\n", r.Early)
	fmt.Printf("not in the list  %d\n", r.Unlisted)
	if r.Delivered > 0 {
		fmt.Printf("last one         %s after the shop opened\n", r.Last.Sub(opened).Round(time.Second))
	}
	if len(r.Missing) > 0 {
		return fmt.Errorf("%d missing:\n%s", len(r.Missing), strings.Join(r.Missing, "\n"))
	}
	return nil
}

func read[T any](dir, name string, parse func(io.Reader) (T, error)) (T, error) {
	var none T
	file, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return none, err
	}
	defer file.Close()
	got, err := parse(file)
	if err != nil {
		return none, fmt.Errorf("%s: %w", name, err)
	}
	return got, nil
}

func moment(in io.Reader) (time.Time, error) {
	text, err := io.ReadAll(in)
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339, strings.TrimSpace(string(text)))
}
