// Package ratelimit 提供进程内的轻量级限流与账号锁定原语
//
// 仅适用于单实例部署；多实例场景需替换为 Redis 等共享存储实现。
package ratelimit

import (
	"sync"
	"time"
)

const cleanupThreshold = 10000 // 桶数量超过该值时触发过期清理，防止 map 无限增长

// FixedWindow 固定时间窗口计数器
// 在 window 时间窗内最多允许 limit 次，超限后拒绝
type FixedWindow struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	buckets map[string]fixedBucket
	now     func() time.Time // 可注入时钟，便于测试
}

type fixedBucket struct {
	start time.Time
	count int
}

// NewFixedWindow 创建固定窗口限流器
//
// 参数：
//   - limit: 窗口内最大放行次数
//   - window: 窗口时长
func NewFixedWindow(limit int, window time.Duration) *FixedWindow {
	return &FixedWindow{
		limit:   limit,
		window:  window,
		buckets: make(map[string]fixedBucket),
		now:     time.Now,
	}
}

// Allow 判断 key 在当前窗口内是否仍可放行，并在放行时计数
func (w *FixedWindow) Allow(key string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()

	now := w.now()
	b, ok := w.buckets[key]
	if !ok || now.Sub(b.start) >= w.window {
		w.cleanupLocked(now)
		w.buckets[key] = fixedBucket{start: now, count: 1}
		return true
	}
	b.count++
	w.buckets[key] = b
	return b.count <= w.limit
}

// cleanupLocked 清理已过期的桶（调用方须持有锁）
func (w *FixedWindow) cleanupLocked(now time.Time) {
	if len(w.buckets) < cleanupThreshold {
		return
	}
	for k, v := range w.buckets {
		if now.Sub(v.start) >= w.window {
			delete(w.buckets, k)
		}
	}
}

// Lockout 账号失败计数与临时锁定
// 连续 maxFails 次失败后锁定 lockFor 时长；成功后清零
type Lockout struct {
	mu       sync.Mutex
	maxFails int
	lockFor  time.Duration
	entries  map[string]lockEntry
	now      func() time.Time
}

type lockEntry struct {
	fails       int
	lastFail    time.Time
	lockedUntil time.Time
}

// NewLockout 创建账号锁定器
//
// 参数：
//   - maxFails: 触发锁定的连续失败次数
//   - lockFor: 每次锁定的时长（同时作为失败计数的遗忘窗口）
func NewLockout(maxFails int, lockFor time.Duration) *Lockout {
	return &Lockout{
		maxFails: maxFails,
		lockFor:  lockFor,
		entries:  make(map[string]lockEntry),
		now:      time.Now,
	}
}

// Locked 返回 key 的剩余锁定时长；0 表示未锁定
func (l *Lockout) Locked(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	e, ok := l.entries[key]
	if !ok {
		return 0
	}
	if remain := e.lockedUntil.Sub(now); remain > 0 {
		return remain
	}
	return 0
}

// Fail 记录一次失败，返回本次失败是否触发锁定
// 锁定触发后计数清零，锁定期结束可重新累计
func (l *Lockout) Fail(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	e, ok := l.entries[key]
	if !ok {
		e = lockEntry{}
	}
	// 锁定期内再次失败：维持锁定
	if e.lockedUntil.After(now) {
		return false
	}
	// 距上次失败超过 lockFor：视为新的一轮，重新计数
	if e.fails > 0 && now.Sub(e.lastFail) >= l.lockFor {
		e.fails = 0
	}
	e.fails++
	e.lastFail = now

	if e.fails >= l.maxFails {
		e.lockedUntil = now.Add(l.lockFor)
		e.fails = 0
		l.cleanupLocked(now)
		l.entries[key] = e
		return true
	}
	l.entries[key] = e
	return false
}

// Success 登录成功后清除失败记录
func (l *Lockout) Success(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

// cleanupLocked 清理已解锁且过期的条目（调用方须持有锁）
func (l *Lockout) cleanupLocked(now time.Time) {
	if len(l.entries) < cleanupThreshold {
		return
	}
	for k, v := range l.entries {
		if v.lockedUntil.Before(now) && now.Sub(v.lastFail) >= l.lockFor {
			delete(l.entries, k)
		}
	}
}
