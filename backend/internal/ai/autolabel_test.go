// SPDX-License-Identifier: AGPL-3.0-only

package ai

import "testing"

func TestExtractJSONPlain(t *testing.T) {
	in := `{"business_label":"Tier Rates","category_position":"Interest Rates","description":"Controls tier caps."}`
	if got := extractJSON(in); got != in {
		t.Errorf("expected plain JSON unchanged, got %q", got)
	}
}

func TestExtractJSONMarkdownFenced(t *testing.T) {
	in := "Sure, here is the JSON:\n```json\n{\"business_label\":\"Tier Rates\"}\n```\nLet me know if you need anything else."
	want := `{"business_label":"Tier Rates"}`
	if got := extractJSON(in); got != want {
		t.Errorf("expected fenced JSON extracted, got %q", got)
	}
}

func TestExtractJSONNoBraces(t *testing.T) {
	in := "I cannot answer that."
	if got := extractJSON(in); got != in {
		t.Errorf("expected fallback to original string, got %q", got)
	}
}
