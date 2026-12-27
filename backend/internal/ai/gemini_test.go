// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

type refuse struct{ got *http.Request }

func (r *refuse) RoundTrip(req *http.Request) (*http.Response, error) {
	r.got = req
	return nil, errors.New("no network")
}

func TestGeminiKeyIsNotInTheAddressOrTheError(t *testing.T) {
	c, rt := NewGeminiClient("AIKEY", ""), &refuse{}
	c.client.Transport = rt
	_, err := c.Complete(context.Background(), "s", "u")
	if err == nil || strings.Contains(err.Error(), "AIKEY") || strings.Contains(rt.got.URL.String(), "AIKEY") {
		t.Errorf("the key leaks: %v", err)
	}
	if rt.got.Header.Get("x-goog-api-key") != "AIKEY" {
		t.Error("the key is not sent")
	}
}
