# Slices, maps and their gotchas

A slice is a view: pointer, length, capacity. Two slices can share an array, so writing through one
is visible through the other.

append may or may not reallocate. Always use the return value: s = append(s, x). Appending to a
slice of a slice can overwrite the original's elements when capacity allows.

Copy with copy(dst, src), which stops at the shorter. To clone, make then copy - a := b aliases.

A map has no order, and ranging one twice gives two orders. Sort the keys when output must be
stable. Reading a missing key gives the zero value; the two-value form tells you which.

A nil map reads fine and panics on write. A nil slice appends fine.
