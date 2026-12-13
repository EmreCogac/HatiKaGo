package middleware

import (
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"

	"hatika-go/internal/domain"
	"hatika-go/internal/pkg/apperror"
)

const limiterIdle = 10 * time.Minute

type bucket struct {
	limiter *rate.Limiter
	seen    time.Time
}

// Limiter is a per-key token bucket held in memory: it is per process, so use a
// shared store when you run more than one replica.
type Limiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	limit   rate.Limit
	burst   int
	clock   domain.Clock
	swept   time.Time
}

func NewLimiter(perSecond float64, burst int, clock domain.Clock) *Limiter {
	return &Limiter{
		buckets: map[string]*bucket{}, limit: rate.Limit(perSecond), burst: burst,
		clock: clock, swept: clock.Now(),
	}
}

func (l *Limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock.Now()
	if now.Sub(l.swept) >= limiterIdle {
		for k, b := range l.buckets {
			if now.Sub(b.seen) >= limiterIdle {
				delete(l.buckets, k)
			}
		}
		l.swept = now
	}
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{limiter: rate.NewLimiter(l.limit, l.burst)}
		l.buckets[key] = b
	}
	b.seen = now
	return b.limiter.AllowN(now, 1)
}

// ByIP limits per client address.
func (l *Limiter) ByIP() gin.HandlerFunc {
	return l.handler(func(c *gin.Context) string { return c.ClientIP() })
}

// ByUser limits per authenticated user and falls back to the address, so a
// wiring mistake can't switch the limit off.
func (l *Limiter) ByUser() gin.HandlerFunc {
	return l.handler(func(c *gin.Context) string {
		if p, ok := Principal(c); ok {
			return p.UserID
		}
		return c.ClientIP()
	})
}

func (l *Limiter) handler(key func(*gin.Context) string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !l.allow(key(c)) {
			c.Header("Retry-After", strconv.Itoa(int(math.Ceil(1/float64(l.limit)))))
			Fail(c, apperror.New(apperror.CodeRateLimited, "too many requests"))
			return
		}
		c.Next()
	}
}
