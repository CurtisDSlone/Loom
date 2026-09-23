# Interfaces and embedding

An interface is a set of method signatures. A type satisfies it by having the methods; there is no
declaration of intent, which is what makes an interface something the consumer defines rather than
the provider.

Keep them small. io.Reader is one method and composes everywhere; an interface with eight methods
has one implementation and no reason to exist.

Accept interfaces, return structs: a function takes the narrowest interface it needs, and returns
a concrete type the caller can use fully.

A nil interface is not the same as an interface holding a nil pointer - the second is non-nil and
a common source of surprising != nil checks.
