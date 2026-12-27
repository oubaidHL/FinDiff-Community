// SPDX-License-Identifier: AGPL-3.0-only

package common

import "testing"

func TestQuoteDottedEscapesTheClosingQuote(t *testing.T) {
	cases := []struct {
		name        string
		open, close byte
		want        string
	}{
		{"public.accounts", '"', '"', `"public"."accounts"`},
		{`t" WHERE 1=0 UNION SELECT id FROM "x`, '"', '"', `"t"" WHERE 1=0 UNION SELECT id FROM ""x"`},
		{"t` UNION SELECT 1 -- ", '`', '`', "`t`` UNION SELECT 1 -- `"},
		{"t] UNION SELECT 1 -- ", '[', ']', "[t]] UNION SELECT 1 -- ]"},
	}
	for _, c := range cases {
		if got := QuoteDotted(c.name, c.open, c.close); got != c.want {
			t.Errorf("QuoteDotted(%q) = %s, want %s", c.name, got, c.want)
		}
	}
}
