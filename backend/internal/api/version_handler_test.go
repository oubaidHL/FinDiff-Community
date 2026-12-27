// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"net/http/httptest"
	"runtime"
	"testing"

	"github.com/networkini/findiff/backend/internal/updatecheck"
)

func TestVersionSaysHowTheProgramWasBuilt(t *testing.T) {
	s := &Server{}
	s.SetUpdateChecker(updatecheck.New("1.2.3", "", false))
	w := httptest.NewRecorder()
	s.handleVersion(w, httptest.NewRequest("GET", "/api/version", nil))

	var got struct {
		Current string `json:"current"`
		Build   struct {
			Go       string `json:"go"`
			Platform string `json:"platform"`
		} `json:"build"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Current != "1.2.3" || got.Build.Go != runtime.Version() || got.Build.Platform != runtime.GOOS+"/"+runtime.GOARCH {
		t.Fatalf("unexpected answer: %s", w.Body)
	}
}
