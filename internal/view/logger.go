// SPDX-License-Identifier: Apache-2.0
// Copyright Authors of K9s

package view

import (
	"bytes"
	"context"
	"strings"

	"github.com/derailed/k9s/internal/config"
	"github.com/derailed/k9s/internal/model"
	"github.com/derailed/k9s/internal/ui"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Logger represents a generic log viewer.
type Logger struct {
	*tview.TextView

	actions        *ui.KeyActions
	app            *App
	title, subject string
	cmdBuff        *model.FishBuff
	lineLimit      int
	lineCount      int
	lastRow        int
	scrolledUp     bool
}

// NewLogger returns a logger viewer.
func NewLogger(app *App) *Logger {
	l := Logger{
		TextView: tview.NewTextView(),
		app:      app,
		actions:  ui.NewKeyActions(),
		cmdBuff:  model.NewFishBuff('/', model.FilterBuffer),
	}
	l.lastRow, _ = l.GetScrollOffset()

	return &l
}

// SetLineLimit sets how many lines the view keeps, zero meaning all of them.
// The view holds up to a quarter more before Trim cuts it back to the limit.
//
// tview's own limit (SetMaxLines) is not used: it trims in every draw of a
// full view, which means indexing the whole text again each time, and it
// restarts the row count when it does, so that the first step up from the end
// lands on the oldest line instead of the one above.
func (l *Logger) SetLineLimit(n int) {
	l.lineLimit = n
	l.SetMaxLines(0)
}

// Write adds to the view's text and keeps count of the lines for Trim.
func (l *Logger) Write(p []byte) (int, error) {
	l.lineCount += bytes.Count(p, []byte{'\n'})

	return l.TextView.Write(p)
}

// Trim drops the oldest lines once the view holds a good deal more than its
// limit. It is for a view that shows the end of its text and will go on doing
// so: the index tview keeps of the text starts over, and with it the row the
// view is scrolled to.
func (l *Logger) Trim() {
	if l.lineLimit <= 0 || l.lineCount <= l.lineLimit+l.lineLimit/4 {
		return
	}
	// The count is a tally of what was written and only says when to look. A
	// cleared or replaced text has fewer lines than that.
	text := l.GetText(false)
	l.lineCount = strings.Count(text, "\n")
	cut := 0
	for ; l.lineCount > l.lineLimit; l.lineCount-- {
		cut += strings.IndexByte(text[cut:], '\n') + 1
	}
	if cut > 0 {
		l.SetText(text[cut:])
	}
}

// Init initializes the viewer.
func (l *Logger) Init(_ context.Context) error {
	if l.title != "" {
		l.SetBorder(true)
	}
	l.SetScrollable(true).SetWrap(true)
	l.SetDynamicColors(true)
	l.SetTitleColor(tcell.ColorAqua)
	l.SetInputCapture(l.keyboard)
	l.SetBorderPadding(0, 0, 1, 1)

	l.app.Styles.AddListener(l)
	l.StylesChanged(l.app.Styles)

	l.app.Prompt().SetModel(l.cmdBuff)
	l.cmdBuff.AddListener(l)

	l.bindKeys()
	l.SetInputCapture(l.keyboard)

	return nil
}

// Draw draws the view and notes which way the user has scrolled since it was
// last drawn. A row offset below the one the last draw left behind means they
// moved up. One that the draw had to move itself means the view is at its end
// again: pulled back because they pushed against the end of the text, or
// carried along because they pressed End.
func (l *Logger) Draw(screen tcell.Screen) {
	before, _ := l.GetScrollOffset()
	l.TextView.Draw(screen)
	after, _ := l.GetScrollOffset()
	switch {
	case before < l.lastRow:
		l.scrolledUp = true
	case after != before:
		l.scrolledUp = false
	}
	l.lastRow = after
}

// Clear empties the view. A pause in following ends with the text it was
// scrolled in.
func (l *Logger) Clear() *tview.TextView {
	l.scrolledUp = false

	return l.TextView.Clear()
}

// ScrolledUp reports whether the user has scrolled away from the end of the
// text and not gone back to it since.
func (l *Logger) ScrolledUp() bool {
	return l.scrolledUp
}

// FollowEnd makes the view show the end of its text and stay there as the
// text grows, which ends a pause. With keepColumn the view stays scrolled
// sideways as it is.
func (l *Logger) FollowEnd(keepColumn bool) {
	l.scrolledUp = false
	if keepColumn {
		l.SetScrollable(false).SetScrollable(true)
		return
	}
	l.ScrollToEnd()
}

// Overfull reports whether the view holds more than twice its line limit.
// That is as far as it may grow while its reader is scrolled up and Trim
// would move the text under them.
func (l *Logger) Overfull() bool {
	if l.lineLimit <= 0 || l.lineCount <= 2*l.lineLimit {
		return false
	}
	l.lineCount = strings.Count(l.GetText(false), "\n")

	return l.lineCount > 2*l.lineLimit
}

// BufferChanged indicates the buffer was changed.
func (*Logger) BufferChanged(_, _ string) {}

// BufferCompleted indicates input was accepted.
func (*Logger) BufferCompleted(_, _ string) {}

// BufferActive indicates the buff activity changed.
func (l *Logger) BufferActive(state bool, k model.BufferKind) {
	l.app.BufferActive(state, k)
}

func (l *Logger) bindKeys() {
	l.actions.Bulk(ui.KeyMap{
		tcell.KeyEscape: ui.NewKeyAction("Back", l.resetCmd, false),
		ui.KeyQ:         ui.NewKeyAction("Back", l.resetCmd, false),
		tcell.KeyCtrlS:  ui.NewKeyAction("Save", l.saveCmd, false),
		ui.KeyC:         ui.NewKeyAction("Copy", cpCmd(l.app.Flash(), l.TextView), true),
		ui.KeySlash:     ui.NewSharedKeyAction("Filter Mode", l.activateCmd, false),
		tcell.KeyDelete: ui.NewSharedKeyAction("Erase", l.eraseCmd, false),
	})
}

func (l *Logger) keyboard(evt *tcell.EventKey) *tcell.EventKey {
	if a, ok := l.actions.Get(ui.AsKey(evt)); ok {
		return a.Action(evt)
	}

	return evt
}

// StylesChanged notifies the skin changed.
func (l *Logger) StylesChanged(*config.Styles) {
	l.SetBackgroundColor(l.app.Styles.BgColor())
	l.SetTextColor(l.app.Styles.FgColor())
}

// SetSubject updates the subject.
func (l *Logger) SetSubject(s string) {
	l.subject = s
}

// Actions returns menu actions.
func (l *Logger) Actions() *ui.KeyActions {
	return l.actions
}

// Name returns the component name.
func (l *Logger) Name() string { return l.title }

// Start starts the view updater.
func (*Logger) Start() {}

// Stop terminates the updater.
func (l *Logger) Stop() {
	l.app.Styles.RemoveListener(l)
}

// Hints returns menu hints.
func (l *Logger) Hints() model.MenuHints {
	return l.actions.Hints()
}

// ExtraHints returns additional hints.
func (*Logger) ExtraHints() map[string]string {
	return nil
}

func (l *Logger) activateCmd(evt *tcell.EventKey) *tcell.EventKey {
	if l.app.InCmdMode() {
		return evt
	}
	l.app.ResetPrompt(l.cmdBuff)

	return nil
}

func (l *Logger) eraseCmd(*tcell.EventKey) *tcell.EventKey {
	if !l.cmdBuff.IsActive() {
		return nil
	}
	l.cmdBuff.Delete()

	return nil
}

func (l *Logger) resetCmd(evt *tcell.EventKey) *tcell.EventKey {
	if !l.cmdBuff.InCmdMode() {
		l.cmdBuff.Reset()
		return l.app.PrevCmd(evt)
	}
	l.cmdBuff.SetActive(false)
	l.cmdBuff.Reset()

	return nil
}

func (l *Logger) saveCmd(*tcell.EventKey) *tcell.EventKey {
	if path, err := saveYAML(l.app.Config.K9s.ContextScreenDumpDir(), l.title, l.GetText(true)); err != nil {
		l.app.Flash().Err(err)
	} else {
		l.app.Flash().Infof("Log %s saved successfully!", path)
	}

	return nil
}
