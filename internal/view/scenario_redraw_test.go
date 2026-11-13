// SPDX-License-Identifier: Apache-2.0
// Copyright Authors of K9s

package view

import (
	"strings"
	"testing"
	"time"

	"github.com/derailed/k9s/internal/client"
	"github.com/gdamore/tcell/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// terminalGarbage is what another process, such as a cluster auth plugin
// asking for a login, writes straight to the terminal underneath k9s.
const terminalGarbage = "PLEASE LOG IN"

// scribble writes text onto the simulated terminal itself, bypassing tcell's
// back buffer the way output of another process does. Must run on the event
// loop goroutine, which owns the screen.
func scribble(screen tcell.SimulationScreen, row, col int, text string) {
	cells, w, _ := screen.GetContents()
	for i, r := range text {
		c := &cells[row*w+col+i]
		c.Runes, c.Bytes, c.Style = []rune{r}, []byte(string(r)), tcell.StyleDefault
	}
}

// terminalText returns what the simulated terminal currently shows.
func terminalText(screen tcell.SimulationScreen) string {
	cells, w, _ := screen.GetContents()
	var b strings.Builder
	for i, c := range cells {
		if i > 0 && i%w == 0 {
			b.WriteByte('\n')
		}
		if len(c.Runes) == 0 {
			b.WriteByte(' ')
			continue
		}
		b.WriteString(string(c.Runes))
	}

	return b.String()
}

// garbageRow and garbageCol place the garbage inside a blank stretch of the
// table, clear of borders and dialogs, which no draw touches unless asked to
// repaint everything.
const garbageRow, garbageCol = 10, 2

// settledText draws until the terminal stops changing, so focus changes and
// other queued updates are on screen before the test looks at it.
func (s *scenario) settledText(screen tcell.SimulationScreen) string {
	s.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	var prev string
	for {
		s.app.QueueUpdateDraw(func() {})
		var text string
		s.inLoop(func() { text = terminalText(screen) })
		if strings.TrimSpace(text) != "" && text == prev {
			return text
		}
		if time.Now().After(deadline) {
			s.t.Fatal("timed out waiting for the UI to settle")
		}
		prev = text
		time.Sleep(10 * time.Millisecond)
	}
}

// assertRedrawClearsGarbage scribbles over the running UI, checks that an
// ordinary draw and an unbound key leave the garbage in place, and that
// Ctrl-R restores what k9s drew.
func assertRedrawClearsGarbage(t *testing.T, s *scenario, screen tcell.SimulationScreen) {
	t.Helper()
	drawn := s.settledText(screen)
	s.inLoop(func() { scribble(screen, garbageRow, garbageCol, terminalGarbage) })

	// tcell only repaints cells that changed in its own buffer, so a regular
	// draw does not touch what someone else wrote to the terminal.
	s.app.QueueUpdateDraw(func() {})
	screen.InjectKey(tcell.KeyF12, 0, tcell.ModNone)
	s.app.QueueUpdateDraw(func() {})
	var text string
	s.inLoop(func() { text = terminalText(screen) })
	require.Contains(t, text, terminalGarbage, "an ordinary draw must leave the garbage alone, or this test proves nothing")

	screen.InjectKey(tcell.KeyCtrlR, 0, tcell.ModCtrl)
	s.eventually("Ctrl-R repaints the whole terminal", func() bool {
		text = terminalText(screen)
		return text == drawn
	})
}

// TestScenarioLoopRedraw repaints a table view that another process wrote
// over.
func TestScenarioLoopRedraw(t *testing.T) {
	s := newScenario(t)
	s.pushTable(client.NewGVR("test"), newScenarioTableModel("a", "b"))
	screen := s.runLoop()

	assertRedrawClearsGarbage(t, s, screen)
}

// TestScenarioLoopRedrawDialog repaints while a dialog is on top, which
// otherwise keeps the app-wide keys to itself.
func TestScenarioLoopRedrawDialog(t *testing.T) {
	s := newScenario(t)
	s.pushTable(client.NewGVR("test"), newScenarioTableModel("a", "b"))
	out := s.showDeleteDialog()
	screen := s.runLoop()

	assertRedrawClearsGarbage(t, s, screen)
	s.inLoop(func() {
		assert.True(t, s.app.Content.IsTopDialog(), "Ctrl-R must leave the dialog open")
	})
	s.inLoop(func() {
		assert.False(t, out.confirmed)
		assert.False(t, out.canceled)
	})
}
