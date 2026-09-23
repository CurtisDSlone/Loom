# Reversing and manipulating strings

A Go string is bytes, not characters. Indexing gives a byte; ranging gives runes.
To reverse a string safely, convert to []rune first, or multi-byte characters break.

    runes := []rune(s)
    for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
        runes[i], runes[j] = runes[j], runes[i]
    }

strings.Builder is the cheap way to concatenate in a loop.
