// SPDX-License-Identifier: Apache-2.0
// Copyright Authors of K9s

package config

const (
	// DefaultLoggerTailCount tracks default log tail size.
	DefaultLoggerTailCount = 100

	// MaxLogThreshold sets the max value for log size.
	MaxLogThreshold = 5_000

	// DefaultSinceSeconds tracks default log age.
	DefaultSinceSeconds = -1 // tail logs by default

	// DefaultLogBufferSize is the channel buffer for log streaming.
	DefaultLogBufferSize = 50

	// DefaultFullLogLimitBytes caps a full-log snapshot fetch per container. The
	// kube API has no way to preflight log size, so this byte cap bounds both the
	// transfer and what each container contributes to the retained lines when
	// the user opts into "full logs". The API counts it from the start of the
	// log file: a larger file loses its newest lines, not its oldest.
	DefaultFullLogLimitBytes = 50 * 1024 * 1024
)

// Logger tracks logger options.
type Logger struct {
	TailCount         int64 `json:"tail" yaml:"tail"`
	BufferSize        int   `json:"buffer" yaml:"buffer"`
	SinceSeconds      int64 `json:"sinceSeconds" yaml:"sinceSeconds"`
	TextWrap          bool  `json:"textWrap" yaml:"textWrap"`
	DisableAutoscroll bool  `json:"disableAutoscroll" yaml:"disableAutoscroll"`
	ColumnLock        bool  `json:"columnLock" yaml:"columnLock"`
	ShowTime          bool  `json:"showTime" yaml:"showTime"`
	LogBufferSize     int   `json:"logBufferSize" yaml:"logBufferSize"`
}

// NewLogger returns a new instance.
func NewLogger() Logger {
	return Logger{
		TailCount:     DefaultLoggerTailCount,
		BufferSize:    MaxLogThreshold,
		SinceSeconds:  DefaultSinceSeconds,
		LogBufferSize: DefaultLogBufferSize,
	}
}

// Validate checks thresholds and make sure we're cool. If not use defaults.
func (l Logger) Validate() Logger {
	if l.TailCount <= 0 {
		l.TailCount = DefaultLoggerTailCount
	}
	if l.TailCount > MaxLogThreshold {
		l.TailCount = MaxLogThreshold
	}
	if l.BufferSize <= 0 || l.BufferSize > MaxLogThreshold {
		l.BufferSize = MaxLogThreshold
	}
	if l.SinceSeconds == 0 {
		l.SinceSeconds = DefaultSinceSeconds
	}
	if l.LogBufferSize <= 0 {
		l.LogBufferSize = DefaultLogBufferSize
	}

	return l
}
