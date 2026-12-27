// SPDX-License-Identifier: AGPL-3.0-only

package ai

import "testing"

func TestLanguageInstruction(t *testing.T) {
	cases := map[string]string{
		"fr":      "Respond in French.",
		"en":      "Respond in English.",
		"":        "Respond in English.",
		"klingon": "Respond in English.",
	}
	for code, want := range cases {
		if got := languageInstruction(code); got != want {
			t.Errorf("languageInstruction(%q) = %q, want %q", code, got, want)
		}
	}
}
