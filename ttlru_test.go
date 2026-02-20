package ttlru

import (
	"container/heap"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGeneral(t *testing.T) {
	l := New(128, WithTTL(2*time.Second))
	require.NotNil(t, l)
	assert.Equal(t, 0, l.Len())
	assert.Equal(t, 128, l.Cap())

	for i := 0; i < 128; i++ {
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

	for i := 0; i < 128; i++ {
		val, ok := l.Get(i)
		assert.False(t, ok)
		assert.Nil(t, val)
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
		assert.Nil(t, val)
	}
}

func TestTTLExpiration(t *testing.T) {
	l := New(128, WithTTL(200*time.Millisecond))
	require.NotNil(t, l)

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
	assert.Nil(t, val)
}

func TestAddReturns(t *testing.T) {
	l := New(1, WithTTL(2*time.Second))
	require.NotNil(t, l)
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
	assert.Nil(t, New(0, WithTTL(1)))
	assert.Nil(t, New(-1, WithTTL(1)))
	assert.Nil(t, New(1, WithTTL(-1)))
}

func TestSetUpdates(t *testing.T) {
	l := New(1, WithTTL(2*time.Second))
	require.NotNil(t, l)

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
	l := New(1, WithTTL(2*time.Second))
	require.NotNil(t, l)

	assert.False(t, l.Set(1, 1))
	v, ok := l.Get(1)
	assert.True(t, ok)
	assert.Equal(t, 1, v)

	assert.True(t, l.Del(1))
	assert.False(t, l.Del(2))
}

func TestWithoutReset(t *testing.T) {
	l := New(1, WithTTL(300*time.Millisecond), WithoutReset())
	require.NotNil(t, l)
	assert.False(t, l.Set(1, 1))

	time.Sleep(200 * time.Millisecond)

	v, ok := l.Get(1)
	assert.True(t, ok)
	assert.Equal(t, 1, v)

	time.Sleep(200 * time.Millisecond)

	v, ok = l.Get(1)
	assert.False(t, ok)
	assert.Nil(t, v)
}

func TestWithoutTTL(t *testing.T) {
	l := New(2)
	require.NotNil(t, l)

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
	assert.Nil(t, v)

	v, ok = l.Get(2)
	assert.True(t, ok)
	assert.Equal(t, 2, v)
}

func TestTTLAfterPurge(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	l := New(1, WithTTL(10*time.Millisecond))
	l.Set("bug", "foo")

	l.Purge()

	// the bug caused a panic here in a different goroutine, so it couldn't be
	// recovered in the test.
	// if the test completes successfully, then there was obviously no panic

	<-ctx.Done()
}

func TestPopEmptyHeap(t *testing.T) {
	var h ttlHeap
	heap.Push(&h, &entry{value: 1})
	heap.Pop(&h)

	assert.NotPanics(t, func() {
		heap.Pop(&h)
	})
}

func TestFullCacheTTLEviction(t *testing.T) {
	// Test that when an item with TTL is evicted, the TTL timer is cancelled
	// Otherwise, the key will be deleted earlier than it should
	l := New(5, WithTTL(1*time.Second))

	for i := 0; i < 6; i++ {
		l.Set(i, "test")
		if i == 0 {
			time.Sleep(500 * time.Millisecond)
		}
	}

	// 0 should have been evicted
	_, ok := l.Get(0)
	require.False(t, ok)
	// add 0 back in
	l.Set(0, "test")
	time.Sleep(500 * time.Millisecond)
	// 0 should still be there
	_, ok = l.Get(0)
	require.True(t, ok)
}
