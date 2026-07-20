// SPDX-License-Identifier: Apache-2.0
// Copyright Authors of K9s

package tviewx_test

import (
	"strings"
	"testing"

	"github.com/derailed/k9s/internal/ui/tviewx"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func translate(t *testing.T, in ...string) string {
	t.Helper()
	var sb strings.Builder
	w := tviewx.ANSIWriter(&sb)
	for _, s := range in {
		n, err := w.Write([]byte(s))
		require.NoError(t, err)
		require.Equal(t, len(s), n)
	}
	return sb.String()
}

func TestAnsiWriter(t *testing.T) {
	uu := map[string]struct {
		in, e string
	}{
		"plain": {
			in: "no escapes at all",
			e:  "no escapes at all",
		},
		"basic-color": {
			in: "\x1b[36mcyan\x1b[39mplain",
			e:  "[teal]cyan[-]plain",
		},
		"fg-bg": {
			in: "\x1b[31;44mtext",
			e:  "[maroon:navy]text",
		},
		"underline-off-explicit": {
			in: "a\x1b[4mb\x1b[24mc",
			e:  "a[::u]b[::U]c",
		},
		"underline-off-via-reset": {
			in: "x\x1b[4;36my\x1b[0mz",
			e:  "x[teal::u]y[-::U]z",
		},
		"underline-colon-styles": {
			in: "\x1b[4:3mcurly\x1b[4:0moff",
			e:  "[::u]curly[::U]off",
		},
		"bold-dim-off": {
			in: "\x1b[1;2ma\x1b[22mb",
			e:  "[::bd]a[::BD]b",
		},
		"eight-bit": {
			in: "\x1b[38;5;209mX",
			e:  "[#ff6633]X",
		},
		"true-color": {
			in: "\x1b[38;2;1;2;3mX",
			e:  "[#010203]X",
		},
		"true-color-colon-itu": {
			in: "\x1b[38:2::10:20:30mX",
			e:  "[#0a141e]X",
		},
		"attrs-after-extended-color": {
			in: "\x1b[38;5;209;4mX\x1b[0mY",
			e:  "[#ff6633::u]X[-::U]Y",
		},
		"redundant-sgr-emits-nothing": {
			in: "\x1b[39ma\x1b[24mb",
			e:  "ab",
		},
		"osc-hyperlink-swallowed": {
			in: "\x1b]8;;http://example.com\x07link\x1b]8;;\x07 done",
			e:  "link done",
		},
		"osc-st-terminated": {
			in: "\x1b]0;title\x1b\\after",
			e:  "after",
		},
		"full-reset-ris": {
			in: "\x1b[4;31mu\x1bcplain",
			e:  "[maroon::u]u[-::U]plain",
		},
	}

	for k := range uu {
		u := uu[k]
		t.Run(k, func(t *testing.T) {
			assert.Equal(t, u.e, translate(t, u.in))
		})
	}
}

func TestAnsiWriterStateAcrossWrites(t *testing.T) {
	// Attribute state must persist across Write calls: the off-switch arrives
	// in a later write (k9s writes one log line per call).
	got := translate(t, "\x1b[4munder\n", "still\x1b[0m plain\n")
	assert.Equal(t, "[::u]under\n[::u]still[::U] plain\n", got)
}

// TestAnsiWriterLinesStandAlone checks that every line carries the style it
// starts with. A text view drops whole lines, when it is cleared or trims to
// its line limit, and with them the tags that set up the style of what follows.
func TestAnsiWriterLinesStandAlone(t *testing.T) {
	uu := map[string]struct {
		in []string
		e  string
	}{
		"open-style-carries-over": {
			in: []string{"\x1b[31mfoo\n", "bar\n"},
			e:  "[maroon]foo\n[maroon]bar\n",
		},
		"same-style-set-again": {
			in: []string{"\x1b[31mfoo\n", "\x1b[31mbar\n"},
			e:  "[maroon]foo\n[maroon]bar\n",
		},
		"reset-at-line-start": {
			in: []string{"\x1b[31mfoo\n", "\x1b[0mbar\n"},
			e:  "[maroon]foo\n[-]bar\n",
		},
		"other-color-keeps-open-attribute": {
			in: []string{"\x1b[1;31mfoo\n", "\x1b[32mbar\n"},
			e:  "[maroon::b]foo\n[green::b]bar\n",
		},
		"attribute-off-at-line-start": {
			in: []string{"\x1b[1;31mfoo\n", "\x1b[22mbar\n"},
			e:  "[maroon::b]foo\n[maroon::B]bar\n",
		},
		"empty-line-gets-no-tag": {
			in: []string{"\x1b[31mfoo\n\nbar\n"},
			e:  "[maroon]foo\n\n[maroon]bar\n",
		},
		"closed-style-needs-no-tag": {
			in: []string{"\x1b[31mfoo\x1b[0m\n", "bar\n"},
			e:  "[maroon]foo[-]\nbar\n",
		},
	}

	for k := range uu {
		u := uu[k]
		t.Run(k, func(t *testing.T) {
			assert.Equal(t, u.e, translate(t, u.in...))
		})
	}
}

// firstCellColor draws tv and returns the foreground of its top left cell.
func firstCellColor(t *testing.T, tv *tview.TextView) tcell.Color {
	t.Helper()
	s := tcell.NewSimulationScreen("UTF-8")
	require.NoError(t, s.Init())
	defer s.Fini()
	s.SetSize(20, 4)
	tv.SetRect(0, 0, 20, 4)
	tv.Draw(s)
	s.Show()
	cells, _, _ := s.GetContents()
	fg, _, _ := cells[0].Style.Decompose()

	return fg
}

// TestAnsiWriterKeepsColorAfterClear covers a log view that is emptied and
// refilled, as on a filter change, while the stream left a color open.
func TestAnsiWriterKeepsColorAfterClear(t *testing.T) {
	tv := tview.NewTextView().SetDynamicColors(true)
	w := tviewx.ANSIWriter(tv)

	_, err := w.Write([]byte("\x1b[31mfoo\n"))
	require.NoError(t, err)
	require.Equal(t, tcell.ColorMaroon, firstCellColor(t, tv))

	tv.Clear()
	_, err = w.Write([]byte("\x1b[31mbar\n"))
	require.NoError(t, err)
	assert.Equal(t, tcell.ColorMaroon, firstCellColor(t, tv))
}

// TestAnsiWriterKeepsColorPastLineLimit covers a text view trimming its oldest
// lines, among them the one that switched the color on.
func TestAnsiWriterKeepsColorPastLineLimit(t *testing.T) {
	tv := tview.NewTextView().SetDynamicColors(true).SetMaxLines(2)
	w := tviewx.ANSIWriter(tv)

	_, err := w.Write([]byte("\x1b[31mfirst\n"))
	require.NoError(t, err)
	for range 4 {
		_, err = w.Write([]byte("more\n"))
		require.NoError(t, err)
		firstCellColor(t, tv) // a draw is what trims the buffer
	}
	assert.Equal(t, tcell.ColorMaroon, firstCellColor(t, tv))
}

// TestAnsiWriterUnderlineNotSticky renders through a real TextView onto a
// simulation screen and asserts the underline actually turns off. This is the
// regression test for the "everything underlined" log view: tview.ANSIWriter's
// SGR-0 translation clears only the underline attribute bit, not the
// tcell.UnderlineStyle that rendering is keyed on, so one ESC[4m in a log
// stream underlined everything after it.
func TestAnsiWriterUnderlineNotSticky(t *testing.T) {
	s := tcell.NewSimulationScreen("UTF-8")
	require.NoError(t, s.Init())
	defer s.Fini()
	s.SetSize(80, 10)

	tv := tview.NewTextView()
	tv.SetDynamicColors(true).SetWrap(false).SetRect(0, 0, 80, 10)

	w := tviewx.ANSIWriter(tv)
	_, err := w.Write([]byte("with \x1b[4munderline\x1b[0m tail\nnext line\n"))
	require.NoError(t, err)

	tv.Draw(s)
	s.Show()

	cells, cw, _ := s.GetContents()
	underlined := func(row, col int) bool {
		c := cells[row*cw+col]
		_, _, attrs := c.Style.Decompose()
		return attrs&tcell.AttrUnderline != 0 ||
			c.Style.GetUnderlineStyle() != tcell.UnderlineStyleNone
	}

	assert.False(t, underlined(0, 0), "prefix must not be underlined")
	assert.True(t, underlined(0, 5), "SGR 4 span must be underlined")
	assert.False(t, underlined(0, 15), "tail after SGR 0 must not be underlined")
	assert.False(t, underlined(1, 0), "next line must not be underlined")
}
