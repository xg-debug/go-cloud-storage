package middleware

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	cache "go-cloud-storage/backend/pkg/platform/cache"
)

type visitor struct {
	lastSeen time.Time
	tokens   int
}

// RateLimiter 基于用户ID的限流器：优先使用 Redis Lua 原子脚本（多实例一致），不可用时降级为进程内存令牌桶。
type RateLimiter struct {
	mu       sync.Mutex
	visitors map[int]*visitor
	rate     int           // 每秒令牌数
	burst    int           // 突发容量
	cleanup  time.Duration // 清理间隔
}

var defaultLimiter *RateLimiter

func InitRateLimiter(rate, burst int) {
	if rate <= 0 {
		defaultLimiter = nil
		return
	}
	if burst <= 0 {
		burst = 100
	}
	defaultLimiter = &RateLimiter{
		visitors: make(map[int]*visitor),
		rate:     rate,
		burst:    burst,
		cleanup:  5 * time.Minute,
	}
	go defaultLimiter.cleanupVisitors()
}

func (rl *RateLimiter) allow(userId int) bool {
	if rdb := cache.GetClient(); rdb != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		limit := rl.burst
		if limit < rl.rate {
			limit = rl.rate
		}
		key := fmt.Sprintf("rl:user:%d", userId)
		n, err := fixedWindowIncrScript.Run(ctx, rdb, []string{key}, int64(1000)).Int64()
		cancel()
		if err == nil {
			return n <= int64(limit)
		}
	}
	return rl.allowMemory(userId)
}

func (rl *RateLimiter) allowMemory(userId int) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	v, exists := rl.visitors[userId]
	now := time.Now()

	if !exists {
		rl.visitors[userId] = &visitor{lastSeen: now, tokens: rl.burst - 1}
		return true
	}

	elapsed := now.Sub(v.lastSeen)
	tokensToAdd := int(elapsed.Seconds()) * rl.rate
	if tokensToAdd > 0 {
		v.tokens += tokensToAdd
		if v.tokens > rl.burst {
			v.tokens = rl.burst
		}
		v.lastSeen = now
	}

	if v.tokens > 0 {
		v.tokens--
		return true
	}

	if elapsed >= time.Second {
		v.tokens = rl.rate - 1
		v.lastSeen = now
		return true
	}

	return false
}

func (rl *RateLimiter) cleanupVisitors() {
	for {
		time.Sleep(rl.cleanup)
		rl.mu.Lock()
		cutoff := time.Now().Add(-rl.cleanup)
		for id, v := range rl.visitors {
			if v.lastSeen.Before(cutoff) {
				delete(rl.visitors, id)
			}
		}
		rl.mu.Unlock()
	}
}

func RateLimitMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if defaultLimiter == nil {
			c.Next()
			return
		}
		userId := c.GetInt("userId")
		if userId == 0 {
			c.Next()
			return
		}
		if !defaultLimiter.allow(userId) {
			c.AbortWithStatusJSON(429, gin.H{
				"code":      30009,
				"message":   "请求过于频繁，请稍后再试",
				"requestId": c.GetString("requestId"),
			})
			return
		}
		c.Next()
	}
}
