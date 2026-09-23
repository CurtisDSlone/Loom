# context.Context: cancellation and deadlines

A Context carries a cancellation signal and a deadline across API boundaries. It is the first
parameter of any function that can block, conventionally named ctx.

    ctx, cancel := context.WithTimeout(parent, 5*time.Second)
    defer cancel()   // always, or the timer leaks until it fires

context.Background() is the root, used in main and in tests. context.TODO() marks a place where a
Context should be threaded through but has not been yet.

Select on ctx.Done() alongside real work; ctx.Err() says whether it was Canceled or
DeadlineExceeded. Never store a Context in a struct field - pass it.
