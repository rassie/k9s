// SPDX-License-Identifier: Apache-2.0
// Copyright Authors of K9s

package tviewx

import (
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// ANSIWriter translates ANSI SGR escape sequences in the written text into
// tview style tags, replacing tview.ANSIWriter which mistranslates attribute
// resets for tview >= 0.34:
//
//  1. tview's tag parser applies flag letters additively (lowercase turns an
//     attribute on, uppercase turns it off; a missing letter means "keep").
//     tview.ANSIWriter only ever emits the currently-on set, so an attribute
//     switched off mid-stream (SGR 22/24/...) is never switched off in the
//     rendered text.
//  2. Underline carries extra state beyond the attribute bit: tcell renders
//     from Style's UnderlineStyle, which only an explicit 'U' flag clears.
//     The '-' flag reset emitted by tview.ANSIWriter for SGR 0 clears just the
//     bit, so a single ESC[4m in a log stream leaves everything after it
//     underlined for the lifetime of the view.
//
// This writer tracks the SGR state itself and emits an explicit off-letter for
// every attribute that changes state, which is correct under both quirks.
//
// A style left open at the end of a line is set again at the start of the
// next. A text view drops whole lines, when it is cleared or trims to its line
// limit, and the tags in them with it; each line therefore has to bring the
// style it starts with.
func ANSIWriter(w io.Writer) io.Writer {
	return &ansiWriter{w: w, lineStart: true}
}

// sgrAttrs is a bitmask of the text attributes expressible as tview flags.
type sgrAttrs uint8

const (
	sgrBold sgrAttrs = 1 << iota
	sgrDim
	sgrItalic
	sgrUnderline
	sgrBlink
	sgrReverse
	sgrStrike
)

// flagLetters maps each attribute bit to its lowercase tview flag letter.
var flagLetters = []struct {
	bit    sgrAttrs
	letter byte
}{
	{sgrBold, 'b'},
	{sgrDim, 'd'},
	{sgrItalic, 'i'},
	{sgrUnderline, 'u'},
	{sgrBlink, 'l'},
	{sgrReverse, 'r'},
	{sgrStrike, 's'},
}

const (
	ansiText = iota
	ansiEscape
	ansiCSI
	ansiOSC
)

// sgrState is the style an SGR stream has set up; fg and bg hold tview color
// words ("" = terminal default).
type sgrState struct {
	fg, bg string
	attrs  sgrAttrs
}

type ansiWriter struct {
	w     io.Writer
	state int
	param bytes.Buffer // CSI parameter bytes

	style sgrState
	// lineStart holds until the current line got its first tag or text. Up to
	// then the view shows either style, carried over from the line before, or
	// the default style, if it dropped that line.
	lineStart bool
}

func (a *ansiWriter) Write(p []byte) (int, error) {
	var out bytes.Buffer
	out.Grow(len(p))

	for _, r := range string(p) {
		switch a.state {
		case ansiEscape:
			switch r {
			case '[':
				a.param.Reset()
				a.state = ansiCSI
			case 'c': // RIS: full reset.
				a.writeTag(&out, sgrState{})
				a.state = ansiText
			case 'P', ']', 'X', '^', '_': // DCS/OSC/SOS/PM/APC: swallow.
				a.state = ansiOSC
			default:
				a.state = ansiText
			}
		case ansiCSI:
			switch {
			case r >= 0x30 && r <= 0x3f: // Parameter bytes.
				a.param.WriteRune(r)
			case r >= 0x20 && r <= 0x2f: // Intermediate bytes: ignore.
			case r >= 0x40 && r <= 0x7e: // Final byte.
				switch r {
				case 'm':
					a.writeTag(&out, a.style.apply(a.param.String()))
				case 'E': // CNL: next line.
					count, _ := strconv.Atoi(a.param.String())
					if count == 0 {
						count = 1
					}
					out.WriteString(strings.Repeat("\n", count))
					a.lineStart = true
				}
				a.state = ansiText
			default: // Malformed: abort sequence.
				a.state = ansiText
			}
		case ansiOSC:
			// Terminated by BEL or by ESC (usually the ESC of an ST "ESC \").
			switch r {
			case '\a':
				a.state = ansiText
			case 27:
				a.state = ansiEscape
			}
		default: // ansiText
			switch r {
			case 27:
				a.state = ansiEscape
			case '\n':
				out.WriteRune(r)
				a.lineStart = true
			default:
				if a.lineStart {
					a.writeTag(&out, a.style)
				}
				out.WriteRune(r)
			}
		}
	}

	if _, err := a.w.Write(out.Bytes()); err != nil {
		return 0, err
	}
	return len(p), nil
}

// basicColors are the tview words for the 16 base ANSI colors, matching the
// table used by tview.ANSIWriter.
var basicColors = []string{
	"black", "maroon", "green", "olive", "navy", "purple", "teal", "silver",
	"gray", "red", "lime", "yellow", "blue", "fuchsia", "aqua", "white",
}

// eightBit resolves an 8-bit palette index to a tview color word.
func eightBit(n int) string {
	switch {
	case n < 0 || n > 255:
		return ""
	case n <= 15:
		return basicColors[n]
	case n <= 231: // 6x6x6 cube.
		r, g, b := (n-16)/36, ((n-16)/6)%6, (n-16)%6
		return fmt.Sprintf("#%02x%02x%02x", 255*r/5, 255*g/5, 255*b/5)
	default: // Greyscale ramp.
		grey := 255 * (n - 232) / 23
		return fmt.Sprintf("#%02x%02x%02x", grey, grey, grey)
	}
}

// sgrOn and sgrOff hold the SGR codes that switch attributes on and off.
var (
	sgrOn = map[int]sgrAttrs{
		1: sgrBold, 2: sgrDim, 3: sgrItalic, 4: sgrUnderline,
		5: sgrBlink, 7: sgrReverse, 9: sgrStrike,
	}
	sgrOff = map[int]sgrAttrs{
		22: sgrBold | sgrDim, 23: sgrItalic, 24: sgrUnderline,
		25: sgrBlink, 27: sgrReverse, 29: sgrStrike,
	}
)

// apply returns the style after one SGR sequence.
func (s sgrState) apply(params string) sgrState {
	fields := strings.Split(params, ";")
	if params == "" {
		fields = []string{"0"}
	}
	for i := 0; i < len(fields); i++ {
		// Support colon sub-parameters (e.g. "4:3", "38:5:196").
		sub := strings.Split(fields[i], ":")
		n, err := strconv.Atoi(sub[0])
		if err != nil {
			continue
		}
		switch {
		case n == 0:
			s = sgrState{}
		case n == 4 && len(sub) > 1 && sub[1] == "0": // "4:0" = underline off.
			s.attrs &^= sgrUnderline
		case sgrOn[n] != 0:
			s.attrs |= sgrOn[n]
		case sgrOff[n] != 0:
			s.attrs &^= sgrOff[n]
		case n == 38 || n == 48:
			color, consumed, ok := extendedColor(sub[1:], fields[i+1:])
			if !ok {
				// Unknown extended-color form: bail out of this sequence to
				// avoid misreading its arguments as SGR codes.
				return s
			}
			i += consumed
			switch {
			case color == "":
			case n == 38:
				s.fg = color
			default:
				s.bg = color
			}
		default:
			s.basicColor(n)
		}
	}

	return s
}

// basicColor applies the SGR codes of the 16 base colors and their resets.
func (s *sgrState) basicColor(n int) {
	switch {
	case n >= 30 && n <= 37:
		s.fg = basicColors[n-30]
	case n == 39:
		s.fg = ""
	case n >= 40 && n <= 47:
		s.bg = basicColors[n-40]
	case n == 49:
		s.bg = ""
	case n >= 90 && n <= 97:
		s.fg = basicColors[n-82]
	case n >= 100 && n <= 107:
		s.bg = basicColors[n-92]
	}
}

// extendedColor resolves the arguments of SGR 38/48 to a tview color word,
// which is empty if they hold no valid color. The colon form carries them
// inline with the code; the semicolon form takes them from the fields that
// follow, and consumed tells how many of those it used up.
func extendedColor(inline, following []string) (color string, consumed int, ok bool) {
	args, colon := inline, true
	if len(args) == 0 {
		args, colon = following, false
	}
	switch {
	case len(args) >= 2 && args[0] == "5":
		if p, err := strconv.Atoi(args[1]); err == nil {
			color = eightBit(p)
		}
		consumed = 2
	case len(args) >= 4 && args[0] == "2":
		rgb := args[1:4]
		// The ITU colon form has a (blank) colorspace slot: 38:2::R:G:B.
		if colon && len(args) >= 5 && args[1] == "" {
			rgb = args[2:5]
		}
		r, e1 := strconv.Atoi(rgb[0])
		g, e2 := strconv.Atoi(rgb[1])
		b, e3 := strconv.Atoi(rgb[2])
		if e1 == nil && e2 == nil && e3 == nil {
			color = fmt.Sprintf("#%02x%02x%02x", r, g, b)
		}
		consumed = 4
	default:
		return "", 0, false
	}
	if colon {
		consumed = 0
	}

	return color, consumed, true
}

// writeTag emits a style tag that brings the view to the given style, with
// explicit uppercase letters for attributes turning off, and tracks that
// style. At the start of a line the tag covers whatever differs from the style
// carried over or from the default style, since the view may show either. No-op
// if nothing differs.
func (a *ansiWriter) writeTag(out *bytes.Buffer, to sgrState) {
	from, alt := a.style, a.style
	if a.lineStart {
		alt = sgrState{}
	}
	a.style, a.lineStart = to, false

	fgField, bgField := colorField(to.fg, from.fg, alt.fg), colorField(to.bg, from.bg, alt.bg)
	var flags []byte
	for _, fl := range flagLetters {
		on, mask := to.attrs&fl.bit, fl.bit
		switch {
		case from.attrs&mask == on && alt.attrs&mask == on:
		case on != 0:
			flags = append(flags, fl.letter)
		default:
			flags = append(flags, fl.letter-('a'-'A'))
		}
	}

	switch {
	case len(flags) > 0:
		fmt.Fprintf(out, "[%s:%s:%s]", fgField, bgField, flags)
	case bgField != "":
		fmt.Fprintf(out, "[%s:%s]", fgField, bgField)
	case fgField != "":
		fmt.Fprintf(out, "[%s]", fgField)
	}
}

// colorField returns the tag field that sets a color to the given word, empty
// if the view shows it already.
func colorField(to, from, alt string) string {
	switch {
	case from == to && alt == to:
		return ""
	case to == "":
		return "-"
	default:
		return to
	}
}
