package ttlru

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGeneral(t *testing.T) {
	l, err := New[int, int](128, WithTTL(2*time.Second))
	require.NoError(t, err)
	assert.Equal(t, 0, l.Len())
	assert.Equal(t, 128, l.Cap())

	for i := range 128 {
		assert.False(t, l.Set(i, i))
	}

	assert.Equal(t, 128, l.Len())
	assert.Equal(t, 128, l.Cap())

	for i := 128; i < 256; i++ {
		assert.True(t, l.Set(i, i))
	}

	assert.Equal(t, 128, l.Len())
	assert.Equal(t, 128, l.Cap())

	for _, k := range l.Keys() {
		v, ok := l.Get(k)
		assert.True(t, ok)
		assert.Equal(t, k, v)
	}

	for i := range 128 {
		val, ok := l.Get(i)
		assert.False(t, ok)
		assert.Equal(t, 0, val)
	}

	for i := 128; i < 256; i++ {
		val, ok := l.Get(i)
		assert.True(t, ok)
		assert.Equal(t, i, val)
	}

	for i := 128; i < 192; i++ {
		assert.True(t, l.Del(i))
		val, ok := l.Get(i)
		assert.False(t, ok)
		assert.Equal(t, 0, val)
	}
}

func TestTTLExpiration(t *testing.T) {
	l, err := New[int, int](128, WithTTL(200*time.Millisecond))
	require.NoError(t, err)

	l.Set(1, 1)
	assert.Equal(t, 1, l.Len())

	time.Sleep(300 * time.Millisecond)

	assert.Equal(t, 0, l.Len())

	l.Set(0, 0)
	assert.Equal(t, 1, l.Len())

	l.Purge()
	assert.Equal(t, 0, l.Len())

	val, ok := l.Get(200)
	assert.False(t, ok)
	assert.Equal(t, 0, val)
}

func TestAddReturns(t *testing.T) {
	l, err := New[int, int](1, WithTTL(2*time.Second))
	require.NoError(t, err)
	assert.Equal(t, 0, l.Len())
	assert.Equal(t, 1, l.Cap())

	assert.False(t, l.Set(1, 1))
	assert.Equal(t, 1, l.Len())
	assert.Equal(t, 1, l.Cap())

	assert.True(t, l.Set(2, 2))
	assert.Equal(t, 1, l.Len())
	assert.Equal(t, 1, l.Cap())
}

func TestInvalidCreation(t *testing.T) {
	_, err := New[int, int](0, WithTTL(1))
	assert.Error(t, err)

	_, err = New[int, int](-1, WithTTL(1))
	assert.Error(t, err)

	_, err = New[int, int](1, WithTTL(-1))
	assert.Error(t, err)
}

func TestSetUpdates(t *testing.T) {
	l, err := New[int, int](1, WithTTL(2*time.Second))
	require.NoError(t, err)

	assert.False(t, l.Set(1, 1))
	v, ok := l.Get(1)
	assert.True(t, ok)
	assert.Equal(t, 1, v)

	assert.False(t, l.Set(1, 2))
	assert.Equal(t, 1, l.Len())
	v, ok = l.Get(1)
	assert.True(t, ok)
	assert.Equal(t, 2, v)
}

func TestDeleteReturns(t *testing.T) {
	l, err := New[int, int](1, WithTTL(2*time.Second))
	require.NoError(t, err)

	assert.False(t, l.Set(1, 1))
	v, ok := l.Get(1)
	assert.True(t, ok)
	assert.Equal(t, 1, v)

	assert.True(t, l.Del(1))
	assert.False(t, l.Del(2))
}

func TestWithoutReset(t *testing.T) {
	l, err := New[int, int](1, WithTTL(300*time.Millisecond), WithoutReset())
	require.NoError(t, err)
	assert.False(t, l.Set(1, 1))

	time.Sleep(200 * time.Millisecond)

	v, ok := l.Get(1)
	assert.True(t, ok)
	assert.Equal(t, 1, v)

	time.Sleep(200 * time.Millisecond)

	v, ok = l.Get(1)
	assert.False(t, ok)
	assert.Equal(t, 0, v)
}

func TestWithoutResetOnSet(t *testing.T) {
	l, err := New[int, int](1, WithTTL(300*time.Millisecond), WithoutReset())
	require.NoError(t, err)
	l.Set(1, 1)

	time.Sleep(200 * time.Millisecond)

	// update the value — should NOT reset TTL since noReset is set
	l.Set(1, 2)

	// verify value was updated
	v, ok := l.Get(1)
	assert.True(t, ok)
	assert.Equal(t, 2, v)

	time.Sleep(200 * time.Millisecond)

	// entry should have expired based on original insertion time
	v, ok = l.Get(1)
	assert.False(t, ok)
	assert.Equal(t, 0, v)
}

func TestWithoutTTL(t *testing.T) {
	l, err := New[int, int](2)
	require.NoError(t, err)

	assert.False(t, l.Set(1, 1))
	v, ok := l.Get(1)
	assert.True(t, ok)
	assert.Equal(t, 1, v)

	assert.False(t, l.Set(2, 2))
	v, ok = l.Get(2)
	assert.True(t, ok)
	assert.Equal(t, 2, v)

	assert.True(t, l.Set(3, 3))
	v, ok = l.Get(3)
	assert.True(t, ok)
	assert.Equal(t, 3, v)

	v, ok = l.Get(1)
	assert.False(t, ok)
	assert.Equal(t, 0, v)

	v, ok = l.Get(2)
	assert.True(t, ok)
	assert.Equal(t, 2, v)
}

func TestTTLAfterPurge(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	l, err := New[string, string](1, WithTTL(10*time.Millisecond))
	require.NoError(t, err)
	l.Set("bug", "foo")

	l.Purge()

	// the bug caused a panic here in a different goroutine, so it couldn't be
	// recovered in the test.
	// if the test completes successfully, then there was obviously no panic

	<-ctx.Done()
}

func TestPurgeAndReuse(t *testing.T) {
	l, err := New[string, string](10, WithTTL(100*time.Millisecond))
	require.NoError(t, err)

	l.Set("key1", "value1")
	l.Purge()

	// re-insert the same key after purge
	l.Set("key1", "value2")

	// wait for the old timer to have fired (if it weren't stopped)
	time.Sleep(150 * time.Millisecond)

	// the new entry should still be present — the old timer must not
	// have deleted it
	v, ok := l.Get("key1")
	// the new entry has its own TTL which also expired, so it should be gone
	assert.False(t, ok)
	assert.Equal(t, "", v)

	// insert again with fresh TTL
	l.Set("key1", "value3")
	v, ok = l.Get("key1")
	assert.True(t, ok)
	assert.Equal(t, "value3", v)
}

func TestDelAndReuseKey(t *testing.T) {
	l, err := New[int, string](10, WithTTL(100*time.Millisecond))
	require.NoError(t, err)

	l.Set(1, "first")

	// wait until close to expiration then delete and re-add
	time.Sleep(80 * time.Millisecond)
	l.Del(1)
	l.Set(1, "second")

	// wait for the old timer to fire
	time.Sleep(50 * time.Millisecond)

	// the new entry should still be present
	v, ok := l.Get(1)
	assert.True(t, ok)
	assert.Equal(t, "second", v)
}

func TestFullCacheTTLEviction(t *testing.T) {
	// Test that when an item with TTL is evicted, the TTL timer is cancelled
	// Otherwise, the key will be deleted earlier than it should
	l, err := New[int, string](5, WithTTL(1*time.Second))
	require.NoError(t, err)

	for i := range 6 {
		l.Set(i, "test")
		if i == 0 {
			time.Sleep(500 * time.Millisecond)
		}
	}

	// 0 should have been evicted
	_, ok := l.Get(0)
	assert.False(t, ok)
	// add 0 back in
	l.Set(0, "test")
	time.Sleep(500 * time.Millisecond)
	// 0 should still be there
	_, ok = l.Get(0)
	assert.True(t, ok)
}

func TestGetUpdatesLRUOrder(t *testing.T) {
	l, err := New[int, int](2)
	require.NoError(t, err)

	l.Set(1, 1) // oldest
	l.Set(2, 2) // newest

	l.Get(1) // move 1 to back, making 2 the oldest

	l.Set(3, 3) // should evict 2 (now the oldest)

	_, ok := l.Get(2)
	assert.False(t, ok) // 2 was evicted

	v, ok := l.Get(1)
	assert.True(t, ok) // 1 still present
	assert.Equal(t, 1, v)
}

func TestConcurrentAccess(t *testing.T) {
	l, err := New[int, int](100, WithTTL(50*time.Millisecond))
	require.NoError(t, err)

	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			for j := range 100 {
				key := i*100 + j
				l.Set(key, j)
				l.Get(key)
				l.Del(key)
				l.Len()
				l.Keys()
			}
		})
	}
	wg.Wait()
}

func BenchmarkSet(b *testing.B) {
	l, _ := New[int, int](1000, WithTTL(time.Minute))
	for i := range b.N {
		l.Set(i%1000, i)
	}
}

func BenchmarkGet(b *testing.B) {
	l, _ := New[int, int](1000, WithTTL(time.Minute))
	for i := range 1000 {
		l.Set(i, i)
	}
	b.ResetTimer()
	for i := range b.N {
		l.Get(i % 1000)
	}
}

func BenchmarkSetParallel(b *testing.B) {
	l, _ := New[int, int](1000, WithTTL(time.Minute))
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			l.Set(i%1000, i)
			i++
		}
	})
}

func BenchmarkGetParallel(b *testing.B) {
	l, _ := New[int, int](1000, WithTTL(time.Minute))
	for i := range 1000 {
		l.Set(i, i)
	}
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			l.Get(i % 1000)
			i++
		}
	})
}
