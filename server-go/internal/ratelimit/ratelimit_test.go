package ratelimit

import (
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time          { return c.t }
func (c *fakeClock) Advance(d time.Duration) { c.t = c.t.Add(d) }

func TestFixedWindowAllowsUpToLimit(t *testing.T) {
	clock := &fakeClock{t: time.Now()}
	w := NewFixedWindow(3, time.Minute)
	w.now = clock.Now

	for i := 0; i < 3; i++ {
		if !w.Allow("ip1") {
			t.Fatalf("request %d should be allowed", i+1)
		}
	}
	if w.Allow("ip1") {
		t.Fatal("4th request within window should be rejected")
	}
	// 其他 key 不受影响
	if !w.Allow("ip2") {
		t.Fatal("different key should be allowed")
	}
	// 窗口滑动后恢复放行
	clock.Advance(time.Minute)
	if !w.Allow("ip1") {
		t.Fatal("request after window expiry should be allowed")
	}
}

func TestLockoutLocksAfterMaxFails(t *testing.T) {
	clock := &fakeClock{t: time.Now()}
	l := NewLockout(5, 15*time.Minute)
	l.now = clock.Now

	for i := 0; i < 4; i++ {
		if l.Fail("alice") {
			t.Fatalf("fail %d should not trigger lockout", i+1)
		}
	}
	if l.Locked("alice") != 0 {
		t.Fatal("should not be locked before max fails")
	}
	if !l.Fail("alice") {
		t.Fatal("5th fail should trigger lockout")
	}
	if remain := l.Locked("alice"); remain <= 0 || remain > 15*time.Minute {
		t.Fatalf("unexpected remaining lock duration: %v", remain)
	}
	// 锁定期内继续失败不延长
	l.Fail("alice")
	clock.Advance(5 * time.Minute)
	if remain := l.Locked("alice"); remain > 10*time.Minute {
		t.Fatalf("lock should not be extended, got %v", remain)
	}
	// 锁定期结束后恢复
	clock.Advance(11 * time.Minute)
	if l.Locked("alice") != 0 {
		t.Fatal("lock should expire after lockFor")
	}
}

func TestLockoutSuccessResets(t *testing.T) {
	clock := &fakeClock{t: time.Now()}
	l := NewLockout(3, time.Minute)
	l.now = clock.Now

	l.Fail("bob")
	l.Fail("bob")
	l.Success("bob")
	for i := 0; i < 2; i++ {
		if l.Fail("bob") {
			t.Fatalf("fail %d after reset should not lock", i+1)
		}
	}
	if l.Locked("bob") != 0 {
		t.Fatal("should not be locked after success reset")
	}
}

func TestLockoutForgetsStaleFails(t *testing.T) {
	clock := &fakeClock{t: time.Now()}
	l := NewLockout(3, time.Minute)
	l.now = clock.Now

	l.Fail("carol")
	l.Fail("carol")
	// 间隔超过遗忘窗口，计数重新开始
	clock.Advance(2 * time.Minute)
	l.Fail("carol")
	if l.Locked("carol") != 0 {
		t.Fatal("stale fails should be forgotten")
	}
}
