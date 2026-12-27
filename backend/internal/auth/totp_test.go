// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"strings"
	"testing"
	"time"
)

// RFC 6238 appendix B test vectors (HMAC-SHA1, secret "12345678901234567890").
// The RFC lists 8-digit codes; ours are the same dynamic-truncation value mod
// 10^6, i.e. the last six digits of each published code.
func TestTOTPMatchesRFC6238Vectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	vectors := []struct {
		unix int64
		want string // last 6 of the RFC's 8-digit code
	}{
		{59, "287082"},          // 94287082
		{1111111109, "081804"},  // 07081804
		{1111111111, "050471"},  // 14050471
		{1234567890, "005924"},  // 89005924
		{2000000000, "279037"},  // 69279037
		{20000000000, "353130"}, // 65353130
	}
	for _, v := range vectors {
		if got := totpCodeAt(secret, v.unix/30); got != v.want {
			t.Errorf("T=%d: got %s, want %s", v.unix, got, v.want)
		}
	}
}

func TestVerifyTOTPWindowAndReplay(t *testing.T) {
	secretB32, err := NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := b32.DecodeString(secretB32)
	now := time.Unix(1_700_000_000, 0)
	step := now.Unix() / 30

	// current, previous and next step are accepted (clock drift)
	for _, d := range []int64{-1, 0, 1} {
		if _, ok := VerifyTOTP(secretB32, totpCodeAt(raw, step+d), now, 0); !ok {
			t.Errorf("step offset %d should be accepted", d)
		}
	}
	// two steps away is rejected
	for _, d := range []int64{-2, 2} {
		if _, ok := VerifyTOTP(secretB32, totpCodeAt(raw, step+d), now, 0); ok {
			t.Errorf("step offset %d must be rejected", d)
		}
	}

	// replay: after accepting step N, the same code (and anything older) fails
	code := totpCodeAt(raw, step)
	matched, ok := VerifyTOTP(secretB32, code, now, 0)
	if !ok || matched != step {
		t.Fatalf("first use rejected: %d %v", matched, ok)
	}
	if _, ok := VerifyTOTP(secretB32, code, now, matched); ok {
		t.Error("the same code must not verify twice")
	}
	if _, ok := VerifyTOTP(secretB32, totpCodeAt(raw, step-1), now, matched); ok {
		t.Error("an older step must not verify after a newer one was used")
	}
	// but the next step is still fine
	if _, ok := VerifyTOTP(secretB32, totpCodeAt(raw, step+1), now, matched); !ok {
		t.Error("the following step should still work")
	}
}

func TestVerifyTOTPRejectsMalformedInput(t *testing.T) {
	secretB32, _ := NewTOTPSecret()
	now := time.Now()
	for _, bad := range []string{"", "12345", "1234567", "abcdef", "12 34"} {
		if _, ok := VerifyTOTP(secretB32, bad, now, 0); ok {
			t.Errorf("%q must be rejected", bad)
		}
	}
	if _, ok := VerifyTOTP("not*base32!", "123456", now, 0); ok {
		t.Error("garbage secret must not verify")
	}
	// spaces inside a typed code are tolerated ("123 456")
	raw, _ := b32.DecodeString(secretB32)
	c := totpCodeAt(raw, now.Unix()/30)
	if _, ok := VerifyTOTP(secretB32, c[:3]+" "+c[3:], now, 0); !ok {
		t.Error("a code typed with a space should be accepted")
	}
}

func TestSecretAndURI(t *testing.T) {
	s, err := NewTOTPSecret()
	if err != nil || len(s) != 32 { // 20 bytes -> 32 base32 chars
		t.Fatalf("secret %q err %v", s, err)
	}
	u := TOTPURI("FinDiff", "bob smith", s)
	for _, want := range []string{"otpauth://totp/FinDiff:bob%20smith", "secret=" + s, "issuer=FinDiff", "digits=6", "period=30"} {
		if !strings.Contains(u, want) {
			t.Errorf("uri missing %q: %s", want, u)
		}
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes, err := NewRecoveryCodes(8)
	if err != nil || len(codes) != 8 {
		t.Fatal(err, len(codes))
	}
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != 11 || c[5] != '-' || seen[c] {
			t.Errorf("bad or duplicate code %q", c)
		}
		seen[c] = true
		if strings.ContainsAny(c, "0o1li") {
			t.Errorf("code %q contains an ambiguous character", c)
		}
	}
	if got := NormalizeRecoveryCode("  ABCDE FGHJK "); got != "abcde-fghjk" {
		t.Errorf("normalize = %q", got)
	}
}
