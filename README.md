# ttlru

[![GoDoc](https://godoc.org/github.com/joshuarubin/ttlru/v2?status.svg)](https://godoc.org/github.com/joshuarubin/ttlru/v2)

Package ttlru provides a simple, goroutine-safe cache with a fixed number of entries. Each entry has a per-cache defined TTL. By default, this TTL is reset on both modification and access to the value; use `WithoutReset` to disable this. As a result, if the cache is full and no items have expired, when adding a new item, the item with the soonest expiration will be evicted.

It is based on the LRU implementation in golang-lru:
[github.com/hashicorp/golang-lru](http://godoc.org/github.com/hashicorp/golang-lru)

Which in turn is based on the LRU implementation in groupcache:
[github.com/golang/groupcache/lru](http://godoc.org/github.com/golang/groupcache/lru)

## Usage

```go
cache, err := ttlru.New[string, int](128, ttlru.WithTTL(5*time.Minute))
if err != nil {
    log.Fatal(err)
}

cache.Set("key", 42)

value, ok := cache.Get("key")
fmt.Println(value, ok) // 42 true
```

Use `WithoutReset` to prevent `Get` and `Set` from resetting an entry's TTL:

```go
cache, err := ttlru.New[string, int](128,
    ttlru.WithTTL(5*time.Minute),
    ttlru.WithoutReset(),
)
```

## Install

```
go get github.com/joshuarubin/ttlru/v2
```
