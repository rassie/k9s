// SPDX-License-Identifier: Apache-2.0
// Copyright Authors of K9s

package view

import (
	"context"
	"testing"

	"github.com/derailed/k9s/internal/config"
	"github.com/derailed/k9s/internal/config/mock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLiveViewSetText(t *testing.T) {
	uu := map[string]string{
		"brackets-in-value": `
apiVersion: v1
  data:
    the secret name you want to quote to use tls.","title":"secretName","type":"string"}},"required":["http","class","classInSpec"],"type":"object"}
`,
		"empty-list-after-list": `last-applied: {"a":[1],"b":[]}`,
		"tag-like-then-empty":   `[INFO] items: []`,
		"escaped-looking":       `[abc[] literal`,
		"posix-class":           `[[:space:]]+count:[[:space:]]*`,
	}

	for k, s := range uu {
		t.Run(k, func(t *testing.T) {
			v := NewLiveView(NewApp(mock.NewMockConfig(t)), "fred", nil)
			require.NoError(t, v.Init(context.Background()))
			v.text.SetText(colorizeYAML(config.Yaml{}, s))

			assert.Equal(t, s, plainText(v.text))
		})
	}
}
