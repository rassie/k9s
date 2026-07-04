// SPDX-License-Identifier: Apache-2.0
// Copyright Authors of K9s

package model

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/derailed/k9s/internal/client"
	"github.com/derailed/k9s/internal/dao"
	"github.com/stretchr/testify/assert"
)

func TestUpdateLogs(t *testing.T) {
	size := 100
	m := NewLog(client.NewGVR("fred"), makeLogOpts(size), 10*time.Millisecond)
	m.Init(makeFactory())

	v := newMockLogView()
	m.AddListener(v)

	c := make(dao.LogChan, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.updateLogs(ctx, c, nil)

	for i := range 2 * size {
		c <- dao.NewLogItemFromString("line" + strconv.Itoa(i))
	}
	time.Sleep(2 * time.Second)
	assert.Equal(t, size, v.count)
}

func BenchmarkUpdateLogs(b *testing.B) {
	size := 100
	m := NewLog(client.NewGVR("fred"), makeLogOpts(size), 10*time.Millisecond)
	m.Init(makeFactory())

	v := newMockLogView()
	m.AddListener(v)

	c := make(dao.LogChan)
	go func() {
		m.updateLogs(context.Background(), c, nil)
	}()
	item := dao.NewLogItem([]byte("\033[0;38m2018-12-14T10:36:43.326972-07:00 \033[0;32mblee line"))

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		c <- item
	}
	close(c)
}

// Helpers...

func makeLogOpts(count int) *dao.LogOptions {
	return &dao.LogOptions{
		Path:      "fred",
		Container: "blee",
		Lines:     int64(count),
		Buffer:    int64(count),
	}
}

type mockLogView struct {
	count int
}

func newMockLogView() *mockLogView {
	return &mockLogView{}
}

func (t *mockLogView) LogChanged(ll [][]byte) {
	t.count += len(ll)
}
func (*mockLogView) LogStop()              {}
func (*mockLogView) LogCanceled()          {}
func (*mockLogView) LogResume()            {}
func (*mockLogView) LogCleared()           {}
func (*mockLogView) LogFailed(error)       {}
func (*mockLogView) LogLoading(int, int64) {}

// ----------------------------------------------------------------------------
// Snapshots...

func TestBeginLoadHoldsOnlyASnapshotBack(t *testing.T) {
	m := NewLog(client.NewGVR("fred"), makeLogOpts(10), 5*time.Millisecond)
	assert.Nil(t, m.beginLoad(1))

	m, _ = newSnapshotLog()
	assert.NotNil(t, m.beginLoad(1))
}

// A snapshot is shown in one piece: nothing reaches the listeners while it
// loads, however much comes in and however long the stream pauses.
func TestSnapshotArrivesInOnePiece(t *testing.T) {
	m, v := newSnapshotLog()
	c := make(dao.LogChan)
	done := m.runSnapshot(c, m.beginLoad(1))

	sendLines(c, 0, 25)
	time.Sleep(4 * m.flushTimeout)
	assert.Empty(t, v.seen())
	sendLines(c, 25, 50)
	assert.Empty(t, v.seen())

	close(c)
	<-done
	assert.Equal(t, []int{50}, v.seen())
}

func TestSnapshotWaitsForEveryStream(t *testing.T) {
	m, v := newSnapshotLog()
	c1, c2 := make(dao.LogChan), make(dao.LogChan)
	snap := m.beginLoad(2)
	done1, done2 := m.runSnapshot(c1, snap), m.runSnapshot(c2, snap)

	sendLines(c1, 0, 10)
	close(c1)
	<-done1
	assert.Empty(t, v.seen())

	sendLines(c2, 10, 30)
	close(c2)
	<-done2
	assert.Equal(t, []int{30}, v.seen())
}

// Whatever redraws the log from the model has to wait as well, or the lines it
// shows would be shown again when the snapshot is complete.
func TestSnapshotIsNotRedrawnWhileLoading(t *testing.T) {
	m, v := newSnapshotLog()
	c := make(dao.LogChan)
	done := m.runSnapshot(c, m.beginLoad(1))

	sendLines(c, 0, 20)
	m.ToggleShowTimestamp(true)
	m.Filter("line")
	m.ClearFilter()
	m.Notify()
	assert.Empty(t, v.seen())
	assert.Zero(t, v.cleared())

	close(c)
	<-done
	assert.Equal(t, []int{20}, v.seen())
}

// The end of a load is reported even when there is nothing to show for it.
func TestSnapshotWithoutMatchingLinesStillEnds(t *testing.T) {
	m, v := newSnapshotLog()
	c := make(dao.LogChan)
	done := m.runSnapshot(c, m.beginLoad(1))

	m.Filter("no such thing")
	sendLines(c, 0, 20)
	close(c)
	<-done
	assert.Equal(t, []int{0}, v.seen())
}

func TestSnapshotOfAnAbandonedLoadIsDropped(t *testing.T) {
	m, v := newSnapshotLog()
	old := make(dao.LogChan)
	oldDone := m.runSnapshot(old, m.beginLoad(1))

	m.Stop()
	m.Clear()
	c := make(dao.LogChan)
	done := m.runSnapshot(c, m.beginLoad(1))
	close(old)
	<-oldDone
	assert.Empty(t, v.seen())

	sendLines(c, 0, 5)
	close(c)
	<-done
	assert.Equal(t, []int{5}, v.seen())
}

func TestSnapshotOfAnAbandonedLoadGoesQuiet(t *testing.T) {
	m, v := newSnapshotLog()
	m.loadingInterval = 0
	c := make(dao.LogChan)
	done := m.runSnapshot(c, m.beginLoad(1))

	m.Stop()
	sendLines(c, 0, 3)
	close(c)
	<-done
	assert.Equal(t, [][2]int64{{0, 0}}, v.progress())
	assert.Empty(t, v.seen())
}

func TestSnapshotReportsItsProgress(t *testing.T) {
	uu := map[string]struct {
		interval time.Duration
		e        [][2]int64
	}{
		"every-line": {
			e: [][2]int64{{0, 0}, {1, 5}, {2, 10}, {3, 15}},
		},
		"throttled": {
			interval: time.Hour,
			e:        [][2]int64{{0, 0}},
		},
	}

	for k, u := range uu {
		t.Run(k, func(t *testing.T) {
			m, v := newSnapshotLog()
			m.loadingInterval = u.interval
			c := make(dao.LogChan)
			done := m.runSnapshot(c, m.beginLoad(1))

			sendLines(c, 0, 3)
			close(c)
			<-done
			assert.Equal(t, u.e, v.progress())
		})
	}
}

func newSnapshotLog() (*Log, *snapshotView) {
	opts := makeLogOpts(10)
	opts.FullLog = true
	m := NewLog(client.NewGVR("fred"), opts, 5*time.Millisecond)
	v := new(snapshotView)
	m.AddListener(v)

	return m, v
}

// runSnapshot reads c the way load does and closes the returned channel once
// the reader is gone.
func (l *Log) runSnapshot(c dao.LogChan, snap *snapshot) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		l.updateLogs(context.Background(), c, snap)
	}()

	return done
}

// sendLines sends lines of five bytes each.
func sendLines(c dao.LogChan, from, to int) {
	for i := from; i < to; i++ {
		c <- dao.NewLogItemFromString("ln" + strconv.Itoa(100+i))
	}
}

// snapshotView records what a model tells its listeners. Unlike mockLogView it
// may be read while the model is still at work.
type snapshotView struct {
	mx      sync.Mutex
	batches []int
	clears  int
	loading [][2]int64
}

func (v *snapshotView) LogChanged(ll [][]byte) {
	v.mx.Lock()
	defer v.mx.Unlock()
	v.batches = append(v.batches, len(ll))
}

func (v *snapshotView) LogCleared() {
	v.mx.Lock()
	defer v.mx.Unlock()
	v.clears++
}

func (v *snapshotView) LogLoading(lines int, size int64) {
	v.mx.Lock()
	defer v.mx.Unlock()
	v.loading = append(v.loading, [2]int64{int64(lines), size})
}

func (*snapshotView) LogStop()        {}
func (*snapshotView) LogCanceled()    {}
func (*snapshotView) LogResume()      {}
func (*snapshotView) LogFailed(error) {}

// seen returns the size of every batch of lines delivered so far.
func (v *snapshotView) seen() []int {
	v.mx.Lock()
	defer v.mx.Unlock()

	return append([]int(nil), v.batches...)
}

func (v *snapshotView) cleared() int {
	v.mx.Lock()
	defer v.mx.Unlock()

	return v.clears
}

func (v *snapshotView) progress() [][2]int64 {
	v.mx.Lock()
	defer v.mx.Unlock()

	return append([][2]int64(nil), v.loading...)
}
