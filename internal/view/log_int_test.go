// SPDX-License-Identifier: Apache-2.0
// Copyright Authors of K9s

package view

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/derailed/k9s/internal/client"
	"github.com/derailed/k9s/internal/dao"
	"github.com/derailed/k9s/internal/ui"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLogAutoScroll(t *testing.T) {
	opts := dao.LogOptions{
		Path:            "fred/p1",
		Container:       "blee",
		SingleContainer: true,
	}
	v := NewLog(client.PodGVR, &opts)
	require.NoError(t, v.Init(makeContext(t)))
	ii := dao.NewLogItems()
	ii.Add(dao.NewLogItemFromString("blee"), dao.NewLogItemFromString("bozo"))
	v.GetModel().Set(ii)
	v.GetModel().Notify()

	assert.Len(t, v.Hints(), 19)

	v.toggleAutoScrollCmd(nil)
	assert.Equal(t, "Autoscroll:Off     ColumnLock:Off     FullScreen:Off     Timestamps:Off     Wrap:Off", v.Indicator().GetText(true))
}

func TestLogColumnLock(t *testing.T) {
	opts := dao.LogOptions{
		Path:      "fred/p1",
		Container: "blee",
	}
	v := NewLog(client.PodGVR, &opts)
	require.NoError(t, v.Init(makeContext(t)))

	buff := dao.NewLogItems()
	for i := range 100 {
		buff.Add(dao.NewLogItemFromString(fmt.Sprintf("line-%d\n", i)))
	}
	v.GetModel().Set(buff)

	v.toggleColumnLockCmd(nil)
	const column = 2
	v.Logs().ScrollTo(-1, column)
	v.toggleAutoScrollCmd(nil)

	r, c := v.Logs().GetScrollOffset()
	assert.Equal(t, -1, r)
	assert.Equal(t, column, c)
}

func TestLogViewNav(t *testing.T) {
	opts := dao.LogOptions{
		Path:      "fred/p1",
		Container: "blee",
	}
	v := NewLog(client.PodGVR, &opts)
	require.NoError(t, v.Init(makeContext(t)))

	buff := dao.NewLogItems()
	for i := range 100 {
		buff.Add(dao.NewLogItemFromString(fmt.Sprintf("line-%d\n", i)))
	}
	v.GetModel().Set(buff)
	v.toggleAutoScrollCmd(nil)

	r, _ := v.Logs().GetScrollOffset()
	assert.Equal(t, -1, r)
}

func TestLogViewClear(t *testing.T) {
	opts := dao.LogOptions{
		Path:      "fred/p1",
		Container: "blee",
	}
	v := NewLog(client.PodGVR, &opts)
	require.NoError(t, v.Init(makeContext(t)))

	v.toggleAutoScrollCmd(nil)
	v.Logs().SetText("blee\nblah")
	v.Logs().Clear()

	assert.Empty(t, v.Logs().GetText(true))
}

func TestLogTimestamp(t *testing.T) {
	opts := dao.LogOptions{
		Path:      "fred/blee",
		Container: "c1",
	}
	l := NewLog(client.NewGVR("test"), &opts)
	require.NoError(t, l.Init(makeContext(t)))
	ii := dao.NewLogItems()
	ii.Add(
		&dao.LogItem{
			Pod:       "fred/blee",
			Container: "c1",
			Bytes:     []byte("ttt Testing 1, 2, 3\n"),
		},
	)
	var list logList
	l.GetModel().AddListener(&list)
	l.GetModel().Set(ii)
	l.SendKeys(ui.KeyT)
	l.Logs().Clear()
	ll := make([][]byte, ii.Len())
	ii.Lines(0, true, ll)
	l.Flush(ll)

	assert.Equal(t, fmt.Sprintf("%-30s %s", "ttt", "fred/blee c1 Testing 1, 2, 3\n"), l.Logs().GetText(true))
	assert.Equal(t, 2, list.change)
	assert.Equal(t, 2, list.clear)
	assert.Equal(t, 0, list.fail)
}

func TestLogFilter(t *testing.T) {
	opts := dao.LogOptions{
		Path:      "fred/blee",
		Container: "c1",
	}
	l := NewLog(client.NewGVR("test"), &opts)
	require.NoError(t, l.Init(makeContext(t)))
	buff := dao.NewLogItems()
	buff.Add(
		dao.NewLogItemFromString("duh"),
		dao.NewLogItemFromString("zorg"),
	)
	var list logList
	l.GetModel().AddListener(&list)
	l.GetModel().Set(buff)
	l.SendKeys(ui.KeySlash)
	l.SendStrokes("zorg")

	assert.Equal(t, "duhzorg", list.lines)
	assert.Equal(t, 1, list.change)
	assert.Equal(t, 1, list.clear)
	assert.Equal(t, 0, list.fail)
}

// ----------------------------------------------------------------------------
// Helpers...

type logList struct {
	change, clear, fail int
	lines               string
}

func (l *logList) LogChanged(ll [][]byte) {
	l.change++
	l.lines = ""
	for _, line := range ll {
		l.lines += string(line)
	}
}
func (*logList) LogCanceled()          {}
func (*logList) LogStop()              {}
func (*logList) LogResume()            {}
func (*logList) LogLoading(int, int64) {}
func (l *logList) LogCleared()         { l.clear++ }
func (l *logList) LogFailed(error)     { l.fail++ }

func TestLogAppendReplacesThePlaceholder(t *testing.T) {
	v := NewLog(client.PodGVR, &dao.LogOptions{Path: "fred/p1", Container: "blee"})
	require.NoError(t, v.Init(makeContext(t)))

	v.appendLines([][]byte{[]byte("blee\n")})
	v.appendLines([][]byte{[]byte("bozo\n")})

	assert.Equal(t, "blee\nbozo\n", v.Logs().GetText(true))
}

// A log line that happens to read like the placeholder is still a log line.
func TestLogAppendKeepsALineThatReadsLikeThePlaceholder(t *testing.T) {
	v := NewLog(client.PodGVR, &dao.LogOptions{Path: "fred/p1", Container: "blee"})
	require.NoError(t, v.Init(makeContext(t)))

	v.appendLines([][]byte{[]byte(logMessage)})
	v.appendLines([][]byte{[]byte("bozo\n")})

	assert.Equal(t, logMessage+"bozo\n", v.Logs().GetText(true))
}

// While a snapshot loads, the view says how far it has come.
func TestLogLoadingShowsProgress(t *testing.T) {
	v := NewLog(client.PodGVR, &dao.LogOptions{Path: "fred/p1", Container: "blee", FullLog: true})
	require.NoError(t, v.Init(makeContext(t)))
	v.clearLogs()

	v.showLoading(0, 0)
	assert.Equal(t, "Loading the current log file...\n", v.Logs().GetText(true))

	v.showLoading(1234, 5<<20)
	assert.Equal(t, "Loading the current log file... 1234 lines, 5.0 MiB\n", v.Logs().GetText(true))

	v.appendLines([][]byte{[]byte("blee\n")})
	assert.Equal(t, "blee\n", v.Logs().GetText(true))

	// The next load starts over.
	v.clearLogs()
	v.showLoading(0, 0)
	assert.Equal(t, "Loading the current log file...\n", v.Logs().GetText(true))
}

// Updates reach the view in no guaranteed order. Progress that comes in after
// the log, after the news that there is none, or after its failure must not
// take their place.
func TestLogLoadingNeverCoversTheLog(t *testing.T) {
	uu := map[string]func(v *Log){
		"lines":    func(v *Log) { v.appendLines([][]byte{[]byte("blee\n")}) },
		"no-lines": func(v *Log) { v.appendLines(nil) },
		"failure":  func(v *Log) { v.showFailure(errors.New("boom")) },
	}

	for k, arrive := range uu {
		t.Run(k, func(t *testing.T) {
			v := NewLog(client.PodGVR, &dao.LogOptions{Path: "fred/p1", Container: "blee", FullLog: true})
			require.NoError(t, v.Init(makeContext(t)))
			v.clearLogs()
			v.showLoading(10, 100)

			arrive(v)
			shown := v.Logs().GetText(true)
			v.showLoading(20, 200)
			assert.Equal(t, shown, v.Logs().GetText(true))
			assert.NotContains(t, shown, "Loading")
		})
	}
}

// Turning autoscroll off pauses a stream. A snapshot comes in one piece and is
// shown regardless.
func TestLogAutoScrollOffHoldsOnlyAStream(t *testing.T) {
	uu := map[string]struct {
		fullLog bool
		e       string
	}{
		"stream":   {},
		"snapshot": {fullLog: true, e: "blee\n"},
	}

	for k, u := range uu {
		t.Run(k, func(t *testing.T) {
			v := NewLog(client.PodGVR, &dao.LogOptions{Path: "fred/p1", Container: "blee", FullLog: u.fullLog})
			require.NoError(t, v.Init(makeContext(t)))
			v.toggleAutoScrollCmd(nil)

			v.appendLines([][]byte{[]byte("blee\n")})
			assert.Equal(t, u.e, v.Logs().GetText(true))
		})
	}
}

// Appending must not cost more the more log the view already holds. The
// smallest of a few appends is taken so that a reallocation of the growing
// buffer does not count.
func TestLogAppendDoesNotReadBackTheBuffer(t *testing.T) {
	v := NewLog(client.PodGVR, &dao.LogOptions{Path: "fred/p1", Container: "blee"})
	require.NoError(t, v.Init(makeContext(t)))

	batch := make([][]byte, 100)
	for i := range batch {
		batch[i] = []byte(strings.Repeat("x", 200) + "\n")
	}
	for range 50 {
		v.appendLines(batch)
	}

	least := ^uint64(0)
	for range 5 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		v.appendLines(batch)
		runtime.ReadMemStats(&after)
		least = min(least, after.TotalAlloc-before.TotalAlloc)
	}

	assert.Less(t, least, uint64(256<<10), "bytes allocated by one append into a 1 MiB view")
}

// visibleLogRows is how many lines a following logScreen shows: its height
// less the empty row after the last line break.
const visibleLogRows = 11

// logScreen draws the log view the way the event loop would after each update.
type logScreen struct {
	t      *testing.T
	v      *Log
	screen tcell.SimulationScreen
	n      int
}

func newLogScreen(t *testing.T, wrap bool) *logScreen {
	t.Helper()
	v := NewLog(client.PodGVR, &dao.LogOptions{Path: "fred/p1", Container: "blee"})
	require.NoError(t, v.Init(makeContext(t)))
	screen := tcell.NewSimulationScreen("UTF-8")
	require.NoError(t, screen.Init())
	screen.SetSize(40, 12)
	v.logs.SetWrap(wrap)
	v.logs.SetRect(0, 0, 40, 12)

	return &logScreen{t: t, v: v, screen: screen}
}

func (s *logScreen) draw() {
	s.v.logs.Draw(s.screen)
	s.screen.Show()
}

// feed appends a batch of numbered lines, each long enough to wrap, and redraws.
func (s *logScreen) feed() {
	ll := make([][]byte, 100)
	for i := range ll {
		ll[i] = []byte(fmt.Sprintf("line %04d %s\n", s.n, strings.Repeat("x", 60)))
		s.n++
	}
	s.v.appendLines(ll)
	s.draw()
}

func (s *logScreen) press(k tcell.Key) {
	s.v.logs.InputHandler()(tcell.NewEventKey(k, 0, tcell.ModNone), func(tview.Primitive) {})
	s.draw()
}

// top returns the start of the first visible row.
func (s *logScreen) top() string {
	var sb strings.Builder
	for x := 1; x < 10; x++ {
		str, _, _ := s.screen.Get(x, 0)
		sb.WriteString(str)
	}

	return sb.String()
}

// rows returns what is on screen, row by row.
func (s *logScreen) rows() []string {
	w, h := s.screen.Size()
	rr := make([]string, h)
	for y := range rr {
		var sb strings.Builder
		for x := range w {
			str, _, _ := s.screen.Get(x, y)
			sb.WriteString(str)
		}
		rr[y] = sb.String()
	}

	return rr
}

// lineCount returns how many lines the view holds.
func (s *logScreen) lineCount() int {
	return strings.Count(s.v.logs.GetText(false), "\n")
}

// A view at its line limit drops its oldest lines as new ones come in. That
// must not move what the user looks at: one step up is one line up.
func TestLogScrollsUpByOneLineAtTheLineLimit(t *testing.T) {
	for _, wrap := range []bool{false, true} {
		t.Run(fmt.Sprintf("wrap=%v", wrap), func(t *testing.T) {
			s := newLogScreen(t, wrap)
			s.v.logs.SetLineLimit(50)
			for range 3 {
				s.feed()
			}
			before := s.rows()

			s.press(tcell.KeyUp)
			after := s.rows()
			assert.Equal(t, before[:len(before)-1], after[1:], "everything on screen moves down by one row")
			assert.NotEqual(t, before[0], after[0])
		})
	}
}

func TestLogKeepsToItsLineLimit(t *testing.T) {
	s := newLogScreen(t, false)
	s.v.logs.SetLineLimit(50)
	for range 5 {
		s.feed()
		assert.GreaterOrEqual(t, s.lineCount(), 50)
		assert.LessOrEqual(t, s.lineCount(), 62)
		assert.Equal(t, fmt.Sprintf("line %04d", s.n-visibleLogRows), s.top())
	}

	text := s.v.logs.GetText(true)
	assert.True(t, strings.HasPrefix(text, "line "), "the view has to start with a whole line")
	assert.True(t, strings.HasSuffix(text, fmt.Sprintf("line %04d %s\n", s.n-1, strings.Repeat("x", 60))))
}

// Lines are not the only thing written to the view, and not every write is one
// line. What is cut off is counted in line breaks all the same.
func TestLogLineLimitCountsLineBreaks(t *testing.T) {
	s := newLogScreen(t, false)
	s.v.logs.SetLineLimit(50)
	s.feed()
	for i := range 200 {
		_, _ = fmt.Fprintf(s.v.ansiWriter, "mark %04d\nand ", i)
		_, _ = fmt.Fprint(s.v.ansiWriter, "its second line\n")
		s.v.appendLines([][]byte{[]byte("blee\n")})
		s.draw()
	}

	assert.GreaterOrEqual(t, s.lineCount(), 50)
	assert.LessOrEqual(t, s.lineCount(), 62)
	text := s.v.logs.GetText(true)
	first, _, _ := strings.Cut(text, "\n")
	assert.Regexp(t, `^(mark \d{4}|and its second line|blee)$`, first, "the view has to start with a whole line")
	assert.True(t, strings.HasSuffix(text, "mark 0199\nand its second line\nblee\n"))
}

// Emptying the view takes lines away without the view's tally knowing. What
// comes next must not be cut short on the strength of that tally.
func TestLogLineLimitAfterAClear(t *testing.T) {
	s := newLogScreen(t, false)
	s.v.logs.SetLineLimit(50)
	s.feed()

	s.v.clearLogs()
	ll := make([][]byte, 20)
	for i := range ll {
		ll[i] = []byte("blee\n")
	}
	s.v.appendLines(ll)
	assert.Equal(t, 20, s.lineCount())
}

// A stream is held to the configured buffer size, a snapshot of the log file
// is kept whole.
func TestLogLineLimitGoesByTheFetchMode(t *testing.T) {
	uu := map[string]struct {
		fullLog bool
		e       int
	}{
		"stream":   {e: 50},
		"full-log": {fullLog: true, e: 300},
	}

	for k, u := range uu {
		t.Run(k, func(t *testing.T) {
			v := NewLog(client.PodGVR, &dao.LogOptions{Path: "fred/p1", Container: "blee", FullLog: u.fullLog})
			require.NoError(t, v.Init(makeContext(t)))
			v.app.Config.K9s.Logger.BufferSize = 50
			v.logs.SetLineLimit(20)

			v.applyRetentionBound()
			ll := make([][]byte, 100)
			for i := range ll {
				ll[i] = []byte("blee\n")
			}
			for range 3 {
				v.appendLines(ll)
			}
			assert.Equal(t, u.e, strings.Count(v.logs.GetText(false), "\n"))
		})
	}
}

// Zero means no limit.
func TestLogWithoutLineLimitKeepsEverything(t *testing.T) {
	s := newLogScreen(t, false)
	s.v.logs.SetLineLimit(0)
	for range 5 {
		s.feed()
	}

	assert.Equal(t, 500, s.lineCount())
}

// A view at its limit must not be measured anew for every draw.
func TestLogDrawAtTheLineLimitStaysCheap(t *testing.T) {
	s := newLogScreen(t, false)
	s.v.logs.SetLineLimit(5000)
	for range 60 {
		s.feed()
	}

	ll := [][]byte{[]byte("one more line\n")}
	fastest := time.Hour
	for range 10 {
		s.v.appendLines(ll)
		start := time.Now()
		s.draw()
		fastest = min(fastest, time.Since(start))
	}

	assert.Less(t, fastest, 20*time.Millisecond, "one draw of a view holding 5000 lines")
}

// A view nobody scrolled follows, whether or not it was drawn, showing its
// placeholder, before the first lines came in.
func TestLogFollowsFromTheStart(t *testing.T) {
	for _, drawnEmpty := range []bool{false, true} {
		t.Run(fmt.Sprintf("drawnEmpty=%v", drawnEmpty), func(t *testing.T) {
			s := newLogScreen(t, false)
			if drawnEmpty {
				s.draw()
			}

			for range 3 {
				s.feed()
				assert.Equal(t, fmt.Sprintf("line %04d", s.n-visibleLogRows), s.top())
				assert.False(t, s.v.logs.ScrolledUp())
			}
		})
	}
}

func TestLogFollowPausesWhenScrolledUp(t *testing.T) {
	for _, wrap := range []bool{false, true} {
		t.Run(fmt.Sprintf("wrap=%v", wrap), func(t *testing.T) {
			s := newLogScreen(t, wrap)
			s.feed()
			following := s.top()

			s.press(tcell.KeyUp)
			paused := s.top()
			require.NotEqual(t, following, paused)

			s.feed()
			assert.Equal(t, paused, s.top(), "new lines must not move a view that was scrolled up")
		})
	}
}

func TestLogFollowResumes(t *testing.T) {
	uu := map[string]func(s *logScreen){
		"end-key": func(s *logScreen) { s.press(tcell.KeyEnd) },
		"pushed-past-the-end": func(s *logScreen) {
			for range 3 {
				s.press(tcell.KeyDown)
			}
		},
	}

	for k, back := range uu {
		t.Run(k, func(t *testing.T) {
			s := newLogScreen(t, false)
			s.feed()
			s.press(tcell.KeyUp)
			back(s)
			before := s.top()

			s.feed()
			assert.NotEqual(t, before, s.top(), "the view should follow new lines again")
			assert.Equal(t, fmt.Sprintf("line %04d", s.n-visibleLogRows), s.top())
		})
	}
}

// A view at its line limit is trimmed as it follows. Neither following nor a
// pause may be thrown off by that.
func TestLogFollowAcrossTrimming(t *testing.T) {
	s := newLogScreen(t, false)
	s.v.logs.SetLineLimit(200)
	for range 3 {
		s.feed()
		assert.Equal(t, fmt.Sprintf("line %04d", s.n-visibleLogRows), s.top())
	}

	s.press(tcell.KeyUp)
	paused := fmt.Sprintf("line %04d", s.n-visibleLogRows-1)
	assert.Equal(t, paused, s.top(), "one step up is one line up")
	s.feed()
	assert.Equal(t, paused, s.top(), "new lines must not move a view that was scrolled up")

	for range 38 {
		s.press(tcell.KeyDown)
	}
	paused = fmt.Sprintf("line %04d", s.n-100-visibleLogRows-1+38)
	assert.Equal(t, paused, s.top())
	s.feed()
	assert.Equal(t, paused, s.top(), "scrolling down short of the end must not end the pause")

	s.press(tcell.KeyEnd)
	s.feed()
	assert.Equal(t, fmt.Sprintf("line %04d", s.n-visibleLogRows), s.top())
}

// A view whose reader went back to the end is trimmed like one that never
// left it.
func TestLogIsTrimmedAgainAfterAPause(t *testing.T) {
	uu := map[string][]tcell.Key{
		"end":               {tcell.KeyUp, tcell.KeyEnd},
		"end-from-last-row": {tcell.KeyUp, tcell.KeyDown, tcell.KeyEnd},
	}

	for k, keys := range uu {
		t.Run(k, func(t *testing.T) {
			s := newLogScreen(t, false)
			s.v.logs.SetLineLimit(200)
			for range 3 {
				s.feed()
			}
			for _, key := range keys {
				s.press(key)
			}

			s.feed()
			for range 5 {
				s.feed()
				assert.LessOrEqual(t, s.lineCount(), 250)
				assert.Equal(t, fmt.Sprintf("line %04d", s.n-visibleLogRows), s.top())
			}
		})
	}
}

// A reader who stays scrolled up does not hold on to the log for good. Once
// the view has twice its limit it follows again and is trimmed.
func TestLogPauseEndsAtTwiceTheLineLimit(t *testing.T) {
	s := newLogScreen(t, false)
	s.v.logs.SetLineLimit(200)
	for range 3 {
		s.feed()
	}
	s.press(tcell.KeyUp)
	paused := s.top()

	s.feed()
	s.feed()
	assert.Equal(t, paused, s.top())
	assert.Equal(t, 400, s.lineCount())

	s.feed()
	assert.Equal(t, 200, s.lineCount())
	assert.Equal(t, fmt.Sprintf("line %04d", s.n-visibleLogRows), s.top())
	assert.False(t, s.v.logs.ScrolledUp())

	s.feed()
	assert.Equal(t, fmt.Sprintf("line %04d", s.n-visibleLogRows), s.top())
}

// Lines that were cleared away do not count towards the end of a pause.
func TestLogPauseCountsOnlyTheLinesInTheView(t *testing.T) {
	s := newLogScreen(t, false)
	s.v.logs.SetLineLimit(200)
	s.feed()
	s.feed()
	s.v.clearLogs()
	ll := make([][]byte, 20)
	for i := range ll {
		ll[i] = []byte("blee\n")
	}
	s.v.appendLines(ll)
	s.draw()
	s.press(tcell.KeyUp)
	paused := s.top()

	s.feed()
	s.feed()
	assert.Equal(t, paused, s.top())
	assert.Equal(t, 220, s.lineCount())
}

// Following again ends a pause there and then, drawn or not.
func TestLogFollowEndEndsAPause(t *testing.T) {
	s := newLogScreen(t, false)
	s.feed()
	s.feed()
	s.press(tcell.KeyUp)
	require.True(t, s.v.logs.ScrolledUp())

	s.v.logs.FollowEnd(false)
	assert.False(t, s.v.logs.ScrolledUp())
}

// Emptying the view, as a new time range or a reload does, starts over at the
// end: a pause belongs to the lines that were scrolled, not to the view.
func TestLogFollowAfterClear(t *testing.T) {
	uu := map[string]tcell.Key{
		"one-line-up": tcell.KeyUp,
		"at-the-top":  tcell.KeyHome,
	}

	for k, key := range uu {
		t.Run(k, func(t *testing.T) {
			s := newLogScreen(t, false)
			s.feed()
			s.feed()
			s.press(key)

			s.v.clearLogs()
			for range 3 {
				s.feed()
				assert.Equal(t, fmt.Sprintf("line %04d", s.n-visibleLogRows), s.top())
				assert.False(t, s.v.logs.ScrolledUp())
			}
		})
	}
}

// Following must not cost more the more log the view already holds.
func TestLogFlushDoesNotMeasureTheBuffer(t *testing.T) {
	s := newLogScreen(t, false)
	s.v.logs.SetLineLimit(0)
	for range 200 {
		s.feed()
	}

	ll := [][]byte{[]byte("one more line\n")}
	fastest := time.Hour
	for range 10 {
		start := time.Now()
		s.v.Flush(ll)
		fastest = min(fastest, time.Since(start))
	}

	assert.Less(t, fastest, 20*time.Millisecond, "one flush into a view holding 20000 lines")
}
