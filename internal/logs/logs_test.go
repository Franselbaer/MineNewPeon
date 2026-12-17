package logs

import (
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// testSet is a set with small limits and a clock the test moves.
func testSet(t *testing.T) (*Set, *time.Time) {
	t.Helper()
	s := NewSet(t.TempDir())
	s.MaxSize, s.Keep = 100, 3
	clock := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	return s, &clock
}

func openLog(t *testing.T, s *Set, name string) *Log {
	t.Helper()
	l, err := s.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// all returns every line of the log, oldest first (compressed generations from the oldest to the newest, then the file).
func all(t *testing.T, s *Set, name string) []string {
	t.Helper()
	var out []string
	for i := s.Keep; i >= 1; i-- {
		f, err := os.Open(fmt.Sprintf("%s.%d.gz", s.path(name), i))
		if err != nil {
			continue
		}
		zr, err := gzip.NewReader(f)
		if err != nil {
			t.Fatalf("generation %d is not gzip: %v", i, err)
		}
		b, _ := io.ReadAll(zr)
		f.Close()
		out = append(out, strings.Split(strings.TrimRight(string(b), "\n"), "\n")...)
	}
	if b, err := os.ReadFile(s.path(name)); err == nil && len(b) > 0 {
		out = append(out, strings.Split(strings.TrimRight(string(b), "\n"), "\n")...)
	}
	return out
}

func TestWritesWholeLinesAndTailReturnsTheLastOnes(t *testing.T) {
	s, _ := testSet(t)
	l := openLog(t, s, "miner")
	fmt.Fprint(l, "a\nb\r\n\n\nc\n")
	if got := s.Last("miner", 2); got != "b\nc" {
		t.Errorf("last 2 = %q", got)
	}
	if got := s.Last("miner", 10); got != "a\nb\nc" {
		t.Errorf("last 10 = %q", got)
	}
	if got := s.Last("nothing", 5); got != "" {
		t.Errorf("a log that does not exist gave %q", got)
	}
}

func TestIncompleteLineWaitsForItsEnd(t *testing.T) {
	s, _ := testSet(t)
	l := openLog(t, s, "proxy")
	fmt.Fprint(l, "ab")
	fmt.Fprint(l, "c\nd")
	if got := s.Last("proxy", 10); got != "abc" {
		t.Errorf("before the newline: %q", got)
	}
	fmt.Fprint(l, "e\n")
	if got := s.Last("proxy", 10); got != "abc\nde" {
		t.Errorf("after the newline: %q", got)
	}
}

func TestAnImmediateRepeatIsWrittenOnce(t *testing.T) {
	s, _ := testSet(t)
	l := openLog(t, s, "miner")
	fmt.Fprint(l, "same\nsame\nother\nsame\n")
	if got := s.Last("miner", 10); got != "same\nother\nsame" {
		t.Errorf("got %q", got)
	}
}

func TestLongLinesAreCut(t *testing.T) {
	s, _ := testSet(t)
	s.MaxSize = 1 << 20
	l := openLog(t, s, "miner")
	fmt.Fprint(l, strings.Repeat("x", 5*maxLine)+"\nnext\n")
	got := strings.Split(s.Last("miner", 10), "\n")
	if len(got) != 2 || len(got[0]) > maxLine+3 || got[1] != "next" {
		t.Errorf("lines: %d, first %d bytes", len(got), len(got[0]))
	}
}

func TestRotatesAtTheSizeAndKeepsEveryLineInOrder(t *testing.T) {
	s, _ := testSet(t)
	l := openLog(t, s, "miner")
	var want []string
	for i := 0; i < 12; i++ { // 12 lines of about 20 bytes against a limit of 100 bytes
		line := fmt.Sprintf("line %02d ....................", i)
		want = append(want, line)
		fmt.Fprintln(l, line)
	}
	got := all(t, s, "miner")
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("lines after rotation:\n got %q\nwant %q", got, want)
	}
	if _, err := os.Stat(s.path("miner") + ".1.gz"); err != nil {
		t.Fatal("no compressed generation")
	}
	if st, err := os.Stat(s.path("miner")); err != nil || st.Size() > s.MaxSize {
		t.Errorf("the current file is over the limit: %v %v", st, err)
	}
}

func TestOnlyKeepGenerationsStay(t *testing.T) {
	s, _ := testSet(t)
	l := openLog(t, s, "miner")
	for i := 0; i < 100; i++ {
		fmt.Fprintf(l, "line %03d ....................\n", i)
	}
	for i := 1; i <= s.Keep; i++ {
		if _, err := os.Stat(fmt.Sprintf("%s.%d.gz", s.path("miner"), i)); err != nil {
			t.Errorf("generation %d missing", i)
		}
	}
	if _, err := os.Stat(fmt.Sprintf("%s.%d.gz", s.path("miner"), s.Keep+1)); err == nil {
		t.Error("more generations than Keep")
	}
	got := all(t, s, "miner")
	if last := got[len(got)-1]; last != "line 099 ...................." {
		t.Errorf("the newest line is gone: %q", last)
	}
	for i := 1; i < len(got); i++ { // what is left is one unbroken stretch of the newest lines
		var a, b int
		fmt.Sscanf(got[i-1], "line %d", &a)
		fmt.Sscanf(got[i], "line %d", &b)
		if b != a+1 {
			t.Fatalf("gap between %q and %q", got[i-1], got[i])
		}
	}
}

func TestRotatesWhenTheFileIsOldButNotWhenItIsEmpty(t *testing.T) {
	s, clock := testSet(t)
	s.MaxSize = 1 << 20
	l := openLog(t, s, "proxy")
	*clock = clock.Add(48 * time.Hour)
	fmt.Fprintln(l, "first") // the file was empty: no rotation, however old
	if _, err := os.Stat(s.path("proxy") + ".1.gz"); err == nil {
		t.Fatal("an empty file was rotated")
	}
	*clock = clock.Add(23 * time.Hour)
	fmt.Fprintln(l, "second")
	if _, err := os.Stat(s.path("proxy") + ".1.gz"); err == nil {
		t.Fatal("rotated before 24 hours")
	}
	*clock = clock.Add(2 * time.Hour)
	fmt.Fprintln(l, "third")
	if _, err := os.Stat(s.path("proxy") + ".1.gz"); err != nil {
		t.Fatal("not rotated after 24 hours")
	}
	if got := strings.Join(all(t, s, "proxy"), "|"); got != "first|second|third" {
		t.Errorf("lines %q", got)
	}
}

func TestTailReachesIntoTheLastGenerationAfterARotation(t *testing.T) {
	s, _ := testSet(t)
	l := openLog(t, s, "miner")
	for i := 0; i < 8; i++ {
		fmt.Fprintf(l, "line %d ....................\n", i)
	}
	got := strings.Split(s.Last("miner", 4), "\n")
	if len(got) != 4 || got[3] != "line 7 ...................." || got[0] != "line 4 ...................." {
		t.Errorf("last 4 = %q", got)
	}
}

func TestTotalCapRemovesTheOldestCompressedFiles(t *testing.T) {
	s, _ := testSet(t)
	s.Keep = 5
	s.TotalCap = 400
	l1, l2 := openLog(t, s, "miner"), openLog(t, s, "proxy")
	for i := 0; i < 200; i++ {
		fmt.Fprintf(l1, "miner %03d ..........................\n", i)
		fmt.Fprintf(l2, "proxy %03d ..........................\n", i)
	}
	var total int64
	for _, f := range s.files() {
		total += f.size
	}
	if total > s.TotalCap+2*s.MaxSize { // the files that are written right now are not counted against the cap
		t.Errorf("%d bytes in the set, cap %d", total, s.TotalCap)
	}
	if got := s.Last("miner", 1); !strings.HasPrefix(got, "miner 199") {
		t.Errorf("the newest line is gone: %q", got)
	}
}

func TestInvalidNames(t *testing.T) {
	s, _ := testSet(t)
	for _, n := range []string{"", "a/b", "../x", "a.b"} {
		if _, err := s.Open(n); err == nil {
			t.Errorf("name %q accepted", n)
		}
	}
}

func TestOpenFailsInADirectoryThatCannotBeCreated(t *testing.T) {
	f := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewSet(filepath.Join(f, "sub")).Open("miner"); err == nil {
		t.Error("expected an error")
	}
}

func TestSeveralWritersAtOnce(t *testing.T) {
	s, _ := testSet(t)
	var wg sync.WaitGroup
	for _, name := range []string{"a", "b", "c"} {
		l := openLog(t, s, name)
		for w := 0; w < 3; w++ {
			wg.Add(1)
			go func(w int) {
				defer wg.Done()
				for i := 0; i < 200; i++ {
					fmt.Fprintf(l, "writer %d line %d ....................\n", w, i)
				}
			}(w)
		}
	}
	wg.Wait()
	for _, name := range []string{"a", "b", "c"} {
		if s.Last(name, 1) == "" {
			t.Errorf("log %s is empty", name)
		}
	}
}

// BFGMiner redraws its status line with a carriage return and repeats the last message in front of the new one.
// Each message must become a line of its own, written once, without the carriage return.
func TestCarriageReturnSeparatesLinesAndRepeatsAreDropped(t *testing.T) {
	s, _ := testSet(t)
	s.MaxSize = 1 << 20
	l := openLog(t, s, "miner")
	l.Write([]byte(" [09:33:54] Accepted 07f3 AMU 2\r"))
	l.Write([]byte(" [09:33:54] Accepted 07f3 AMU 2 \r [09:33:59] Accepted 1888 AMU 2\r"))
	l.Write([]byte(" [09:33:59] Accepted 1888 AMU 2 \r [09:34:01] Accepted 18fc AMU 2\r\nplain\r\n"))
	b, err := os.ReadFile(filepath.Join(s.Dir, "miner.log"))
	if err != nil {
		t.Fatal(err)
	}
	want := " [09:33:54] Accepted 07f3 AMU 2\n [09:33:59] Accepted 1888 AMU 2\n [09:34:01] Accepted 18fc AMU 2\nplain\n"
	if string(b) != want {
		t.Errorf("got %q\nwant %q", b, want)
	}
}

// A carriage return must not separate a secret word from what follows it: the redaction works on one line at a time.
func TestCarriageReturnKeepsASecretRecordInOnePiece(t *testing.T) {
	s, _ := testSet(t)
	s.MaxSize = 1 << 20
	var sent []string
	s.Forward = func(_ string, _ int, line string) { sent = append(sent, RedactLine(line)) }
	l := openLog(t, s, "system")
	l.Write([]byte("Enter password:\rhunter2\nplain one\rplain two\n"))
	want := []string{"(line removed)", "plain one", "plain two"}
	if len(sent) != len(want) {
		t.Fatalf("sent %q", sent)
	}
	for i := range want {
		if sent[i] != want[i] {
			t.Errorf("line %d: %q, want %q", i, sent[i], want[i])
		}
	}
}
