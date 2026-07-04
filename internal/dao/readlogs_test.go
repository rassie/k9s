// SPDX-License-Identifier: Apache-2.0
// Copyright Authors of K9s

package dao

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestReadLogs_Normal(t *testing.T) {
	input := "line one\nline two\nline three\n"
	stream := io.NopCloser(strings.NewReader(input))
	out := make(chan *LogItem, 100)
	opts := &LogOptions{Path: "ns/pod", Container: "c1"}

	result := readLogs(context.Background(), stream, out, opts)
	close(out)

	assert.Equal(t, streamEOF, result)

	var lines []string
	for item := range out {
		if !item.IsError {
			lines = append(lines, string(item.Bytes))
		}
	}
	assert.Len(t, lines, 3)
}

func TestReadLogs_DropsOnFullChannel(t *testing.T) {
	// Create more lines than the channel can hold
	var sb strings.Builder
	lineCount := 20
	for i := range lineCount {
		sb.WriteString("log line ")
		sb.WriteByte(byte('A' + i%26))
		sb.WriteByte('\n')
	}
	stream := io.NopCloser(strings.NewReader(sb.String()))

	// Intentionally small buffer to force drops.
	// readLogs sends an EOF error item via a blocking send,
	// so we drain in a goroutine to prevent deadlock.
	out := make(chan *LogItem, 2)
	opts := &LogOptions{Path: "ns/pod", Container: "c1"}

	var received int
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range out {
			received++
		}
	}()

	result := readLogs(context.Background(), stream, out, opts)
	close(out)
	<-done

	assert.Equal(t, streamEOF, result)
	// Some lines should have been dropped since buffer is tiny
	assert.Less(t, received, lineCount+2, "some lines should be dropped when channel is full")
	assert.Positive(t, received, "at least some lines should be delivered")
}

// numberedLines returns a stream of n lines and a reader that collects what
// arrives on out, taking its time over each line.
func numberedLines(n int) io.ReadCloser {
	var sb strings.Builder
	for i := range n {
		fmt.Fprintf(&sb, "line %d\n", i)
	}
	return io.NopCloser(strings.NewReader(sb.String()))
}

func collectSlowly(out <-chan *LogItem) (lines *[]string, done chan struct{}) {
	lines, done = new([]string), make(chan struct{})
	go func() {
		defer close(done)
		for item := range out {
			if !item.IsError {
				*lines = append(*lines, strings.TrimSpace(string(item.Bytes)))
			}
			time.Sleep(50 * time.Microsecond)
		}
	}()
	return lines, done
}

// The first lines of a stream are history the server replays, as many as the
// requested tail. They have to arrive however slowly they are read.
func TestReadLogs_KeepsTheBacklog(t *testing.T) {
	const backlog = 100
	out := make(chan *LogItem, 2)
	opts := &LogOptions{Path: "ns/pod", Container: "c1", Lines: backlog}
	lines, done := collectSlowly(out)

	result := readLogs(context.Background(), numberedLines(backlog), out, opts)
	close(out)
	<-done

	assert.Equal(t, streamEOF, result)
	assert.Len(t, *lines, backlog)
}

// Past the backlog the stream is live: a reader that falls behind loses lines
// rather than holding up the stream.
func TestReadLogs_DropsOnlyPastTheBacklog(t *testing.T) {
	const backlog, live = 10, 200
	out := make(chan *LogItem, 2)
	opts := &LogOptions{Path: "ns/pod", Container: "c1", Lines: backlog}
	lines, done := collectSlowly(out)

	result := readLogs(context.Background(), numberedLines(backlog+live), out, opts)
	close(out)
	<-done

	assert.Equal(t, streamEOF, result)
	want := make([]string, backlog)
	for i := range want {
		want[i] = fmt.Sprintf("line %d", i)
	}
	if assert.GreaterOrEqual(t, len(*lines), backlog) {
		assert.Equal(t, want, (*lines)[:backlog])
	}
	assert.Less(t, len(*lines), backlog+live, "live lines should be dropped when the channel is full")
}

// A snapshot is history from end to end, so all of it has to arrive.
func TestReadLogs_FullLogKeepsEveryLine(t *testing.T) {
	const lineCount = 200
	out := make(chan *LogItem, 2)
	opts := &LogOptions{Path: "ns/pod", Container: "c1", FullLog: true}
	lines, done := collectSlowly(out)

	result := readLogs(context.Background(), numberedLines(lineCount), out, opts)
	close(out)
	<-done

	assert.Equal(t, streamEOF, result)
	assert.Len(t, *lines, lineCount)
}

// The API serves the current log file from its start and stops at the byte
// limit, so a snapshot has to say whether it got to the end of that file.
func TestReadLogs_FullLogSaysWhereItEnded(t *testing.T) {
	const lineCount = 20
	uu := map[string]struct {
		limit int64
		e     string
	}{
		"whole-file": {
			limit: 1 << 20,
			e:     "end of the current log file (20 lines",
		},
		"cut-off": {
			limit: 64,
			e:     "newest lines are missing",
		},
	}

	for k, u := range uu {
		t.Run(k, func(t *testing.T) {
			out := make(chan *LogItem, 2*lineCount)
			opts := &LogOptions{Path: "ns/pod", Container: "c1", FullLog: true, LimitBytes: u.limit}

			readLogs(context.Background(), numberedLines(lineCount), out, opts)
			close(out)

			var notices []string
			for item := range out {
				if item.IsError {
					notices = append(notices, string(item.Bytes))
				}
			}
			if assert.Len(t, notices, 1) {
				assert.Contains(t, notices[0], u.e)
			}
		})
	}
}

func TestReadLogs_CancelStopsEarly(t *testing.T) {
	// out is sized to fill exactly with the pre-cancel lines, so the final
	// line can only be read once ctx is canceled, forcing a deterministic
	// streamCanceled result instead of racing the send-vs-cancel select.
	const preCancelLines = 5
	pr, pw := io.Pipe()
	stream := io.NopCloser(pr)
	out := make(chan *LogItem, preCancelLines)
	opts := &LogOptions{Path: "ns/pod", Container: "c1"}

	ctx, cancel := context.WithCancel(context.Background())

	releaseWriter := make(chan struct{})
	go func() {
		for range preCancelLines {
			_, _ = pw.Write([]byte("line\n"))
		}
		<-releaseWriter
		_, _ = pw.Write([]byte("line\n"))
		_ = pw.Close()
	}()

	done := make(chan streamResult, 1)
	go func() {
		done <- readLogs(ctx, stream, out, opts)
	}()

	cancel()
	close(releaseWriter)

	result := <-done
	assert.Equal(t, streamCanceled, result)
}

func TestReadLogs_PartialLineAtEOF(t *testing.T) {
	// Input without trailing newline
	input := "full line\npartial line without newline"
	stream := io.NopCloser(strings.NewReader(input))
	out := make(chan *LogItem, 100)
	opts := &LogOptions{Path: "ns/pod", Container: "c1"}

	result := readLogs(context.Background(), stream, out, opts)
	close(out)

	assert.Equal(t, streamEOF, result)

	var items []*LogItem
	for item := range out {
		items = append(items, item)
	}
	// Should get: full line, partial line, and the EOF error message
	assert.GreaterOrEqual(t, len(items), 2, "should emit partial line before EOF")

	// Find the partial line (non-error item that doesn't end with newline)
	foundPartial := false
	for _, item := range items {
		if !item.IsError && strings.Contains(string(item.Bytes), "partial line without newline") {
			foundPartial = true
		}
	}
	assert.True(t, foundPartial, "partial line at EOF should be emitted")
}

func TestBacklogLines(t *testing.T) {
	uu := map[string]struct {
		opts LogOptions
		e    int64
	}{
		"tail": {
			opts: LogOptions{Lines: 100, SinceSeconds: -1},
			e:    100,
		},
		"time-window": {
			opts: LogOptions{Lines: 100, Buffer: 5000, SinceSeconds: 60},
			e:    5000,
		},
		"time-window-unbounded": {
			opts: LogOptions{Lines: 100, SinceSeconds: 60},
			e:    -1,
		},
		"head": {
			opts: LogOptions{Lines: 100, Head: true},
			e:    -1,
		},
		"full-log": {
			opts: LogOptions{Lines: 100, Buffer: 5000, FullLog: true},
			e:    -1,
		},
	}

	for k, u := range uu {
		t.Run(k, func(t *testing.T) {
			assert.Equal(t, u.e, backlogLines(u.opts.ToPodLogOptions()))
		})
	}
}
