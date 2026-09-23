# Goroutines and channels

A goroutine is a function running independently. Channels carry values between them.
Use sync.WaitGroup to wait for a set of goroutines. A closed channel reads as the zero value.
Prefer channels for passing ownership, mutexes for protecting state.
