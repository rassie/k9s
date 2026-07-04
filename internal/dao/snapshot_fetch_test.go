// SPDX-License-Identifier: Apache-2.0
// Copyright Authors of K9s

package dao

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"
	restclient "k8s.io/client-go/rest"
)

// A snapshot is fetched once. Trying again would start over from the first
// line, behind the lines that are already in, and it would keep the whole
// snapshot waiting for a container that may never answer.
func TestTailLogs_SnapshotIsFetchedOnce(t *testing.T) {
	uu := map[string]struct {
		logger *fakeLogger
		lines  int
		e      string
	}{
		"no-request": {
			logger: &fakeLogger{err: errors.New("no such pod")},
			e:      "no such pod",
		},
		"refused": {
			logger: &fakeLogger{status: http.StatusBadRequest, body: strings.NewReader(waitingToStart)},
			e:      "waiting to start",
		},
		"broken-off": {
			logger: &fakeLogger{status: http.StatusOK, body: io.MultiReader(strings.NewReader("line 1\nline 2\n"), failingReader{})},
			lines:  2,
			e:      "connection lost",
		},
	}

	for k, u := range uu {
		t.Run(k, func(t *testing.T) {
			opts := &LogOptions{Path: "ns/pod", Container: "c1", FullLog: true}
			items, closed := collectFor(tailLogs(context.Background(), u.logger, opts), time.Second)

			require.True(t, closed, "the stream has to end without waiting for a retry")
			assert.Equal(t, int32(1), u.logger.calls.Load())
			require.Len(t, items, u.lines+1)
			last := items[len(items)-1]
			assert.True(t, last.IsError)
			assert.Contains(t, string(last.Bytes), u.e)
		})
	}
}

// waitingToStart is what the API answers for a container that has no log yet.
const waitingToStart = `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"BadRequest","code":400,` +
	`"message":"container \"c1\" in pod \"pod\" is waiting to start: ContainerCreating"}`

// A stream that is followed keeps trying: its container may yet start.
func TestTailLogs_FollowedStreamRetries(t *testing.T) {
	logger := fakeLogger{err: errors.New("no such pod")}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	items, closed := collectFor(tailLogs(ctx, &logger, &LogOptions{Path: "ns/pod", Container: "c1"}), time.Second)

	assert.False(t, closed)
	assert.Empty(t, items)
	assert.Greater(t, logger.calls.Load(), int32(1))
}

// collectFor collects what c delivers until it closes or the time is up, and says
// which of the two it was.
func collectFor(c LogChan, limit time.Duration) (items []*LogItem, closed bool) {
	timeout := time.After(limit)
	for {
		select {
		case item, ok := <-c:
			if !ok {
				return items, true
			}
			items = append(items, item)
		case <-timeout:
			return items, false
		}
	}
}

// fakeLogger answers a log request with an error, or with a request whose
// response has the given status and body.
type fakeLogger struct {
	err    error
	status int
	body   io.Reader
	calls  atomic.Int32
}

func (f *fakeLogger) Logs(string, *v1.PodLogOptions) (*restclient.Request, error) {
	f.calls.Add(1)
	if f.err != nil {
		return nil, f.err
	}
	base, err := url.Parse("http://localhost")
	if err != nil {
		return nil, err
	}
	gv := schema.GroupVersion{Version: "v1"}
	cfg := restclient.ClientContentConfig{
		GroupVersion: gv,
		Negotiator:   runtime.NewClientNegotiator(scheme.Codecs.WithoutConversion(), gv),
	}

	return restclient.NewRequestWithClient(base, "", cfg, &http.Client{Transport: f}).Verb(http.MethodGet), nil
}

func (f *fakeLogger) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: f.status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(f.body),
	}, nil
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, errors.New("connection lost")
}
