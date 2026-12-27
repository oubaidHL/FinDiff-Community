// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"testing"
	"time"
)

func newTestLimiter() (*LoginLimiter, *time.Time) {
	clock := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	l := NewLoginLimiter()
	l.now = func() time.Time { return clock }
	return l, &clock
}

func TestLoginLimiter_AllowsFreeFailures(t *testing.T) {
	l, _ := newTestLimiter()
	for i := 0; i < maxFreeFailures-1; i++ {
		if d := l.RecordFailure("admin", "1.2.3.4"); d != 0 {
			t.Fatalf("failure %d should not lock out, got %v", i+1, d)
		}
		if ok, _ := l.Allow("admin", "1.2.3.4"); !ok {
			t.Fatalf("attempt after failure %d should be allowed", i+1)
		}
	}
}

func TestLoginLimiter_LocksOutAndBacksOff(t *testing.T) {
	l, clock := newTestLimiter()
	for i := 0; i < maxFreeFailures-1; i++ {
		l.RecordFailure("admin", "1.2.3.4")
	}
	if d := l.RecordFailure("admin", "1.2.3.4"); d != baseLockout {
		t.Fatalf("first lockout = %v, want %v", d, baseLockout)
	}
	if ok, wait := l.Allow("admin", "1.2.3.4"); ok || wait != baseLockout {
		t.Fatalf("expected locked for %v, got ok=%v wait=%v", baseLockout, ok, wait)
	}

	*clock = clock.Add(baseLockout + time.Second)
	if ok, _ := l.Allow("admin", "1.2.3.4"); !ok {
		t.Fatal("lockout should have expired")
	}
	if d := l.RecordFailure("admin", "1.2.3.4"); d != 2*baseLockout {
		t.Fatalf("second lockout = %v, want %v", d, 2*baseLockout)
	}
}

func TestLoginLimiter_CapsLockout(t *testing.T) {
	l, _ := newTestLimiter()
	var d time.Duration
	for i := 0; i < 40; i++ {
		d = l.RecordFailure("admin", "1.2.3.4")
	}
	if d != maxLockout {
		t.Fatalf("lockout = %v, want cap %v", d, maxLockout)
	}
}

func TestLoginLimiter_SuccessResets(t *testing.T) {
	l, _ := newTestLimiter()
	for i := 0; i < maxFreeFailures; i++ {
		l.RecordFailure("admin", "1.2.3.4")
	}
	l.RecordSuccess("admin", "1.2.3.4")
	if ok, _ := l.Allow("admin", "1.2.3.4"); !ok {
		t.Fatal("success should clear the lockout")
	}
}

func TestLoginLimiter_KeysAreIndependent(t *testing.T) {
	l, _ := newTestLimiter()
	for i := 0; i < maxFreeFailures; i++ {
		l.RecordFailure("admin", "1.2.3.4")
	}
	if ok, _ := l.Allow("admin", "9.9.9.9"); !ok {
		t.Fatal("different IP must not be locked")
	}
	if ok, _ := l.Allow("other", "1.2.3.4"); !ok {
		t.Fatal("different user must not be locked")
	}
	if ok, _ := l.Allow("ADMIN ", "1.2.3.4"); ok {
		t.Fatal("username matching should be case/space-insensitive")
	}
}
