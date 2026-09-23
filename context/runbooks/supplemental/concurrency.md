# Concurrency: goroutines, channels and what they cost

Read on demand, beside `go.md`, when a task starts something that runs on its own.

**Search words:** goroutine, concurrent, parallel, channel, worker, pool, race, mutex, lock,
WaitGroup, context, cancel, timeout, deadlock, atomic, sync

## The rules

- **Every goroutine has an owner who waits for it.** A `sync.WaitGroup`, a channel the caller reads
  to completion, or an `errgroup`. A goroutine nobody waits for is a leak, and the test that would
  have caught it finished first.
- **A goroutine that can block takes a `context.Context`.** It is the first parameter, named `ctx`,
  and it is checked - `select` on `ctx.Done()` alongside the real work.
- **The sender closes a channel, never the receiver**, and only when no other sender remains. A
  receive from a closed channel gives the zero value immediately, which is a loop that spins.
- **Prefer a channel for passing ownership, a mutex for protecting state.** If two goroutines need
  the same struct field, that is a mutex. If one is handing work to another, that is a channel.

## What vet and the race detector catch

`go vet` catches a `sync.Mutex` copied by value - passing a struct that holds one, or returning it.
Hold mutexes by pointer.

`go test -race` catches the rest, and it is worth running on anything with a goroutine in it. A
race that only shows under load is still a race.

## The shape that works

```go
func fetchAll(ctx context.Context, urls []string) ([]string, error) {
	out := make([]string, len(urls))
	var wg sync.WaitGroup
	errs := make(chan error, len(urls))

	for i, u := range urls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body, err := fetch(ctx, u)
			if err != nil {
				errs <- err
				return
			}
			out[i] = body // each goroutine owns its own index, so no lock is needed
		}()
	}
	wg.Wait()
	close(errs)
	if err := <-errs; err != nil {
		return nil, err
	}
	return out, nil
}
```

Writing to distinct indices of a slice needs no lock: the goroutines never touch the same memory.
Appending to a shared slice does.
